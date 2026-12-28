// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { vendorModelRoutes } from '../inbox/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { sourceRoutes } from '../upstream/fixtures';
import type { VendorList } from '../upstream/sources';
import { fixtures as registry } from './fixtures';
import { failingText } from './VendorListFailing';

const NOW = new Date('2026-12-15T12:00:00Z');
const at = (min: number) => new Date(NOW.getTime() - min * 60e3).toISOString();
const list = (over: Partial<VendorList>): VendorList => ({ vendor: 'fake-c', last_run: at(12), failures: 0, last_error: '', listed: 14, ...over });
const all = () => [...sourceRoutes(), ...vendorModelRoutes(), ...registry, ...capacity, ...catalog, ...spend];

describe("a vendor's failing model list", () => {
  it('says how many checks failed, why, and how old the list is', () => {
    expect(failingText(undefined, NOW)).toBeUndefined();
    expect(failingText(list({ last_ok_at: at(12) }), NOW)).toBeUndefined();
    expect(failingText(list({ failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401', last_ok_at: at(180) }), NOW)).toBe(
      "The last 3 checks of this vendor's model list failed: the key was refused (HTTP 401). The last good one was 3\u00a0h\u00a0ago, and the list below is from then.");
    expect(failingText(list({ failures: 1, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 503' }), NOW)).toBe(
      "The last check of this vendor's model list failed: could not be read (HTTP 503). None has worked yet.");
    expect(failingText(list({ failures: 2 }), NOW)).toBe("The last 2 checks of this vendor's model list failed: no reason given. None has worked yet.");
  });

  it("shows on the vendor's page with a link to where bobr looks, and the list's date matches", async () => {
    await renderSettled({ routes: all(), hash: '#/vendors/fake-c' });
    const line = await screen.findByText(/^The last 3 checks of this vendor's model list failed: the key was refused \(HTTP 401\)\. The last good one was /);
    expect(line.querySelector('a')?.textContent).toBe('Where bobr looks');
    expect(line.querySelector('a')?.getAttribute('href')).toBe('#/upstream');
    // A warning is the kit's amber note with its icon, not amber words.
    const note = line.closest('p') as HTMLElement;
    expect(note.className).toBe('note warn vb-listfail');
    expect(note.querySelector('svg')).toBeTruthy();
    expect(screen.getByText(/^Listed .*this week\.$/).textContent).not.toMatch(/min ago/);
  });

  it('says nothing for a vendor whose last check worked', async () => {
    await renderSettled({ routes: all(), hash: '#/vendors/fake-a' });
    await screen.findByText(/^Listed .*this week\.$/);
    expect(screen.queryByText(/of this vendor's model list failed/)).toBeNull();
  });
});
