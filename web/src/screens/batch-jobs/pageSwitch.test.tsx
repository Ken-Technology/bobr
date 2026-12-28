// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Batch (Jobs, Targets) and Cache (Responses, Prompt cache) are two lists each, and the switch between them
// stands where a list's scope stands. On a phone every list's toolbar is the search and Filters, so the switch is
// in the Filters sheet, under "Show", as the call list's All and Errors is.
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../*/fixtures.ts', { eager: true })).flatMap((m) => m.fixtures ?? []);

beforeEach(() => {
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
});
afterEach(() => vi.unstubAllGlobals());

it.each([
  ['#/batch', 'Batch jobs', 'Targets', '#/batch-targets'],
  ['#/batch-targets', 'Batch targets', 'Jobs', '#/batch'],
  ['#/cache', 'Response cache', 'Prompt cache', '#/prompt-cache'],
  ['#/prompt-cache', 'Prompt cache', 'Responses', '#/cache'],
])('%s has the search and Filters on a phone, and its switch in the Filters sheet', async (hash, label, other, to) => {
  const { user } = renderWithApp({ routes: DEMO, hash });
  const bar = await screen.findByRole('toolbar', { name: label });
  // The row is the search, then Filters: no row of its own for the switch.
  await waitFor(() => expect((bar.children[0] as HTMLElement).dataset.slot).toBe('search'));
  expect(bar.classList.contains('fold')).toBe(true);
  expect(bar.querySelector('[data-slot="pages"]')).toBeNull();
  await user.click(within(bar).getByRole('button', { name: /^Filters/ }));
  const sheet = screen.getByRole('dialog', { name: 'Filters' });
  await user.click(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: other }));
  expect(location.hash.split('?')[0]).toBe(to);
});
