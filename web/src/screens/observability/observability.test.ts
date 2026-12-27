// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { CallRow, SettingsSpec } from '../../api/types';
import {
  channelSpec, type ExportHealth, exporterSpec, funnel, healthTone, mergeHealth, reasonProblem, traceUrlProblem, unknownOperations,
  utcDay, withObservability,
} from './observability';

const row = (instance: string, h: Partial<ExportHealth>): ExportHealth => ({
  project: 'demo', exporter: 'local', instance, sent: 0, dropped: 0, failed: 0, updated_at: '2026-11-25T12:00:00Z', ...h,
});

describe('mergeHealth', () => {
  it('sums the counts of every instance and keeps the newest success and error', () => {
    const merged = mergeHealth([
      row('a', { sent: 1204, dropped: 2, failed: 1, last_success_at: '2026-11-25T11:58:00Z', last_error_at: '2026-11-25T09:00:00Z', last_error: 'old' }),
      row('b', { sent: 980, dropped: 1, last_success_at: '2026-11-25T11:59:30Z', last_error_at: '2026-11-25T10:00:00Z', last_error: 'newer' }),
      row('c', { exporter: 'tempo', sent: 5 }),
    ]);
    expect(merged.local).toEqual({
      sent: 2184, dropped: 3, failed: 1,
      last_success_at: '2026-11-25T11:59:30Z', last_error_at: '2026-11-25T10:00:00Z', last_error: 'newer',
    });
    expect(merged.tempo.sent).toBe(5);
    expect(merged.tempo.last_success_at).toBeUndefined();
  });

  it('takes a name that is also a built-in object key as a name', () => {
    expect(mergeHealth([])['constructor']).toBeUndefined();
    const merged = mergeHealth([row('a', { exporter: 'constructor', sent: 3 }), row('b', { exporter: 'constructor', sent: 4 })]);
    expect(Object.hasOwn(merged, 'constructor')).toBe(true);
    expect(merged['constructor']).toEqual({ sent: 7, dropped: 0, failed: 0 });
    expect('sent' in Object).toBe(false); // nothing was written onto the global Object
  });
});

describe('healthTone', () => {
  const now = new Date('2026-11-25T12:00:00Z');
  it('is ok when the newest success is within 10 minutes and newer than the newest error', () => {
    expect(healthTone({ sent: 1, dropped: 0, failed: 0, last_success_at: '2026-11-25T11:51:00Z' }, now)).toBe('ok');
    expect(healthTone({
      sent: 1, dropped: 0, failed: 0, last_success_at: '2026-11-25T11:55:00Z', last_error_at: '2026-11-25T11:50:00Z',
    }, now)).toBe('ok');
  });
  it('is fail when the newest error is newer than the newest success, or there is no success', () => {
    expect(healthTone({
      sent: 1, dropped: 0, failed: 1, last_success_at: '2026-11-25T11:55:00Z', last_error_at: '2026-11-25T11:56:00Z',
    }, now)).toBe('fail');
    expect(healthTone({ sent: 0, dropped: 0, failed: 1, last_error_at: '2026-11-25T08:00:00Z' }, now)).toBe('fail');
  });
  it('is none when no instance reported, and warn when the last success is older than 10 minutes', () => {
    expect(healthTone(undefined, now)).toBe('none');
    expect(healthTone({ sent: 0, dropped: 0, failed: 0 }, now)).toBe('none');
    expect(healthTone({ sent: 1, dropped: 0, failed: 0, last_success_at: '2026-11-25T11:49:00Z' }, now)).toBe('warn');
  });
});

describe('withObservability', () => {
  const spec = {
    defaults: { thinking: 'low' }, capture_days: 14, members: { 'ana@example.com': 'admin' },
    observability: { exporters: { local: { endpoint: 'http://collector:4318/v1/traces' } }, trace_url: 'http://x/{trace_id}' },
  } as SettingsSpec;

  it('changes only observability and keeps every other field as read', () => {
    const out = withObservability(spec, (o) => ({ ...o, exporters: { ...o.exporters, jaeger: { endpoint: 'http://jaeger:4318/v1/traces' } } }));
    expect(out).toEqual({
      ...spec,
      observability: {
        ...spec.observability,
        exporters: { local: { endpoint: 'http://collector:4318/v1/traces' }, jaeger: { endpoint: 'http://jaeger:4318/v1/traces' } },
      },
    });
    expect(spec.observability!.exporters!.jaeger).toBeUndefined();
  });

  it('leaves out exporters when the last one is removed, and observability when nothing is left', () => {
    const out = withObservability(spec, (o) => {
      delete o.exporters!.local;
      return o;
    });
    expect(out.observability).toEqual({ trace_url: 'http://x/{trace_id}' });
    const none = withObservability(out, (o) => ({ ...o, trace_url: '' }));
    expect('observability' in none).toBe(false);
    expect(none.capture_days).toBe(14);
  });

  it('starts from {} when the spec has no observability', () => {
    expect(withObservability({}, (o) => ({ ...o, trace_url: 'http://x/{trace_id}' }))).toEqual({ observability: { trace_url: 'http://x/{trace_id}' } });
  });
});

describe('the forms', () => {
  it('takes an empty note, and needs a note that is given to fit a header', () => {
    expect(reasonProblem('')).toBeUndefined();
    expect(reasonProblem('  ')).toBeUndefined();
    expect(reasonProblem('ok\nnot')).toMatch(/A request header cannot carry/);
    expect(reasonProblem('ok\tnot')).toMatch(/A request header cannot carry/);
    expect(reasonProblem('new exporter')).toBeUndefined();
  });

  it('builds an exporter spec without empty fields or defaults, and keeps fields it does not show', () => {
    const base = { endpoint: '', protocol: 'http/protobuf', content: 'ref', sample: '', groups: '', operations: '', headers_ref: '', service_name: '', legacy: false, disabled: false };
    expect(exporterSpec({ ...base, endpoint: ' http://jaeger:4318/v1/traces ' })).toEqual({ spec: { endpoint: 'http://jaeger:4318/v1/traces' } });
    expect(exporterSpec({
      ...base, endpoint: 'https://t.example.com/v1/traces', protocol: 'http/json', content: 'none', sample: '0.25', groups: 'support, search,',
      headers_ref: 'tempo-headers', disabled: true,
    }, { endpoint: 'old', future: 1 } as never)).toEqual({
      spec: {
        endpoint: 'https://t.example.com/v1/traces', protocol: 'http/json', content: 'none', sample: 0.25, groups: ['support', 'search'],
        headers_ref: 'tempo-headers', disabled: true, future: 1,
      },
    });
    expect(exporterSpec(base).errors).toEqual({ endpoint: 'Give the traces URL.' });
    for (const sample of ['0', '1.5', 'half']) expect(exporterSpec({ ...base, endpoint: 'http://x', sample }).errors?.sample).toBeTruthy();
  });

  it('builds a channel spec: a webhook needs a URL or a URL secret, Slack a URL secret', () => {
    expect(channelSpec({ type: 'webhook', url: 'https://hooks.example.com/x', url_ref: '', secret_ref: 'hook-secret', disabled: false }))
      .toEqual({ spec: { type: 'webhook', url: 'https://hooks.example.com/x', secret_ref: 'hook-secret' } });
    expect(channelSpec({ type: 'webhook', url: '', url_ref: '', secret_ref: '', disabled: false }).errors?.url).toBe('A webhook needs a URL or a URL secret.');
    expect(channelSpec({ type: 'slack', url: 'https://x', url_ref: '', secret_ref: 's', disabled: false }).errors?.url_ref).toBe('A Slack channel needs a URL secret.');
    expect(channelSpec({ type: 'slack', url: 'https://x', url_ref: 'slack-url', secret_ref: 's', disabled: true }))
      .toEqual({ spec: { type: 'slack', url_ref: 'slack-url', disabled: true } });
  });

  it('refuses a trace link without {trace_id}', () => {
    expect(traceUrlProblem('http://localhost:16686/trace/')).toBe('The link must hold {trace_id}');
    expect(traceUrlProblem('http://localhost:16686/trace/{trace_id}')).toBeUndefined();
    expect(traceUrlProblem('  ')).toBeUndefined();
  });
});

describe('ingest', () => {
  it('lists the funnel in order, then any other outcome under its own name', () => {
    expect(funnel({ rejected_limit: 2, accepted: 10, span_stored: 40, score_imported: 5, zebra: 1, alpha: 3 }).map((f) => [f.label, f.count])).toEqual([
      ['Stored', 10], ['Already stored', 0], ['Skipped: already recorded by the gateway', 0], ['Skipped: not a model call', 0],
      ['Skipped: outer AI SDK span', 0], ['Text dropped: sensitive operation', 0], ['Rejected: invalid', 0], ['Rejected: over a limit', 2],
      // The trace store's counts (core.SpanOutcomes), each in words rather than under its raw name.
      ['Spans stored', 40], ['Spans already stored', 0], ['Spans dropped: sampled out', 0], ["Spans dropped: over the trace's span limit", 0],
      ['Spans dropped: outside the time window', 0], ['Span text dropped: sensitive operation', 0], ['Scores imported', 5],
      ['alpha', 3], ['zebra', 1],
    ]);
    expect(funnel({})).toEqual([]);
    expect(funnel(undefined)).toEqual([]);
  });

  it('keeps each unknown operation once, newest first, at most 20', () => {
    const rows: CallRow[] = [
      { operation: 'b', started_at: '2026-11-25T11:00:00Z' },
      { operation: 'a', started_at: '2026-11-25T11:30:00Z' },
      { operation: 'b', started_at: '2026-11-25T11:45:00Z' },
      { started_at: '2026-11-25T11:50:00Z' },
      ...Array.from({ length: 30 }, (_, i) => ({ operation: `op${i}`, started_at: '2026-11-25T10:00:00Z' })),
    ];
    const ops = unknownOperations(rows);
    expect(ops.slice(0, 2)).toEqual([{ name: 'b', last: '2026-11-25T11:45:00Z' }, { name: 'a', last: '2026-11-25T11:30:00Z' }]);
    expect(ops).toHaveLength(20);
  });
});

describe('utcDay', () => {
  it('writes a UTC day as the app writes a date, in any time zone', () => {
    expect(utcDay('2026-11-25')).toBe('Nov 25');
    expect(utcDay('2026-01-01')).toBe('Jan 1');
    expect(utcDay('2026-12-31')).toBe('Dec 31');
  });
});
