// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented prompts for `pnpm demo` and the tests: three folders, their versions, diffs, stats,
// promotion checks, label writes, renames and change sets. Times are relative to when the page loaded.
// Only fixtures mode and the tests import this file; the production bundle leaves it out.
import type { ApiObject, Change, ExportDocument, WriteResult } from '../../api/types';
import type { ApiRequest } from '../../api/client';
import { registerSetGuard, registerSetKind, type SetWriteMeta } from '../../fixtures/changeSets';
import { registerRenamer } from '../../fixtures/renames';
import type { FixtureRoute } from '../../fixtures/transport';
import { declaredOrInferred, usedIncludes } from './shared/template';
import type {
  CheckResult, LabelMove, ObjectWrite, PromptBinding, PromptCheck, PromptDiff, PromptSpec, PromptStats, PromptVariableIn,
  PromptVariableList, PromptVersion, PromptVersions, PromptVersionStats, Summaries,
} from './shared/types';

const HOUR = 3600e3;
const LOADED = Date.now();
const at = (hoursAgo: number) => new Date(LOADED - hoursAgo * HOUR).toISOString();
const PROTECTED = ['production'];
// PROMPT_NAME is the server's prompt name rule (core.ValidObjectName), less its length and its "..".
const PROMPT_NAME = /^[a-z0-9][a-z0-9._-]*(\/[a-z0-9][a-z0-9._-]*)*$/;

interface Stored {
  spec?: PromptSpec; // absent on a delete
  reason: string;
  actor: string;
  on_behalf_of?: string;
  created_at: string;
}
interface Prompt { versions: Stored[]; labels: Record<string, number>; bindings: PromptBinding[]; stats: Omit<PromptVersionStats, 'refused' | 'mean_input_tokens' | 'mean_output_tokens'>[] }

const REPLY_VARS = [{ name: 'product', description: 'The product the customer uses' }, { name: 'customer_name' }];

function seed(): Record<string, Prompt> {
  return {
    'support/reply-system': {
      versions: [
        {
          spec: { type: 'text', text: 'You answer for {{product}}. The customer is {{customer_name}}.', variables: REPLY_VARS, description: 'The system prompt of support replies', tags: ['support'] },
          reason: 'First version', actor: 'ana@example.com', created_at: at(24 * 9),
        },
        {
          spec: {
            type: 'text', text: 'You reply for {{product}}. The customer is {{customer_name}}.', variables: REPLY_VARS,
            description: 'The system prompt of support replies', tags: ['support'],
            examples: [{ name: 'Kite customer', variables: { product: 'Kite', customer_name: 'Lee' } }],
          },
          reason: 'Say reply, not answer', actor: 'bo@example.com', on_behalf_of: 'TICKET-12', created_at: at(24 * 4),
        },
        {
          spec: {
            type: 'text', text: 'You reply for {{product}}. The customer is {{customer_name}} on the {{plan}} plan.',
            variables: [...REPLY_VARS, { name: 'plan', description: 'The plan the customer pays for' }],
            description: 'The system prompt of support replies', tags: ['support'],
            examples: [{ name: 'Kite customer on pro', variables: { product: 'Kite', customer_name: 'Lee', plan: 'pro' } }],
          },
          reason: "Name the customer's plan", actor: 'ana@example.com', created_at: at(5),
        },
      ],
      // The registry fixtures bind only production, the low-thinking variant included; the calls on v2
      // come from an app that renders staging itself and names it in X-Bobr-Prompt.
      labels: { production: 1, staging: 2 },
      // Three operations bind it (the registry fixtures give each the same prompt), so the list's Used by cell
      // names two and counts the third: the demo shows the "+1".
      bindings: [
        { kind: 'operation', name: 'support.reply', label: 'production' }, { kind: 'operation', name: 'support.draft', label: 'production' },
        { kind: 'operation', name: 'agents.plan', label: 'production' },
      ],
      stats: [
        { version: 2, calls: 300, errors: 6, cost_usd: 0.9, p50_ms: 1100, p95_ms: 2400 },
        { version: 1, calls: 1200, errors: 12, cost_usd: 2.4, p50_ms: 950, p95_ms: 2100 },
      ],
    },
    'support/tone': {
      versions: [{ spec: { type: 'text', text: 'Write in a calm, friendly tone. Keep it short.', tags: ['style'] }, reason: 'Shared tone', actor: 'ana@example.com', created_at: at(24 * 12) }],
      labels: { production: 1 },
      bindings: [],
      stats: [],
    },
    'support/triage': {
      versions: [
        {
          spec: { type: 'chat', messages: [{ role: 'system', content: 'Sort the message into billing, bug or question. {{> support/tone@production}}' }, { placeholder: 'history' }, { role: 'user', content: '{{message}}' }] },
          reason: 'First version', actor: 'bo@example.com', created_at: at(24 * 6),
        },
        {
          spec: { type: 'chat', messages: [{ role: 'system', content: 'Sort the message into billing, bug or question. Answer with one word. {{> support/tone@production}}' }, { placeholder: 'history' }, { role: 'user', content: '{{message}}' }], tags: ['support'] },
          reason: 'One word answers', actor: 'deploy-key', created_at: at(30),
        },
      ],
      labels: { production: 2 },
      bindings: [{ kind: 'operation', name: 'support.classify', label: 'production' }],
      stats: [{ version: 2, calls: 860, errors: 0, cost_usd: 0.43, p50_ms: 420, p95_ms: 900 }],
    },
    'billing/invoice-note': {
      versions: [{
        spec: {
          type: 'text', text: 'Write a short note for invoice {{invoice_id}} in a {{tone}} tone.', tags: ['billing'],
          variables: [{ name: 'invoice_id', description: 'The invoice number' }, { name: 'tone', required: false, default: 'plain' }],
        },
        reason: 'Invoice notes', actor: 'ana@example.com', created_at: at(24 * 3),
      }],
      labels: { production: 1 },
      bindings: [{ kind: 'operation', name: 'billing.note', version: 1 }],
      stats: [{ version: 1, calls: 42, errors: 1, cost_usd: 0.05, p50_ms: 800, p95_ms: 1500 }],
    },
    'onboarding/welcome': {
      versions: [
        { spec: { type: 'text', text: 'Welcome {{name}} to {{product}}.', tags: ['email'] }, reason: 'First version', actor: 'bo@example.com', created_at: at(24 * 20) },
        { reason: 'Not used yet', actor: 'bo@example.com', created_at: at(24 * 15) },
        { spec: { type: 'text', text: 'Welcome, {{name}}. Here is how {{product}} works.', tags: ['email'] }, reason: 'Back for the new sign-up mail', actor: 'ana@example.com', created_at: at(2) },
      ],
      labels: { staging: 3 },
      bindings: [],
      stats: [{ version: 3, calls: 15, errors: 0, cost_usd: 0.01, p50_ms: 600, p95_ms: 700 }],
    },
  };
}

const notFound = (message: string) => ({ status: 404, body: { error: { code: 'not_found', message } } });
const invalid = (message: string) => ({ status: 400, body: { error: { code: 'invalid', message } } });
const conflict = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });
// sentences is the server's refusal of several things at once: each sentence once, sorted, joined by "; ".
const sentences = (msgs: string[]) => [...new Set(msgs)].sort().join('; ');
// A prompt is live while its newest version is not a delete. A change set's labels write for a prompt the
// store lacks makes an entry with no versions yet.
const live = (p: Prompt) => p.versions.at(-1)?.spec !== undefined;

// eachInclude calls fn with every include of every held version of every live prompt, by prompt name, then
// version, as the server's eachInclude (internal/prompts/rules.go).
function eachInclude(prompts: Record<string, Prompt>, fn: (user: string, version: number, ref: { name: string; label?: string; version?: number }) => void) {
  for (const user of Object.keys(prompts).sort()) {
    const p = prompts[user];
    if (!live(p)) continue;
    p.versions.forEach((v, i) => {
      if (v.spec) for (const ref of usedIncludes(v.spec)) fn(user, i + 1, ref);
    });
  }
}

// The prompts of the latest promptFixtures(), which the change sets' guard reads: the latest store of each
// kind is the one a change set writes.
let current: Record<string, Prompt> = {};

// The server refuses a change set that deletes a prompt, or removes a label, that an include of a live prompt
// still uses, whatever a drawer let through (internal/prompts/rules.go: deleteRule, then labelRemovalRule).
registerSetGuard((plan) => {
  // The prompts as the set leaves them: a deleted one is no longer live, a written one holds its new version.
  const state: Record<string, Prompt> = { ...current };
  for (const w of plan) {
    if (w.kind !== 'prompt') continue;
    const p = current[w.name] ?? { versions: [], labels: {}, bindings: [], stats: [] };
    const next: Stored = { ...(w.after === null ? {} : { spec: w.after as PromptSpec }), reason: '', actor: '', created_at: '' };
    state[w.name] = { ...p, versions: [...p.versions, next] };
  }
  const deleted = new Set(plan.filter((w) => w.kind === 'prompt' && w.after === null).map((w) => w.name));
  const gone: string[] = [];
  eachInclude(state, (user, version, ref) => {
    if (deleted.has(ref.name)) gone.push(`prompt ${ref.name} is still used by ${user} v${version} (an include)`);
  });
  if (gone.length) return { status: 409, code: 'conflict', message: sentences(gone) };
  const removed = new Set(plan.filter((w) => w.kind === 'prompt_labels').flatMap((w) => {
    const kept = (w.after as { labels?: Record<string, number> } | null)?.labels ?? {};
    return Object.keys(current[w.name]?.labels ?? {}).filter((l) => !(l in kept)).map((l) => `${w.name}@${l}`);
  }));
  const used: string[] = [];
  eachInclude(state, (user, version, ref) => {
    // An include with no label follows production; one at latest or at a version follows no label.
    const label = ref.label || 'production';
    if (ref.version === undefined && ref.label !== 'latest' && removed.has(`${ref.name}@${label}`)) {
      used.push(`label ${label} of ${ref.name} is still used by ${user} v${version} (an include)`);
    }
  });
  return used.length ? { status: 409, code: 'conflict', message: sentences(used) } : undefined;
});
// opaque is a spec as the generated Object type holds it.
const opaque = (v: unknown) => v as ApiObject['spec'];
const labelsOf = (p: Prompt, version: number) => Object.keys(p.labels).filter((l) => p.labels[l] === version).sort();

// diffDoc is what the diff compares: a text prompt's text, a chat prompt's messages as JSON.
function diffDoc(spec?: PromptSpec): string[] {
  if (!spec) return [];
  return (spec.type === 'chat' ? JSON.stringify(spec.messages ?? [], null, 2) : (spec.text ?? '')).split('\n');
}

const required = (spec?: PromptSpec) => (spec ? declaredOrInferred(spec).filter((v) => v.required !== false).map((v) => v.name) : []);

// checks are the promotion checks of moving label to version.
function checks(name: string, p: Prompt, label: string, version: number): CheckResult[] {
  if (!PROTECTED.includes(label)) return [];
  const from = p.labels[label];
  const added = from ? required(p.versions[version - 1].spec).filter((v) => !required(p.versions[from - 1].spec).includes(v)) : [];
  return [
    { name: 'render', ok: true, message: `v${version} renders with each of its examples.` },
    added.length
      ? { name: 'variables', ok: false, message: `v${version} needs ${added.join(', ')}, which v${from} does not. Callers of ${name}@${label} may not send it.` }
      : { name: 'variables', ok: true, message: 'No new required variable.' },
    { name: 'includes', ok: true, message: 'Every include resolves.' },
  ];
}

function change(name: string, kind: Change['kind'], version: number, req: ApiRequest, before: unknown, after: unknown): Change {
  return {
    id: Math.floor(LOADED / 1000) % 100000 + version, project: 'demo', kind, name, version, before: opaque(before), after: opaque(after),
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', on_behalf_of: req.headers['X-Bobr-On-Behalf-Of'],
    created_at: new Date().toISOString(),
  };
}

function labelsObject(name: string, p: Prompt, version: number): ApiObject {
  return { project: 'demo', kind: 'prompt_labels', name, version, spec: opaque({ labels: p.labels }), updated_at: new Date().toISOString(), updated_by: 'ana@example.com' };
}

// promptDocuments are the demo's live prompts, from the copy promptFixtures() made last, as `bobr export` writes
// them: each prompt's newest version, and the labels of each prompt that has some, by name. For the demo export.
export function promptDocuments(): { prompts: ExportDocument[]; labels: ExportDocument[] } {
  const names = Object.keys(current).filter((name) => live(current[name])).sort();
  return {
    prompts: names.map((name) => ({ kind: 'prompt', name, spec: opaque(current[name].versions.at(-1)!.spec) as ExportDocument['spec'] })),
    labels: names.filter((name) => Object.keys(current[name].labels).length > 0)
      .map((name) => ({ kind: 'prompt_labels', name, spec: opaque({ labels: { ...current[name].labels } }) as ExportDocument['spec'] })),
  };
}

// promptFixtures answers the prompt routes from its own copy of the prompts, so labels move and
// versions are saved in the demo. Each test takes a fresh copy.
export function promptFixtures(): FixtureRoute[] {
  const prompts = seed();
  current = prompts;
  // Each prompt's labels are one object with its own version, which every label write adds one to. A
  // seeded prompt with labels starts at version 1; one that never had any has no labels object.
  const labelVersions = new Map(Object.entries(prompts).map(([name, p]) => [name, Object.keys(p.labels).length ? 1 : 0]));
  const labelsAt = (name: string) => labelVersions.get(name) ?? 0;
  const bumpLabels = (name: string) => {
    labelVersions.set(name, labelsAt(name) + 1);
    return labelsAt(name);
  };
  const lookup = (m: RegExpMatchArray | null) => {
    const name = decodeURIComponent(m![1]);
    return { name, p: prompts[name] as Prompt | undefined };
  };

  // The demo's change sets write prompts and their labels here, so a bulk edit shows in the list and on
  // each prompt's page. A prompt's version is how many versions it holds (a delete is one). Each
  // promptFixtures() registers its own copy, replacing the one before.
  let setChange = 90_000;
  const setChangeOf = (name: string, kind: 'prompt' | 'prompt_labels', version: number, before: unknown, after: unknown, meta: SetWriteMeta): Change => ({
    id: setChange++, project: 'demo', kind, name, version, before: opaque(before), after: opaque(after),
    reason: meta.reason, actor: 'ana@example.com', actor_kind: 'user', created_at: new Date().toISOString(),
    ...(meta.changeSet ? { change_set: meta.changeSet } : {}), ...(meta.revertOf ? { revert_of: meta.revertOf } : {}),
  });
  const entry = (name: string) => prompts[name] ?? (prompts[name] = { versions: [], labels: {}, bindings: [], stats: [] });
  registerSetKind('prompt', {
    get: (name) => {
      const p = prompts[name];
      return p && live(p) ? { version: p.versions.length, spec: p.versions.at(-1)!.spec } : undefined;
    },
    write: (name, spec, meta) => {
      const p = entry(name);
      const before = p.versions.at(-1)?.spec ?? null;
      p.versions.push({ ...(spec === null ? {} : { spec: spec as PromptSpec }), reason: meta.reason, actor: 'ana@example.com', created_at: new Date().toISOString() });
      return setChangeOf(name, 'prompt', p.versions.length, before, spec, meta);
    },
  });
  registerSetKind('prompt_labels', {
    get: (name) => {
      const p = prompts[name];
      return p && live(p) && labelsAt(name) > 0 ? { version: labelsAt(name), spec: { labels: { ...p.labels } } } : undefined;
    },
    write: (name, spec, meta) => {
      const p = entry(name);
      const before = labelsAt(name) > 0 ? { labels: { ...p.labels } } : null;
      p.labels = spec === null ? {} : { ...(spec as { labels?: Record<string, number> }).labels };
      return setChangeOf(name, 'prompt_labels', bumpLabels(name), before, spec === null ? null : { labels: p.labels }, meta);
    },
  });

  // rename answers a rename as the server does (internal/api/rename.go), in its order of checks: the prompt keeps its
  // versions, labels, bindings and stats under the new name, with one more version. A deleted prompt's history keeps
  // its name. A bulk rename of prompts renames each one here (registerRenamer).
  function rename(req: ApiRequest, name: string) {
    const p = prompts[name] as Prompt | undefined;
    const to = String((JSON.parse(req.body ?? '{}') as { to?: unknown }).to ?? '');
    if (!to) return invalid("to is required: the object's new name");
    if (!PROMPT_NAME.test(to) || to.length > 256 || to.includes('..')) {
      return invalid(`prompt name "${to}" must be 1-256 characters: segments of a-z, 0-9, '.', '_' and '-', each starting with a letter or digit, joined by '/', with no '..'`);
    }
    if (to === name) return invalid(`prompt ${name} is already named ${to}`);
    if (!p || !live(p)) return notFound(`prompt ${name} does not exist`);
    const there = prompts[to];
    if (there && live(there)) return conflict(`prompt ${to} already exists`);
    if (there) return conflict(`prompt ${to} was deleted, and its history keeps the name; pick another name`);
    // A rename ends the old name, which an include of another prompt may still use (deleteRule).
    const users: string[] = [];
    eachInclude(prompts, (user, version, ref) => {
      if (user !== name && ref.name === name) users.push(`prompt ${name} is still used by ${user} v${version} (an include)`);
    });
    if (users.length) return conflict(sentences(users));
    const dry = req.query.get('dry_run') === 'true';
    const spec = p.versions.at(-1)!.spec!;
    const c = change(to, 'prompt', p.versions.length + 1, req, spec, spec);
    if (!dry) {
      p.versions.push({ spec, reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', created_at: new Date().toISOString() });
      delete prompts[name];
      prompts[to] = p;
      labelVersions.set(to, labelsAt(name));
      labelVersions.delete(name);
    }
    return { body: { change_set: null, changes: [{ ...c, id: dry ? 0 : c.id, renamed_from: name }], warnings: [] } };
  }
  registerRenamer('prompt', rename);

  return [
    {
      method: 'GET',
      path: '/admin/v1/prompts',
      reply: (req) => {
        const [prefix, label, tag, q] = ['prefix', 'label', 'tag', 'q'].map((k) => req.query.get(k) ?? '');
        const list = Object.entries(prompts)
          .filter(([name, p]) => live(p) && name.startsWith(prefix))
          .filter(([, p]) => !label || label in p.labels)
          .filter(([, p]) => !tag || (p.versions.at(-1)!.spec!.tags ?? []).includes(tag))
          .filter(([name, p]) => !q || name.includes(q) || (p.versions.at(-1)!.spec!.description ?? '').includes(q))
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([name, p]) => {
            const newest = p.versions.at(-1)!;
            return {
              name, type: newest.spec!.type, newest_version: p.versions.length, labels: p.labels, tags: newest.spec!.tags,
              description: newest.spec!.description, updated_at: newest.created_at, updated_by: newest.actor, bindings: p.bindings,
            };
          });
        return { body: { prompts: list } satisfies Summaries };
      },
    },
    {
      // Every variable across the live prompts, read at the label's version or the newest, as the server's
      // GET /admin/v1/prompt-variables answers. No seeded include declares variables, so leaving includes out
      // answers what the server would.
      method: 'GET',
      path: '/admin/v1/prompt-variables',
      reply: (req) => {
        const [prefix, label, tag] = ['prefix', 'label', 'tag'].map((k) => req.query.get(k) ?? '');
        const uses = new Map<string, PromptVariableIn[]>();
        for (const [name, p] of Object.entries(prompts).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) {
          if (!live(p) || !name.startsWith(prefix)) continue;
          if (tag && !(p.versions.at(-1)!.spec!.tags ?? []).includes(tag)) continue;
          const version = label && label !== 'latest' ? p.labels[label] : p.versions.length;
          const spec = version ? p.versions[version - 1]?.spec : undefined;
          if (!spec) continue;
          for (const v of declaredOrInferred(spec)) {
            const list = uses.get(v.name) ?? [];
            list.push({
              prompt: name, version, required: v.required !== false,
              ...(v.default ? { default: v.default } : {}), ...(v.description ? { description: v.description } : {}),
            });
            uses.set(v.name, list);
          }
        }
        const variables = [...uses.keys()].sort().map((name) => ({ name, prompts: uses.get(name)! }));
        return { body: { variables, errors: [] } satisfies PromptVariableList };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/prompts\/([^/]+)$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        if (!p || !live(p)) return notFound(`prompt ${name} does not exist`);
        // Label "latest" is the newest version, as on the server (internal/prompts/snapshot.go); it is never stored.
        const label = req.query.get('label');
        const version = Number(req.query.get('version') ?? (label && label !== 'latest' ? p.labels[label] ?? 0 : p.versions.length));
        const v = p.versions[version - 1];
        if (!v) return notFound(label ? `prompt ${name} has no label ${label}` : `prompt ${name} has no version ${version}`);
        if (!v.spec) return notFound(`version ${version} of ${name} is a delete`);
        return {
          body: {
            name, version, newest_version: p.versions.length, spec: v.spec, labels: labelsOf(p, version), reason: v.reason,
            actor: v.actor, actor_kind: v.actor.includes('@') ? 'user' : 'key', on_behalf_of: v.on_behalf_of, change_id: 100 + version,
            created_at: v.created_at,
          } satisfies PromptVersion,
        };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/versions$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        if (!p) return notFound(`prompt ${name} does not exist`);
        const before = Number(req.query.get('before') ?? p.versions.length + 1);
        const limit = Number(req.query.get('limit') ?? 50);
        const versions = p.versions
          .map((v, i) => ({
            version: i + 1, deleted: v.spec ? undefined : true, labels: labelsOf(p, i + 1), reason: v.reason, actor: v.actor,
            actor_kind: v.actor.includes('@') ? 'user' : 'key', on_behalf_of: v.on_behalf_of, change_id: 100 + i + 1, created_at: v.created_at,
          }))
          .filter((v) => v.version < before)
          .reverse()
          .slice(0, limit);
        return { body: { name, versions } satisfies PromptVersions };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/diff$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        if (!p) return notFound(`prompt ${name} does not exist`);
        const [from, to] = ['from', 'to'].map((k) => Number(req.query.get(k)));
        const a = p.versions[from - 1];
        const b = p.versions[to - 1];
        if (!a || !b) return invalid('from and to must be versions of the prompt');
        const [da, db] = [diffDoc(a.spec), diffDoc(b.spec)];
        const lines = [`--- ${name}@v${from}`, `+++ ${name}@v${to}`, ...da.filter((l) => !db.includes(l)).map((l) => `-${l}`), ...db.filter((l) => !da.includes(l)).map((l) => `+${l}`)];
        const [va, vb] = [a.spec, b.spec].map((s) => (s ? declaredOrInferred(s).map((v) => v.name) : []));
        return {
          body: {
            name, from, to, diff: lines.length > 2 ? lines.join('\n') + '\n' : '',
            variables_added: vb.filter((v) => !va.includes(v)), variables_removed: va.filter((v) => !vb.includes(v)),
          } satisfies PromptDiff,
        };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/stats$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        if (!p) return notFound(`prompt ${name} does not exist`);
        // The stored numbers are a week's, the route's default. The list asks for the last 24 hours: a seventh.
        const since = req.query.get('since');
        const part = (n: number) => (since === '24h' ? Math.round(n / 7) : n);
        return {
          body: {
            name, since: since ?? at(24 * 7),
            versions: p.stats.map((s) => ({
              ...s, calls: part(s.calls), errors: part(s.errors), cost_usd: since === '24h' ? s.cost_usd / 7 : s.cost_usd,
              refused: 0, mean_input_tokens: 640, mean_output_tokens: 180,
            })),
          } satisfies PromptStats,
        };
      },
    },
    {
      method: 'POST',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/check$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        if (!p) return notFound(`prompt ${name} does not exist`);
        const body = JSON.parse(req.body ?? '{}') as { version: number; label?: string };
        const label = body.label || 'production';
        if (!p.versions[body.version - 1]?.spec) return invalid(`${name} has no version ${body.version} to move a label to`);
        const list = checks(name, p, label, body.version);
        return {
          body: {
            name, label, from_version: p.labels[label] ?? 0, version: body.version, protected: PROTECTED.includes(label),
            ok: list.every((c) => c.ok || c.advisory), checks: list,
          } satisfies PromptCheck,
        };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/labels\/([^/]+)$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        const label = decodeURIComponent(m![2]);
        if (!p) return notFound(`prompt ${name} does not exist`);
        const body = JSON.parse(req.body ?? '{}') as { version: number; force?: boolean };
        if (!p.versions[body.version - 1]?.spec) return invalid(`${name} has no version ${body.version} to move a label to`);
        const list = checks(name, p, label, body.version);
        if (!body.force && list.some((c) => !c.ok && !c.advisory)) {
          return { status: 409, body: { error: { code: 'check_failed', message: `moving ${label} to v${body.version} failed a check: ${list.filter((c) => !c.ok).map((c) => c.name).join(', ')}`, checks: list } } };
        }
        if (p.labels[label] === body.version) {
          return {
            body: { changed: false, error: { code: 'no_change', message: `${label} already names v${body.version}` }, object: labelsObject(name, p, labelsAt(name)) } satisfies LabelMove,
          };
        }
        const before = { labels: { ...p.labels } };
        p.labels = { ...p.labels, [label]: body.version };
        const version = bumpLabels(name);
        const warnings = list.filter((c) => !c.ok && c.advisory);
        return {
          body: {
            object: labelsObject(name, p, version), change: change(name, 'prompt_labels', version, req, before, { labels: p.labels }),
            warnings: warnings.length ? warnings : undefined,
          } satisfies LabelMove,
        };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/prompts\/([^/]+)\/labels\/([^/]+)$/,
      reply: (req, m) => {
        const { name, p } = lookup(m);
        const label = decodeURIComponent(m![2]);
        if (!p || !(label in p.labels)) return notFound(`prompt ${name} has no label ${label}`);
        const binder = p.bindings.find((b) => b.label === label || (!b.label && !b.version && label === 'production'));
        if (binder) return { status: 409, body: { error: { code: 'conflict', message: `${binder.kind} ${binder.name} binds ${name}@${label}` } } };
        const before = { labels: { ...p.labels } };
        const rest = { ...p.labels };
        delete rest[label];
        p.labels = rest;
        const version = bumpLabels(name);
        return {
          body: { object: labelsObject(name, p, version), change: change(name, 'prompt_labels', version, req, before, { labels: p.labels }) } satisfies WriteResult,
        };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/prompt\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        const body = JSON.parse(req.body ?? '{}') as { spec: PromptSpec; expected_version: number };
        const p = prompts[name] ?? (prompts[name] = { versions: [], labels: {}, bindings: [], stats: [] });
        if (body.expected_version !== p.versions.length) {
          return { status: 409, body: { error: { code: 'conflict', message: `${name} is at v${p.versions.length}, not v${body.expected_version}` } } };
        }
        const newest = p.versions.at(-1);
        const object = (version: number, spec: unknown): ApiObject => ({
          project: 'demo', kind: 'prompt', name, version, spec: opaque(spec), updated_at: new Date().toISOString(), updated_by: 'ana@example.com',
        });
        if (newest?.spec && JSON.stringify(newest.spec) === JSON.stringify(body.spec)) {
          return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: object(p.versions.length, newest.spec) } satisfies ObjectWrite };
        }
        p.versions.push({ spec: body.spec, reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', on_behalf_of: req.headers['X-Bobr-On-Behalf-Of'], created_at: new Date().toISOString() });
        const version = p.versions.length;
        return { body: { object: object(version, body.spec), change: change(name, 'prompt', version, req, newest?.spec ?? null, body.spec) } satisfies ObjectWrite };
      },
    },
    {
      // A rename as the server answers it (rename).
      method: 'POST',
      path: /^\/admin\/v1\/objects\/prompt\/([^/]+)\/rename$/,
      reply: (req, m) => rename(req, lookup(m).name),
    },
  ];
}

export const fixtures: FixtureRoute[] = promptFixtures();
