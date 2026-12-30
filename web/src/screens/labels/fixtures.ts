// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented rubrics and label items for `pnpm demo` and the tests. labelRoutes holds its own queue, plus what enqueue added,
// so each call starts fresh, with the answers people labelled before (the ones the judges were calibrated on) done: next answers a rubric's items in order, then no item, and 404 for a
// rubric that does not exist, as the server does; a submit moves one item from pending to done and
// answers the judge's choice; a skip moves one to skipped.
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { overviews } from '../judges/fixtures.overview';
import type { JudgeOverview } from '../judges/judges';
import type { Item, Marks, NextAnswer, NextBody, Queue, Queues, RubricSpec, SubmitAnswer } from './labels';

const helpful = {
  criteria: [{
    name: 'helpful',
    question: 'Does the reply answer what the customer asked?',
    choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }],
  }],
  codes: [{ key: 'invented_fact', description: 'States something the input does not support' }],
} satisfies RubricSpec;

const tone = {
  criteria: [
    {
      name: 'warmth',
      question: 'How warm does the reply sound?',
      choices: [{ key: 'cold', score: 0 }, { key: 'neutral', score: 0.5 }, { key: 'warm', score: 1 }],
      ordinal: true,
    },
    { name: 'clarity', question: 'Can the customer act on the reply without asking again?', choices: [{ key: 'clear', score: 1 }, { key: 'unclear', score: 0 }] },
  ],
} satisfies RubricSpec;

const rubric = (name: string, spec: RubricSpec): ApiObject => ({
  project: 'demo', kind: 'rubric', name, version: 1, spec: spec as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com',
});

// rubricObjects are the rubrics as GET /admin/v1/objects/rubric/{name} answers them.
export const rubricObjects: Record<string, ApiObject> = { helpful: rubric('helpful', helpful), tone: rubric('tone', tone) };

const SYSTEM = 'You answer customers of a small online shop that sells tea and kitchen tools. Answer in one short paragraph, '
  + 'name the order number when the customer gives one, and never promise a delivery date the order page does not show. '
  + 'When you do not know, say so and offer to pass the question to a person.';

const ask = (text: string): Item['input'] => ({
  system: [{ type: 'text', text: SYSTEM }],
  messages: [{ role: 'user', content: [{ type: 'text', text }] }],
});

const LOCKED = '2026-11-26T12:10:00Z';

// labelItems are each rubric's items, in the order next answers them.
export const labelItems: Record<string, Item[]> = {
  helpful: [
    {
      id: 'li-1', rubric: 'helpful', reason: 'sample', input: ask('Where is my order 4417? I placed it last Monday.'),
      output: 'Order 4417 left our warehouse on Thursday and is with the courier now. The order page shows delivery by '
        + 'Tuesday, and the tracking link is in your shipping email.',
      call_id: '0193a1b2-0000-7000-8000-0000000001a1', operation: 'support.reply', variant: 'default', model: 'small-1', locked_until: LOCKED,
    },
    {
      id: 'li-2', rubric: 'helpful', reason: 'panel_split',
      input: ask('Can I still return the teapot I bought three weeks ago? It was a gift and is unopened.'),
      output: 'Thanks for reaching out! Our teapots are made from heat-resistant glass and are a customer favourite. '
        + 'Let us know if there is anything else we can help with.',
      run_id: 'run-0412', case_id: 'q12', operation: 'support.reply', variant: 'short', model: 'small-1', locked_until: LOCKED,
    },
  ] satisfies Item[],
  tone: [
    {
      id: 'lt-1', rubric: 'tone', reason: 'feedback_disagrees',
      input: ask('My kettle arrived with a dent in the lid. Can I swap it?'),
      output: 'Sorry about the dent. Reply with a photo of the lid and we will send a new kettle today; keep the old one.',
      call_id: '0193a1b2-0000-7000-8000-0000000001b1', operation: 'support.reply', variant: 'default', model: 'large-1', locked_until: LOCKED,
    },
  ] satisfies Item[],
};

// judgeChoices is what the judge picked on each item; lt-1's clarity has no judge answer.
const judgeChoices: Record<string, Marks> = { 'li-1': { helpful: 'yes' }, 'li-2': { helpful: 'no' }, 'lt-1': { warmth: 'warm' } };

const notFound = (id: string) => ({ status: 404, body: { error: { code: 'not_found', message: `label item ${id} is not locked to you` } } });

// queueJudges is what the server lists under a rubric's queue: its classify judges, with no runner, that still need
// held-out labels, each with the to_go of its overview, so the Labels screen and the judge's page agree.
const queueJudges = (rubric: string): Queue['judges'] =>
  (Object.values(overviews) as JudgeOverview[])
    .filter((o) => o.what.rubric === rubric && o.what.kind === 'classify' && !o.what.runner && o.trust.to_go > 0)
    .map((o) => ({ judge: o.judge, to_go: o.trust.to_go }));

// labelled is how many of a rubric's answers people have labelled: the labels_now of its judges' overviews, which
// the judge's page counts ("On the 34 answers people labelled"). The queue holds them as done, so the Labels screen
// and the judge's page agree on that number too.
const labelled = (rubric: string): number =>
  Math.max(0, ...(Object.values(overviews) as JudgeOverview[]).filter((o) => o.what.rubric === rubric).map((o) => o.trust.labels_now));

// queued is what POST /admin/v1/eval/labels/enqueue added to each rubric's queue since the demo started, and inQueue each
// rubric's trace or answer already queued. Every labelRoutes counts them in its queues' pending.
const queued = new Map<string, number>();
const inQueue = new Set<string>();

// enqueue queues keys (trace ids, or run answer ids) on rubric's queue, as the server does: a key the queue holds
// already is a duplicate.
export function enqueue(rubric: string, keys: string[]): { added: number; duplicates: number } {
  const fresh = [...new Set(keys)].filter((k) => !inQueue.has(`${rubric}:${k}`));
  for (const k of fresh) inQueue.add(`${rubric}:${k}`);
  queued.set(rubric, (queued.get(rubric) ?? 0) + fresh.length);
  return { added: fresh.length, duplicates: keys.length - fresh.length };
}

export function labelRoutes(): FixtureRoute[] {
  const queues: Queue[] = [
    { rubric: 'helpful', pending: 34, done: labelled('helpful'), skipped: 0, locked: 0, judges: queueJudges('helpful') },
    { rubric: 'tone', pending: 18, done: labelled('tone'), skipped: 0, locked: 0, judges: queueJudges('tone') },
  ];
  const left: Record<string, Item[]> = Object.fromEntries(Object.entries(labelItems).map(([k, v]) => [k, [...v]]));
  const taken = new Map<string, Item>();

  // release ends an item's lock and moves one of its queue's pending items to done or skipped.
  const release = (id: string, to: 'done' | 'skipped'): Item | undefined => {
    const item = taken.get(id);
    if (!item) return undefined;
    taken.delete(id);
    const q = queues.find((x) => x.rubric === item.rubric);
    if (q && q.pending > 0) {
      q.pending--;
      q[to]++;
      q.locked = Math.max(0, q.locked - 1);
    }
    return item;
  };

  return [
    {
      method: 'GET', path: '/admin/v1/eval/labels',
      reply: () => ({ body: { queues: queues.map((q) => ({ ...q, pending: q.pending + (queued.get(q.rubric) ?? 0) })) } satisfies Queues }),
    },
    {
      method: 'POST',
      path: '/admin/v1/eval/labels/next',
      reply: (req) => {
        const { rubric: name } = JSON.parse(req.body ?? '{}') as NextBody;
        if (!Object.hasOwn(rubricObjects, name)) return { status: 404, body: { error: { code: 'not_found', message: `rubric ${name} does not exist` } } };
        const item = left[name]?.shift() ?? null;
        if (item) {
          taken.set(item.id, item);
          const q = queues.find((x) => x.rubric === name);
          if (q) q.locked++;
        }
        return { body: { item } satisfies NextAnswer };
      },
    },
    {
      method: 'POST',
      path: /^\/admin\/v1\/eval\/labels\/([^/]+)\/submit$/,
      reply: (_req, m) => {
        const id = decodeURIComponent(m![1]);
        const item = release(id, 'done');
        if (!item) return notFound(id);
        const choices = judgeChoices[id];
        return { body: { judge: choices ? { judge: `${item.rubric}-judge`, version: 1, choices } : null } satisfies SubmitAnswer };
      },
    },
    {
      method: 'POST',
      path: /^\/admin\/v1\/eval\/labels\/([^/]+)\/skip$/,
      reply: (_req, m) => {
        const id = decodeURIComponent(m![1]);
        return release(id, 'skipped') ? { status: 204 } : notFound(id);
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/rubric\/([^/]+)$/,
      reply: (_req, m) => {
        const name = decodeURIComponent(m![1]);
        const obj = Object.hasOwn(rubricObjects, name) ? rubricObjects[name] : undefined;
        return obj ? { body: obj } : { status: 404, body: { error: { code: 'not_found', message: 'no such rubric' } } };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = labelRoutes();

// The demo's routes of this screen. The judges fixture owns a rubric there: it answers one from the rubrics its
// writes keep, which this file's rubrics follow.
export const demo: FixtureRoute[] = fixtures.filter((r) => typeof r.path === 'string' || !r.path.test('/admin/v1/objects/rubric/helpful'));
