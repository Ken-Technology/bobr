// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented observability data for `pnpm demo`: the settings object, the export status and the two
// test routes. Screen folders' fixtures are combined in alphabetical order and the first match
// wins, so the settings routes here answer before the registry's generic object fixture, and the
// registry's Settings page reads this object too. Only fixtures mode imports this file.
import type { ApiRequest } from '../../api/client';
import type { ApiObject, SettingsSpec } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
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

let current = { version: 4, spec: clone(SEED), updated_at: minutesAgo(300), updated_by: 'ops-agent' };
let nextChange = 900;

const object = (): ApiObject => ({ project: 'demo', kind: 'settings', name: 'project', ...clone(current), spec: current.spec as never });
const error = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

const health = (exporter: string, instance: string, h: object) => ({
  project: 'demo', exporter, instance, sent: 0, dropped: 0, failed: 0, updated_at: minutesAgo(0.5), ...h,
});

// put answers a PUT as the server would: a reason is required, a stale version is a 409, a dry run
// writes nothing, and the same spec is no change.
function put(req: ApiRequest) {
  const reason = req.headers['X-Bobr-Reason'] ?? '';
  if (!reason.trim()) return error(400, 'invalid', 'X-Bobr-Reason is required');
  const body = JSON.parse(req.body ?? '{}') as { spec?: SettingsSpec; expected_version?: number };
  if (typeof body.spec !== 'object' || body.spec === null || Array.isArray(body.spec)) return error(400, 'invalid', 'spec must be an object');
  if (body.expected_version !== undefined && body.expected_version !== current.version) {
    return error(409, 'conflict', `settings project is at version ${current.version}, not ${body.expected_version}`);
  }
  if (JSON.stringify(body.spec) === JSON.stringify(current.spec)) {
    return { body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: object() } };
  }
  const next = { version: current.version + 1, spec: clone(body.spec), updated_at: new Date().toISOString(), updated_by: 'ana@example.com' };
  const change = {
    id: 0, project: 'demo', kind: 'settings', name: 'project', version: next.version, before: current.spec, after: next.spec, reason,
    actor: 'ana@example.com', actor_kind: 'user', created_at: next.updated_at,
  };
  if (req.query.get('dry_run') === 'true') return { body: { object: { ...object(), ...clone(next), spec: next.spec }, change } };
  current = next;
  return { body: { object: object(), change: { ...change, id: nextChange++ } } };
}

const named = (field: 'exporters' | 'channels', name: string) => current.spec.observability?.[field]?.[name];

export const fixtures: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [object()] }) },
  { method: 'GET', path: '/admin/v1/objects/settings/project', reply: () => ({ body: object() }) },
  { method: 'PUT', path: '/admin/v1/objects/settings/project', reply: put },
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
            rejected_invalid: 3, rejected_limit: 0,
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
