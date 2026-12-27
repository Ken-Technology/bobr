// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A rubric's words for its form: the judges that use a rubric, the form's own check (the server's rules,
// said in words), the review's lines and the notice that names the judges a change reaches.
import type { components } from '../../api/schema';
import { count, decimal, twoDecimals } from '../../lib/format';
import { changedPaths, NAME, valueText } from '../../lib/objects';
import type { Problem } from '../../ui/ObjectEditor';
import type { JudgeObject, RubricSpec } from './judges';

type S = components['schemas'];
export type Criterion = S['Criterion'];
export type Choice = S['Choice'];
export type Code = S['Code'];
export type Subject = S['EvalSubject'];
export type Bar = S['CalibrationBar'];

export const SUBJECTS: { value: Subject; label: string }[] = [
  { value: 'call', label: 'Calls' }, { value: 'trace', label: 'Agent traces' }, { value: 'session', label: 'Sessions' },
];
export const subjectLabel = (s: Subject | undefined) => SUBJECTS.find((x) => x.value === (s ?? 'call'))?.label ?? s ?? 'Calls';

// The bar's defaults, as the server reads an absent field (barOf in judges.ts).
export const DEFAULT_LABELS = 30;
export const DEFAULT_KAPPA = 0.6;

const plural = (n: number, one: string) => `${count(n)} ${n === 1 ? one : `${one}s`}`;
const list = <T,>(v: T[] | undefined | null): T[] => (Array.isArray(v) ? v : []);

// usedBy is the names of the judges that grade with the rubric, sorted.
export function usedBy(rubric: string, judges: JudgeObject[]): string[] {
  return judges.filter((j) => j.spec.rubric === rubric).map((j) => j.name).sort();
}

// ---- the form's own check ----

const BAD_NAME = 'use lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit.';
const isScore = (n: unknown) => typeof n === 'number' && n >= 0 && n <= 1;

// rubricMissing names what a new rubric still needs before it can be reviewed: "a question" when it asks none, and
// "a name for question 2" for each question without one. The form says them while Review and create is held.
export function rubricMissing(spec: RubricSpec): string[] {
  const criteria = list(spec.criteria);
  if (!criteria.length) return ['a question'];
  return criteria.flatMap((c, i) => (c.name ? [] : [`a name for question ${i + 1}`]));
}

// rubricProblem is everything the server would refuse, in the form's order, so the person fixes it in one
// pass; each problem names the data-field it is about: criteria.<i>.name, criteria.<i>.choices.<j>.score,
// codes.<i>.key and so on. A question with no usable name is "Question <n>" in the messages that follow.
// A question with no text is not a problem: the server takes it (a rubric the CLI wrote may have one), so
// the form warns about it instead (rubricWarnings) and lets the review go on. It takes the name and the stored
// spec as ObjectEditor's problem does, and needs neither: every name the server takes, the form takes.
export function rubricProblem(spec: RubricSpec, _name?: string, _stored?: RubricSpec): Problem[] | undefined {
  const out: Problem[] = [];
  const add = (field: string, message: string) => out.push({ field, message });
  const criteria = list(spec.criteria);
  if (!criteria.length) add('criteria', 'Add at least one question.');
  const names: string[] = [];
  for (const [i, c] of criteria.entries()) {
    const at = `criteria.${i}`;
    const q = c.name ?? '';
    let label = q;
    if (!q) add(`${at}.name`, `Question ${i + 1} has no name.`);
    else if (!NAME.test(q)) add(`${at}.name`, `Question ${i + 1}'s name: ${BAD_NAME}`);
    else if (names.includes(q)) add(`${at}.name`, `Two questions are named ${q}.`);
    if (!q || !NAME.test(q)) label = `Question ${i + 1}`;
    names.push(q);
    const choices = list(c.choices);
    if (choices.length < 2) add(`${at}.choices`, `${label}: give it at least two choices.`);
    const keys: string[] = [];
    for (const [j, ch] of choices.entries()) {
      const key = ch.key ?? '';
      if (!key) add(`${at}.choices.${j}.key`, `${label}: choice ${j + 1} has no answer.`);
      else if (!NAME.test(key)) add(`${at}.choices.${j}.key`, `${label}, choice ${j + 1}: ${BAD_NAME}`);
      else if (keys.includes(key)) add(`${at}.choices.${j}.key`, `${label}: two choices are both ${key}.`);
      keys.push(key);
      if (!isScore(ch.score)) add(`${at}.choices.${j}.score`, `${label}: a score must be from 0 to 1.`);
    }
    if (typeof c.weight === 'number' && c.weight < 0) add(`${at}.weight`, `${label}: a weight must be 0 or more.`);
  }
  const codes: string[] = [];
  for (const [i, c] of list(spec.codes).entries()) {
    const key = c.key ?? '';
    if (!key) add(`codes.${i}.key`, `Code ${i + 1} has no name.`);
    else if (!NAME.test(key)) add(`codes.${i}.key`, `Code ${i + 1}: ${BAD_NAME}`);
    else if (codes.includes(key)) add(`codes.${i}.key`, `Two codes are both ${key}.`);
    codes.push(key);
  }
  const bar = spec.calibration ?? {};
  // null is no value, as the server reads it.
  const labels = bar.min_labels;
  if (labels != null && !(Number.isInteger(labels) && labels >= 0)) add('calibration.min_labels', 'Labels needed: use a whole number, 0 or more.');
  const kappa = bar.min_kappa;
  if (typeof kappa === 'number' && !(kappa >= -1 && kappa <= 1)) add('calibration.min_kappa', 'Agreement needed: use a number from -1 to 1.');
  const share = bar.double_label_share;
  if (share != null && !isScore(share)) add('calibration.double_label_share', 'Labelled twice: use a share from 0 to 100%.');
  return out.length ? out : undefined;
}

// noText says a question has no text to show the judge and the people who label.
export const noText = (c: Pick<Criterion, 'question'>) => !(c.question ?? '').trim();

// rubricWarnings is what the server takes but the person should know before a save, in the form's order:
// each question with no text, which the judge and the people who label see only by its name.
export function rubricWarnings(spec: RubricSpec): string[] {
  return list(spec.criteria).flatMap((c, i) => {
    if (!noText(c)) return [];
    const name = c.name && NAME.test(c.name) ? c.name : `Question ${i + 1}`;
    return [`${name} has no question text: the judge and the people who label see only its name.`];
  });
}

// ---- the review ----

// percentOf writes a share as the form shows it: 0.1 is 10, with no float noise.
export const percentOf = (share: number) => Number((share * 100).toFixed(6));
const scoreText = (n: unknown) => (typeof n === 'number' ? decimal(n) : 'none');
const labelsText = (n: number | undefined) => count(n && n > 0 ? n : DEFAULT_LABELS);
const kappaText = (n: number | null | undefined) => twoDecimals(n ?? DEFAULT_KAPPA);
const shareText = (n: number | undefined) => `${percentOf(n ?? 0)}%`;
const weightText = (n: number | undefined) => decimal(n || 1);

// Pair is an item before and after a change: a rename is both, at the same place under another key.
interface Pair<T> { b?: T; a?: T }

// pairsOf matches after's items with before's by key, in after's order, then pairs an item left over on
// each side at the same place as a rename; what is left of before was removed and comes last.
function pairsOf<T>(before: T[], after: T[], key: (t: T) => string): Pair<T>[] {
  const afterKeys = new Set(after.map(key));
  const used = new Set<number>();
  const out: Pair<T>[] = after.map((a, i) => {
    let j = before.findIndex((b) => key(b) === key(a));
    if (j < 0 && i < before.length && !afterKeys.has(key(before[i])) && !used.has(i)) j = i;
    if (j < 0) return { a };
    used.add(j);
    return { b: before[j], a };
  });
  return [...out, ...before.filter((_, j) => !used.has(j)).map((b) => ({ b }))];
}

// moved says whether the keys both sides hold are in another order.
function moved<T>(before: T[], after: T[], key: (t: T) => string): boolean {
  const a = after.map(key);
  const b = before.map(key);
  return a.filter((k) => b.includes(k)).join('\n') !== b.filter((k) => a.includes(k)).join('\n');
}

// rest is a line per path the form does not know, as changeLines words it, with prefix before the path.
function rest(before: unknown, after: unknown, known: string[], prefix: string): string[] {
  const out: string[] = [];
  for (const c of changedPaths(before ?? {}, after ?? {})) {
    if (known.includes(c.path.split('.')[0])) continue;
    const name = prefix + c.path;
    if (c.before === undefined) out.push(`${name}: set to ${valueText(c.after)}`);
    else if (c.after === undefined) out.push(`${name}: removed (was ${valueText(c.before)})`);
    else out.push(`${name}: ${valueText(c.before)} to ${valueText(c.after)}`);
  }
  return out;
}

const CRITERION_KEYS = ['name', 'question', 'choices', 'ordinal', 'weight'];
const choiceKey = (c: Choice) => c.key;

// criterionLines says what changed in one question, b absent for a new one.
function criterionLines(b: Criterion | undefined, a: Criterion): string[] {
  const n = a.name;
  const ac = list(a.choices);
  if (!b) {
    const asked = (a.question ?? '').trim();
    const each = ac.map((c) => `${c.key || 'no answer'} scores ${scoreText(c.score)}`).join(', ');
    return [
      `Adds the question ${n} with ${plural(ac.length, 'choice')}${each ? `: ${each}` : ''}`,
      ...(asked ? [`${n} asks: ${asked}`] : []),
      ...(a.ordinal ? [`${n}: the choices are in order`] : []),
      ...(a.weight !== undefined ? [`${n}: weight ${decimal(a.weight)}`] : []),
      ...rest({}, a, CRITERION_KEYS, `${n}: `),
    ];
  }
  const out: string[] = [];
  if (b.name !== a.name) out.push(`Renames the question ${b.name} to ${n}`);
  if ((b.question ?? '') !== (a.question ?? '')) out.push(`${n}: the question changed`);
  const bc = list(b.choices);
  for (const p of pairsOf(bc, ac, choiceKey)) {
    if (!p.b) out.push(`${n}: adds the choice ${p.a!.key}, scoring ${scoreText(p.a!.score)}`);
    else if (!p.a) out.push(`${n}: removes the choice ${p.b.key}`);
    else {
      if (p.b.key !== p.a.key) out.push(`${n}: the choice ${p.b.key} is now ${p.a.key}`);
      if (p.b.score !== p.a.score) out.push(`${n}: the choice ${p.a.key} scores ${scoreText(p.a.score)} (was ${scoreText(p.b.score)})`);
      out.push(...rest(p.b, p.a, ['key', 'score'], `${n}: the choice ${p.a.key}: `));
    }
  }
  if (moved(bc, ac, choiceKey)) out.push(`${n}: the choices are in a new order`);
  if (!!b.ordinal !== !!a.ordinal) out.push(a.ordinal ? `${n}: the choices are in order` : `${n}: the choices are no longer in order`);
  if ((b.weight || 1) !== (a.weight || 1)) out.push(`${n}: weight ${weightText(b.weight)} to ${weightText(a.weight)}`);
  out.push(...rest(b, a, CRITERION_KEYS, `${n}: `));
  return out;
}

// barLine says one field of the bar: "Labels needed: 30 to 50", "... 0.70 to 0.60, the default".
function barLine(label: string, b: string, a: string, cleared: boolean): string {
  return `${label}: ${b === a ? a : `${b} to ${a}`}${cleared ? ', the default' : ''}`;
}

const TOP_KEYS = ['subject', 'instructions', 'criteria', 'codes', 'calibration'];
const BAR_KEYS = ['min_labels', 'min_kappa', 'double_label_share'];

// describeRubric is the review's lines, in the form's order and words: "Adds the question on_topic with 2
// choices: yes scores 1, no scores 0", "helpful: the choice maybe scores 0.5 (was 0.4)", "Removes the code too_formal", "Labels
// needed: 30 to 50". A new rubric (no before) is "Creates the rubric." and a line for every field, the
// defaults it relies on too. A path the form does not know reads as changeLines reads it, last.
export function describeRubric(before: RubricSpec | undefined, after: RubricSpec): string[] {
  const isNew = !before;
  const b = before ?? ({} as RubricSpec);
  const out: string[] = isNew ? ['Creates the rubric.'] : [];
  if (isNew) out.push(`It grades: ${subjectLabel(after.subject)}`);
  else if ((b.subject ?? 'call') !== (after.subject ?? 'call')) out.push(`It grades: ${subjectLabel(b.subject)} to ${subjectLabel(after.subject)}`);
  const bi = b.instructions ?? '';
  const ai = after.instructions ?? '';
  if (bi !== ai) out.push(`Instructions: ${!bi ? 'added' : !ai ? 'removed' : 'changed'}`);

  const bq = list(b.criteria);
  const aq = list(after.criteria);
  const qKey = (c: Criterion) => c.name;
  for (const p of pairsOf(bq, aq, qKey)) {
    if (p.a) out.push(...criterionLines(p.b, p.a));
    else out.push(`Removes the question ${p.b!.name}`);
  }
  if (moved(bq, aq, qKey)) out.push('The questions are in a new order');

  const bk = list(b.codes);
  const ak = list(after.codes);
  const kKey = (c: Code) => c.key;
  for (const p of pairsOf(bk, ak, kKey)) {
    if (!p.b) out.push(`Adds the code ${p.a!.key}${p.a!.description ? `: ${p.a!.description}` : ''}`);
    else if (!p.a) out.push(`Removes the code ${p.b.key}`);
    else {
      if (p.b.key !== p.a.key) out.push(`Renames the code ${p.b.key} to ${p.a.key}`);
      const bd = p.b.description ?? '';
      const ad = p.a.description ?? '';
      if (bd !== ad) out.push(`Code ${p.a.key}: what it means ${!bd ? 'is added' : !ad ? 'is removed' : 'changed'}`);
      out.push(...rest(p.b, p.a, ['key', 'description'], `Code ${p.a.key}: `));
    }
  }
  if (moved(bk, ak, kKey)) out.push('The codes are in a new order');

  const bb = b.calibration ?? {};
  const ab = after.calibration ?? {};
  const fields: [label: string, text: (bar: Bar) => string, key: keyof Bar][] = [
    ['Labels needed', (x) => labelsText(x.min_labels), 'min_labels'],
    ['Agreement needed', (x) => kappaText(x.min_kappa), 'min_kappa'],
    ['Labelled twice', (x) => shareText(x.double_label_share), 'double_label_share'],
  ];
  for (const [label, text, key] of fields) {
    if (isNew) out.push(`${label}: ${text(ab)}`);
    else if (JSON.stringify(bb[key]) !== JSON.stringify(ab[key])) out.push(barLine(label, text(bb), text(ab), ab[key] === undefined));
  }
  out.push(...rest(bb, ab, BAR_KEYS, 'calibration.'));
  out.push(...rest(b, after, TOP_KEYS, ''));
  return out;
}

// ---- the notice ----

// choiceKeys is each question's choice keys in order, as the server keeps them with a calibration.
function choiceKeys(spec: RubricSpec): string {
  return JSON.stringify(list(spec.criteria).map((c) => [c.name, list(c.choices).map(choiceKey)]).sort(([x], [y]) => (x < y ? -1 : x > y ? 1 : 0)));
}

// choicesChanged says whether a judge at gate on this rubric drops to advisory: the server compares each
// question's choice keys, in order, with the ones the judge was calibrated on (internal/eval/drift.go).
// A score, a question's text or its weight does not count.
export function choicesChanged(before: RubricSpec, after: RubricSpec): boolean {
  return choiceKeys(before) !== choiceKeys(after);
}

// rubricNotice names the judges a change of a stored rubric reaches, and what it does to them.
export function rubricNotice(before: RubricSpec | undefined, after: RubricSpec, judges: string[]): string | undefined {
  if (!before || !judges.length) return undefined;
  const one = judges.length === 1;
  const who = `${plural(judges.length, 'judge')} ${one ? 'uses' : 'use'} this rubric: ${judges.join(', ')}.`;
  if (choicesChanged(before, after)) {
    return one
      ? `${who} A change to the choices drops it to advisory, if it is at gate, until it is calibrated again.`
      : `${who} A change to the choices drops any of them that is at gate to advisory until it is calibrated again.`;
  }
  return `${who} ${one ? 'It grades' : 'They grade'} with it from ${one ? 'its' : 'their'} next answer.`;
}
