// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures, listingsAt } from './fixtures';
import type { ListingList } from './types';

describe('listings fixture', () => {
  it('has a new, a gone and an unmatched listing on fake-a', () => {
    const now = Date.parse('2026-12-15T12:00:00Z');
    const a = listingsAt(now).filter((l) => l.vendor === 'fake-a');
    expect(a.some((l) => l.vendor_model === 'fake-a/swift-4' && now - Date.parse(l.first_seen) < 7 * 86_400_000)).toBe(true);
    expect(a.some((l) => l.gone_since)).toBe(true);
    expect(a.some((l) => l.model_id === '')).toBe(true);
  });

  it('answers by vendor and by matched', async () => {
    setTransport(fixtureTransport(fixtures));
    const ids = async (query: Record<string, string>) =>
      (await api.get<ListingList>('/admin/v1/catalog/listings', query)).listings.map((l) => l.vendor_model);
    expect(await ids({ vendor: 'fake-c' })).toEqual(['c-large-1', 'c-cirrus-1']);
    expect(await ids({ vendor: 'fake-a', matched: 'false' })).toEqual(['fake-a/small-1', 'fake-a/small-2']);
    expect(await ids({ matched: 'true' })).not.toContain('fake-a/small-1');
    expect(await ids({})).toHaveLength(8);
    expect(await ids({ matched: '' })).toHaveLength(8);
  });
});
