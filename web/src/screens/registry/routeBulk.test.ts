// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ModelSpec } from '../../api/types';
import {
  limitsLine, limitsProblem, liveVendors, routeVendors, withLimitsAt, withVendorAdded, withVendorMoved, withVendorRemoved,
} from './routeBulk';

const A = { vendor: 'fake-a', vendor_model: 'a', weight: 3 };
const B = { vendor: 'fake-b', vendor_model: 'b', limits: { concurrency: 10, rpm: 600 } };
const B_BATCH = { vendor: 'fake-b', vendor_model: 'b-batch', lane: 'batch' as const };
const C = { vendor: 'fake-c', vendor_model: 'c' };
const C_BATCH = { vendor: 'fake-c', vendor_model: 'c-batch', lane: 'batch' as const };
// Tier 0 is a pool of fake-a and fake-b, with fake-b's batch entry; tier 1 is fake-c alone.
const SPEC: ModelSpec = { types: ['chat'], route: [{ vendors: [A, B, B_BATCH], pool: { initial: 8 } }, { vendors: [C] }] };
// fake-c serves only batch rows here: no live call goes to it.
const BATCHY: ModelSpec = { types: ['chat'], route: [{ vendors: [A, C_BATCH] }] };

describe('route edits for many models', () => {
  it('lists the vendors of a route, and the ones live calls go to', () => {
    expect(routeVendors(SPEC)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(routeVendors(BATCHY)).toEqual(['fake-a', 'fake-c']);
    expect(liveVendors(BATCHY)).toEqual(['fake-a']);
  });

  it('adds a vendor at the end of the first tier, unless live calls go there already', () => {
    expect(withVendorAdded(BATCHY, 'fake-c', 'c-live')).toEqual({
      types: ['chat'], route: [{ vendors: [A, C_BATCH, { vendor: 'fake-c', vendor_model: 'c-live' }] }],
    });
    expect(withVendorAdded(SPEC, 'fake-b', 'other')).toBe(SPEC);
    expect(withVendorAdded(SPEC, 'fake-c', 'c2')).toBe(SPEC);
  });

  it('removes every entry of a vendor, in every lane, and drops a tier left empty', () => {
    expect(withVendorRemoved(SPEC, 'fake-b')).toEqual({ types: ['chat'], route: [{ vendors: [A], pool: { initial: 8 } }, { vendors: [C] }] });
    expect(withVendorRemoved(SPEC, 'fake-c')).toEqual({ types: ['chat'], route: [{ vendors: [A, B, B_BATCH], pool: { initial: 8 } }] });
    expect(withVendorRemoved(BATCHY, 'fake-b')).toBe(BATCHY);
  });

  it('moves a vendor into a tier of its own, first or last; a tier with nothing else moves whole', () => {
    expect(withVendorMoved(SPEC, 'fake-c', 'first')).toEqual({ types: ['chat'], route: [{ vendors: [C] }, { vendors: [A, B, B_BATCH], pool: { initial: 8 } }] });
    expect(withVendorMoved(SPEC, 'fake-b', 'last')).toEqual({
      types: ['chat'], route: [{ vendors: [A, B_BATCH], pool: { initial: 8 } }, { vendors: [C] }, { vendors: [B] }],
    });
    expect(withVendorMoved(SPEC, 'fake-a', 'first')).toEqual({
      types: ['chat'], route: [{ vendors: [A] }, { vendors: [B, B_BATCH], pool: { initial: 8 } }, { vendors: [C] }],
    });
    expect(withVendorMoved(SPEC, 'fake-c', 'last')).toBe(SPEC);
    expect(withVendorMoved(BATCHY, 'fake-c', 'first')).toBe(BATCHY);
  });

  it('moves a tier that holds nothing but the entry whole, its pool with it', () => {
    const pooled: ModelSpec = { types: ['chat'], route: [{ vendors: [A, B] }, { vendors: [C], pool: { initial: 4 } }] };
    expect(withVendorMoved(pooled, 'fake-c', 'first')).toEqual({ types: ['chat'], route: [{ vendors: [C], pool: { initial: 4 } }, { vendors: [A, B] }] });
  });

  it('leaves a vendor that live calls already try alone at that end, whatever batch entries share its tier', () => {
    const solo: ModelSpec = { types: ['chat'], route: [{ vendors: [A] }, { vendors: [B, C_BATCH] }] };
    expect(withVendorMoved(solo, 'fake-b', 'last')).toBe(solo);
    expect(withVendorMoved(solo, 'fake-a', 'first')).toBe(solo);
    expect(withVendorMoved(solo, 'fake-a', 'last')).toEqual({ types: ['chat'], route: [{ vendors: [B, C_BATCH] }, { vendors: [A] }] });
  });

  it('edits the limits of every entry at a vendor: undefined leaves one, null clears it, a number sets it', () => {
    expect(withLimitsAt(SPEC, 'fake-b', { concurrency: 20, rpm: null })).toEqual({
      types: ['chat'],
      route: [{ vendors: [A, { ...B, limits: { concurrency: 20 } }, { ...B_BATCH, limits: { concurrency: 20 } }], pool: { initial: 8 } }, { vendors: [C] }],
    });
    const cleared = withLimitsAt(SPEC, 'fake-b', { concurrency: null, rpm: null });
    expect(cleared.route[0].vendors[1]).toEqual({ vendor: 'fake-b', vendor_model: 'b' });
    expect('limits' in cleared.route[0].vendors[1]).toBe(false);
    expect(withLimitsAt(SPEC, 'fake-c', { tpm: 90000 }).route[1].vendors[0]).toEqual({ ...C, limits: { tpm: 90000 } });
  });

  it('returns the spec itself when the limits are already as asked', () => {
    expect(withLimitsAt(SPEC, 'fake-c', { tpm: null })).toBe(SPEC);
    expect(withLimitsAt(SPEC, 'fake-a', {})).toBe(SPEC);
    const same: ModelSpec = { types: ['chat'], route: [{ vendors: [B] }] };
    expect(withLimitsAt(same, 'fake-b', { concurrency: 10, tpm: null })).toBe(same);
  });

  it('says what keeps a limits edit from being sent', () => {
    expect(limitsProblem({})).toBe('Change at least one limit.');
    expect(limitsProblem({ tpm: undefined })).toBe('Change at least one limit.');
    for (const bad of [NaN, 0, -5, 1.5]) expect(limitsProblem({ rpm: bad })).toBe('Enter each limit you set as a whole number above 0.');
    expect(limitsProblem({ rpm: null })).toBeUndefined();
    expect(limitsProblem({ concurrency: 20, tpm: null })).toBeUndefined();
  });

  it('says limits in words', () => {
    expect(limitsLine({ concurrency: 10, rpm: 600, tpm: 90000 })).toBe('10 at once, 600 a minute, 90,000 tokens a minute');
    expect(limitsLine({ concurrency: 0 })).toBe('No limits');
    expect(limitsLine(undefined)).toBe('No limits');
  });
});
