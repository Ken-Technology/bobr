// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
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
