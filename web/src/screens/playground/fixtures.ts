// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented prompts, models, calls and runs for the playground's tests and `pnpm demo`. In the demo
// the prompts, registry and calls folders answer their own routes, so `fixtures` adds only the run
// route and leaves them in place; the tests take playgroundFixtures(), a fresh copy of every route.
// Each body is typed with the generated schema, so a drift from the route's shape fails the
// typecheck. Only fixtures mode and the tests import this file.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, CallList, CallRow, CaptureText, Change } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { declaredOrInferred, render, usedIncludes } from '../prompts/shared/template';
import type { ObjectWrite, PromptSpec, PromptVariable, PromptVersion, Summaries } from '../prompts/shared/types';
import type { ColumnResult, RunRequest, RunResult } from './run';

export const NAME = 'support/reply-system';
export const V1 = 'You answer for {{product}}. The customer is {{customer_name}}.';
export const V2 = 'You reply for {{product}}. The customer is {{customer_name}}.';
export const TRIAGE = 'support/triage'; // a chat prompt
export const GREETING = 'support/greeting'; // includes NAME v1, so it fills NAME's variables too
export const CAPTURED = '0193f0a2-7c1e-7d40-9a51-3c2b8e6f0a12'; // the call with a capture
export const SENSITIVE = '0193f0a2-91d4-7a0b-8e27-55c1d3a9b604'; // sensitive, as support.reply requires zero retention: no capture
export const SENSITIVE_CAPTURED = '0193f0a2-a3b9-7c55-9f10-6d2e4b7a8c13'; // a sensitive call whose row claims a capture

const LOADED = Date.now();
const at = (minutesAgo: number) => new Date(LOADED - minutesAgo * 60e3).toISOString();

interface Stored { spec: PromptSpec; reason: string; created_at: string }
interface Prompt { versions: Stored[]; labels: Record<string, number> }

function seed(): Record<string, Prompt> {
  const variables = [{ name: 'product', description: 'The product the customer uses' }, { name: 'customer_name' }];
  const examples = [{ name: 'ana', variables: { customer_name: 'Ana', product: 'Widget' } }];
  const about = { description: 'The system prompt of support replies', tags: ['support'] };
  return {
    [NAME]: {
      versions: [
        { spec: { type: 'text', text: V1, variables, examples, ...about }, reason: 'First version', created_at: at(60 * 24 * 9) },
        { spec: { type: 'text', text: V2, variables, examples, ...about }, reason: 'Say reply, not answer', created_at: at(60 * 24 * 4) },
      ],
      labels: { production: 1 },
    },
    [TRIAGE]: {
      versions: [{
        spec: { type: 'chat', messages: [{ role: 'system', content: 'Sort the message into billing, bug or question.' }, { role: 'user', content: '{{message}}' }] },
        reason: 'First version',
        created_at: at(60 * 24 * 6),
      }],
      labels: { production: 1 },
    },
    [GREETING]: {
      versions: [{ spec: { type: 'text', text: `Greet {{customer_name}} first. {{> ${NAME}@v1}}` }, reason: 'First version', created_at: at(60 * 24 * 2) }],
      labels: {},
    },
  };
}

// resolvedVariables are the variables of spec with its includes expanded, one level deep: its own,
// then each included version's, each name once (the first wins). Enough for these prompts.
function resolvedVariables(spec: PromptSpec, prompts: Record<string, Prompt>): PromptVariable[] {
  const all = [...declaredOrInferred(spec)];
  for (const inc of usedIncludes(spec)) {
    const p = prompts[inc.name];
    const at = inc.version ?? (inc.label && inc.label !== 'latest' ? p?.labels[inc.label] : p?.versions.length);
    const included = at ? p?.versions[at - 1]?.spec : undefined;
    if (included) all.push(...declaredOrInferred(included));
  }
  return all.filter((v, i) => all.findIndex((x) => x.name === v.name) === i);
}

const problem = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const opaque = (v: unknown) => v as ApiObject['spec'];

// versionOf is the version a column's prompt names: its version, its label's, the newest for latest
// or none, 0 for a draft, and undefined for no prompt.
function versionOf(col: RunRequest['columns'][number], prompts: Record<string, Prompt>): number | undefined {
  if (!col.prompt) return undefined;
  if (col.draft) return 0;
  const p = prompts[col.prompt.name];
  const newest = p?.versions.length ?? 1;
  if (col.prompt.version) return col.prompt.version;
  if (col.prompt.label && col.prompt.label !== 'latest') return p?.labels[col.prompt.label] ?? newest;
  return newest;
}

// OPERATION_MODELS is the model each chat operation of the registry's demo runs on, which a column
// that names no model gets; another operation gets the support group's small-1.
const OPERATION_MODELS: Record<string, string> = { 'support.reply': 'large-1', 'support.classify': 'small-1', 'agents.plan': 'large-1' };

// answer is a column's call: its prompt filled with the run's variables, and a fixed answer that
// names the version. Every demo chat model has a route on fake-a.
function answer(col: RunRequest['columns'][number], i: number, body: RunRequest, prompts: Record<string, Prompt>, variant: string): ColumnResult {
  const version = versionOf(col, prompts);
  const spec = col.draft ?? (col.prompt && version ? prompts[col.prompt.name]?.versions[version - 1]?.spec : undefined);
  const values = Object.fromEntries(Object.entries(body.variables ?? {}).map(([k, v]) => [k, String(v)]));
  const usage = { input_tokens: 12, output_tokens: 5 };
  const model = col.model ?? OPERATION_MODELS[col.operation ?? ''] ?? 'small-1';
  return {
    call_id: `0193f0b7-2a10-7e55-8c3d-${String(i + 1).padStart(12, '0')}`,
    operation: col.operation,
    model,
    vendor: 'fake-a',
    variant,
    ...(col.prompt && version !== undefined && { prompt: { name: col.prompt.name, version } }),
    request: {
      ...(spec?.text !== undefined && { system: [{ type: 'text', text: render(spec.text, values) }] }),
      messages: body.messages ?? [],
    },
    response: {
      id: `resp-${i + 1}`, vendor_model: `fake-a/${model}`, finish_reason: 'stop', usage,
      content: [{ type: 'text', text: version === undefined ? "Answer from the operation's prompt." : version === 0 ? 'Answer from the draft.' : `Answer from v${version}.` }],
    },
    usage,
    cost_usd: 0.000022,
    latency_ms: 840,
  };
}

export type ColumnError = NonNullable<ColumnResult['error']>;

// runRoute answers a run, column by column; refuse[i] makes column i answer that error instead, and
// variants[i] names the variant column i reports, default when it has none, as the server does.
export function runRoute(prompts: Record<string, Prompt> = seed(), refuse: Record<number, ColumnError> = {}, variants: Record<number, string> = {}): FixtureRoute {
  return {
    method: 'POST',
    path: '/admin/v1/playground/runs',
    reply: (req) => {
      const body = JSON.parse(req.body ?? '{}') as RunRequest;
      if (!body.columns?.length || body.columns.length > 4) return problem(400, 'invalid', 'a run takes 1 to 4 columns');
      const columns = body.columns.map((col, i): ColumnResult => {
        const error = refuse[i];
        if (error) return { call_id: `0193f0b7-2a10-7e55-8c3d-${String(i + 1).padStart(12, '0')}`, operation: col.operation, cost_usd: 0, latency_ms: 3, error };
        return answer(col, i, body, prompts, variants[i] ?? 'default');
      });
      return { body: { run: 'playground-0193f0b7-2a0f-7b11-9d02-6e4a1c8b5f30', columns } satisfies RunResult };
    },
  };
}

const CALLS: CallRow[] = [
  { id: SENSITIVE, call_id: SENSITIVE, attempt: 1, started_at: at(4), operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', sensitive: true, has_capture: false },
  { id: CAPTURED, call_id: CAPTURED, attempt: 1, started_at: at(125), operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', has_capture: true },
  {
    id: SENSITIVE_CAPTURED, call_id: SENSITIVE_CAPTURED, attempt: 1, started_at: at(190), operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok',
    sensitive: true, has_capture: true,
  },
];

const CAPTURE: CaptureText = {
  request: JSON.stringify({
    format: 'native',
    messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is my order?' }] }],
    variables: { customer_name: 'Ana', product: 'Widget' },
  }),
  response: JSON.stringify({ id: 'resp-9', vendor_model: 'fake-a/large-1', content: [{ type: 'text', text: 'It ships today.' }], finish_reason: 'stop' }),
  truncated: false,
};

const MODELS: ApiObject[] = ['large-1', 'small-1', 'small-2'].map((name) => ({
  project: 'demo', kind: 'model', name, version: 1, spec: opaque({}), updated_at: at(60 * 24 * 20), updated_by: 'ana@example.com',
}));

// playgroundFixtures answers every route the playground uses from its own copy of the prompts, so
// a saved draft shows up as the newest version. Each test takes a fresh copy.
export function playgroundFixtures(opts: { refuse?: Record<number, ColumnError>; variants?: Record<number, string> } = {}): FixtureRoute[] {
  const prompts = seed();
  const object = (name: string, version: number, spec: unknown): ApiObject => ({
    project: 'demo', kind: 'prompt', name, version, spec: opaque(spec), updated_at: new Date().toISOString(), updated_by: 'ana@example.com',
  });
  const change = (name: string, version: number, req: ApiRequest, before: unknown, after: unknown): Change => ({
    id: 700 + version, project: 'demo', kind: 'prompt', name, version, before: opaque(before), after: opaque(after),
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
  });

  return [
    runRoute(prompts, opts.refuse, opts.variants),
    {
      method: 'GET',
      path: '/admin/v1/prompts',
      reply: () => ({
        body: {
          prompts: Object.entries(prompts).map(([name, p]) => {
            const newest = p.versions.at(-1)!;
            return {
              name, type: newest.spec.type, newest_version: p.versions.length, labels: p.labels, tags: newest.spec.tags,
              description: newest.spec.description, updated_at: newest.created_at, updated_by: 'ana@example.com', bindings: [],
            };
          }),
        } satisfies Summaries,
      }),
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/prompts\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        const p = prompts[name];
        if (!p) return problem(404, 'not_found', `prompt ${name} does not exist`);
        const label = req.query.get('label');
        const asked = req.query.get('version');
        const version = asked ? Number(asked) : label && label !== 'latest' ? p.labels[label] : p.versions.length;
        const v = version ? p.versions[version - 1] : undefined;
        if (!v) return problem(404, 'not_found', asked ? `${name} has no v${asked}` : `${name} has no label ${label}`);
        // resolved holds only what the playground reads of it: the variables of the expanded template.
        const resolved = req.query.get('resolve') === 'true'
          ? { name, version, type: v.spec.type, variables: resolvedVariables(v.spec, prompts), hash: '0000000000000000' }
          : undefined;
        return {
          body: {
            name, version, newest_version: p.versions.length, spec: v.spec, labels: Object.keys(p.labels).filter((l) => p.labels[l] === version),
            reason: v.reason, actor: 'ana@example.com', actor_kind: 'user', change_id: 100 + version, created_at: v.created_at, resolved,
          } satisfies PromptVersion,
        };
      },
    },
    { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: MODELS }) },
    {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: (req) => ({ body: { calls: CALLS.filter((c) => c.operation === req.query.get('operation')), next_cursor: '' } satisfies CallList }),
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/calls\/([^/]+)\/capture$/,
      reply: (_req, m) => (decodeURIComponent(m![1]) === CAPTURED ? { body: CAPTURE } : problem(404, 'not_found', 'this call has no capture')),
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/prompt\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        if (!req.headers['X-Bobr-Reason']) return problem(400, 'invalid', 'X-Bobr-Reason is required');
        const body = JSON.parse(req.body ?? '{}') as { spec: PromptSpec; expected_version: number };
        const p = prompts[name];
        if (!p) return problem(404, 'not_found', `prompt ${name} does not exist`);
        if (body.expected_version !== p.versions.length) return problem(409, 'conflict', `${name} is at v${p.versions.length}, not v${body.expected_version}`);
        const before = p.versions.at(-1)!.spec;
        p.versions.push({ spec: body.spec, reason: req.headers['X-Bobr-Reason'], created_at: new Date().toISOString() });
        const version = p.versions.length;
        return { body: { object: object(name, version, body.spec), change: change(name, version, req, before, body.spec) } satisfies ObjectWrite };
      },
    },
  ];
}

// In the demo the prompts, registry and calls folders answer the other routes; this folder adds the run.
export const fixtures: FixtureRoute[] = [runRoute()];
