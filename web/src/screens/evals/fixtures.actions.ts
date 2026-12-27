// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The run actions' routes, for `pnpm demo` and the tests: POST /admin/v1/eval/runs answers a preview with
// dry_run=true and a start without it, POST .../stop a stop, and POST .../rescore answers a rescore's preview
// with dry_run=true, built from the run as the start's preview is, and a started rescore without it (the
// fixture rescore run-q0). A start keeps the run its preview shows under a new id (run-new-1, run-new-2, ...),
// running, so the runs list and the page it opens show it; a stop keeps too: the run reads stopped from then on,
// in the list, on its page and in its result. A preview on another dataset names it, and keeps support-gold's counts; an experiment's replay passes
// the counts of the dataset it made. Every name is invented.
import type { components } from '../../api/schema';
import type { ModelSpec } from '../../api/types';
import { setKindObject } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { levelsOf, nearestLevel } from '../../lib/thinking';
import type { CandidateRan, EvalRun, RunCheck, RunSide, RunTested, SuiteSpec } from './evals';
import { calibrations, RUN_ORDER, runs, suiteObjects } from './fixtures.data';
import { runTested } from './fixtures.tested';
import { runningVerdicts, runVerdicts } from './fixtures.verdicts';

type StartBody = components['schemas']['StartRun'];
type EvalRunPreview = components['schemas']['EvalRunPreview'];
type Scorer = SuiteSpec['scorers'][number];

// Counts is a dataset's cases on each split. CASES is support-gold's, as the run fixtures hold them: 34 dev and 6
// held out.
type Counts = { dev: number; holdout: number; all: number };
const CASES: Counts = { dev: 34, holdout: 6, all: 40 };
// DEFAULT_CAP is the project's run cap when neither the request nor the suite sets one.
const DEFAULT_CAP = 5;
// QUESTION is what the judges of the fixtures ask, as the run fixtures and the judges screen say it.
const QUESTION = 'Does the reply answer what the customer asked?';

const fail = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const specOf = (name: string | undefined) => suiteObjects.find((o) => o.name === name)?.spec as unknown as SuiteSpec | undefined;

// kindOf is a candidate string's kind as the server parses it: a model: candidate is a settings one.
function kindOf(raw: string): RunSide['kind'] {
  if (raw === 'stable') return 'stable';
  return raw.startsWith('variant:') ? 'variant' : 'settings';
}

// ranOf is what a candidate runs on support.reply, as the registry sets it: stable and the default variant large-1
// at thinking medium with 1024 tokens on the production prompt (v1), concise large-1 at max on prompt v3, another variant
// the default's settings with its own thinking level, and a model: candidate its model, at its thinking level, max
// tokens and temperature when set. Each level is sent as the model takes it (the nearest level it has, none on a
// model with no thinking control), and each model at the version the registry holds, as a run started now runs it.
function ranOf(raw: string): CandidateRan {
  const base: CandidateRan = {
    source: 'gateway', operation: 'support.reply', variant: 'default', model: 'large-1', model_version: 4, vendors: ['fake-a', 'fake-b'],
    thinking: 'medium', thinking_sent: 'medium', max_tokens: 1024, prompt: 'support/reply-system', prompt_version: 1, prompt_label: 'production',
  };
  if (raw === 'variant:concise') {
    return { ...base, variant: 'concise', ...sentOn('large-1', 'max'), prompt_version: 3, prompt_label: undefined };
  }
  if (raw.startsWith('variant:')) {
    const variant = raw.slice('variant:'.length);
    const op = setKindObject('operation', 'support.reply')?.spec as { variants?: { name: string; settings?: { thinking?: string } }[] } | undefined;
    const thinking = op?.variants?.find((v) => v.name === variant)?.settings?.thinking as CandidateRan['thinking'] | undefined;
    return { ...base, variant, ...(thinking && sentOn(base.model!, thinking)) };
  }
  const m = /^model:([^,]+)(?:,thinking=([a-z]+))?(?:,max_tokens=(\d+))?(?:,temperature=([\d.]+))?/.exec(raw);
  if (!m) return base;
  const { thinking_sent: _sent, ...rest } = base;
  return {
    ...rest, model: m[1], ...sentOn(m[1], (m[2] ?? base.thinking) as CandidateRan['thinking']),
    ...(m[3] && { max_tokens: Number(m[3]) }), ...(m[4] && { temperature: Number(m[4]) }),
  };
}

// sentOn is a model's version and the level it is sent for thinking, from the registry's model when it holds one;
// without the registry, the version its seeds are at.
function sentOn(model: string, thinking: CandidateRan['thinking']): Pick<CandidateRan, 'model_version' | 'thinking' | 'thinking_sent'> {
  const m = setKindObject('model', model) as { version: number; spec: ModelSpec } | undefined;
  if (!m || !thinking) return { model_version: m?.version ?? 4, thinking, thinking_sent: thinking };
  const sent = nearestLevel(levelsOf(m.spec), thinking) as CandidateRan['thinking_sent'] | undefined;
  return { model_version: m.version, thinking, ...(sent && { thinking_sent: sent }) };
}

// checkOf is a suite's scorer as a run's check. A judge counts only at gate, and no fixture judge is; a
// pairwise judge never counts.
function checkOf(s: Scorer): RunCheck {
  if (s.type === 'judge' || s.type === 'pairwise') {
    const cal = s.judge ? calibrations[s.judge] : undefined;
    return {
      name: s.name, type: s.type, kind: 'judge', required: false, sufficient: false, counts: false,
      says: s.type === 'pairwise' ? `judge ${s.judge} compares the answer with the baseline's, asking: ${QUESTION}` : `judge ${s.judge} asks: ${QUESTION}`,
      judge: s.judge, judge_version: cal?.version, judge_status: cal?.status, judge_models: ['small-2'],
    };
  }
  return { name: s.name, type: s.type, kind: 'code', required: false, sufficient: false, counts: true, says: `the answer matches "${s.pattern ?? ''}"` };
}

// preview answers a dry run of body as the server would: the run as it would start (no id), on the split the
// body names, else the one the suite's gate reads (all when the dataset has none of its cases), what it would
// test with the cases it would score, its items, the cases times the candidates times the repeats, and its notes.
// counts is the dataset's cases: support-gold's, unless the caller made the dataset (an experiment's replay).
function preview(body: StartBody, counts = CASES): { status?: number; body?: unknown } {
  const spec = specOf(body.suite);
  if (!spec) return fail(400, 'invalid', `suite ${body.suite ?? ''} does not exist`);
  const raws = [...(body.baseline ? [body.baseline] : []), ...(body.candidates ?? [])];
  if (!raws.length) return fail(400, 'invalid', 'a run needs at least one candidate');
  const gate = spec.gate?.split ?? 'holdout';
  const split = body.split ?? (counts[gate] > 0 ? gate : 'all');
  const notes: string[] = [];
  if (!body.split && split === 'all' && gate !== 'all') notes.push(`dataset ${spec.dataset} has no case on the ${gate} split, so this run is on the all split`);
  if (split !== gate) notes.push(`this run is on the ${split} split, and the result reads the ${gate} split: the run will read undecided`);
  const repeats = body.repeats ?? spec.repeats ?? 1;
  const cases = Math.min(counts[split], body.sample ?? Infinity);
  // The server lists the baseline first: with one, the first side is the baseline.
  const sides: RunSide[] = raws.map((raw, i) => ({
    candidate: raw, role: !!body.baseline && i === 0 ? 'baseline' : 'candidate', kind: kindOf(raw), ran: ranOf(raw),
  }));
  const tested: RunTested = {
    operation: spec.operation, dataset: body.dataset ?? spec.dataset, split, cases, dataset_cases: counts.all, repeats, item_pass: spec.item_pass ?? 0.5,
    suite_version: 1, gate: { split: 'holdout', min_n: 20, max_grader_errors: 0.1, max_errors: 0.1, ...spec.gate },
    checks: spec.scorers.map(checkOf), sides,
    ...(body.sample !== undefined && { sample_n: body.sample }),
  };
  // As the server's previewNotes: a run on fewer cases than the gate's min_n, or with no check that counts, reads undecided.
  const minN = tested.gate?.min_n ?? 20;
  if (cases > 0 && cases < minN) notes.push(`this run scores ${cases} ${cases === 1 ? 'case' : 'cases'}, fewer than the ${minN} its gate needs (min_n): the run will read undecided`);
  if (cases > 0 && !tested.checks.some((c) => c.counts)) notes.push('no score counts: no judge is trusted yet and the suite has no code check, so the run will read undecided');
  const run: EvalRun = {
    ...runs['run-q3'], id: '', suite: body.suite, dataset: body.dataset ?? spec.dataset, split, repeats, sample_n: body.sample, baseline: body.baseline,
    candidates: sides.map((s) => ({ kind: s.kind, raw: s.candidate, ran: s.ran })),
    status: 'running', cap_usd: body.cap_usd ?? spec.cap_usd ?? DEFAULT_CAP, spent_usd: 0, summary: null, finished_at: null,
  };
  const answer: EvalRunPreview = { run, tested, items: cases * raws.length * repeats, ...(notes.length > 0 && { notes }) };
  return { body: answer };
}

// started counts the runs the demo started, for their ids.
let started = 0;

// startRun starts body as the server does without dry_run: the run its preview shows, under a new id (run-new-1,
// run-new-2, ...), kept so the runs list and its page show it. An experiment's replay starts its run here too, on the
// dataset it made, whose counts it passes.
export function startRun(body: StartBody, counts = CASES): { status?: number; body?: unknown } {
  const spec = specOf(body.suite);
  if (!spec) return fail(400, 'invalid', `suite ${body.suite ?? ''} does not exist`);
  const res = preview(body, counts);
  if (res.status) return res;
  const { run, tested } = res.body as EvalRunPreview;
  const id = `run-new-${++started}`;
  runs[id] = { ...run, id, specs: { ...run.specs, suite: spec }, created_at: new Date().toISOString() };
  // The server counts the cases with a result (internal/api/eval_tested.go): none yet on a run just started.
  runTested[id] = { ...tested, cases: 0 };
  // Its verdicts are a running run's, as the run page reads them.
  runVerdicts[id] = runningVerdicts(runs[id], spec, calibrations);
  RUN_ORDER.unshift(id);
  return { status: 201, body: runs[id] };
}

// STOP_REASON is why a run a person stopped says it stopped, as the server writes it.
const STOP_REASON = 'requested';

// stopRun ends a fixture run as the server's stop does, and keeps it: the next read of the run or of the list says
// stopped, with when and why. Its verdicts stay undecided, and say so as evalgate words a stopped run: the line
// "the run is still running" becomes the stop's, in each verdict's reasons and in its sentence.
function stopRun(id: string): EvalRun {
  runs[id] = { ...runs[id], status: 'stopped', stop_reason: STOP_REASON, finished_at: new Date().toISOString() };
  runVerdicts[id] = (runVerdicts[id] ?? []).map((v) => ({
    ...v,
    sentence: v.sentence.replace('the run is still running.', `the run was stopped (${STOP_REASON}).`),
    reasons: v.reasons.map((r) => (r.code === 'run_running'
      ? { code: 'run_stopped' as const, effect: r.effect, text: `the run was stopped: ${STOP_REASON}`, why: STOP_REASON }
      : r)),
  }));
  return runs[id];
}

// The start's path is a pattern, not the string: these routes come before the runs list's GET on the same
// path, and a test that looks a route up by its path string finds that one.
export const actionFixtures: FixtureRoute[] = [
  {
    method: 'POST',
    path: /^\/admin\/v1\/eval\/runs$/,
    reply: (req) => {
      const body = JSON.parse(req.body ?? '{}') as StartBody;
      return req.query.get('dry_run') === 'true' ? preview(body) : startRun(body);
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/eval\/runs\/([^/]+)\/stop$/,
    reply: (_req, m) => {
      const id = decodeURIComponent(m![1]);
      const run = runs[id];
      if (!run) return fail(404, 'not_found', `no run ${id}`);
      if (run.status !== 'running' && run.status !== 'paused') return fail(409, 'conflict', `run ${id} is already ${run.status}`);
      return { body: stopRun(id) };
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/eval\/runs\/([^/]+)\/rescore$/,
    reply: (req, m) => {
      const id = decodeURIComponent(m![1]);
      const parent = runs[id];
      if (!parent) return fail(404, 'not_found', `run ${id} does not exist`);
      if (parent.kind !== 'run' && parent.kind !== 'rescore') return fail(400, 'invalid', 'only runs of kind run or rescore can be re-scored');
      const body = JSON.parse(req.body || '{}') as { cap_usd?: number; fresh?: boolean };
      if (req.query.get('dry_run') !== 'true') return { status: 201, body: runs['run-q0'] };
      const out = preview({
        suite: parent.suite, baseline: parent.baseline, split: parent.split, repeats: parent.repeats, cap_usd: body.cap_usd,
        candidates: parent.candidates.map((c) => c.raw).filter((raw) => raw !== parent.baseline),
        ...(parent.sample_n ? { sample: parent.sample_n } : {}),
      });
      if (!out.body) return out;
      // A rescore generates nothing: each side keeps what the parent ran, or, when the parent kept none, the
      // answers recorded in it, as the server says.
      const ran = (raw: string): CandidateRan =>
        parent.candidates.find((c) => c.raw === raw)?.ran ?? { source: 'recorded', recorded_run: parent.id };
      const pv = out.body as EvalRunPreview;
      return {
        body: {
          ...pv,
          run: { ...pv.run, kind: 'rescore', parent_run: parent.id, fresh: body.fresh ?? false,
            candidates: pv.run.candidates.map((c) => ({ ...c, ran: ran(c.raw) })) },
          tested: { ...pv.tested, sides: pv.tested.sides.map((sd) => ({ ...sd, ran: ran(sd.candidate) })) },
        },
      };
    },
  },
];
