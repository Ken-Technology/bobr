// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The observability screen's data and rules: the settings object's observability field and how a
// form writes it back, exporter health merged across processes, the ingest funnel and the
// operations ingest saw that the registry does not know.
import { useCallback, useRef } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, CallRow, SettingsSpec } from '../../api/types';
import { utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';

type S = components['schemas'];
export type ObservabilitySettings = S['ObservabilitySettings'];
export type ExporterSpec = S['ExporterSpec'];
export type ChannelSpec = S['ChannelSpec'];
export type ExportHealth = S['ExportHealth'];
export type ExportTest = S['ExportTest'];
export type ChannelTest = S['ChannelTest'];
export type OtelStatus = S['OtelStatus'];

export const SETTINGS_PATH = '/admin/v1/objects/settings/project';
export const STATUS_PATH = '/admin/v1/otel/status';
export const CONFLICT = 'The settings changed meanwhile. They have been reloaded; try again.';

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const time = (iso?: string) => (iso ? Date.parse(iso) : NaN);
const newer = (a?: string, b?: string) => (a && (!b || time(a) > time(b)) ? a : b);
// latest is the higher version of two reads of one object.
const latest = (a?: ApiObject, b?: ApiObject) => (a && (!b || a.version > b.version) ? a : b);

// withObservability is spec with its observability field replaced by change applied to a copy of
// it. Every other field stays as read; an empty exporters or channels map, an empty trace link and
// an empty observability field are left out.
export function withObservability(spec: SettingsSpec, change: (o: ObservabilitySettings) => ObservabilitySettings): SettingsSpec {
  const out = clone(spec);
  const o = change(clone(spec.observability ?? {}));
  if (o.exporters && !Object.keys(o.exporters).length) delete o.exporters;
  if (o.channels && !Object.keys(o.channels).length) delete o.channels;
  if (!o.trace_url) delete o.trace_url;
  if (Object.keys(o).length) out.observability = o;
  else delete out.observability;
  return out;
}

// Obs is what every tab reads: the settings object, its observability field, the status, and the
// one way to write.
export interface Obs {
  object?: ApiObject;
  spec: SettingsSpec;
  obs: ObservabilitySettings;
  status?: OtelStatus;
  statusError?: unknown;
  loading: boolean;
  error?: unknown;
  reload(): void;
  writeObservability(change: (o: ObservabilitySettings) => ObservabilitySettings, reason: string): Promise<void>;
}

// useObservability reads the settings object and the status. writeObservability puts the whole
// spec back with the version read: the web client has no PATCH. It starts from the newer of the
// object read and the one the last write answered, so a second save made before the reload is
// back builds on the first. A 409 reloads and throws CONFLICT; any other refusal is thrown as the
// server said it.
export function useObservability(): Obs {
  const settings = useApi<ApiObject>(SETTINGS_PATH);
  const status = useApi<OtelStatus>(STATUS_PATH);
  // Before the first write the server reads it as version 0; a 404 means the same.
  const missing = settings.error instanceof ApiError && settings.error.status === 404;
  const object = settings.data;
  const spec = (object?.spec ?? {}) as unknown as SettingsSpec;
  const { reload: reloadSettings } = settings;
  const { reload: reloadStatus } = status;
  const written = useRef<ApiObject>(undefined);
  const reload = useCallback(() => {
    reloadSettings();
    reloadStatus();
  }, [reloadSettings, reloadStatus]);

  const writeObservability = useCallback(async (change: (o: ObservabilitySettings) => ObservabilitySettings, reason: string) => {
    const base = latest(object, written.current);
    const body = { spec: withObservability((base?.spec ?? {}) as unknown as SettingsSpec, change), expected_version: base?.version ?? 0 };
    try {
      const res = await api.send<{ object?: ApiObject }>('PUT', SETTINGS_PATH, body, { reason: reason.trim() || undefined });
      written.current = latest(res?.object, written.current);
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        reload();
        throw new ApiError(409, e.code, CONFLICT);
      }
      throw e;
    }
    reload();
  }, [object, reload]);

  return {
    object,
    spec,
    obs: spec.observability ?? {},
    status: status.data,
    statusError: status.error,
    // Only the first read: a reload keeps the page and any open form.
    loading: object === undefined && settings.error === undefined,
    error: missing ? undefined : settings.error,
    reload,
    writeObservability,
  };
}

// utcDay is a UTC day the server names ("2026-11-25") as the app writes a date, "Nov 25": the date of the
// app's UTC stamp of that day's first minute, so the month's word is lib/format.ts's own.
export function utcDay(day: string): string {
  return utcStamp(`${day}T00:00:00Z`).split(',')[0];
}

// messageOf is what a form says about a refused write or test.
export function messageOf(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

// MergedHealth is one exporter's health over every process that reported it.
export interface MergedHealth {
  sent: number;
  dropped: number;
  failed: number;
  last_success_at?: string;
  last_error_at?: string;
  last_error?: string;
}

// mergeHealth is each exporter's rows merged: the counts summed, the newest success, and the
// newest error with its text. The map has no prototype, so a name like constructor is only a name.
export function mergeHealth(rows: ExportHealth[]): Record<string, MergedHealth> {
  const out = Object.create(null) as Record<string, MergedHealth>;
  for (const r of rows) {
    const m = (out[r.exporter] ??= { sent: 0, dropped: 0, failed: 0 });
    m.sent += r.sent ?? 0;
    m.dropped += r.dropped ?? 0;
    m.failed += r.failed ?? 0;
    m.last_success_at = newer(r.last_success_at, m.last_success_at);
    if (r.last_error_at && newer(r.last_error_at, m.last_error_at) === r.last_error_at) {
      m.last_error_at = r.last_error_at;
      m.last_error = r.last_error;
    }
  }
  for (const m of Object.values(out)) {
    for (const k of ['last_success_at', 'last_error_at', 'last_error'] as const) if (m[k] === undefined) delete m[k];
  }
  return out;
}

export type Tone = 'ok' | 'fail' | 'warn' | 'none';
const FRESH_MS = 10 * 60e3;

// healthTone: ok when the newest success is within 10 minutes and newer than the newest error;
// fail when the newest error is newer than the newest success, or there is no success; none when
// nothing reported; warn when the last success is older than 10 minutes.
export function healthTone(h: MergedHealth | undefined, now: Date = new Date()): Tone {
  if (!h || (!h.last_success_at && !h.last_error_at)) return 'none';
  if (h.last_error_at && (!h.last_success_at || time(h.last_error_at) > time(h.last_success_at))) return 'fail';
  return now.getTime() - time(h.last_success_at) <= FRESH_MS ? 'ok' : 'warn';
}

export const TONE_LABEL: Record<Tone, string> = { ok: 'Healthy', fail: 'Failing', warn: 'Nothing sent in 10 min', none: 'No data yet' };

// testAnswer is the line a Send test leaves in its row.
export function testAnswer(t: { ok: boolean; status: number; message?: string }): { ok: boolean; text: string } {
  if (t.ok) return { ok: true, text: `Sent: HTTP ${t.status}` };
  return { ok: false, text: `Failed: ${t.message || (t.status ? `HTTP ${t.status}` : 'no answer')}` };
}

// The registry's rules for a name and a reason, copied so the forms check what the server checks.
export const NAME = /^[a-z0-9][a-z0-9._-]{0,127}$/;
export const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

// reasonProblem says why a note cannot be sent. An empty note is fine: it is sent as no header. A note
// travels in a header as its UTF-8 bytes, so any language fits but a control character does not.
export function reasonProblem(reason: string): string | undefined {
  if (!reason.trim()) return undefined;
  const bad = [...reason].find((c) => {
    const n = c.codePointAt(0)!;
    return n === 0x7f || n < 0x20; // a tab too: the server refuses every control character
  });
  return bad === undefined ? undefined : `A request header cannot carry "${bad}". Use plain letters, digits and punctuation.`;
}

export function traceUrlProblem(url: string): string | undefined {
  return url.trim() && !url.includes('{trace_id}') ? 'The link must hold {trace_id}' : undefined;
}

const list = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean);

// set writes value to spec[key], or removes the key when value is empty, false or a default.
function set<T extends object>(spec: T, key: string, value: unknown, empty: unknown[] = []) {
  const r = spec as Record<string, unknown>;
  if (value === '' || value === false || value === undefined || (Array.isArray(value) && !value.length) || empty.includes(value)) delete r[key];
  else r[key] = value;
}

export interface ExporterForm {
  endpoint: string;
  protocol: string;
  content: string;
  sample: string;
  groups: string;
  operations: string;
  headers_ref: string;
  service_name: string;
  legacy: boolean;
  disabled: boolean;
}

export function exporterForm(s?: ExporterSpec): ExporterForm {
  return {
    endpoint: s?.endpoint ?? '',
    protocol: s?.protocol ?? 'http/protobuf',
    content: s?.content ?? 'ref',
    sample: s?.sample ? String(s.sample) : '',
    groups: (s?.groups ?? []).join(', '),
    operations: (s?.operations ?? []).join(', '),
    headers_ref: s?.headers_ref ?? '',
    service_name: s?.service_name ?? '',
    legacy: s?.legacy ?? false,
    disabled: s?.disabled ?? false,
  };
}

// exporterSpec is the form as a spec, starting from the exporter as read so fields the form does
// not show stay; empty fields and the defaults (http/protobuf, ref) are left out.
export function exporterSpec(f: ExporterForm, old?: ExporterSpec): { spec?: ExporterSpec; errors?: Partial<Record<keyof ExporterForm, string>> } {
  const errors: Partial<Record<keyof ExporterForm, string>> = {};
  if (!f.endpoint.trim()) errors.endpoint = 'Give the traces URL.';
  const sample = f.sample.trim() ? Number(f.sample) : undefined;
  if (sample !== undefined && !(sample > 0 && sample <= 1)) errors.sample = 'The sample is a number more than 0 and at most 1.';
  if (Object.keys(errors).length) return { errors };
  const spec = { ...(old ? clone(old) : {}), endpoint: f.endpoint.trim() } as ExporterSpec;
  set(spec, 'protocol', f.protocol, ['http/protobuf']);
  set(spec, 'content', f.content, ['ref']);
  set(spec, 'sample', sample);
  set(spec, 'groups', list(f.groups));
  set(spec, 'operations', list(f.operations));
  set(spec, 'headers_ref', f.headers_ref.trim());
  set(spec, 'service_name', f.service_name.trim());
  set(spec, 'legacy', f.legacy);
  set(spec, 'disabled', f.disabled);
  return { spec };
}

export interface ChannelForm { type: string; url: string; url_ref: string; secret_ref: string; disabled: boolean }

export function channelForm(s?: ChannelSpec): ChannelForm {
  return { type: s?.type ?? 'webhook', url: s?.url ?? '', url_ref: s?.url_ref ?? '', secret_ref: s?.secret_ref ?? '', disabled: s?.disabled ?? false };
}

// channelSpec is the form as a spec. A webhook needs one of a URL and a URL secret; Slack needs a
// URL secret and has no URL or signing secret.
export function channelSpec(f: ChannelForm, old?: ChannelSpec): { spec?: ChannelSpec; errors?: Partial<Record<keyof ChannelForm, string>> } {
  const slack = f.type === 'slack';
  const url = slack ? '' : f.url.trim();
  const urlRef = f.url_ref.trim();
  const errors: Partial<Record<keyof ChannelForm, string>> = {};
  if (slack && !urlRef) errors.url_ref = 'A Slack channel needs a URL secret.';
  if (!slack && !url && !urlRef) errors.url = 'A webhook needs a URL or a URL secret.';
  if (!slack && url && urlRef) errors.url = 'Set a URL or a URL secret, not both.';
  if (Object.keys(errors).length) return { errors };
  const spec = { ...(old ? clone(old) : {}), type: f.type } as ChannelSpec;
  set(spec, 'url', url);
  set(spec, 'url_ref', urlRef);
  set(spec, 'secret_ref', slack ? '' : f.secret_ref.trim());
  set(spec, 'disabled', f.disabled);
  return { spec };
}

// OUTCOMES are the ingest funnel's outcomes in order, with their words: the ledger rows'
// (core.IngestOutcomes), then the trace store's (core.SpanOutcomes, docs/traces.md).
export const OUTCOMES: [string, string][] = [
  ['accepted', 'Stored'],
  ['duplicate', 'Already stored'],
  ['skipped_gateway', 'Skipped: already recorded by the gateway'],
  ['skipped_not_model', 'Skipped: not a model call'],
  ['skipped_outer_span', 'Skipped: outer AI SDK span'],
  ['text_dropped_sensitive', 'Text dropped: sensitive operation'],
  ['rejected_invalid', 'Rejected: invalid'],
  ['rejected_limit', 'Rejected: over a limit'],
  ['span_stored', 'Spans stored'],
  ['span_duplicate', 'Spans already stored'],
  ['span_dropped_sampled', 'Spans dropped: sampled out'],
  ['span_dropped_limit', "Spans dropped: over the trace's span limit"],
  ['span_dropped_time', 'Spans dropped: outside the time window'],
  ['span_text_dropped_sensitive', 'Span text dropped: sensitive operation'],
  ['score_imported', 'Scores imported'],
];

// funnel is every known outcome in order (0 when absent), then any other outcome by name; nothing
// when there are no counts.
export function funnel(counts?: Record<string, number>): { key: string; label: string; count: number }[] {
  if (!counts || !Object.keys(counts).length) return [];
  const known = new Set(OUTCOMES.map(([k]) => k));
  return [
    ...OUTCOMES.map(([key, label]) => ({ key, label, count: counts[key] ?? 0 })),
    ...Object.keys(counts).filter((k) => !known.has(k)).sort().map((key) => ({ key, label: key, count: counts[key] })),
  ];
}

// unknownOperations is each operation of rows once, newest first, with when it was last seen.
export function unknownOperations(rows: CallRow[], max = 20): { name: string; last: string }[] {
  const last = new Map<string, string>();
  for (const r of rows) {
    if (!r.operation || !r.started_at) continue;
    const seen = last.get(r.operation);
    last.set(r.operation, newer(r.started_at, seen)!);
  }
  return [...last].map(([name, at]) => ({ name, last: at })).sort((a, b) => time(b.last) - time(a.last)).slice(0, max);
}
