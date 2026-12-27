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
    expect(vendorStatus(undefined, false, NOW)).toEqual({ value: undefined, label: undefined, word: '' });
  });

  it('says so for a vendor bobr checks no list of', () => {
    expect(vendorStatus(undefined, true, NOW)).toEqual({ value: undefined, label: 'No model list to check', word: '' });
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

  it('is no status for a list never read', () => {
    expect(vendorStatus(check({}), true, NOW)).toEqual({ value: undefined, label: 'Never listed', word: 'Never listed' });
  });
});
