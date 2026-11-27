// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented prompts for the editor's tests, and the render route for `pnpm demo`. The prompts
// folder's fixtures answer the other prompt routes in the demo, so `fixtures` adds only the render
// route and leaves them in place; the tests take editorFixtures(), a fresh copy of every route.
import type { ApiRequest } from '../../api/client';
import type { paths } from '../../api/schema';
import type { ApiObject, Change } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import type { ObjectWrite, PromptSpec, PromptVersion, Summaries } from '../prompts/shared/types';

type RenderRoute = paths['/admin/v1/prompts/render']['post'];
type RenderRequest = RenderRoute['requestBody']['content']['application/json'];
type RenderResult = RenderRoute['responses'][200]['content']['application/json'];

const DAY = 24 * 3600e3;
const LOADED = Date.now();
const at = (daysAgo: number) => new Date(LOADED - daysAgo * DAY).toISOString();

interface Stored { spec: PromptSpec; reason: string; created_at: string }
interface Prompt { versions: Stored[]; labels: Record<string, number> }

function seed(): Record<string, Prompt> {
  const vars = [{ name: 'product', description: 'The product the customer uses' }, { name: 'customer_name' }];
  const about = { description: 'The system prompt of support replies', tags: ['support'] };
  return {
    'support/reply-system': {
      versions: [
        { spec: { type: 'text', text: 'You answer for {{product}}. The customer is {{customer_name}}.', variables: vars, ...about }, reason: 'First version', created_at: at(9) },
        { spec: { type: 'text', text: 'You reply for {{product}}. The customer is {{customer_name}}.', variables: vars, ...about }, reason: 'Say reply, not answer', created_at: at(4) },
      ],
      labels: { production: 1, staging: 2 },
    },
    'support/tone': {
      versions: [{ spec: { type: 'text', text: 'Write in a calm, friendly tone. Keep it short.', tags: ['style'] }, reason: 'Shared tone', created_at: at(12) }],
      labels: { production: 1 },
    },
    'support/triage': {
      versions: [{
        spec: {
          type: 'chat',
          messages: [{ role: 'system', content: 'Sort the message into billing, bug or question.' }, { placeholder: 'messages' }, { role: 'user', content: '{{message}}' }],
          config: { temperature: 0 },
        },
        reason: 'First version',
        created_at: at(6),
      }],
      labels: { production: 1 },
    },
  };
}

const problem = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });
const opaque = (v: unknown) => v as ApiObject['spec'];

// prefixOf is how the demo counts the cacheable prefix: the UTF-8 bytes before the first "{{" of a
// text prompt, or of a chat prompt's messages joined with "\n" up to its first placeholder. The
// server counts the expanded template; this is enough to see the number move.
function prefixOf(spec: PromptSpec): { prefix: number; shown: string } {
  const bytes = (s: string) => new TextEncoder().encode(s).length;
  let shown = spec.text ?? '';
  if (spec.type === 'chat') {
    const messages = spec.messages ?? [];
    const cut = messages.findIndex((m) => m.placeholder !== undefined);
    const before = (cut < 0 ? messages : messages.slice(0, cut)).map((m) => m.content ?? '').join('\n');
    shown = messages.filter((m) => m.placeholder === undefined).map((m) => m.content ?? '').join('\n');
    const i = before.indexOf('{{');
    return { prefix: bytes(i < 0 ? before : before.slice(0, i)), shown };
  }
  const i = shown.indexOf('{{');
  return { prefix: bytes(i < 0 ? shown : shown.slice(0, i)), shown };
}

// renderRoute answers a draft's render: a chat draft with no messages, or a text draft with no
// text, is not valid, with the server's reason.
const renderRoute: FixtureRoute = {
  method: 'POST',
  path: '/admin/v1/prompts/render',
  reply: (req) => {
    const body = JSON.parse(req.body ?? '{}') as RenderRequest;
    const spec = body.spec;
    if (!spec) return problem(400, 'invalid', 'set one of version, label and spec');
    if (spec.type === 'chat' && !spec.messages?.length) return problem(400, 'invalid', 'messages: must hold 1 to 100 messages');
    if (spec.type === 'text' && !spec.text) return problem(400, 'invalid', 'text: is required for a text prompt');
    const { prefix, shown } = prefixOf(spec);
    const answer = {
      name: body.name, type: spec.type, missing: [], cacheable_prefix: prefix, variables: spec.variables ?? [],
      ...(spec.type === 'chat' ? { system: [{ type: 'text' as const, text: shown }], messages: [] } : { text: shown }),
    } satisfies RenderResult;
    return { body: answer };
  },
};

// editorFixtures answers the routes the editor uses from its own copy of the prompts, so a saved
// version shows up as the newest. Each test takes a fresh copy.
export function editorFixtures(): FixtureRoute[] {
  const prompts = seed();
  const lookup = (m: RegExpMatchArray | null) => {
    const name = decodeURIComponent(m![1]);
    return { name, p: prompts[name] as Prompt | undefined };
  };
  const object = (name: string, version: number, spec: unknown): ApiObject => ({
    project: 'demo', kind: 'prompt', name, version, spec: opaque(spec), updated_at: new Date().toISOString(), updated_by: 'ana@example.com',
  });
  const change = (name: string, version: number, req: ApiRequest, before: unknown, after: unknown): Change => ({
    id: 500 + version, project: 'demo', kind: 'prompt', name, version, before: opaque(before), after: opaque(after),
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', on_behalf_of: req.headers['X-Bobr-On-Behalf-Of'],
    created_at: new Date().toISOString(),
  });

  return [
    {
      method: 'GET',
      path: '/admin/v1/prompts',
      reply: () => ({
        body: {
          prompts: Object.entries(prompts)
            .sort(([a], [b]) => a.localeCompare(b))
            .map(([name, p]) => {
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
      reply: (_req, m) => {
        const { name, p } = lookup(m);
        if (!p) return problem(404, 'not_found', `prompt ${name} does not exist`);
        const version = p.versions.length;
        const v = p.versions[version - 1];
        return {
          body: {
            name, version, newest_version: version, spec: v.spec, labels: Object.keys(p.labels).filter((l) => p.labels[l] === version),
            reason: v.reason, actor: 'ana@example.com', actor_kind: 'user', change_id: 100 + version, created_at: v.created_at,
          } satisfies PromptVersion,
        };
      },
    },
    renderRoute,
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/prompt\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        if (!req.headers['X-Bobr-Reason']) return problem(400, 'invalid', 'X-Bobr-Reason is required');
        const body = JSON.parse(req.body ?? '{}') as { spec: PromptSpec; expected_version: number };
        const p = prompts[name] ?? { versions: [], labels: {} };
        if (body.expected_version !== p.versions.length) {
          return problem(409, 'conflict', `${name} is at v${p.versions.length}, not v${body.expected_version}`);
        }
        const newest = p.versions.at(-1);
        if (newest && JSON.stringify(newest.spec) === JSON.stringify(body.spec)) {
          return {
            body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: object(name, p.versions.length, newest.spec) } satisfies ObjectWrite,
          };
        }
        prompts[name] = p;
        p.versions.push({ spec: body.spec, reason: req.headers['X-Bobr-Reason'], created_at: new Date().toISOString() });
        const version = p.versions.length;
        return { body: { object: object(name, version, body.spec), change: change(name, version, req, newest?.spec ?? null, body.spec) } satisfies ObjectWrite };
      },
    },
  ];
}

// In the demo the prompts folder answers the other prompt routes; this folder adds the render route.
export const fixtures: FixtureRoute[] = [renderRoute];
