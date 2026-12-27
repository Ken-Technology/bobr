// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented observability data for `pnpm demo`: the settings object with its history and revert,
// the export status and the two test routes. Screen folders' fixtures are combined in alphabetical
// order and the first match wins, so the settings routes here answer before the registry's generic
// object fixture, and the registry's Settings page reads this object and its history too. Every
// other object's history and revert goes on to the registry's fixture. Only fixtures mode imports
// this file.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, Change, ChangeList, SettingsSpec } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures as registry } from '../registry/fixtures';
import type { OtelStatus } from './observability';

const LOADED = Date.now();
const minutesAgo = (m: number) => new Date(LOADED - m * 60e3).toISOString();
// todayAgo is n when m minutes ago is still today in UTC, else 0: the server's counts start again
// at 0 each UTC day, while the last success and last error carry over.
const todayAgo = (m: number, n: number) => (minutesAgo(m).slice(0, 10) === minutesAgo(0).slice(0, 10) ? n : 0);
const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;

// The registry fixture's settings seed, plus observability.
const SEED: SettingsSpec = {
  defaults: { thinking: 'low' },
  capture_days: 14,
  members: { 'ana@example.com': 'admin', '@example.com': 'read' },
  observability: {
    exporters: {
      local: { endpoint: 'http://collector:4318/v1/traces' },
      tempo: { endpoint: 'https://tempo.example.com/v1/traces', protocol: 'http/json', content: 'none', sample: 0.25, headers_ref: 'tempo-headers' },
    },
    channels: {
      'ops-hook': { type: 'webhook', url: 'https://hooks.example.com/bobr', secret_ref: 'hook-secret' },
      'team-slack': { type: 'slack', url_ref: 'slack-url' },
    },
    trace_url: 'http://localhost:16686/trace/{trace_id}',
    health_channel: 'ops-hook',
  },
};

// STEPS are how the settings came to SEED, oldest first: the registry's start, then the local
// exporter with the trace link, the channels, and tempo.
const { observability: OBS = {}, ...BASE } = SEED;
const STEPS: [SettingsSpec, string, string, Change['actor_kind'], number][] = [
  [BASE, 'Initial registry', 'bootstrap', 'bootstrap', 2880],
  [{ ...BASE, observability: { exporters: { local: OBS.exporters!.local }, trace_url: OBS.trace_url } }, 'Send spans to the local collector',
    'ana@example.com', 'user', 1440],
  [{ ...BASE, observability: { exporters: { local: OBS.exporters!.local }, channels: OBS.channels, trace_url: OBS.trace_url, health_channel: OBS.health_channel } },
    'Alerts and health notifications go to the ops hook', 'ana@example.com', 'user', 720],
  [SEED, 'Send a quarter of the calls to Tempo', 'ops-agent', 'key', 300],
];

let current = { version: STEPS.length, spec: clone(SEED), updated_at: minutesAgo(300), updated_by: 'ops-agent' };
let nextChange = 9000; // the registry fixture numbers its changes from 100, the alerts fixture from 5000
const history: Change[] = []; // newest first
const byId = new Map<number, Change>();

// record numbers a change and puts it on top of the history.
function record(c: Omit<Change, 'id'>): Change {
  const out = { ...c, id: nextChange++ };
  history.unshift(out);
  byId.set(out.id, out);
  return out;
}

STEPS.forEach(([spec, reason, actor, actor_kind, ago], i) => record({
  project: 'demo', kind: 'settings', name: 'project', version: i + 1, before: (i ? clone(STEPS[i - 1][0]) : null) as never, after: clone(spec) as never,
  reason, actor, actor_kind, created_at: minutesAgo(ago),
}));

const object = (): ApiObject => ({ project: 'demo', kind: 'settings', name: 'project', ...clone(current), spec: current.spec as never });
const error = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

const health = (exporter: string, instance: string, h: object) => ({
  project: 'demo', exporter, instance, sent: 0, dropped: 0, failed: 0, updated_at: minutesAgo(0.5), ...h,
});

// write answers a PUT or a revert as the server would: a dry run writes nothing, and the same spec
// is no change. A write stores the next version and adds its change to the history.
function write(req: ApiRequest, spec: SettingsSpec, revertOf?: number) {
  if (JSON.stringify(spec) === JSON.stringify(current.spec)) {
    return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: object() } };
  }
  const next = { version: current.version + 1, spec: clone(spec), updated_at: new Date().toISOString(), updated_by: 'ana@example.com' };
  const change: Omit<Change, 'id'> = {
    project: 'demo', kind: 'settings', name: 'project', version: next.version, before: current.spec as never, after: next.spec as never,
    reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: next.updated_at,
    ...(revertOf ? { revert_of: revertOf } : {}),
  };
  if (req.query.get('dry_run') === 'true') return { body: { object: { ...object(), ...clone(next), spec: next.spec as never }, change: { ...change, id: 0 } } };
  current = next;
  return { body: { object: object(), change: record(change) } };
}

// put answers a PUT: the note is optional and a stale version is a 409.
function put(req: ApiRequest) {
  const body = JSON.parse(req.body ?? '{}') as { spec?: SettingsSpec; expected_version?: number };
  if (typeof body.spec !== 'object' || body.spec === null || Array.isArray(body.spec)) return error(400, 'invalid', 'spec must be an object');
  if (body.expected_version !== undefined && body.expected_version !== current.version) {
    return error(409, 'conflict', `settings project is at version ${current.version}, not ${body.expected_version}`);
  }
  return write(req, body.spec);
}

const named = (field: 'exporters' | 'channels', name: string) => Object.hasOwn(current.spec.observability?.[field] ?? {}, name);

// The registry fixture's routes for every other object's history and revert.
const registryChanges = registry.find((r) => r.method === 'GET' && r.path === '/admin/v1/changes')!;
const registryRevert = registry.find((r) => r.method === 'POST' && typeof r.path !== 'string' && r.path.test('/admin/v1/changes/1/revert'))!;

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [object()] }) },
  { method: 'GET', path: '/admin/v1/objects/settings/project', reply: () => ({ body: object() }) },
  { method: 'PUT', path: '/admin/v1/objects/settings/project', reply: put },
  {
    method: 'GET',
    path: '/admin/v1/changes',
    reply: (req, m) => {
      if (req.query.get('kind') !== 'settings' || req.query.get('name') !== 'project') return registryChanges.reply(req, m);
      // As the server pages: newest first, and the cursor is the last id of the page before.
      const limit = Number(req.query.get('limit') ?? 50);
      const before = Number(req.query.get('cursor') ?? 0);
      const page = history.filter((c) => !before || c.id < before).slice(0, limit);
      return { body: { changes: page, next_cursor: page.length === limit ? String(page.at(-1)!.id) : '' } satisfies ChangeList };
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/changes\/(\d+)\/revert$/,
    reply: (req, m) => {
      const c = byId.get(Number(m![1]));
      if (!c) return registryRevert.reply(req, m);
      // The first change created the settings: reverting it deletes them, and the settings read as empty again.
      return write(req, (c.before ?? {}) as SettingsSpec, c.id);
    },
  },
  {
    method: 'GET',
    path: '/admin/v1/otel/status',
    reply: () => ({
      body: {
        exporters: [
          health('local', 'bobr-7f2c', {
            sent: 1204, dropped: 2, failed: todayAgo(400, 12), last_success_at: minutesAgo(0.5), last_error_at: minutesAgo(400), last_error: 'timeout after 10s',
          }),
          health('local', 'bobr-a91e', { sent: 980, last_success_at: minutesAgo(1) }),
          // tempo sent until its key stopped working about 3 hours ago, and has failed since.
          health('tempo', 'bobr-7f2c', {
            sent: todayAgo(190, 286), failed: 37, last_success_at: minutesAgo(190), last_error_at: minutesAgo(2), last_error: 'the endpoint answered HTTP 401',
          }),
          health('tempo', 'bobr-a91e', {
            sent: todayAgo(185, 241), failed: 29, last_success_at: minutesAgo(185), last_error_at: minutesAgo(3), last_error: 'the endpoint answered HTTP 401',
          }),
        ],
        ingest: {
          day: new Date(LOADED).toISOString().slice(0, 10),
          counts: {
            accepted: 412, duplicate: 18, skipped_gateway: 230, skipped_not_model: 64, skipped_outer_span: 41, text_dropped_sensitive: 7,
            rejected_invalid: 3, rejected_limit: 0, span_stored: 1386, span_duplicate: 22, span_dropped_sampled: 0, span_dropped_limit: 0,
            span_dropped_time: 4, span_text_dropped_sensitive: 9, score_imported: 31,
          },
        },
      } satisfies OtelStatus,
    }),
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/otel\/exporters\/([^/]+)\/test$/,
    reply: (_req, m) => {
      const name = decodeURIComponent(m![1]);
      if (!named('exporters', name)) return error(404, 'not_found', `exporter ${name} does not exist`);
      if (name === 'tempo') return { body: { exporter: name, ok: false, status: 401, message: 'the endpoint answered HTTP 401: check the headers secret' } };
      return { body: { exporter: name, ok: true, status: 200 } };
    },
  },
  {
    method: 'POST',
    path: /^\/admin\/v1\/channels\/([^/]+)\/test$/,
    reply: (_req, m) => {
      const name = decodeURIComponent(m![1]);
      if (!named('channels', name)) return error(404, 'not_found', `channel ${name} does not exist`);
      if (name === 'team-slack') return error(502, 'channel_failed', 'the channel answered HTTP 404');
      return { body: { channel: name, ok: true, status: 200 } };
    },
  },
];

// The demo's routes of this screen. The keys fixture owns GET /admin/v1/changes there: it answers a key's changes
// and calls this file's route for the rest.
export const demo: FixtureRoute[] = fixtures.filter((r) => r.path !== '/admin/v1/changes');
