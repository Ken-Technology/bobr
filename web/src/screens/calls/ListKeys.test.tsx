// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The keys that walk a list beside its open peek are said in the list's footer, the same on every list with a
// peek: Calls, the response cache, the prompt cache and the batch targets. The hint is the kit's (ui/ListKeys.tsx,
// tested beside it); this is that each of those lists draws it.
import { describe, expect, it } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true })).flatMap((m) => m.fixtures ?? []);
const keys = () => document.querySelector('.lbody-foot .lkeys');

describe('the keys of a list with a peek', () => {
  it.each([
    ['#/calls', 'Calls'],
    ['#/cache', 'Operations'],
    ['#/prompt-cache', 'Operations'],
    ['#/batch-targets', 'Targets'],
  ])('%s says them in its footer once a row is open, and only then', async (hash, label) => {
    const { user } = renderWithApp({ routes: DEMO, hash });
    const table = await screen.findByRole('table', { name: label });
    await waitFor(() => expect(table.querySelector('tbody tr.dtbl-row')).toBeTruthy());
    expect(document.querySelector('.lbody-foot')).toBeTruthy();
    expect(keys()).toBeNull();
    await user.click(table.querySelector<HTMLElement>('tbody tr.dtbl-row')!);
    await waitFor(() => expect(keys()).toBeTruthy());
    expect([...keys()!.querySelectorAll('kbd')].map((k) => k.textContent)).toEqual(['K', 'J']);
    // The hint stands in the footer's own part, after its words: one footer, one line.
    expect(keys()!.closest('.lbody-more')).toBeTruthy();
  });
});
