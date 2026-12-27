// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Batch (Jobs, Targets) and Cache (Responses, Prompt cache) are two pages each, and the switch between them is
// navigation: on a phone it stays on the page, over the search, and is not one of the Filters.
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
])('%s keeps its page switch over the search on a phone', async (hash, label, other, to) => {
  const { user } = renderWithApp({ routes: DEMO, hash });
  const bar = await screen.findByRole('toolbar', { name: label });
  await waitFor(() => expect((bar.children[0] as HTMLElement).dataset.slot).toBe('pages'));
  const pages = bar.children[0] as HTMLElement;
  await user.click(within(bar).getByRole('button', { name: 'Filters' }));
  expect(within(screen.getByRole('dialog', { name: 'Filters' })).queryByRole('button', { name: other })).toBeNull();
  await user.click(screen.getByRole('button', { name: 'Done' }));
  await user.click(within(pages).getByRole('button', { name: other }));
  expect(location.hash.split('?')[0]).toBe(to);
});
