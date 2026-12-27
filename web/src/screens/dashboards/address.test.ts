// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { parseHash } from '../../shell/route';
import { addressOf, dashHref } from './address';

const read = (hash: string) => {
  const r = parseHash(hash);
  return addressOf(r.rest, r.query);
};

describe('the address of a dashboard', () => {
  it('opens Overview over the last 7 days, grouped as the dashboard is', () => {
    expect(read('#/dashboards')).toEqual({ name: 'overview', range: '7d', where: '' });
    expect(read('#/dashboards/latency')).toEqual({ name: 'latency', range: '7d', where: '' });
  });

  it('reads the range, the grouping, the filter and the open chart', () => {
    expect(read('#/dashboards/errors?range=24h&group=vendor&where=operation%3Asupport.*%20-status%3Aok&chart=error_rate'))
      .toEqual({ name: 'errors', range: '24h', group: 'vendor', where: 'operation:support.* -status:ok', chart: 'error_rate' });
    expect(read('#/dashboards?group=none').group).toBeNull();
    expect(read('#/dashboards?since=2026-11-01T00:00:00Z&until=2026-11-08T00:00:00Z'))
      .toEqual({ name: 'overview', range: '7d', since: '2026-11-01T00:00:00Z', until: '2026-11-08T00:00:00Z', where: '' });
  });

  it('drops what it cannot use', () => {
    expect(read('#/dashboards?range=1y&group=nope')).toEqual({ name: 'overview', range: '7d', where: '' });
    // A window the bar has no row for still opens: a saved view may keep one.
    expect(read('#/dashboards?range=14d').range).toBe('14d');
    expect(read('#/dashboards?since=2026-11-08T00:00:00Z&until=2026-11-01T00:00:00Z').since).toBeUndefined();
    expect(read('#/dashboards?since=soon&until=later').since).toBeUndefined();
    expect(read('#/dashboards?since=2026-11-01T00:00:00Z').since).toBeUndefined();
  });

  it('writes the shortest address, and reads it back', () => {
    expect(dashHref({ name: 'overview', range: '7d', where: '' })).toBe('#/dashboards');
    expect(dashHref({ name: 'cost-and-tokens', range: '7d', where: ' ' })).toBe('#/dashboards/cost-and-tokens');
    const all = { name: 'errors', range: '30d', group: 'vendor', where: 'operation:support.* -status:ok', chart: 'error_rate' };
    expect(dashHref(all)).toBe('#/dashboards/errors?range=30d&group=vendor&where=operation%3Asupport.*%20-status%3Aok&chart=error_rate');
    expect(read(dashHref(all))).toEqual(all);
    const fixed = { name: 'overview', range: '7d', since: '2026-11-01T00:00:00Z', until: '2026-11-08T00:00:00Z', group: null, where: '' };
    expect(dashHref(fixed)).toBe('#/dashboards?since=2026-11-01T00%3A00%3A00Z&until=2026-11-08T00%3A00%3A00Z&group=none');
    expect(read(dashHref(fixed))).toEqual(fixed);
  });

  it('keeps how the open chart compares and ranks only while a chart is open', () => {
    const open = { name: 'errors', range: '7d', where: '', chart: 'errors', compare: 'week' as const, order: 'change' as const };
    expect(dashHref(open)).toBe('#/dashboards/errors?chart=errors&compare=week&order=change');
    expect(read(dashHref(open))).toEqual(open);
    expect(dashHref({ ...open, chart: undefined })).toBe('#/dashboards/errors');
    expect(read('#/dashboards/errors?chart=errors&compare=previous&order=value')).toEqual({ name: 'errors', range: '7d', where: '', chart: 'errors' });
  });
});
