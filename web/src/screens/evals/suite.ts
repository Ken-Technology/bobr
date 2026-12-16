// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The suite form's words: the thirteen check types as the app names them, the gate's splits and live
// scoring's periods, the first problem the form finds before the dry run, a check in words, a suite in one
// line, and a schema check's JSON Schema read from text. A check is one of a suite's scorers (ScorerSpec): the
// app calls them checks.
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { NAME, priceUsd, specKey } from '../../lib/objects';
import type { Problem } from '../../ui/formContext';
import type { SuiteSpec } from './evals';

type S = components['schemas'];
export type Scorer = SuiteSpec['scorers'][number];
export type ScorerType = S['ScorerType'];
export type EvalSubject = S['EvalSubject'];
export type ToolMatch = S['ToolMatch'];
export type TraceLimits = S['TraceLimits'];
export type GateSpec = S['GateSpec'];
export type OnlineSpec = S['OnlineSpec'];
export type EvalSplit = S['EvalSplit'];
export type CheckGroup = 'Text' | 'Structure' | 'Judged by a model' | 'Agent traces';

// CHECK_TYPES names each scorer type: its group in the Add a check menu, its label, a line on what it
// checks, the slug a new check is named after, and whether it reads a whole agent trace.
export const CHECK_TYPES: Record<ScorerType, { group: CheckGroup; label: string; desc: string; slug: string; trace?: boolean }> = {
  regex: { group: 'Text', label: 'Matches a pattern', desc: 'The answer matches a regular expression.', slug: 'pattern' },
  exact: { group: 'Text', label: 'Equals', desc: 'The answer is exactly a value, or the expected answer.', slug: 'equals' },
  contains: { group: 'Text', label: 'Contains', desc: 'The answer includes a value, or the expected answer.', slug: 'contains' },
  length: { group: 'Text', label: 'Length', desc: 'The answer is between a shortest and a longest length.', slug: 'length' },
  json_valid: { group: 'Structure', label: 'Valid JSON', desc: 'The whole answer parses as JSON.', slug: 'valid-json' },
  json_schema: { group: 'Structure', label: 'Matches a schema', desc: 'The JSON answer matches a JSON Schema you write.', slug: 'schema' },
  json_fields: { group: 'Structure', label: 'Has fields', desc: 'Its fields hold the same values as the expected answer.', slug: 'fields' },
  numeric: { group: 'Structure', label: 'Number in range', desc: 'The answer is a number between two limits.', slug: 'in-range' },
  judge: { group: 'Judged by a model', label: 'A judge scores it', desc: 'A judge model grades the answer against a rubric.', slug: 'judged' },
  pairwise: { group: 'Judged by a model', label: 'Compare two answers', desc: 'A judge picks the better of the candidate and the baseline.', slug: 'preferred' },
  trace_tools: { group: 'Agent traces', label: 'Used the right tools', desc: 'The tools the agent called match a list.', slug: 'tools', trace: true },
  trace_loops: { group: 'Agent traces', label: 'Did not loop', desc: 'No step repeats past a limit.', slug: 'no-loops', trace: true },
  trace_limits: {
    group: 'Agent traces', label: 'Stayed within limits', desc: 'Steps, calls, errors, cost and time stay under limits.', slug: 'limits', trace: true,
  },
};

export const CHECK_GROUPS: CheckGroup[] = ['Text', 'Structure', 'Judged by a model', 'Agent traces'];

// SUBJECTS are what a suite scores, with the words the form and the review use for each.
export const SUBJECTS: { value: EvalSubject; label: string; words: string; hint: string }[] = [
  { value: 'call', label: 'Calls', words: 'calls', hint: 'One request and its answer.' },
  { value: 'trace', label: 'Agent traces', words: 'agent traces', hint: 'A whole agent run: every step and tool call.' },
  { value: 'session', label: 'Sessions', words: 'sessions', hint: 'A whole conversation: every trace of one session.' },
];

// MATCHES are the ways a trace_tools check compares the tools the agent called with its list.
export const MATCHES: { value: ToolMatch; label: string }[] = [
  { value: 'superset', label: 'Called at least these' },
  { value: 'subset', label: 'Called only these' },
  { value: 'unordered', label: 'Exactly these, any order' },
  { value: 'strict', label: 'Exactly these, in order' },
  { value: 'in_order', label: 'These in order' },
  { value: 'none', label: 'None of these' },
];

// LOOP_DEFAULTS are the limits a trace_loops check uses when it sets none, as the agent graph marks loops.
export const LOOP_DEFAULTS = { max_in_parent: 9, max_in_a_row: 4 } as const;
export const LIMIT_KEYS = ['max_steps', 'max_calls', 'max_errors', 'max_cost_usd', 'max_duration_ms'] as const;
export const LOOP_KEYS = ['max_in_parent', 'max_in_a_row'] as const;

// MAX_WHERE is the longest trace filter a suite takes, in bytes of UTF-8.
export const MAX_WHERE = 2048;

// MAX_CAP_USD is the highest spend cap a suite takes; DEFAULT_RUN_CAP_USD is the project's run cap
// (tests.run_cap_usd) when it sets none.
export const MAX_CAP_USD = 1_000_000;
export const DEFAULT_RUN_CAP_USD = 5;

// SPLITS are the cases the gate counts; absent is held out, the server's default.
export const SPLITS: { value: EvalSplit; label: string; words: string }[] = [
  { value: 'dev', label: 'Dev', words: 'dev cases' },
  { value: 'holdout', label: 'Held out', words: 'held-out cases' },
  { value: 'all', label: 'All', words: 'all cases' },
];

// EVERY are how often live scoring runs, and SETTLES how long it waits for a trace to end.
export const EVERY: { value: string; label: string }[] = [
  { value: '5m', label: 'Every 5 minutes' },
  { value: '15m', label: 'Every 15 minutes' },
  { value: '1h', label: 'Every hour' },
  { value: '6h', label: 'Every 6 hours' },
  { value: '24h', label: 'Every day' },
];
export const SETTLES: { value: string; label: string }[] = [
  { value: '10s', label: '10 seconds' },
  { value: '1m', label: '1 minute' },
  { value: '10m', label: '10 minutes' },
  { value: '1h', label: '1 hour' },
];
// everyLabel says a period, also one the list does not have: "Every hour", "Every 90m".
export const everyLabel = (every: string): string => EVERY.find((o) => o.value === every)?.label ?? `Every ${every}`;

// A share is stored from 0 to 1 and shown as a percent: 0.1 is 10. Both round away float noise (0.07 * 100).
export const toPercent = (share: number): number => Number((share * 100).toPrecision(12));
export const toShare = (percent: number): number => Number((percent / 100).toPrecision(12));

export const subjectOf = (spec: Pick<SuiteSpec, 'subject'>): EvalSubject => spec.subject ?? 'call';
export const utf8Bytes = (s: string): number => new TextEncoder().encode(s).length;
const isNum = (v: unknown): v is number => typeof v === 'number';

// checkName is the name a new check of type gets: its slug, then slug-2, slug-3 while the name is taken.
export function checkName(type: ScorerType, scorers: Pick<Scorer, 'name'>[]): string {
  const slug = CHECK_TYPES[type].slug;
  const taken = new Set(scorers.map((s) => s.name));
  let name = slug;
  for (let n = 2; taken.has(name); n++) name = `${slug}-${n}`;
  return name;
}

// newCheck is a check of type to append to scorers: a free name and the type, and for a schema check a
// schema the server takes (any JSON object).
export function newCheck(type: ScorerType, scorers: Pick<Scorer, 'name'>[]): Scorer {
  const c: Scorer = { name: checkName(type, scorers), type };
  if (type === 'json_schema') c.schema = { type: 'object' };
  return c;
}

// checkField is the data-field of the check at index i, or of one of its fields, as the full dot path of
// the spec: "scorers.2", "scorers.2.pattern", "scorers.2.limits.max_steps".
export const checkField = (i: number, key?: string): string => (key ? `scorers.${i}.${key}` : `scorers.${i}`);

type FieldProblem = { field: string; message: string };

// suiteProblems is the form's own check before the dry run: every problem it finds, in the form's order,
// each with the data-field of the field it is about (operation, dataset, where, scorers, or a check's
// field), so the person fixes them in one pass. A check gets one problem at a time, its first.
export function suiteProblems(spec: SuiteSpec): FieldProblem[] {
  const out: FieldProblem[] = [];
  const subject = subjectOf(spec);
  if (subject === 'call') {
    if (!spec.operation) out.push({ field: 'operation', message: 'Pick the operation this suite tests.' });
    if (!spec.dataset) out.push({ field: 'dataset', message: 'Pick a dataset.' });
  } else if (spec.where && utf8Bytes(spec.where) > MAX_WHERE) {
    out.push({ field: 'where', message: `Shorten the filter: it holds at most ${count(MAX_WHERE)} bytes, and this is ${count(utf8Bytes(spec.where))}.` });
  }
  const scorers = spec.scorers ?? [];
  if (!scorers.length) out.push({ field: 'scorers', message: 'Add at least one check.' });
  for (const [i, c] of scorers.entries()) {
    const p = checkProblem(c, i, scorers, subject);
    if (p) out.push(p);
  }
  for (const b of BOUNDS) {
    const v = b.value(spec);
    if (v !== undefined && v !== null && !b.ok(v)) out.push({ field: b.field, message: b.message });
  }
  return out;
}

// suiteProblem is the first problem suiteProblems finds, or undefined for a suite the form takes.
export function suiteProblem(spec: SuiteSpec): Problem | undefined {
  return suiteProblems(spec)[0];
}

const inRange = (lo: number, hi: number, whole = false) => (v: number) => v >= lo && v <= hi && (!whole || Number.isInteger(v));
const above0 = (hi = Infinity, whole = false) => (v: number) => v > 0 && v <= hi && (!whole || Number.isInteger(v));

// promotesBad counts the names in promotes the server refuses: an empty one, or one named before.
const promotesBad = (names: string[]) => names.filter((n, i) => !n || names.indexOf(n) < i).length;

// BOUNDS are the ranges the server takes for the Passing, Gate, What it guards and live fields, in the
// form's order. bobr reads a 0 in item_pass, cap_usd, gate.sample, gate.min_n, gate.max_cost_usd,
// gate.max_latency_ms and floor as the default (0.5, the project's cap, every case, 20, no limit, none), so
// the form takes only more than 0 there, and empty for the default. A seed is any whole number the browser
// holds exactly. promotes is checked as the count of the names the server refuses.
const BOUNDS: { field: string; value(s: SuiteSpec): number | null | undefined; ok(v: number): boolean; message: string }[] = [
  { field: 'item_pass', value: (s) => s.item_pass, ok: above0(1), message: 'A case passes at a score above 0 and at most 1. Empty counts as 0.5.' },
  { field: 'repeats', value: (s) => s.repeats, ok: inRange(1, 10, true), message: 'Run each case 1 to 10 times.' },
  { field: 'cap_usd', value: (s) => s.cap_usd, ok: above0(MAX_CAP_USD), message: "A spend cap is more than $0 and at most $1,000,000. Empty uses the project's cap." },
  { field: 'gate.sample', value: (s) => s.gate?.sample, ok: above0(Infinity, true), message: 'Only some cases takes a whole number of cases, at least 1. Empty counts every case.' },
  {
    field: 'gate.seed', value: (s) => s.gate?.seed, ok: Number.isSafeInteger,
    message: `The seed is a whole number from -${count(Number.MAX_SAFE_INTEGER)} to ${count(Number.MAX_SAFE_INTEGER)}.`,
  },
  { field: 'gate.max_drop', value: (s) => s.gate?.max_drop, ok: inRange(0, 1), message: 'The largest drop is from 0 to 1.' },
  { field: 'gate.min', value: (s) => s.gate?.min, ok: inRange(0, 1), message: 'The lowest score is from 0 to 1.' },
  { field: 'gate.min_n', value: (s) => s.gate?.min_n, ok: above0(Infinity, true), message: 'The fewest scored cases is 1 or more. Empty counts as 20.' },
  { field: 'gate.max_errors', value: (s) => s.gate?.max_errors, ok: inRange(0, 1), message: 'Failed calls are from 0% to 100%.' },
  { field: 'gate.max_grader_errors', value: (s) => s.gate?.max_grader_errors, ok: inRange(0, 1), message: 'Checks that could not score are from 0% to 100%.' },
  { field: 'gate.max_cost_usd', value: (s) => s.gate?.max_cost_usd, ok: above0(), message: 'The cost per case is more than $0. Empty is no limit.' },
  { field: 'gate.max_latency_ms', value: (s) => s.gate?.max_latency_ms, ok: above0(Infinity, true), message: 'The latency is more than 0 ms. Empty is no limit.' },
  { field: 'promotes', value: (s) => (s.promotes ? promotesBad(s.promotes) : undefined), ok: (v) => v === 0, message: 'Name each prompt it guards once, with no empty name.' },
  { field: 'floor', value: (s) => s.floor, ok: above0(1), message: 'The quality floor is a score above 0 and at most 1. Empty sets none.' },
  // share is required: an online block without one is a problem too (NaN is never ok).
  { field: 'online.share', value: (s) => (s.online ? (s.online.share ?? NaN) : undefined), ok: (v) => v > 0 && v <= 1, message: 'Score more than 0% and at most 100% of live calls.' },
  { field: 'online.label_per_day', value: (s) => s.online?.label_per_day, ok: inRange(0, Infinity, true), message: 'Send 0 or more calls a day to label.' },
];

function checkProblem(c: Scorer, i: number, all: Scorer[], subject: EvalSubject): FieldProblem | undefined {
  const at = (key: string, message: string) => ({ field: checkField(i, key), message });
  const n = c.name;
  if (!n) return at('name', `Check ${i + 1}: give it a name.`);
  if (all.slice(0, i).some((x) => x.name === n)) return at('name', `Two checks are named ${n}.`);
  if (!NAME.test(n)) return at('name', `${n}: use lowercase letters, digits, dots and dashes.`);
  if (CHECK_TYPES[c.type]?.trace && subject === 'call') return at('name', `${n}: needs a suite that scores agent traces or sessions.`);
  // bobr reads a weight of 0 as 1, so the form takes only more than 0, and empty for 1.
  if (isNum(c.weight) && c.weight <= 0) return at('weight', `${n}: a weight is more than 0. Empty counts as 1.`);
  const limits = c.limits ?? {};
  switch (c.type) {
    case 'regex':
      if (!c.pattern) return at('pattern', `${n}: write a pattern.`);
      break;
    case 'json_schema':
      if (c.schema === undefined || c.schema === null) return at('schema', `${n}: write a JSON Schema.`);
      break;
    case 'judge':
    case 'pairwise':
      if (!c.judge) return at('judge', `${n}: pick a judge.`);
      break;
    case 'trace_tools':
      if (!c.tools?.length) return at('tools', `${n}: add at least one tool.`);
      break;
    case 'length':
    case 'numeric':
      if (c.type === 'length' && [c.min, c.max].some((v) => isNum(v) && v < 0)) return at(isNum(c.min) && c.min < 0 ? 'min' : 'max', `${n}: a length is 0 or more.`);
      if (isNum(c.min) && isNum(c.max) && c.min > c.max) {
        return at('min', c.type === 'length' ? `${n}: the shortest is longer than the longest.` : `${n}: the lowest is higher than the highest.`);
      }
      break;
    case 'trace_loops': {
      const low = LOOP_KEYS.find((k) => isNum(limits[k]) && limits[k] < 1);
      if (low) return at(`limits.${low}`, `${n}: a limit is 1 or more.`);
      break;
    }
    case 'trace_limits': {
      if (!LIMIT_KEYS.some((k) => isNum(limits[k]))) return at('limits', `${n}: set at least one limit.`);
      const low = LIMIT_KEYS.find((k) => isNum(limits[k]) && limits[k] < 0);
      if (low) return at(`limits.${low}`, `${n}: a limit is 0 or more.`);
      break;
    }
  }
  return undefined;
}

const list = (v: string[] | undefined) => v?.join(', ') ?? '';
const matchWords = (m: ToolMatch | undefined) => (MATCHES.find((x) => x.value === (m ?? 'superset'))?.label ?? m ?? '').toLowerCase();
const schemaKeys = (schema: unknown): string[] => {
  const props = (schema as { properties?: unknown } | null | undefined)?.properties;
  return props && typeof props === 'object' && !Array.isArray(props) ? Object.keys(props) : [];
};

// LIMIT_WORDS says each trace limit with its number: "20 steps", "$0.50", "30,000 ms".
const LIMIT_WORDS: Record<keyof TraceLimits, (v: number) => string> = {
  max_in_parent: (v) => `${count(v)} ${v === 1 ? 'time' : 'times'} under one parent`,
  max_in_a_row: (v) => `${count(v)} ${v === 1 ? 'time' : 'times'} in a row`,
  max_steps: (v) => `${count(v)} ${v === 1 ? 'step' : 'steps'}`,
  max_calls: (v) => `${count(v)} model ${v === 1 ? 'call' : 'calls'}`,
  max_errors: (v) => `${count(v)} ${v === 1 ? 'error' : 'errors'}`,
  max_cost_usd: (v) => priceUsd(v),
  max_duration_ms: (v) => `${count(v)} ms`,
};

// between says a range: "between 40 and 1,200 characters", "at least 40", "at most 600", or any.
function between(min: number | null | undefined, max: number | null | undefined, unit: string, any: string): string {
  const u = unit ? ` ${unit}` : '';
  if (isNum(min) && isNum(max)) return `between ${count(min)} and ${count(max)}${u}`;
  if (isNum(min)) return `at least ${count(min)}${u}`;
  if (isNum(max)) return `at most ${count(max)}${u}`;
  return any;
}

// checkSummary says what a check passes on, then its flags: "matches ^Hello, required".
export function checkSummary(c: Scorer): string {
  const l = c.limits ?? {};
  let s: string;
  switch (c.type) {
    case 'regex':
      s = c.pattern ? `matches ${c.pattern}` : 'matches a pattern';
      break;
    case 'exact':
      s = c.value ? `equals "${c.value}"` : "equals the case's expected answer";
      break;
    case 'contains':
      s = c.value ? `contains "${c.value}"` : "contains the case's expected answer";
      break;
    case 'length':
      s = `is ${between(c.min, c.max, 'characters', 'of any length')}`;
      break;
    case 'numeric':
      s = `is a number ${between(c.min, c.max, '', 'of any size')}`;
      break;
    case 'json_valid':
      s = 'is valid JSON';
      break;
    case 'json_schema': {
      const f = schemaKeys(c.schema);
      s = f.length ? `matches a schema with the fields ${f.join(', ')}` : 'matches a schema';
      break;
    }
    case 'json_fields':
      s = c.fields?.length ? `has the fields ${list(c.fields)} of the expected answer` : 'has every field of the expected answer';
      break;
    case 'judge':
      s = c.judge ? `scored by the judge ${c.judge}` : 'scored by a judge';
      break;
    case 'pairwise':
      s = c.judge ? `compared with the baseline by the judge ${c.judge}` : 'compared with the baseline by a judge';
      break;
    case 'trace_tools':
      s = `${matchWords(c.match)}: ${list(c.tools) || 'no tool yet'}`;
      break;
    case 'trace_loops':
      s = `no step runs more than ${LIMIT_WORDS.max_in_parent(l.max_in_parent ?? LOOP_DEFAULTS.max_in_parent)} or ${LIMIT_WORDS.max_in_a_row(l.max_in_a_row ?? LOOP_DEFAULTS.max_in_a_row)}`;
      break;
    case 'trace_limits': {
      const set = LIMIT_KEYS.filter((k) => isNum(l[k])).map((k) => LIMIT_WORDS[k](l[k]!));
      s = set.length ? `stays within ${set.join(', ')}` : 'stays within limits';
      break;
    }
    default:
      s = String(c.type);
  }
  const flags = [c.required && 'required', c.sufficient && 'enough by itself', isNum(c.weight) && c.weight > 0 && c.weight !== 1 && `weight ${c.weight}`];
  return [s, ...flags].filter(Boolean).join(', ');
}

// suiteLine is a suite in one line: "support.reply · support-gold · 4 checks".
export function suiteLine(spec: SuiteSpec): string {
  const n = spec.scorers?.length ?? 0;
  const what = spec.operation ?? (subjectOf(spec) === 'call' ? undefined : SUBJECTS.find((s) => s.value === subjectOf(spec))?.label);
  return [what, spec.dataset, `${count(n)} ${n === 1 ? 'check' : 'checks'}`].filter(Boolean).join(' · ');
}

// scorersChanged says the checks of after differ from before's.
export const scorersChanged = (before: SuiteSpec, after: SuiteSpec): boolean => specKey(before.scorers ?? []) !== specKey(after.scorers ?? []);

// SchemaRead is a schema check's JSON Schema read from the text a person typed: ok with the schema (absent
// when the text is empty), or not ok. Text that is not JSON has no problem of its own, as the code field says
// why; JSON that is not an object has the problem to show.
export type SchemaRead = { ok: true; schema?: Record<string, unknown> } | { ok: false; problem?: string };

export function readSchema(text: string): SchemaRead {
  if (!text.trim()) return { ok: true };
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    return { ok: false };
  }
  if (v === null || typeof v !== 'object' || Array.isArray(v)) return { ok: false, problem: 'A JSON Schema is a JSON object, such as {"type": "object"}.' };
  return { ok: true, schema: v as Record<string, unknown> };
}

// schemaText is a stored schema as the code field shows it: indented JSON, or empty for none.
export const schemaText = (schema: unknown): string => (schema === undefined || schema === null ? '' : JSON.stringify(schema, null, 2));
