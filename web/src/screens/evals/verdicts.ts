// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// How a run's verdicts read on its page: a result in a word and a tone, the verdict the page leads with,
// and each of the gate's lines as a plain sentence. The server writes each verdict's own sentence; the
// page words the lines under it from their code and fields, and shows the gate's own text for a code it
// does not know or a line without a field its sentence needs. A name is in backticks; the page draws it
// in mono.
import { count, duration, percent, utcStamp } from '../../lib/format';
import { priceUsd } from '../../lib/objects';
import { fmtScore, type RunVerdict, type VerdictReason } from './evals';

export const RESULT_WORDS: Record<RunVerdict['result'], string> = { passed: 'Passed', failed: 'Failed', undecided: 'Undecided' };

export const RESULT_TONE: Record<RunVerdict['result'], 'ok' | 'fail' | 'warn'> = { passed: 'ok', failed: 'fail', undecided: 'warn' };

// resultTone is the tone a result is drawn in: green for a pass, red for a fail, and none for an undecided one,
// which is neither a warning nor stale: amber is kept for those.
export function resultTone(result: RunVerdict['result']): 'ok' | 'fail' | 'neutral' {
  return result === 'passed' ? 'ok' : result === 'failed' ? 'fail' : 'neutral';
}

// headlineVerdict is the verdict the page leads with: the first whose role is candidate, else the first
// (a lone candidate is the run's baseline), as the server picks it for a list.
export function headlineVerdict(vs: RunVerdict[] | undefined): RunVerdict | undefined {
  return vs?.find((v) => v.role === 'candidate') ?? vs?.[0];
}

const name = (s: string | undefined) => (s ? `\`${s}\`` : 'a side');
// clause is a free text the server passes on (a stop reason, a calibration's reason), without the full
// stop it may end with, so the sentence ends with one.
const clause = (s: string) => s.replace(/[.\s]+$/, '');

// tooFew says how few cases were scored: on both sides when the gate's text says so (a candidate against
// the baseline), else on the one side (a baseline against the suite's minimum).
function tooFew(r: VerdictReason): string | undefined {
  if (r.count === undefined || r.limit === undefined) return undefined;
  const where = /both sides/.test(r.text) ? ' on both sides' : '';
  const scored = r.count === 0 ? 'No case was' : r.count === 1 ? 'Only 1 case was' : `Only ${count(r.count)} cases were`;
  return `${scored} scored${where}; a result needs at least ${count(r.limit)}.`;
}

// STOPPED says the stop reasons the server sets for a stopped run; any other reason is passed on.
const STOPPED: Record<string, string> = {
  requested: 'Someone stopped the run before it finished.',
  client_gone: 'The run stopped before it finished: the client running it stopped answering.',
};

// WORDS says each line the gate can write, by its code. A function answers undefined when the line lacks
// a field it needs; reasonWords then shows the gate's own text.
const WORDS: Record<VerdictReason['code'], (r: VerdictReason) => string | undefined> = {
  run_running: () => 'The run is still running, so its numbers can still change.',
  run_paused_daily_cap: (r) =>
    r.until ? `The run is paused by the daily test cap until ${utcStamp(r.until)} UTC.` : 'The run is paused by the daily test cap.',
  run_paused: () => 'The run is paused, so it has no final numbers yet.',
  run_cap_reached: () => 'The run reached its spending cap before it finished.',
  run_stopped: (r) => {
    if (!r.why) return 'The run was stopped before it finished.';
    return STOPPED[r.why] ?? `The run was stopped before it finished: ${clause(r.why)}.`;
  },
  run_failed: () => 'The run failed, so it has no result.',
  run_status: (r) => (r.why ? `The run is ${r.why}, so it has no result yet.` : undefined),
  imported_run: () => 'The run was imported from another tool, and an imported run never decides a result.',
  baseline_imported: (r) => `The baseline ${name(r.candidate)} is an imported run, and an imported run never decides a result.`,
  wrong_split: (r) =>
    r.split && r.want_split ? `The run used the ${r.split} split, and the result reads the ${r.want_split} split.` : undefined,
  no_suite: () => 'The run has no suite, so there are no checks and no bar to read.',
  judge_not_counted: (r) => {
    if (!r.judge) return undefined;
    const j = `${name(r.judge)}${r.judge_version ? ` v${r.judge_version}` : ''}`;
    if (r.judge_status === 'uncalibrated') return `${j} has not been checked against people's labels yet, so its scores do not count.`;
    return r.why ? `${j} is not trusted yet, so its scores do not count: ${clause(r.why)}.` : `${j} is not trusted yet, so its scores do not count.`;
  },
  no_score_counts: () => 'No score counts: no judge is trusted yet, and the suite has no code check.',
  no_candidate: () => 'The run has no candidate besides its baseline.',
  no_summary: () => 'The run has no numbers yet.',
  grader_errors: (r) =>
    r.count !== undefined && r.of !== undefined && r.limit !== undefined
      ? `The checks could not score ${count(r.count)} of ${count(r.of)} answers from ${name(r.candidate)}, more than the ${percent(r.limit)} allowed.`
      : undefined,
  generation_errors: (r) =>
    r.count !== undefined && r.of !== undefined && r.limit !== undefined
      ? `${name(r.candidate)} returned an error for ${count(r.count)} of ${count(r.of)} answers, more than the ${percent(r.limit)} allowed.`
      : undefined,
  too_few_cases: tooFew,
  code_checks: () => "The result reads the code checks only, because no judge's scores count yet.",
  diff: (r) => {
    if (r.value === undefined || r.limit === undefined) return undefined;
    const none = r.limit === 0;
    if (r.effect === 'fails') {
      return none
        ? `The score is ${fmtScore(-r.value)} below the baseline's, and this suite's gate allows no drop.`
        : `The score is ${fmtScore(-r.value)} below the baseline's, more than the drop of ${fmtScore(r.limit)} allowed.`;
    }
    const allowed = none ? "this suite's gate allows no drop" : `a drop of at most ${fmtScore(r.limit)} is allowed`;
    if (Math.abs(r.value) < 0.0005) return `The score is the same as the baseline's; ${allowed}.`;
    return r.value > 0
      ? `The score is ${fmtScore(r.value)} above the baseline's; ${allowed}.`
      : `The score is ${fmtScore(-r.value)} below the baseline's; ${allowed}.`;
  },
  score_vs_min: (r) => {
    if (r.value === undefined || r.limit === undefined) return undefined;
    return r.effect === 'fails'
      ? `The score ${fmtScore(r.value)} is below the suite's minimum of ${fmtScore(r.limit)}.`
      : `The score is ${fmtScore(r.value)}; the suite's minimum is ${fmtScore(r.limit)}.`;
  },
  limits_not_measured: () => 'Cost and latency were not measured: the run generated no answers.',
  // A cost per answer and its limit keep their decimals (priceUsd): to the cent, $0.0123 over a $0.01 limit would
  // read "$0.01 per answer, above the $0.01 limit".
  cost_over: (r) =>
    r.value !== undefined && r.limit !== undefined
      ? `${name(r.candidate)} costs ${priceUsd(r.value)} per answer, above the ${priceUsd(r.limit)} limit.`
      : undefined,
  latency_over: (r) =>
    r.value !== undefined && r.limit !== undefined
      ? `${name(r.candidate)} takes ${duration(r.value)} at p95, above the ${duration(r.limit)} limit.`
      : undefined,
  no_bar: () => 'The run has one candidate and the suite sets no minimum score, so there is nothing to compare it with.',
  is_baseline: () => 'The other candidates are compared with this one.',
};

// reasonWords is one of the gate's lines as a plain sentence: the gate's own text for a code this page
// does not know (a newer server) or a line without the field its sentence needs.
export function reasonWords(r: VerdictReason): string {
  // Own keys only, so a code such as "constructor" never reaches the object's prototype.
  return Object.hasOwn(WORDS, r.code) ? (WORDS[r.code](r) ?? r.text) : r.text;
}

// soFarWords stands for "The run has no numbers yet." while a run is running or paused: how many cases have a
// result, as What was tested counts them.
export function soFarWords(cases: number): string {
  if (cases === 0) return 'No case has a result yet.';
  return cases === 1 ? 'So far 1 case has a result.' : `So far ${count(cases)} cases have a result.`;
}

// holdsBack is a line that keeps a verdict from passing: one that blocks it or fails it.
const holdsBack = (r: VerdictReason) => r.effect === 'blocks' || r.effect === 'fails';

// whyLines are the lines that kept a verdict from passing, the blocking and the failing ones, in the
// gate's order, as sentences.
export function whyLines(v: RunVerdict): string[] {
  return v.reasons.filter(holdsBack).map(reasonWords);
}

// sentenceReason is the line the server's sentence already says, so the page need not say it twice: for a
// verdict with no bar, the line that says so (no_bar or is_baseline); else the first line that blocks or
// fails (the blocking lines come first). A pass says none, nor an undecided verdict that only its interval
// keeps open.
export function sentenceReason(v: RunVerdict): VerdictReason | undefined {
  if (v.against === 'none') return v.reasons.find((r) => r.code === 'no_bar' || r.code === 'is_baseline');
  return v.reasons.find(holdsBack);
}

// SHORT says in a few words a line that keeps a verdict undecided, for a list's row: the row has the room for
// "no baseline", not for a sentence. The words follow a score on the row's line, so they start small.
const SHORT: Partial<Record<VerdictReason['code'], (r: VerdictReason) => string>> = {
  run_running: () => 'still running',
  run_paused_daily_cap: () => 'paused by the daily cap',
  run_paused: () => 'paused',
  run_cap_reached: () => 'spend cap reached',
  run_stopped: () => 'stopped early',
  run_failed: () => 'the run failed',
  imported_run: () => 'imported',
  baseline_imported: () => 'imported baseline',
  wrong_split: (r) => (r.split ? `${r.split} split` : 'another split'),
  no_suite: () => 'no suite',
  no_score_counts: () => 'no score counts',
  no_summary: () => 'no numbers yet',
  grader_errors: () => 'too many unscored answers',
  generation_errors: () => 'too many errors',
  too_few_cases: () => 'too few cases',
  no_bar: () => 'no baseline',
  is_baseline: () => 'is the baseline',
};

// undecidedWhy is why nothing decided a verdict, in a few words: the line its sentence gives (sentenceReason, the
// one the run's page leads with), by its code. It is never empty. A line with no short words (a newer server's
// code) is the gate's own text. With no line at all it says what is true of the verdict: it has no bar ("no
// baseline"), no score was read, or nothing blocks and the interval alone leaves it open ("inside the noise").
export function undecidedWhy(v: RunVerdict): string {
  const r = sentenceReason(v);
  if (r) return (Object.hasOwn(SHORT, r.code) ? SHORT[r.code]?.(r) : undefined) ?? clause(r.text);
  if (v.against === 'none') return 'no baseline';
  return v.score === null ? 'no score to read' : 'inside the noise';
}
