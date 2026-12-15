// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { redirectFor } from './redirects';
import { parseHash, replaceHash } from './route';

const to = (hash: string) => redirectFor(parseHash(hash));

describe('redirects', () => {
  afterEach(() => vi.restoreAllMocks());

  it('send Agents to Keys and agents, keeping the query', () => {
    expect(to('#/agents')).toBe('#/keys/connect');
    expect(to('#/agents?from=mail')).toBe('#/keys/connect?from=mail');
  });

  it('send channels to Notifications, and leave the rest of Observability where it is', () => {
    expect(to('#/observability/channels')).toBe('#/channels');
    expect(to('#/observability')).toBeUndefined();
    expect(to('#/observability/ingest')).toBeUndefined();
    expect(to('#/observability/exporters')).toBeUndefined();
  });

  it('leave every other address alone', () => {
    for (const h of ['#/spend', '#/keys', '#/keys/connect', '#/alerts/spend-high', '#/catalog/acme/swift-3', '#/capacity']) expect(to(h)).toBeUndefined();
  });

  it('replace the history entry, so Back skips the old address', () => {
    const spy = vi.spyOn(history, 'replaceState');
    const heard = vi.fn();
    window.addEventListener('hashchange', heard);
    replaceHash('#/keys/connect');
    window.removeEventListener('hashchange', heard);
    expect(spy).toHaveBeenCalledWith(history.state, '', '#/keys/connect');
    expect(location.hash).toBe('#/keys/connect');
    expect(heard).toHaveBeenCalledTimes(1);
  });
});
