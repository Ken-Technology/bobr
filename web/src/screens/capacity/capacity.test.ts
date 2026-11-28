// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import {
  barScale, byModel, byVendor, type CapacityMember, holdLeft, holdOf, isNotBuilt, keyText, limitText, newestSave, rateText, ratesLine,
  sourceLabel, type VendorHold,
} from './capacity';

function member(model: string, vendor: string, extra: Partial<CapacityMember> = {}): CapacityMember {
  return {
    model, vendor, vendor_model: model, concurrency: 4, ceiling: 256, in_flight: 1, rpm: 0, tpm: 0,
    limits_source: 'learned', share_last_hour: 0.5, rate_limits_last_hour: 0, ...extra,
  };
}

function hold(vendor: string, key_id: string, held_until: string): VendorHold {
  return { project: 'demo', vendor, key_id, reason: 'billing', held_until, set_at: '2026-11-24T09:59:40Z' };
}

const NOW = new Date('2026-11-24T10:00:00Z');

describe('capacity helpers', () => {
  it('byModel sorts models by name and keeps route order inside each', () => {
    const groups = byModel([member('pooled-1', 'fake-p2'), member('large-1', 'fake-b'), member('pooled-1', 'fake-p1'), member('large-1', 'fake-a')]);
    expect(groups.map((g) => [g.key, g.members.map((m) => m.vendor)])).toEqual([
      ['large-1', ['fake-b', 'fake-a']],
      ['pooled-1', ['fake-p2', 'fake-p1']],
    ]);
  });

  it('byVendor sorts vendors, then vendor model, then model', () => {
    const groups = byVendor([
      member('small-1', 'fake-b', { vendor_model: 'z-model' }),
      member('large-1', 'fake-a'),
      member('mid-1', 'fake-b', { vendor_model: 'a-model' }),
      member('large-1', 'fake-b', { vendor_model: 'a-model' }),
    ]);
    expect(groups.map((g) => [g.key, g.members.map((m) => `${m.vendor_model}/${m.model}`)])).toEqual([
      ['fake-a', ['large-1/large-1']],
      ['fake-b', ['a-model/large-1', 'a-model/mid-1', 'z-model/small-1']],
    ]);
  });

  it('sourceLabel names each source and passes an unknown one through', () => {
    expect(['vendor_header', 'learned', 'config', 'other'].map(sourceLabel)).toEqual(['vendor header', 'learned', 'config', 'other']);
  });

  it('limitText has one decimal under 10 and none from 10 up', () => {
    expect(limitText({ concurrency: 3.64, ceiling: 256 })).toBe('3.6 of 256');
    expect(limitText({ concurrency: 11.4, ceiling: 256 })).toBe('11 of 256');
    expect(limitText({ concurrency: 256, ceiling: 256 })).toBe('256 of 256');
    expect(limitText({ concurrency: 1500, ceiling: 2048 })).toBe('1,500 of 2,048');
  });

  it('rateText counts a known rate and dashes an unknown one', () => {
    expect(rateText(6000, 'rpm')).toBe('6,000 rpm');
    expect(rateText(1_000_000, 'tpm')).toBe('1,000,000 tpm');
    expect(rateText(0, 'rpm')).toBe('-');
  });

  it('barScale is four times the larger of limit and in flight, up to the ceiling', () => {
    expect(barScale({ concurrency: 3.6, in_flight: 3, ceiling: 256 })).toBe(15);
    expect(barScale({ concurrency: 2, in_flight: 9, ceiling: 256 })).toBe(36);
    expect(barScale({ concurrency: 100, in_flight: 10, ceiling: 256 })).toBe(256);
    expect(barScale({ concurrency: 0, in_flight: 0, ceiling: 64 })).toBe(64);
  });

  it('ratesLine puts the known rates, the 429s and the share on one line', () => {
    const m = { rpm: 120, tpm: 48_000, rate_limits_last_hour: 0, share_last_hour: 0.32 };
    expect(ratesLine(m)).toBe('120 RPM · 48k TPM · 0 429s · 32% share');
    expect(ratesLine({ ...m, rpm: 0, rate_limits_last_hour: 1 })).toBe('48k TPM · 1 429 · 32% share');
    expect(ratesLine({ ...m, rpm: 0, tpm: 0, rate_limits_last_hour: 1200, share_last_hour: 0 })).toBe('1,200 429s · 0% share');
  });

  it('holdLeft rounds up to whole minutes and says ending under one', () => {
    expect(holdLeft(hold('fake-d', '', new Date(NOW.getTime() + 8.2 * 60_000).toISOString()), NOW)).toBe('9 min left');
    expect(holdLeft(hold('fake-d', '', '2026-11-24T10:08:00Z'), NOW)).toBe('8 min left');
    expect(holdLeft(hold('fake-d', '', '2026-11-24T10:00:30Z'), NOW)).toBe('ending');
    expect(holdLeft(hold('fake-d', '', '2026-11-24T09:59:00Z'), NOW)).toBe('ending');
    expect(holdLeft(hold('fake-d', '', 'not a time'), NOW)).toBe('ending');
  });

  it('keyText and holdOf prefer the operator key', () => {
    expect(keyText({ key_id: '' })).toBe('operator key');
    expect(keyText({ key_id: 'tk_01' })).toBe('tk_01');
    const holds = [hold('fake-c', 'tk_01', '2026-11-24T10:03:00Z'), hold('fake-c', 'tk_02', '2026-11-24T10:06:00Z'), hold('fake-d', '', '2026-11-24T10:01:00Z'), hold('fake-d', 'tk_03', '2026-11-24T10:09:00Z')];
    expect(holdOf('fake-c', holds)?.key_id).toBe('tk_02');
    expect(holdOf('fake-d', holds)?.key_id).toBe('');
    expect(holdOf('fake-a', holds)).toBeUndefined();
  });

  it('newestSave is the latest saved_at, or nothing', () => {
    expect(newestSave([member('a', 'x', { saved_at: '2026-11-24T09:58:00Z' }), member('a', 'y'), member('a', 'z', { saved_at: '2026-11-24T09:59:00Z' })])).toBe('2026-11-24T09:59:00Z');
    expect(newestSave([member('a', 'x')])).toBeUndefined();
  });

  it('isNotBuilt knows only the stub answer', () => {
    expect(isNotBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/capacity is not built yet'))).toBe(true);
    expect(isNotBuilt(new ApiError(404, 'not_found', 'model x does not exist'))).toBe(false);
    expect(isNotBuilt(new ApiError(500, 'internal', 'is not built yet'))).toBe(false);
    expect(isNotBuilt(new Error('is not built yet'))).toBe(false);
  });
});
