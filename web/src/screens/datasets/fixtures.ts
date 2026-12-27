// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented datasets for `pnpm demo`: the example cases of support.reply, cases taken from its calls,
// the labelled examples of the rubric helpful, and a few cases of search.rerank. A case is held out
// when sha256 of its id, read as one big-endian integer, is 0 mod 5; the held-out ids below follow
// that rule.
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { Change } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import { suiteObjects } from '../evals/fixtures.data';
import { datasetBulkFixtures } from './fixtures.bulk';

type Dataset = components['schemas']['Dataset'];
type Case = components['schemas']['Case'];
type CaseList = components['schemas']['CaseList'];
type CaseCounts = components['schemas']['CaseCounts'];
type PutDatasetRequest = components['schemas']['PutDatasetRequest'];

export const datasets: Dataset[] = [
  {
    name: 'labels.helpful', kind: 'labels', rubric: 'helpful', description: 'Labelled replies of support.reply',
    created_at: '2026-11-02T09:00:00Z', cases: 34, dev: 15, holdout: 19,
  },
  {
    name: 'support-gold', kind: 'cases', operation: 'support.reply', description: 'Invented support questions',
    created_at: '2026-11-01T09:00:00Z', cases: 40, dev: 34, holdout: 6,
  },
  {
    name: 'from-prod', kind: 'cases', operation: 'support.reply', description: 'Replies taken from production calls',
    created_at: '2026-11-12T09:00:00Z', cases: 10, dev: 7, holdout: 3,
  },
  {
    name: 'search-gold', kind: 'cases', operation: 'search.rerank', description: 'Invented searches and their best match',
    created_at: '2026-11-05T09:00:00Z', cases: 5, dev: 5, holdout: 0,
  },
];

const QUESTIONS = ['How do I reset my password?', 'Where is my order?', 'Can I change my billing address?', 'How do I cancel my plan?'];
const NO_TOKENS = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };
const two = (n: number) => String(n).padStart(2, '0');
const ask = (text: string): Case['input'] => ({ messages: [{ role: 'user', content: [{ type: 'text', text }] }] });

const goldHeld = new Set(['c09', 'c25', 'c27', 'c28', 'c32', 'c40']);
const gold: Case[] = Array.from({ length: 40 }, (_, i) => {
  const id = `c${two(i + 1)}`;
  return {
    id, split: goldHeld.has(id) ? 'holdout' : 'dev', input: ask(`[q${two(i + 1)}] ${QUESTIONS[i % QUESTIONS.length]}`),
    ...(i % 5 === 0 && { expected: `Answer ${two(i + 1)}: point to the help page.` }),
    valid_from: '2026-11-01T09:00:00Z',
  };
});

const callId = (n: number) => `0194a2f0-1c4b-7a00-8000-${n.toString(16).padStart(12, '0')}`;
const prodHeld = new Set([6, 8, 9]);
const prod: Case[] = Array.from({ length: 10 }, (_, i) => {
  const id = callId(i + 1);
  return {
    id, split: prodHeld.has(i + 1) ? 'holdout' : 'dev', input: ask(`Hi, ${QUESTIONS[i % QUESTIONS.length].toLowerCase()} Order ${2100 + i}.`),
    recorded: {
      id: `resp-p${i + 1}`, vendor_model: 'fake-a/large-1', content: [{ type: 'text', text: `Thanks for asking about order ${2100 + i}.` }],
      finish_reason: 'stop', usage: NO_TOKENS,
    },
    meta: { call_id: id, tenant: i % 2 ? 'tenant-a' : 'tenant-b', entity: `ticket-${4800 + i}` },
    valid_from: `2026-11-${two(12 + (i % 3))}T10:00:00Z`,
  };
});

const labelHeld = 'l004 l011 l012 l014 l016 l018 l029 l033 l036 l038 l040 l041 l042 l043 l051 l052 l059 l061 l065'.split(' ');
const labelDev = 'l001 l002 l003 l005 l006 l007 l008 l009 l010 l013 l015 l017 l019 l020 l021'.split(' ');
const labels: Case[] = [...labelHeld, ...labelDev].sort().map((id, i) => ({
  id, split: labelHeld.includes(id) ? 'holdout' : 'dev', input: ask(`[${id}] ${QUESTIONS[i % QUESTIONS.length]}`),
  expected: [{ labeler: 'ana@example.com', choices: { helpful: i % 3 ? 'yes' : 'no' }, at: '2026-11-03T15:00:00Z' }],
  meta: { source_case: `c${two((i % 40) + 1)}` },
  valid_from: '2026-11-03T15:00:00Z',
}));

const SEARCHES = ['blue running shoes', 'return a gift', 'store hours on sunday', 'gift card balance', 'size guide for jackets'];
const search: Case[] = SEARCHES.map((q, i) => ({
  id: `s0${i + 1}`, split: 'dev', input: ask(q), expected: { best: `doc-${i * 3 + 2}` }, valid_from: '2026-11-05T09:00:00Z',
}));

// cases is each dataset's live cases, by id; putCases adds to them.
export const cases = new Map<string, Case[]>([['support-gold', gold], ['from-prod', prod], ['labels.helpful', labels], ['search-gold', search]]);

const notFound = (name: string) => ({ status: 404, body: { error: { code: 'not_found', message: `no dataset named ${name}` } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });

function info(d: Dataset): Dataset {
  const live = cases.get(d.name) ?? [];
  const holdout = live.filter((c) => c.split === 'holdout').length;
  return { ...d, cases: live.length, dev: live.length - holdout, holdout };
}

// heldOut applies the split rule to a new case: the sum of the hash's bytes mod 5 is the integer's
// mod 5, as 256 is 1 mod 5. Where the browser has no subtle crypto, the case is dev.
async function heldOut(id: string): Promise<boolean> {
  try {
    const hash = await globalThis.crypto.subtle.digest('SHA-256', new TextEncoder().encode(id));
    return new Uint8Array(hash).reduce((sum, b) => sum + b, 0) % 5 === 0;
  } catch {
    return false;
  }
}

// captured counts the calls fromCalls took, so each case's id is new.
let captured = 0x1000;

// fromCalls adds dataset name on operation, filled from captured calls as an experiment's replay fills one: the given
// number of calls of each variant, each held out by the rule above. A case names no call in its meta: the calls page
// holds none of these, so a link to one would open nothing. It answers the dataset's cases on each split, which a
// run on it reads.
export async function fromCalls(name: string, operation: string, perVariant: number[]): Promise<{ dev: number; holdout: number; all: number }> {
  const at = new Date().toISOString();
  const made: Case[] = [];
  for (const n of perVariant) {
    for (let i = 0; i < n; i++) {
      const id = callId(++captured);
      const split = (await heldOut(id)) ? 'holdout' : 'dev';
      made.push({ id, split, input: ask(QUESTIONS[made.length % QUESTIONS.length]), valid_from: at });
    }
  }
  const holdout = made.filter((c) => c.split === 'holdout').length;
  datasets.push({ name, kind: 'cases', operation, created_at: at, cases: made.length, dev: made.length - holdout, holdout });
  cases.set(name, made);
  return { dev: made.length - holdout, holdout, all: made.length };
}

// listCases answers a page of 25 cases by id after cursor; held-out cases only with include_holdout.
function listCases(req: ApiRequest, name: string) {
  const q = req.query;
  const split = q.get('split');
  let rows = (cases.get(name) ?? []).slice().sort((a, b) => a.id.localeCompare(b.id));
  if (q.get('include_holdout') !== 'true') rows = rows.filter((c) => c.split !== 'holdout');
  if (split === 'dev' || split === 'holdout') rows = rows.filter((c) => c.split === split);
  const cursor = q.get('cursor');
  if (cursor) rows = rows.filter((c) => c.id > cursor);
  const limit = Number(q.get('limit') || 25);
  const page = rows.slice(0, limit);
  return { body: { cases: page, ...(rows.length > limit && { next_cursor: page[page.length - 1].id }) } satisfies CaseList };
}

const same = (a: Case, b: Case) =>
  JSON.stringify([a.input, a.expected, a.recorded, a.meta]) === JSON.stringify([b.input, b.expected, b.recorded, b.meta]);

// putCases reads NDJSON or a JSON array, upserts by id and answers the counts; dry_run writes nothing.
async function putCases(req: ApiRequest, d: Dataset) {
  if (d.kind !== 'cases') return invalid(`${d.name} is a labels dataset: the label queue and label import write it`);
  const body = req.body ?? '';
  let lines: unknown[];
  if ((req.headers['Content-Type'] ?? '').startsWith('application/json')) {
    try {
      lines = JSON.parse(body) as unknown[];
    } catch {
      return invalid('the body is not a JSON array of cases');
    }
  } else {
    lines = [];
    for (const [i, line] of body.split('\n').entries()) {
      if (!line.trim()) continue;
      try {
        lines.push(JSON.parse(line));
      } catch {
        return invalid(`line ${i + 1}: not JSON`);
      }
    }
  }
  const incoming: Case[] = [];
  for (const [i, v] of lines.entries()) {
    const c = v as Partial<Case>;
    if (typeof c?.id !== 'string' || !c.id) return invalid(`line ${i + 1}: a case needs an id`);
    if (!Array.isArray(c.input?.messages)) return invalid(`line ${i + 1}: case ${c.id} needs an input with messages`);
    incoming.push({ ...(c as Case), valid_from: new Date().toISOString() });
  }
  const live = cases.get(d.name) ?? [];
  const counts: CaseCounts = { added: 0, changed: 0, unchanged: 0 };
  const next = live.slice();
  for (const c of incoming) {
    const at = next.findIndex((x) => x.id === c.id);
    if (at < 0) {
      counts.added++;
      next.push({ ...c, split: (await heldOut(c.id)) ? 'holdout' : 'dev' });
    } else if (same(next[at], c)) {
      counts.unchanged++;
    } else {
      counts.changed++;
      next[at] = { ...c, split: next[at].split };
    }
  }
  if (req.query.get('dry_run') !== 'true') cases.set(d.name, next);
  return { body: counts };
}

// made numbers the changes of the datasets the demo created (the bulk routes count theirs from 7400).
let made = 7600;
// fieldsOf is what the server compares when a name is taken.
const fieldsOf = (d: Partial<Dataset>) => JSON.stringify([d.kind, d.subject || 'call', d.operation ?? '', d.rubric ?? '', d.description ?? '']);

// putDataset creates a cases dataset as the server answers it (internal/api/eval_datasets.go and
// internal/store/eval_datasets.go), refusing in its words and its order. It never writes over a live dataset:
// the same fields again are answered with no change, other fields are a conflict. It does not check that the
// operation exists: the registry's objects are another screen's fixtures.
function putDataset(req: ApiRequest, name: string) {
  const b = JSON.parse(req.body || '{}') as Partial<PutDatasetRequest>;
  const subject = b.subject || 'call';
  if (b.kind && b.kind !== 'cases') return invalid('a labels dataset is written only by the label queue and label import');
  if (!['call', 'trace', 'session'].includes(subject)) return invalid('subject must be call, trace or session');
  if (subject !== 'call' && b.operation) return invalid(`a ${subject} dataset names no operation`);
  if (!NAME.test(name)) return invalid(`dataset name ${JSON.stringify(name)} must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit`);
  if (subject === 'call' && !b.operation) return invalid('a cases dataset needs an operation');
  if (name.startsWith('labels.')) return invalid("dataset names starting with labels. are kept for rubrics' labelled examples");
  const next: Dataset = {
    name, kind: 'cases', ...(subject !== 'call' && { subject }), ...(b.operation ? { operation: b.operation } : {}),
    ...(b.description ? { description: b.description } : {}), created_at: new Date().toISOString(), cases: 0, dev: 0, holdout: 0,
  };
  const have = datasets.find((d) => d.name === name);
  if (have) {
    if (fieldsOf(have) === fieldsOf(next)) return { body: { dataset: info(have), change: null } };
    return { status: 409, body: { error: { code: 'conflict', message: `dataset ${name} already exists with another kind, operation, rubric or description` } } };
  }
  const dry = req.query.get('dry_run') === 'true';
  const after: unknown = { kind: next.kind, subject, operation: next.operation, description: next.description };
  const change: Change = {
    id: dry ? 0 : made++, project: 'demo', kind: 'dataset', name, version: 1, before: null, after: after as Change['after'],
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: next.created_at,
  };
  if (!dry) {
    datasets.push(next);
    cases.set(name, []);
  }
  return { body: { dataset: next, change } };
}

const named = (m: RegExpMatchArray | null) => datasets.find((d) => d.name === decodeURIComponent(m![1]));

export const fixtures: FixtureRoute[] = [
  ...datasetBulkFixtures({ datasets, cases, suites: suiteObjects }),
  { method: 'GET', path: '/admin/v1/eval/datasets', reply: () => ({ body: { datasets: datasets.map(info) } }) },
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/datasets\/([^/]+)$/,
    reply: (_req, m) => {
      const d = named(m);
      return d ? { body: info(d) satisfies Dataset } : notFound(decodeURIComponent(m![1]));
    },
  },
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/datasets\/([^/]+)\/cases$/,
    reply: (req, m) => {
      const d = named(m);
      return d ? listCases(req, d.name) : notFound(decodeURIComponent(m![1]));
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/eval\/datasets\/([^/]+)\/cases$/,
    reply: (req, m) => {
      const d = named(m);
      return d ? putCases(req, d) : notFound(decodeURIComponent(m![1]));
    },
  },
  { method: 'PUT', path: /^\/admin\/v1\/eval\/datasets\/([^/]+)$/, reply: (req, m) => putDataset(req, decodeURIComponent(m![1])) },
];
