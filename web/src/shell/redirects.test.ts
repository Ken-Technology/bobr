// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { redirectFor } from './redirects';
import { guardNavigation, parseHash, replaceHash, useRoute } from './route';

const to = (hash: string) => redirectFor(parseHash(hash));

describe('redirects', () => {
  it('send channels to Notifications, and leave the rest of Observability where it is', () => {
    expect(to('#/observability/channels')).toBe('#/channels');
    expect(to('#/observability')).toBeUndefined();
    expect(to('#/observability/ingest')).toBeUndefined();
    expect(to('#/observability/exporters')).toBeUndefined();
  });

  it('send Capacity to the model or vendor page that shows the load', () => {
    expect(to('#/capacity')).toBe('#/models');
    expect(to('#/capacity?model=large-1')).toBe('#/models/large-1');
    expect(to('#/capacity?vendor=fake-a')).toBe('#/vendors/fake-a');
    expect(to('#/capacity?model=large-1&vendor=fake-a')).toBe('#/models/large-1');
    expect(to('#/capacity?view=vendor')).toBe('#/vendors');
  });

  it('send Analytics to the dashboards, as the chart the address described', () => {
    expect(to('#/analytics')).toBe('#/dashboards');
    // The page opened on cost by operation over 24 hours; the dashboards open on 7 days.
    expect(to('#/analytics?measure=errors&by=vendor')).toBe('#/dashboards?measure=errors&by=vendor&range=24h');
    expect(to('#/analytics?by=model&range=7d')).toBe('#/dashboards?by=model&range=7d&measure=cost_usd');
    expect(to('#/analytics?where=vendor%3Afake-a')).toBe('#/dashboards?where=vendor%3Afake-a&measure=cost_usd&range=24h');
    // A view named alone opens as the view holds it, so no measure is written for it.
    expect(to('#/analytics?view=errors-by-vendor')).toBe('#/dashboards?view=errors-by-vendor&range=24h');
    expect(to('#/analytics?measure=calls&since=2026-11-01T00%3A00%3A00Z&until=2026-11-11T00%3A00%3A00Z'))
      .toBe('#/dashboards?measure=calls&since=2026-11-01T00%3A00%3A00Z&until=2026-11-11T00%3A00%3A00Z');
  });

  it('end an Analytics window that had no end with the hour', () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-11-24T10:20:00Z'));
    try {
      expect(to('#/analytics?since=2026-11-20T00%3A00%3A00Z')).toBe('#/dashboards?since=2026-11-20T00%3A00%3A00Z&measure=cost_usd&until=2026-11-24T11%3A00%3A00Z');
    } finally {
      vi.useRealTimers();
    }
  });

  it('leave every other address alone', () => {
    for (const h of ['#/spend', '#/keys', '#/alerts/spend-high', '#/catalog/acme/swift-3']) expect(to(h)).toBeUndefined();
  });

  it('send the old connect panel to the connect flow, keeping the query', () => {
    expect(to('#/keys/connect')).toBe('#/agents?connect=');
    expect(to('#/keys/connect?from=mail')).toBe('#/agents?from=mail&connect=');
    expect(to('#/keys')).toBeUndefined();
  });

  // An old address is the app's move, not the person's: it replaces the entry the tab is on, and asks no
  // guard (an editor with unsaved changes asks the person only about their own moves).
  it('replace the address in place, and ask no guard', () => {
    history.replaceState(null, '', '/#/agents?from=mail');
    const { result } = renderHook(() => useRoute());
    expect(result.current.path).toBe('agents');
    const asked: string[] = [];
    const lift = guardNavigation((u) => {
      asked.push(u);
      return true;
    });
    try {
      const entries = history.length;
      act(() => replaceHash('#/keys/connect?from=mail'));
      expect(location.hash).toBe('#/keys/connect?from=mail');
      expect(history.length).toBe(entries);
      expect([result.current.path, result.current.rest, result.current.query.get('from')]).toEqual(['keys', ['connect'], 'mail']);
      expect(asked).toEqual([]);
    } finally {
      lift();
    }
  });
});
