// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Start a run. StartRunButton opens StartRun, a sheet that builds StartRun's body from pickers: the suite, the
// dataset the cases come from, each candidate (a model with its thinking level, longest reply and temperature) and
// the baseline, the split, a sample with its seed, the repeats and the cap. The split opens on the one the suite's
// gate reads, on the dataset the run reads, which the server picks for a body that names none, so the run's
// result can be decided.
// Preview sends it to POST /admin/v1/eval/runs?dry_run=true and draws what the run will do, which writes and spends nothing;
// Start run sends the same body without dry_run. Any change clears the preview, so a run starts only as
// previewed. A run is not a config change: the route takes no note. Starting needs the role change. A trace
// or session suite's runs take only the candidate recorded.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import { createPortal, flushSync } from 'react-dom';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, ThinkingLevel } from '../../api/types';
import { count, decimal, money, utcStamp } from '../../lib/format';
import { useObjects, useSharedGet } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { navigate } from '../../shell/route';
import { can, useSession } from '../../session/session';
import { NumberField, RowList, Section, Select, Term } from '../../ui/form';
import { Button, Field, Segmented } from '../../ui/kit';
import { ModelPicker, ObjectPicker } from '../../ui/pickers';
import { Sheet } from '../../ui/Sheet';
import { ThinkingSelect } from '../../ui/ThinkingSelect';
import { toast } from '../../ui/Toast';
import { blankCandidate, CANDIDATE_KINDS, type CandidateDraft, type CandidateKind, candidateString, variantsOf } from './candidates';
import type { EvalRun, SuiteSpec } from './evals';
import { runHref } from './RunState';
import { TestedCard } from './RunTested';
import './start-run.css';

type StartBody = components['schemas']['StartRun'];
type Split = components['schemas']['EvalSplit'];
type Dataset = components['schemas']['Dataset'];
type DatasetList = components['schemas']['DatasetList'];
export type EvalRunPreview = components['schemas']['EvalRunPreview'];

// DEFAULT_CAP is the project's run cap when its settings set none (tests.run_cap_usd).
const DEFAULT_CAP = 5;
const NOTHING = 'nothing';
const MAX_CANDIDATES = 10;

interface Draft {
  suite: string | null;
  // null is the suite's own dataset; a name runs on that cases dataset of the operation.
  dataset: string | null;
  candidates: CandidateDraft[];
  // undefined is the default (baselineOf); null is Nothing.
  baseline?: CandidateDraft | null;
  // null is the default: the split the suite's gate reads (defaultSplit), left to the server.
  split: Split | null;
  repeats: number | null;
  cap: number | null;
  sample: number | null;
  // Sent only with a sample: a seed alone changes nothing.
  seed: number | null;
}

interface Problem { field: string; message: string }

// baselineOf is the run's baseline: the one picked, else the stable setup, unless a candidate already is.
function baselineOf(d: Pick<Draft, 'baseline' | 'candidates'>): CandidateDraft | null {
  if (d.baseline !== undefined) return d.baseline;
  return d.candidates.some((c) => c.kind === 'stable') ? null : { kind: 'stable' };
}

// rowProblem is what is missing or out of range in one candidate row, by the field it is about.
function rowProblem(c: CandidateDraft): Problem | undefined {
  if (c.kind === 'variant' && !c.variant) return { field: 'variant', message: 'Pick a variant.' };
  if (c.kind === 'model') {
    if (!c.model) return { field: 'model', message: 'Pick a model.' };
    if (c.maxTokens !== undefined && !(Number.isSafeInteger(c.maxTokens) && c.maxTokens >= 1)) {
      return { field: 'max_tokens', message: 'Longest reply takes a whole number of tokens, at least 1.' };
    }
    if (c.temperature !== undefined && !(c.temperature >= 0 && c.temperature <= 2)) {
      return { field: 'temperature', message: 'Temperature takes a number from 0 to 2.' };
    }
  }
  return undefined;
}

// startProblem is the first problem in the form's order, before anything is sent. The baseline counts
// first among the candidates, as the server lists it first, so a candidate that repeats it is marked. A
// suite with no dataset (a trace suite may have none) has no cases to run.
function startProblem(d: Draft, spec: SuiteSpec | undefined, traces: boolean): Problem | undefined {
  if (!d.suite) return { field: 'suite', message: 'Pick a suite.' };
  if (spec && !spec.dataset) {
    return { field: 'suite', message: 'This suite has no dataset: add one in the suite to run it.' };
  }
  if (!traces) {
    const rows = d.candidates.map((c, i) => ({ at: `candidates.${i}`, c }));
    const base = baselineOf(d);
    for (const r of base ? [...rows, { at: 'baseline', c: base }] : rows) {
      const p = rowProblem(r.c);
      if (p) return { field: `${r.at}.${p.field}`, message: p.message };
    }
    const seen = new Set<string>();
    for (const r of base ? [{ at: 'baseline', c: base }, ...rows] : rows) {
      const s = candidateString(r.c);
      if (seen.has(s)) return { field: `${r.at}.kind`, message: `${s} is listed twice.` };
      seen.add(s);
    }
  }
  if (d.repeats !== null && !(Number.isInteger(d.repeats) && d.repeats >= 1 && d.repeats <= 10)) {
    return { field: 'repeats', message: 'Runs each case takes a whole number from 1 to 10.' };
  }
  if (d.cap !== null && !(d.cap > 0)) return { field: 'cap_usd', message: 'Enter a spend cap above $0.' };
  if (d.sample !== null && !(Number.isInteger(d.sample) && d.sample >= 1)) {
    return { field: 'sample', message: 'Only some cases takes a whole number of cases, at least 1.' };
  }
  if (d.sample !== null && d.seed !== null && !Number.isSafeInteger(d.seed)) {
    return { field: 'seed', message: 'Seed takes a whole number.' };
  }
  return undefined;
}

// startBody is what Preview and Start run send: every field that is empty or at its default is left out.
function startBody(d: Draft, traces: boolean): StartBody {
  const body: StartBody = { kind: 'run', suite: d.suite ?? '' };
  if (!traces && d.dataset !== null) body.dataset = d.dataset;
  if (traces) {
    body.candidates = ['recorded'];
  } else {
    body.candidates = d.candidates.map(candidateString);
    const base = baselineOf(d);
    if (base) body.baseline = candidateString(base);
  }
  if (d.split !== null) body.split = d.split;
  if (d.repeats !== null) body.repeats = d.repeats;
  if (d.cap !== null) body.cap_usd = d.cap;
  if (d.sample !== null) body.sample = d.sample;
  if (d.sample !== null && d.seed !== null) body.seed = d.seed;
  return body;
}

const specOf = (o: ApiObject | undefined) => o?.spec as unknown as SuiteSpec | undefined;
const above0 = (n: number | undefined) => (n !== undefined && n > 0 ? n : undefined);
const plural = (n: number, one: string) => `${count(n)} ${n === 1 ? one : `${one}s`}`;

// suiteLine is a suite's line under its name: "support.reply · support-gold · 2 checks"; a trace or
// session suite names its subject in place of an operation.
function suiteLine(spec: SuiteSpec): string {
  const what = spec.operation ?? (spec.subject && spec.subject !== 'call' ? `${spec.subject} suite` : undefined);
  return [what, spec.dataset, plural(spec.scorers?.length ?? 0, 'check')].filter(Boolean).join(' · ');
}
// suiteHint is the picker's line under each suite. It is one function for every render, as ObjectPicker asks.
const suiteHint = (o: ApiObject) => suiteLine(specOf(o) ?? ({} as SuiteSpec));

// blankDraft is the form as it opens on suite: its own dataset, one variant to pick, compared with the stable
// setup, on the split the suite's gate reads.
const blankDraft = (suite: string | null): Draft => ({
  suite, dataset: null, candidates: [blankCandidate('variant')], split: null, repeats: null, cap: null, sample: null, seed: null,
});

// gateSplit is the split the suite's result reads: its gate's, holdout when it sets none.
const gateSplit = (spec: SuiteSpec | undefined): Split => spec?.gate?.split ?? 'holdout';

// defaultSplit is the split a run that names none runs on, as the server picks it: the gate's, or all when the
// dataset has no case on it.
function defaultSplit(spec: SuiteSpec | undefined, info: Dataset | undefined): Split {
  const gate = gateSplit(spec);
  return gate !== 'all' && info?.[gate] === 0 ? 'all' : gate;
}

// sentence is a note of the server's as a sentence: a capital first and a full stop.
const sentence = (s: string) => `${s.charAt(0).toUpperCase()}${s.slice(1)}${s.endsWith('.') ? '' : '.'}`;

// wrongSplit is the preview's line for a run whose split is not the one its result reads.
const wrongSplit = (split: Split, gate: Split) =>
  `this run is on the ${split} split, and the result reads the ${gate} split: the run will read undecided`;

// previewLines is what a preview says above what will be tested: how many answers the run makes, the cap
// it stops at, whether today's test spend would hold it paused, and the server's notes, such as that its
// result will read undecided.
export function previewLines(pv: EvalRunPreview): string[] {
  const { run, items } = pv;
  const lines: string[] = [];
  if (items === 0) {
    lines.push('Nothing to run: the dataset has no case on this split.');
  } else {
    const each = run.repeats > 1 ? `, ${count(run.repeats)} times each` : '';
    lines.push(`${plural(pv.tested.cases, 'case')}, ${plural(run.candidates.length, 'candidate')}${each}: ${plural(items, 'answer')} to make and score.`);
  }
  if (run.cap_usd > 0) lines.push(`It stops when it has spent ${money(run.cap_usd)}.`);
  if (run.status === 'paused') {
    const until = run.resume_at ? ` until ${utcStamp(run.resume_at)} UTC` : '';
    lines.push(`It starts paused${until}: today's test spend has reached the project's daily cap.`);
  }
  for (const n of pv.notes ?? []) lines.push(sentence(n));
  return lines;
}

// StartRunButton is Start a run, on suite when given, for the role change or above; for a lower role it
// draws nothing, as the route would refuse it. A started run's page opens and a toast says it started. The
// sheet is drawn in the page's body, but React passes its clicks up to where the button sits: in a table whose
// rows open on a click, a click in the sheet would open the row under it, so they stop at the sheet's wrapper.
export interface StartRunButtonProps {
  suite?: string; // the suite the form opens on; absent lets the person pick one
  variant?: 'primary' | 'outline'; // primary in a page's header or an empty state, outline in a table row
  size?: 'md' | 'sm'; // sm in a header or a row (the default), md in an empty state
}

export function StartRunButton({ suite, variant = 'outline', size = 'sm' }: StartRunButtonProps): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  if (!can(session, 'change')) return null;
  return (
    <>
      <Button size={size} variant={variant} onClick={() => setOpen(true)}>Start a run</Button>
      {open && (
        <span className="srun-host" onClick={(e) => e.stopPropagation()}>
          <StartRun suite={suite} onClose={() => setOpen(false)}
            onStarted={(run) => {
              setOpen(false);
              // The address first: a toast belongs to the screen the address names when it is said.
              navigate(runHref(run.id));
              toast(`Started the run ${run.id}.`);
            }} />
        </span>
      )}
    </>
  );
}

// StartRun is the sheet: the form in titled sections, and under them what a preview answered. suite fixes the
// suite it runs (a suite's row, Run again); without it the first field picks one. Preview sends the form with
// dry_run and draws what the run will do; Start run sends the same body without it and is off until a preview of
// what is set now has something to run. onStarted gets the run the server started. The sheet is drawn in the
// page's body, as the dialog it replaced was: a kit Sheet is drawn where it is rendered, and in a suite's row
// that is a table cell, whose styles would reach it and whose column a phone leaves off.
// The preview stays under the form and not in the sheet's aside: its card is a table with a column a side, and
// needs the form's width.
export function StartRun({ suite, onClose, onStarted }: { suite?: string; onClose(): void; onStarted(run: EvalRun): void }): ReactElement {
  const [draft, setDraft] = useState<Draft>(() => blankDraft(suite ?? null));
  const [problem, setProblem] = useState<Problem | null>(null);
  const [answer, setAnswer] = useState<string | null>(null);
  // preview is the server's answer to a dry run with the body it was for: Start run sends that body.
  const [preview, setPreview] = useState<{ body: StartBody; answer: EvalRunPreview } | null>(null);
  const [busy, setBusy] = useState<'preview' | 'start' | null>(null);
  // edits counts the form's changes: an answer to a preview sent before the last change is dropped.
  const edits = useRef(0);
  const form = useRef<HTMLDivElement>(null);
  const shown = useRef<HTMLElement>(null);
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);
  // A new preview is brought into view under the form.
  useEffect(() => {
    if (preview) shown.current?.scrollIntoView?.({ block: 'nearest' });
  }, [preview]);

  const suites = useObjects('suite');
  const specFor = (name: string | null) => specOf(suites.data?.find((o) => o.name === name));
  const spec = specFor(draft.suite);
  const traces = !!spec && (spec.subject ?? 'call') !== 'call';
  const settings = useApi<ApiObject>('/admin/v1/objects/settings/project');
  const projectCap = above0((settings.data?.spec as { tests?: { run_cap_usd?: number } } | undefined)?.tests?.run_cap_usd);
  const capDefault = above0(spec?.cap_usd) ?? projectCap ?? DEFAULT_CAP;
  const repeatsDefault = above0(spec?.repeats) ?? 1;
  // datasetName is the dataset the run reads: the one picked under Cases from, else the suite's.
  const datasetName = traces ? undefined : draft.dataset ?? spec?.dataset;
  const info = useApi<Dataset>(datasetName ? `/admin/v1/eval/datasets/${encodeURIComponent(datasetName)}` : null);

  const errorFor = (field: string) => (problem?.field === field ? problem.message : undefined);
  // update takes any change of the form: it clears the problem, the server's answer and the preview, so
  // Start run waits for a preview of what is set now.
  const update = (next: Draft) => {
    edits.current += 1;
    setDraft(next);
    setProblem(null);
    setAnswer(null);
    setPreview(null);
  };
  const set = (part: Partial<Draft>) => update({ ...draft, ...part });
  // Another suite may run another operation: its variants start over, and so does the dataset, back to the suite's.
  // A dataset picked that is the next suite's own goes back to the suite's too: Cases from lists it as that.
  const pickSuite = (name: string | null) => {
    const next = specFor(name);
    const same = next?.operation === spec?.operation;
    const clear = (c: CandidateDraft): CandidateDraft => (c.kind === 'variant' && !same ? blankCandidate('variant') : c);
    update({
      ...draft, suite: name, dataset: same && draft.dataset !== next?.dataset ? draft.dataset : null, candidates: draft.candidates.map(clear),
      baseline: draft.baseline ? clear(draft.baseline) : draft.baseline,
    });
  };

  // send previews the run (dryRun) or starts it. A preview sends the form; a problem in it is marked on its
  // field, with the focus on it, and nothing is sent. A preview's answer, or its refusal, that comes back
  // after the form changed is dropped: what it says is not about what is set now. Start run sends the body
  // the preview was for, so the run starts exactly as previewed.
  const send = async (dryRun: boolean) => {
    if (busy) return;
    let body: StartBody;
    if (dryRun) {
      const p = startProblem(draft, spec, traces);
      if (p) {
        flushSync(() => setProblem(p));
        form.current?.querySelector<HTMLElement>(`[data-field="${p.field}"]`)
          ?.querySelector<HTMLElement>('input:not([type="hidden"]), select, textarea, button')?.focus();
        return;
      }
      body = startBody(draft, traces);
    } else {
      if (!preview) return;
      body = preview.body;
    }
    const at = edits.current;
    const current = () => live.current && (!dryRun || at === edits.current);
    setBusy(dryRun ? 'preview' : 'start');
    setAnswer(null);
    try {
      if (dryRun) {
        const answer = await api.send<EvalRunPreview>('POST', '/admin/v1/eval/runs', body, { dryRun: true });
        if (current()) setPreview({ body, answer });
      } else {
        const run = await api.send<EvalRun>('POST', '/admin/v1/eval/runs', body);
        if (live.current) onStarted(run);
      }
    } catch (err) {
      if (current()) setAnswer(err instanceof ApiError ? err.message : 'Something went wrong. Try again.');
    } finally {
      if (live.current) setBusy(null);
    }
  };

  const close = () => {
    if (!busy) onClose();
  };
  const ready = !!preview && preview.answer.items > 0;
  const split = draft.split ?? defaultSplit(spec, info.data);
  const gate = gateSplit(spec);
  const splitLabel = (label: string, n: number | undefined) => (n === undefined ? label : <>{label} <span className="srun-n">{count(n)}</span></>);

  return createPortal(
    <Sheet title="Start a run" className="ev-run" onClose={close} aria-busy={busy ? true : undefined}
      primary={
        <>
          <Button variant={preview ? 'outline' : 'primary'} held={!!busy} onClick={() => void send(true)}>
            {busy === 'preview' ? 'Previewing' : 'Preview'}
          </Button>
          <Button variant={preview ? 'primary' : 'outline'} disabled={!ready} held={busy === 'start'} onClick={() => void send(false)}>
            {busy === 'start' ? 'Starting' : 'Start run'}
          </Button>
        </>
      }>
      <div ref={form} className="srun-sheet">
        <p className="srun-lede">Runs every case through the setups you pick, scores each answer and compares them. Preview it first: nothing is spent until you start it.</p>
        <Section title="The suite" hint="Its checks score every answer. The cases come from its dataset unless you pick another.">
          {suite ? (
            <div className="srun-fixed">
              <span className="srun-lbl">Suite</span>
              <span className="mono">{suite}</span>
              {spec && <span className="muted">{suiteLine(spec)}</span>}
            </div>
          ) : (
            <Field label="Suite" data-field="suite" error={errorFor('suite')}>
              <ObjectPicker kind="suite" value={draft.suite} onChange={pickSuite} hint={suiteHint} placeholder="Pick a suite" />
            </Field>
          )}
          {spec && !traces && <CasesFrom spec={spec} value={draft.dataset} onChange={(v) => set({ dataset: v })} />}
        </Section>
        {traces ? (
          <Section title="What to test">
            <p className="srun-rec">The recorded traces of its dataset (<span className="mono">recorded</span>)</p>
          </Section>
        ) : (
          <>
            <Section title="What to test"
              hint={<>Each setup, a <Term help="One setup to score: a variant of the operation, a model with a thinking level, or what runs today.">candidate</Term>, answers every case.</>}>
              {/* data-field sits on the body, not on the section: a refused field is focused through its first
                  control, and on the section that would be the term in its hint. */}
              <div data-field="candidates">
                <RowList<CandidateDraft> label="What to test" rows={draft.candidates} min={1} max={MAX_CANDIDATES} addLabel="Add a candidate"
                  blank={() => blankCandidate('variant')} onChange={(rows) => set({ candidates: rows })}
                  render={(c, setRow, i) => (
                    <CandidateRow at={`candidates.${i}`} label={`Candidate ${i + 1}`} value={c} operation={spec?.operation} errorFor={errorFor}
                      onChange={(v) => v && setRow(v)} />
                  )} />
              </div>
            </Section>
            <Section title="Compare with"
              hint={<>The <Term help="The setup every candidate is compared with, case by case.">baseline</Term>. The result says whether each candidate is better or worse than it.</>}>
              <div data-field="baseline">
                <CandidateRow at="baseline" label="Compare with" value={baselineOf(draft)} nothing operation={spec?.operation} errorFor={errorFor}
                  onChange={(v) => set({ baseline: v })} />
              </div>
            </Section>
          </>
        )}
        <Section title="Cases and limits">
          <div className="field" data-field="split">
            <span className="srun-lbl">Which cases</span>
            <Segmented<Split> label="Which cases" value={split} onChange={(s) => set({ split: s })} options={[
              { value: 'dev', label: splitLabel('Dev', info.data?.dev) },
              { value: 'holdout', label: splitLabel('Held out', info.data?.holdout) },
              { value: 'all', label: splitLabel('All', info.data?.cases) },
            ]} />
            <div className="field-hint">{split === gate ? 'Tune on dev. Held out gives the honest score.' : sentence(wrongSplit(split, gate))}</div>
          </div>
          <div className="srun-grid">
            <Field label="Only some cases" data-field="sample" error={errorFor('sample')}>
              <NumberField integer min={1} unit="cases, at random" placeholder="All" value={draft.sample} onChange={(v) => set({ sample: v })} />
            </Field>
            <Field label="Seed" hint="The same seed picks the same cases again." data-field="seed" error={errorFor('seed')}>
              <NumberField integer placeholder="0" disabled={draft.sample === null} value={draft.seed} onChange={(v) => set({ seed: v })} />
            </Field>
            <Field label="Runs each case" data-field="repeats" error={errorFor('repeats')}>
              <NumberField integer min={1} max={10} unit="times" placeholder={decimal(repeatsDefault)} value={draft.repeats}
                onChange={(v) => set({ repeats: v })} />
            </Field>
            <Field label="Spend cap" hint="The run stops when it has spent this." data-field="cap_usd" error={errorFor('cap_usd')}>
              <NumberField above={0} unit="USD" placeholder={decimal(capDefault)} value={draft.cap} onChange={(v) => set({ cap: v })} />
            </Field>
          </div>
        </Section>
        {answer && <div className="dlg-err" role="alert">{answer}</div>}
        {preview && (
          <section ref={shown} className="srun-pv" aria-label="Preview">
            <h3 className="srun-h">What will be tested</h3>
            <div className="srun-pvl">{previewLines(preview.answer).map((l) => <p key={l}>{l}</p>)}</div>
            <TestedCard tested={preview.answer.tested} />
          </section>
        )}
      </div>
    </Sheet>,
    document.body,
  );
}

// CasesFrom picks the run's dataset: the suite's own (null, sent as nothing), or another cases dataset of the suite's
// operation, or of none, which the server accepts too.
function CasesFrom({ spec, value, onChange }: { spec: SuiteSpec; value: string | null; onChange(v: string | null): void }): ReactElement {
  const list = useSharedGet<DatasetList>('/admin/v1/eval/datasets');
  const others = (list.data?.datasets ?? []).filter((d) => d.kind === 'cases' && (d.subject ?? 'call') === 'call' &&
    (!d.operation || d.operation === spec.operation) && d.name !== spec.dataset);
  const options = [
    { value: '', label: spec.dataset ? `The suite's dataset (${spec.dataset})` : "The suite's dataset" },
    ...others.map((d) => ({ value: d.name, label: d.name })),
  ];
  return (
    <Field label="Cases from" hint="Run on another dataset of the same operation, or keep the suite's." data-field="dataset">
      <Select value={value ?? ''} options={options} onChange={(v) => onChange(v || null)} />
    </Field>
  );
}

const KIND_OPTIONS = CANDIDATE_KINDS;
const BASELINE_OPTIONS: { value: CandidateKind | typeof NOTHING; label: string }[] = [{ value: NOTHING, label: 'Nothing' }, ...CANDIDATE_KINDS];

const complete = (c: CandidateDraft) => !(c.kind === 'variant' && !c.variant) && !(c.kind === 'model' && !c.model);

// CandidateRow is one candidate: its kind and that kind's fields, then the string it sends. With nothing,
// it is the baseline's row, whose first choice is Nothing (value null).
function CandidateRow({ at, label, value, nothing, operation, errorFor, onChange }: {
  at: string;
  label: string;
  value: CandidateDraft | null;
  nothing?: boolean;
  operation?: string;
  errorFor(field: string): string | undefined;
  onChange(v: CandidateDraft | null): void;
}): ReactElement {
  const f = (key: string) => ({ 'data-field': `${at}.${key}`, error: errorFor(`${at}.${key}`) });
  return (
    <div className="srun-cand" role="group" aria-label={label}>
      <div className="srun-cgrid">
        <Field label="Kind" {...f('kind')}>
          {nothing ? (
            <Select value={value?.kind ?? NOTHING} options={BASELINE_OPTIONS} onChange={(k) => onChange(k === NOTHING ? null : blankCandidate(k))} />
          ) : (
            <Select value={value!.kind} options={KIND_OPTIONS} onChange={(k) => onChange(blankCandidate(k))} />
          )}
        </Field>
        {value?.kind === 'variant' && (
          <VariantField operation={operation} value={value.variant} onChange={(v) => onChange({ kind: 'variant', variant: v })} {...f('variant')} />
        )}
        {value?.kind === 'model' && (
          <>
            <Field label="Model" {...f('model')}>
              <ModelPicker value={value.model || null} onChange={(m) => onChange({ ...value, model: m ?? '' })} />
            </Field>
            <Field label="Thinking" {...f('thinking')}>
              <ThinkingSelect model={value.model || undefined} value={value.thinking}
                onChange={(t) => onChange({ ...value, thinking: t as ThinkingLevel | undefined })} />
            </Field>
            <Field label="Longest reply" {...f('max_tokens')}>
              <NumberField integer min={1} unit="tokens" placeholder="Default" value={value.maxTokens ?? null}
                onChange={(n) => onChange({ ...value, maxTokens: n ?? undefined })} />
            </Field>
            <Field label="Temperature" {...f('temperature')}>
              <NumberField min={0} max={2} step={0.1} placeholder="Default" value={value.temperature ?? null}
                onChange={(n) => onChange({ ...value, temperature: n ?? undefined })} />
            </Field>
          </>
        )}
      </div>
      {value && complete(value) && (
        <div className="srun-sent">
          {value.kind === 'stable' && 'What the operation serves today. '}The run names it <span className="mono">{candidateString(value)}</span>.
        </div>
      )}
    </div>
  );
}

// VariantField picks a variant of the suite's operation, each with its model when it sets one.
function VariantField({ operation, value, onChange, error, ...rest }: {
  operation?: string;
  value: string;
  onChange(v: string): void;
  error?: string;
  'data-field': string;
}): ReactElement {
  if (!operation) {
    return (
      <Field label="Variant" error={error} {...rest}>
        <Select value={value} options={[]} placeholder="Pick a suite first" disabled onChange={onChange} />
      </Field>
    );
  }
  return <OperationVariants operation={operation} value={value} onChange={onChange} error={error} {...rest} />;
}

function OperationVariants({ operation, value, onChange, error, ...rest }: {
  operation: string;
  value: string;
  onChange(v: string): void;
  error?: string;
  'data-field': string;
}): ReactElement {
  const op = useSharedGet<ApiObject>(`/admin/v1/objects/operation/${encodeURIComponent(operation)}`);
  const loading = op.loading && !op.data;
  const options = loading ? [] : variantsOf(op.data).map((v) => ({ value: v.name, label: v.model ? `${v.name} · ${v.model}` : v.name }));
  const hint = op.error ? `The variants of ${operation} could not be read: ${op.error instanceof ApiError ? op.error.message : 'something went wrong'}.` : undefined;
  return (
    <Field label="Variant" hint={hint} error={error} {...rest}>
      <Select value={value} options={options} placeholder={loading ? 'Loading the variants' : 'Pick a variant'} onChange={onChange} />
    </Field>
  );
}
