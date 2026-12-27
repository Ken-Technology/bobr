// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A judge's words for its page and its form: what it grades with, what it is asked to do, the variables
// a custom template can use, the form's own check (the server's rules, said in words), which models can
// grade, the review's lines, the notice that a new version starts uncalibrated, the rubric picker's line
// and the levels a panel shares.
import type { components } from '../../api/schema';
import type { ApiObject, ModelThinking } from '../../api/types';
import { count } from '../../lib/format';
import { changedPaths, valueText } from '../../lib/objects';
import { LADDER } from '../../lib/thinking';
import type { Problem } from '../../ui/ObjectEditor';
import type { JudgeSpec, RubricSpec } from './judges';

type S = components['schemas'];
export type JudgeKind = S['JudgeKind'];
export type Thinking = S['ThinkingLevel'];
export type EvalSubject = S['EvalSubject'];

export const KINDS: { value: JudgeKind; label: string; hint: string }[] = [
  { value: 'classify', label: 'Classify one answer', hint: 'Picks a choice for each question of the rubric, for one answer.' },
  {
    value: 'pairwise', label: 'Compare two answers',
    hint: 'Says which of two answers is better on each question. A suite uses it in a Compare two answers check.',
  },
];

// kindText says what a judge of kind does: "classifies one answer", "compares two answers".
export const kindText = (kind: JudgeKind | undefined) => (kind === 'pairwise' ? 'compares two answers' : 'classifies one answer');

// runsWith names what grades: "large-1", "a panel of large-1, small-1", "the CLI runner cli/large-1".
export function runsWith(spec: JudgeSpec): string {
  if (spec.runner) return `the CLI runner ${spec.runner}`;
  if (spec.panel?.length) return `a panel of ${spec.panel.join(', ')}`;
  return spec.model || 'no model';
}

// templateVars is what a custom template of kind can name, in the order the built-in template uses them.
// A pairwise judge sees two answers in place of one; a judge of a trace or session rubric also sees the
// steps and the turns. The server fills those only for one answer (internal/eval/score_judge.go), so a
// pairwise judge never gets them.
export function templateVars(kind: JudgeKind, subject?: EvalSubject): string[] {
  const pair = kind === 'pairwise';
  const whole = !pair && (subject === 'trace' || subject === 'session') ? ['steps', 'turns'] : [];
  return ['instructions', 'input', ...whole, ...(pair ? ['output_a', 'output_b'] : ['output']), 'expected', 'criteria', 'nonce'].map((v) => `{{${v}}}`);
}

// ---- the rubric picker and the panel's thinking ----

const plural = (n: number, one: string) => `${count(n)} ${n === 1 ? one : `${one}s`}`;
const list = <T,>(v: T[] | undefined | null): T[] => (Array.isArray(v) ? v : []);

// rubricLine is a rubric's line in the rubric picker: "2 questions · 3 codes", "1 question · no codes".
export function rubricLine(spec: RubricSpec): string {
  const codes = list(spec.codes).length;
  return `${plural(list(spec.criteria).length, 'question')} · ${codes ? plural(codes, 'code') : 'no codes'}`;
}

// panelLevels is the thinking levels every model of the panel has, lowest first (GET /admin/v1/thinking/levels
// with no model answers every chat model and family). undefined while the answer loads, for an empty panel, and
// when a panel model is not in the answer (a name the server does not know): the field then offers the six levels.
export function panelLevels(models: ModelThinking[] | undefined, panel: string[]): string[] | undefined {
  if (!models || panel.length === 0) return undefined;
  const each = panel.map((p) => models.find((m) => m.name === p)?.levels);
  if (each.some((l) => l === undefined)) return undefined;
  return LADDER.filter((l) => each.every((levels) => levels!.includes(l as never)));
}

// ---- the form's own check ----

const isNum = (v: unknown): v is number => typeof v === 'number';

// judgeProblem is every thing the server would refuse, in the form's order, so the person fixes them all
// in one pass. A runner judge is taken as it is stored: the form neither writes nor checks a runner.
export function judgeProblem(spec: JudgeSpec): Problem[] | undefined {
  const out: Problem[] = [];
  if (!spec.rubric) out.push({ field: 'rubric', message: 'Pick a rubric.' });
  if (!spec.runner) {
    const panel = spec.panel;
    if (panel !== undefined) {
      if (panel.length < 2 || panel.length > 5 || new Set(panel).size !== panel.length) {
        out.push({ field: 'panel', message: 'Pick 2 to 5 different models for the panel.' });
      }
    } else if (!spec.model) out.push({ field: 'model', message: 'Pick a model.' });
  }
  const t = spec.temperature;
  if (isNum(t) && !(t >= 0 && t <= 2)) out.push({ field: 'temperature', message: 'Temperature: use a number from 0 to 2.' });
  const m = spec.max_tokens;
  if (isNum(m) && !(Number.isInteger(m) && m >= 0)) out.push({ field: 'max_tokens', message: 'Longest reply: use a whole number, 0 or more.' });
  if (spec.template !== undefined && !spec.template.trim()) out.push({ field: 'template', message: 'Write the template, or pick Built-in.' });
  return out.length ? out : undefined;
}

// judgeMissing names what a new judge still needs before it can be reviewed, in the form's order: "a rubric", then
// "a model" or "the panel's models". A runner judge needs no model. The form says them while Review and create is held.
export function judgeMissing(spec: JudgeSpec): string[] {
  const out: string[] = [];
  if (!spec.rubric) out.push('a rubric');
  if (!spec.runner && !spec.model && !spec.panel?.length) out.push(spec.panel !== undefined ? "the panel's models" : 'a model');
  return out;
}

// ---- the models that can grade ----

// canGrade says a model can be a judge's: a judge asks its model in a chat (internal/eval/score_judge.go),
// so the model must list the type chat. An embedding, rerank or image model cannot answer it.
export function canGrade(o: ApiObject): boolean {
  return ((o.spec as { types?: string[] }).types ?? []).includes('chat');
}

const names = (a: string[]) => (a.length < 2 ? a.join('') : `${a.slice(0, -1).join(', ')} and ${a[a.length - 1]}`);

// gradeProblem says which model the judge names cannot grade, on the field that names it. The pickers list
// only models that can, but a stored judge may name another, which they show as it is. models is the model
// list; a name it does not hold is left to the server.
export function gradeProblem(spec: JudgeSpec, models: ApiObject[] | undefined): { field: string; message: string } | undefined {
  if (!models || spec.runner) return undefined;
  const cannot = (name: string) => models.some((o) => o.name === name && !canGrade(o));
  if (spec.panel !== undefined) {
    const bad = spec.panel.filter(cannot);
    if (!bad.length) return undefined;
    const one = bad.length === 1;
    return {
      field: 'panel',
      message: `${names(bad)} ${one ? 'is not a chat model' : 'are not chat models'}, so ${one ? 'it cannot' : 'they cannot'} grade answers. ` +
        `Take ${one ? 'it' : 'them'} out of the panel.`,
    };
  }
  if (spec.model && cannot(spec.model)) {
    return { field: 'model', message: `${spec.model} is not a chat model, so it cannot grade answers. Pick a chat model.` };
  }
  return undefined;
}

// ---- the review ----

const DEFAULT = 'the model default';
const thinkingText = (v: Thinking | undefined) => v ?? DEFAULT;
const temperatureText = (v: number | null | undefined) => (isNum(v) ? String(v) : DEFAULT);
const tokensText = (v: number | undefined) => (v ? `${count(v)} tokens` : "the model's own limit");
const templateText = (spec: JudgeSpec) => (spec.template === undefined ? 'Uses the built-in template' : 'Uses a custom template');
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// KNOWN is the spec's keys the lines below say in words; any other key is said as the registry says it.
const KNOWN = ['rubric', 'kind', 'model', 'panel', 'runner', 'thinking', 'temperature', 'max_tokens', 'reasoning', 'template'];

function rest(before: object, after: object): string[] {
  return changedPaths(before, after).filter((c) => !KNOWN.includes(c.path.split('.')[0])).map((c) => {
    if (c.before === undefined) return `${c.path}: set to ${valueText(c.after)}`;
    if (c.after === undefined) return `${c.path}: removed (was ${valueText(c.before)})`;
    return `${c.path}: ${valueText(c.before)} to ${valueText(c.after)}`;
  });
}

// describeJudge is the review's lines, in the form's order and words: "Model: large-1 to small-1",
// "Grades with a panel of large-1, small-1 (was large-1)", "Thinking: low to medium", "Uses a custom
// template". A new judge (no before) is "Creates the judge." and a line for every field, the defaults it
// relies on too.
export function describeJudge(before: JudgeSpec | undefined, after: JudgeSpec): string[] {
  if (!before) {
    return [
      'Creates the judge.',
      `Rubric: ${after.rubric}`,
      cap(kindText(after.kind)),
      `Grades with ${runsWith(after)}`,
      `Thinking: ${thinkingText(after.thinking)}`,
      `Temperature: ${temperatureText(after.temperature)}`,
      `Longest reply: ${tokensText(after.max_tokens)}`,
      after.reasoning ? 'Explains each choice' : 'Does not explain each choice',
      templateText(after),
      ...rest({}, after),
    ];
  }
  const out: string[] = [];
  if (before.rubric !== after.rubric) out.push(`Rubric: ${before.rubric} to ${after.rubric}`);
  if (kindText(before.kind) !== kindText(after.kind)) {
    out.push(after.kind === 'pairwise' ? 'Compares two answers instead of classifying one' : 'Classifies one answer instead of comparing two');
  }
  const was = runsWith(before);
  const now = runsWith(after);
  if (was !== now) out.push(before.model && after.model ? `Model: ${before.model} to ${after.model}` : `Grades with ${now} (was ${was})`);
  if (before.thinking !== after.thinking) out.push(`Thinking: ${thinkingText(before.thinking)} to ${thinkingText(after.thinking)}`);
  const bt = temperatureText(before.temperature);
  const at = temperatureText(after.temperature);
  if (bt !== at) out.push(`Temperature: ${bt} to ${at}`);
  const bm = tokensText(before.max_tokens);
  const am = tokensText(after.max_tokens);
  if (bm !== am) out.push(`Longest reply: ${bm} to ${am}`);
  if (!!before.reasoning !== !!after.reasoning) out.push(after.reasoning ? 'Explains each choice' : 'No longer explains each choice');
  if (before.template !== after.template) {
    out.push(before.template !== undefined && after.template !== undefined ? 'The custom template changed' : templateText(after));
  }
  out.push(...rest(before, after));
  return out;
}

// judgeNotice is the review's notice. A save of a stored judge makes version next, and every version starts
// uncalibrated: a calibration belongs to one.
export function judgeNotice(isNew: boolean, next?: number): string {
  if (isNew) return 'A new judge starts uncalibrated: its scores show on runs, and count in a gate only after you calibrate it.';
  return `Saving makes ${next ? `version ${next}` : 'a new version'} of this judge. A new version starts uncalibrated: its scores count in a gate `
    + 'again only after you calibrate it.';
}
