// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The words of "What was tested": the data a run read, what each side ran, each check and the bar to pass,
// from the run's `tested`. Pure functions, so every sentence a person reads is tested on its own.
import { count, dateShort, decimal, duration, percent } from '../../lib/format';
import { priceUsd } from '../../lib/objects';
import { LEVEL_WORDS } from '../../ui/ThinkingSelect';
import { fmtKappa } from '../judges/judges';
import { plural, type RunCheck, type RunSide, type RunTested } from './evals';

type Ran = NonNullable<RunSide['ran']>;

// ROLE_WORDS head each side's column.
export const ROLE_WORDS: Record<RunSide['role'], string> = { baseline: 'Baseline', candidate: 'Candidate' };

export const NOT_RECORDED = 'Not recorded: this run started before bobr kept what each side ran.';

// splitWords is a split as a sentence names it: "the dev split", "the held-out split", "every split".
export function splitWords(split: RunTested['split']): string {
  if (split === 'all') return 'every split';
  return split === 'holdout' ? 'the held-out split' : `the ${split} split`;
}

// casesWords is the data the run read: "33 of 120 cases, the dev split, as of Dec 10". The dataset's own count
// is left out when there is none (no dataset, or one deleted since); a sample and repeats are said when set:
// "20 of 1,200 cases, a sample of 20, the held-out split, each run 3 times". While the run is running or paused
// (running), the count is the cases with a result so far, of total, the cases the run reads, when it is known:
// "9 of 34 cases so far, the dev split"; else of the dataset's own count over every split.
export function casesWords(
  t: Pick<RunTested, 'cases' | 'dataset_cases' | 'sample_n' | 'split' | 'dataset_as_of' | 'repeats'>, running = false, total?: number,
): string {
  const of = running && total !== undefined ? total : t.dataset_cases;
  const parts = [(of !== undefined ? `${count(t.cases)} of ${plural(of, 'case')}` : plural(t.cases, 'case')) + (running ? ' so far' : '')];
  if (t.sample_n) parts.push(`a sample of ${count(t.sample_n)}`);
  parts.push(splitWords(t.split));
  if (t.dataset_as_of) parts.push(`as of ${dateShort(t.dataset_as_of)}`);
  if (t.repeats > 1) parts.push(`each run ${count(t.repeats)} times`);
  return parts.join(', ');
}

// runTotal is how many cases a run reads: the cases of its split, at most its sample. Every split's count is the
// run's own (dataset_cases); one split's comes from the dataset's counts now (GET /admin/v1/eval/datasets/{name}),
// so a dataset edited during the run can make it differ. undefined when it is not known.
export function runTotal(t: Pick<RunTested, 'dataset_cases' | 'split' | 'sample_n'>, counts?: { dev: number; holdout: number }): number | undefined {
  const all = t.split === 'all' ? t.dataset_cases : t.split === 'dev' ? counts?.dev : t.split === 'holdout' ? counts?.holdout : undefined;
  if (all === undefined || all === null) return undefined;
  return t.sample_n ? Math.min(t.sample_n, all) : all;
}

export type RowKey = 'model' | 'thinking' | 'prompt' | 'max_tokens' | 'temperature' | 'vendors' | 'variant';

// SideCell is one fact of one side: its value, in mono when it is a name and linked when that name has a page
// (vendors, each a link, for the vendors a side ran on), a version after it, and a muted note under it.
export interface SideCell { value: string; mono?: boolean; link?: 'model' | 'prompt'; vendors?: string[]; version?: string; note?: string }

export interface SideRow { key: RowKey; label: string; cells: (SideCell | undefined)[]; differs: boolean }

// shown says whether a side shows its facts in rows: it ran through the gateway and resolved at start. Every
// other side shows one note in place of its rows (sideNote).
function shown(s: RunSide): s is RunSide & { ran: Ran } {
  return !!s.ran && s.ran.source === 'gateway' && !s.ran.error;
}

const level = (l: string) => LEVEL_WORDS[l] ?? l;
const version = (v: number | undefined) => (v ? `v${v}` : undefined);

const ROWS: { key: RowKey; label: string; cell(r: Ran): SideCell | undefined }[] = [
  { key: 'model', label: 'Model', cell: (r) => (r.model ? { value: r.model, mono: true, link: 'model', version: version(r.model_version) } : undefined) },
  {
    key: 'thinking', label: 'Thinking', cell: (r) => {
      // An empty thinking_sent beside an asked level: the model has no thinking control, so nothing was sent. Asking
      // none of it is what its calls get anyway, so that says nothing more (lib/thinking levelShown).
      if (r.thinking) {
        const unsent = !r.thinking_sent && r.thinking !== 'none';
        const note = unsent ? 'not sent' : r.thinking_sent && r.thinking_sent !== r.thinking ? `sent as ${level(r.thinking_sent)}` : undefined;
        return { value: level(r.thinking), note };
      }
      return r.thinking_sent ? { value: `Sent as ${level(r.thinking_sent)}` } : undefined;
    },
  },
  {
    key: 'prompt', label: 'Prompt', cell: (r) => (r.prompt ? {
      value: r.prompt, mono: true, link: 'prompt', version: version(r.prompt_version),
      note: r.prompt_label ? `the ${r.prompt_label} label` : undefined,
    } : undefined),
  },
  { key: 'max_tokens', label: 'Max output tokens', cell: (r) => (r.max_tokens ? { value: count(r.max_tokens) } : undefined) },
  { key: 'temperature', label: 'Temperature', cell: (r) => (typeof r.temperature === 'number' ? { value: decimal(r.temperature) } : undefined) },
  { key: 'vendors', label: 'Vendors', cell: (r) => (r.vendors?.length ? { value: r.vendors.join(', then '), mono: true, vendors: r.vendors } : undefined) },
  { key: 'variant', label: 'Variant', cell: (r) => (r.variant ? { value: r.variant, mono: true } : undefined) },
];

const same = (c: SideCell | undefined) => (c ? `${c.value}|${c.version ?? ''}|${c.note ?? ''}` : '');

// sideRows is "What each side ran" as rows, in this order: model, thinking, prompt, max output tokens,
// temperature, vendors, variant. cells[i] is sides[i]'s: undefined for a side that shows a note instead, or
// that left the fact unset. A row no side sets is left out. A row differs when two sides that show their facts
// have different values in it, an unset value included.
export function sideRows(sides: RunSide[]): SideRow[] {
  const out: SideRow[] = [];
  for (const def of ROWS) {
    const cells = sides.map((s) => (shown(s) ? def.cell(s.ran) : undefined));
    if (cells.every((c) => !c)) continue;
    const values = new Set(sides.flatMap((s, i) => (shown(s) ? [same(cells[i])] : [])));
    out.push({ key: def.key, label: def.label, cells, differs: values.size > 1 });
  }
  return out;
}

export type SideNote =
  | { kind: 'not_recorded' }
  | { kind: 'error'; error: string }
  | { kind: 'recorded'; run?: string }
  | { kind: 'runner'; runner: string; model?: string };

// sideNote is what a side shows in place of its rows: nothing recorded (a run from before bobr kept it), why it
// could not be resolved, recorded answers (from another run, or on each case), or the client runner that made
// them. undefined for a side that shows its rows. An import never starts, so its sides (kind recorded) carry no
// ran: their answers are still the ones recorded on each case.
export function sideNote(s: RunSide): SideNote | undefined {
  const r = s.ran;
  if (!r) return s.kind === 'recorded' ? { kind: 'recorded' } : { kind: 'not_recorded' };
  if (r.error) return { kind: 'error', error: r.error };
  if (r.source === 'recorded') return { kind: 'recorded', run: r.recorded_run };
  if (r.source === 'runner') return { kind: 'runner', runner: r.runner ?? '', model: r.model };
  return undefined;
}

export interface CheckLine {
  says: string;
  kind: 'Code' | 'Judge';
  notes: string[];
  judge?: { name: string; version?: number; models: string[]; status: string };
  questions: string[];
}

// judgeStatus is whether a judge check's scores count, in words.
function judgeStatus(c: RunCheck): string {
  if (c.type === 'pairwise') return 'compares two answers: shown, never counted';
  if (c.counts) return 'trusted';
  if (c.judge_status === 'gate') return 'trusted, but not counted while another judge of this suite is not trusted yet';
  return 'not trusted yet: its scores do not count';
}

// checkWords is one check as "Checks on every case" says it: the server's sentence with its first letter in
// upper case (the name and type when there is none), its kind, what it does to a case (required: the case fails
// when it fails; enough on its own: the case passes when it passes; a weight other than 1), and for a judge
// check the judge, its models and whether its scores count. A judge that asks more than one question lists
// them all; one question is already in the sentence.
export function checkWords(c: RunCheck): CheckLine {
  const says = c.says ? c.says.charAt(0).toUpperCase() + c.says.slice(1) : `${c.name} (${c.type})`;
  const notes: string[] = [];
  if (c.required) notes.push('required');
  if (c.sufficient) notes.push('enough on its own');
  if (c.weight && c.weight !== 1) notes.push(`weight ${decimal(c.weight)}`);
  const line: CheckLine = { says, kind: c.kind === 'judge' ? 'Judge' : 'Code', notes, questions: [] };
  if (c.kind === 'judge') {
    line.judge = { name: c.judge ?? c.name, version: c.judge_version, models: c.judge_models ?? [], status: judgeStatus(c) };
    const criteria = c.criteria ?? [];
    if (criteria.length > 1) line.questions = criteria.map((q) => q.question);
  }
  return line;
}

// calibrationPassWords is what a calibration run must reach for its judge's scores to count: its rubric's bar, every
// criterion with min_labels held-out labels and a kappa lower bound of at least min_kappa (docs/evals.md, "The
// three statuses"). A calibration reads no gate.
export function calibrationPassWords(bar: { min_labels: number; min_kappa: number }): string[] {
  return [
    `The judge's scores count once every criterion has at least ${count(bar.min_labels)} held-out labels and a lowest likely agreement with people of ${fmtKappa(bar.min_kappa)} or more.`,
    'Only held-out labels count toward the bar.',
  ];
}

// passWords is the bar to pass, one sentence each, the comparison first: what a candidate's score is held to
// (the baseline's, less max_drop; the suite's min), what the gate needs before it decides (its split, min_n
// cases, the error shares), the cost and latency limits when set, and last what one case needs. A run with no
// suite has no gate: only what a case needs, and that no gate reads it.
export function passWords(t: Pick<RunTested, 'gate' | 'item_pass' | 'sides'>): string[] {
  const caseBar = `A case passes at a score of ${decimal(t.item_pass)} or more.`;
  const g = t.gate;
  if (!g) return [caseBar, 'No gate reads this run: it has no suite.'];
  const out: string[] = [];
  const paired = t.sides.some((s) => s.role === 'baseline') && t.sides.some((s) => s.role === 'candidate');
  const min = g.min ?? undefined;
  if (paired) {
    out.push(g.max_drop ? `A candidate's score may drop at most ${decimal(g.max_drop)} below the baseline's.` : "A candidate's score may not drop below the baseline's.");
    if (min !== undefined) out.push(`It must also score at least ${decimal(min)}.`);
  } else if (min !== undefined) {
    out.push(`The candidate must score at least ${decimal(min)}.`);
  } else {
    out.push('Nothing to pass: there is no baseline to compare with, and the suite sets no minimum score.');
  }
  const minN = g.min_n || 20;
  const scored = paired ? plural(minN, 'case scored by both sides', 'cases scored by both sides') : plural(minN, 'scored case');
  out.push(`The gate reads ${splitWords(g.split ?? 'holdout')} and needs at least ${scored}, with at most ${percent(g.max_grader_errors ?? 0.1)} grader errors and ${percent(g.max_errors ?? 0.1)} generation errors.`);
  const limits: string[] = [];
  if (g.max_cost_usd) limits.push(`it costs more than ${priceUsd(g.max_cost_usd)} a case`);
  if (g.max_latency_ms) limits.push(`its p95 latency is over ${duration(g.max_latency_ms)}`);
  if (limits.length) out.push(`A candidate fails when ${limits.join(' or ')}.`);
  out.push(caseBar);
  return out;
}
