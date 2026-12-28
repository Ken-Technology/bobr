// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { VendorList } from '../upstream/sources';
import { vendorStatus } from './vendorStatus';

const NOW = new Date('2026-12-15T12:00:00Z');
// check is the vendors source's state of one vendor's list.
const check = (more: Partial<VendorList>) => ({ vendor: 'fake-a', failures: 0, listed: 12, ...more }) as VendorList;

describe('vendorStatus', () => {
  it('is no status, with no words of its own, while the checks are not read', () => {
    expect(vendorStatus(undefined, false, NOW)).toEqual({ value: undefined, label: undefined, word: '', why: '' });
  });

  it('says so for a vendor bobr checks no list of', () => {
    expect(vendorStatus(undefined, true, NOW)).toEqual({ value: undefined, label: 'No model list to check', word: '', why: '' });
  });

  it('is ok after a good check, and says when', () => {
    const s = vendorStatus(check({ last_ok_at: '2026-12-15T11:48:00Z' }), true, NOW);
    expect(s.value).toBe('ok');
    expect(s.label).toMatch(/^Checked /);
    expect(s.word).toBe(s.label);
  });

  it('is failed while the checks fail: the reason on the list, short words for a header', () => {
    const s = vendorStatus(check({ failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401', last_ok_at: '2026-12-14T10:00:00Z' }), true, NOW);
    expect(s.value).toBe('failed');
    expect(s.label).toMatch(/^Failed: the key was refused \(HTTP 401\)\. Last listed /);
    expect(s.word).toBe('Model list check failing');
  });

  // What a check of the model list cannot see: a key the vendor refuses for want of money, and a change that waits.
  const hold = (key_id: string, more: object = {}) => ({
    project: 'demo', vendor: 'fake-a', key_id, reason: 'billing', held_until: '2026-12-15T12:08:00Z', set_at: '2026-12-15T11:58:00Z', ...more,
  });
  const good = check({ last_ok_at: '2026-12-15T11:48:00Z' });

  it('is red, and says why, while the vendor refuses the operator key: never a green Checked over it', () => {
    const s = vendorStatus(good, true, NOW, { holds: [hold('')] });
    expect([s.tone, s.word, s.why]).toEqual(['fail', 'Account has no money', 'Account has no money']);
    expect(s.label).toBe('fake-a said its account has no money 2\u00a0min\u00a0ago. Calls skip it for 8 more minutes.');
    // The hold says more than a failing list check does: calls skip the vendor.
    const both = vendorStatus(check({ failures: 3, last_error: 'boom' }), true, NOW, { holds: [hold('')] });
    expect(both.word).toBe('Account has no money');
  });

  it('says why a failing list check is red in the row too', () => {
    const s = vendorStatus(check({ failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401' }), true, NOW);
    expect([s.tone, s.why]).toEqual(['fail', 'Model list check failing']);
  });

  it("warns while only tenants' own keys are refused, and counts them", () => {
    const one = vendorStatus(good, true, NOW, { holds: [hold('tk_1')] });
    expect([one.tone, one.word, one.why]).toEqual(['warn', '1 tenant key has no money', '1 tenant key has no money']);
    expect(vendorStatus(good, true, NOW, { holds: [hold('tk_1'), hold('tk_2')] }).word).toBe('2 tenant keys have no money');
    // billing is the only reason the server writes: a hold for another says held, not money.
    expect(vendorStatus(good, true, NOW, { holds: [hold('tk_1', { reason: 'other' })] }).word).toBe('1 tenant key is held');
    expect(vendorStatus(good, true, NOW, { holds: [hold('tk_1'), hold('tk_2', { reason: 'other' })] }).word).toBe('2 tenant keys are held');
    // A hold on another vendor is not this vendor's.
    expect(vendorStatus(good, true, NOW, { holds: [hold('tk_1', { vendor: 'fake-b' })] }).value).toBe('ok');
  });

  it('warns while a change it saw waits for a person: the row says so in its Last change cell, the header here', () => {
    const s = vendorStatus(good, true, NOW, { waiting: 'Price change' });
    expect([s.tone, s.word, s.why]).toEqual(['warn', 'Price change needs you', '']);
    // A refused key is the vendor's state before a change that waits.
    expect(vendorStatus(good, true, NOW, { waiting: 'Price change', holds: [hold('tk_1')] }).word).toBe('1 tenant key has no money');
  });

  it('gives a green or an empty status no reason', () => {
    expect(vendorStatus(good, true, NOW).why).toBe('');
    expect(vendorStatus(undefined, true, NOW).why).toBe('');
  });

  it('is no status for a list never read', () => {
    expect(vendorStatus(check({}), true, NOW)).toEqual({ value: undefined, label: 'Never listed', word: 'Never listed', why: '' });
  });
});
