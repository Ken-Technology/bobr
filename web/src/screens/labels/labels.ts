// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The label queue's types, named from the generated schema, and the pure helpers its screen uses.
import type { components, operations } from '../../api/schema';
import { count, NONE } from '../../lib/format';

type S = components['schemas'];
// Ok is an operation's 200 JSON answer. The infer form is needed: indexing [200] directly does not
// compile for a generic Op, since some operations have no 200 answer.
type Ok<Op extends keyof operations> =
  operations[Op] extends { responses: { 200: { content: { 'application/json': infer T } } } } ? T : never;

export type Queues = Ok<'listLabelQueues'>;
export type Queue = S['LabelQueue'];
export type QueueJudge = S['LabelQueueJudge'];
export type NextAnswer = Ok<'nextLabel'>;
export type NextBody = S['NextLabelRequest'];
export type Item = S['LabelTask'];
export type SubmitBody = S['SubmitLabelRequest'];
export type SubmitAnswer = Ok<'submitLabel'>;
export type RubricSpec = S['RubricSpec'];
export type Criterion = S['Criterion'];

// Marks is criterion name to choice key.
export type Marks = Record<string, string>;
export interface Tally { agreed: number; compared: number }

export const NO_TALLY: Tally = { agreed: 0, compared: 0 };

// judgeNeeds says what a judge of a queue's rubric still needs before its scores can count, the number its page
// shows: "needs 18 more held-out labels". About half of what people label is held out.
export const judgeNeeds = (j: QueueJudge): string => `needs ${count(j.to_go)} more held-out ${j.to_go === 1 ? 'label' : 'labels'}`;

// blind is the item with only the fields a person labels from. Anything else a next answer carries,
// such as a judge's choice, is dropped before it can reach the screen.
export function blind(item: Item): Item {
  const { id, rubric, reason, input, output, call_id, run_id, case_id, operation, variant, model, locked_until } = item;
  return { id, rubric, reason, input, output, call_id, run_id, case_id, operation, variant, model, locked_until };
}

// progress is where the person is in a rubric's queue: item n of total, with left still pending.
// Once the last item is in, done is the total, and n stays at the last item.
export function progress(queue: Pick<Queue, 'pending' | 'done'>): { n: number; total: number; left: number } {
  const total = queue.done + queue.pending;
  return { n: Math.min(queue.done + 1, Math.max(total, 1)), total, left: queue.pending };
}

// choiceForKey is the choice a number key picks: "1" the first, up to "9". Any other key, or a
// number past the last choice, picks nothing.
export function choiceForKey(criterion: Pick<Criterion, 'choices'>, key: string): string | undefined {
  if (!/^[1-9]$/.test(key)) return undefined;
  return criterion.choices[Number(key) - 1]?.key;
}

// judgeChoice is the judge's choice on a criterion, undefined when it gave none. hasOwn, not an
// index: a criterion named constructor is not a choice every object inherits.
export function judgeChoice(judge: Marks | null | undefined, name: string): string | undefined {
  return judge && Object.hasOwn(judge, name) ? judge[name] : undefined;
}

// tally adds one submit to the session's agreement: each criterion the judge answered counts once,
// and agrees when the judge picked the person's choice. A criterion the judge left out is not counted.
export function tally(prev: Tally, mine: Marks, judge: Marks | null | undefined): Tally {
  let { agreed, compared } = prev;
  for (const [name, choice] of Object.entries(mine)) {
    const theirs = judgeChoice(judge, name);
    if (!theirs) continue;
    compared++;
    if (theirs === choice) agreed++;
  }
  return { agreed, compared };
}

// agreement is the pill's text and title for the session so far; with nothing compared yet the text is the dash
// every empty value has (NONE).
export function agreement(t: Tally): { text: string; title: string } {
  if (t.compared === 0) return { text: NONE, title: 'No marks yet' };
  return { text: `${Math.round((t.agreed / t.compared) * 100)}%`, title: `${t.agreed} of ${t.compared} marks so far` };
}

const REASONS: Record<string, string> = {
  panel_split: "The judge's panel split",
  position_flip: 'The pairwise judge flipped',
  feedback_disagrees: 'The judge disagrees with app feedback',
  sample: 'Random sample',
};

// reasonText says in words why an item came into the queue; an unknown reason shows as it is.
export function reasonText(reason: string): string {
  return Object.hasOwn(REASONS, reason) ? REASONS[reason] : reason;
}

// isTyping is whether a key went to a field the person types in, where the queue's keys stay out.
export function isTyping(target: EventTarget | null): boolean {
  return target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement || target instanceof HTMLSelectElement;
}

// scoreTone is what a choice's score says: a score of 1 is good, 0 is bad, anything between is mid. The label
// session does not colour a picked choice by it: a pick is a selection, drawn in violet.
export function scoreTone(score: number): 'good' | 'bad' | 'mid' {
  if (score >= 1) return 'good';
  if (score <= 0) return 'bad';
  return 'mid';
}

// rubricSpec reads a registry object's spec as a rubric. A spec with no criteria list reads as none.
export function rubricSpec(spec: unknown): RubricSpec {
  const s = (spec ?? {}) as Partial<RubricSpec>;
  return { ...s, criteria: Array.isArray(s.criteria) ? s.criteria : [], codes: Array.isArray(s.codes) ? s.codes : [] };
}
