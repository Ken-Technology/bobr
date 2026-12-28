// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The phone card of the lists of evals and experiments: one shape in every one of them: the short
// values ride in the lines under the name after their labels (the kit's phoneInline), a long one has its own line.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as datasetFixtures } from '../datasets/fixtures';
import { fixtures as experimentFixtures } from '../experiments/fixtures';
import { fixtures as judgeFixtures } from '../judges/fixtures';
import { fixtures } from './fixtures';

const LISTS: { hash: string; label: string; routes: FixtureRoute[]; order: string[]; long?: string[] }[] = [
  { hash: '#/evals', label: 'Runs', routes: fixtures, order: ['Status', 'Suite', 'Result', 'Cost', 'Duration'] },
  { hash: '#/suites', label: 'Suites', routes: [...fixtures, ...judgeFixtures], order: ['Operation', 'Last result'] },
  { hash: '#/judges', label: 'Judges', routes: judgeFixtures, order: ['Status', 'Runs on', 'Against the bar'], long: ['Status', 'Runs on', 'Against the bar'] },
  { hash: '#/datasets', label: 'Datasets', routes: datasetFixtures, order: ['Kind', 'Belongs to', 'Cases', 'Dev', 'Held out'] },
  { hash: '#/experiments', label: 'Experiments', routes: experimentFixtures, order: ['State', 'Operation', 'Phase', 'Split', 'Primary metric', 'Result'], long: ['Primary metric', 'Result'] },
];

afterEach(() => vi.unstubAllGlobals());

describe('a phone card of a list', () => {
  it.each(LISTS)('is the name, then every value after its label, in one order: $label', async ({ hash, label, routes, order, long = [] }) => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    renderWithApp({ routes, hash });
    const table = await screen.findByRole('table', { name: label });
    await waitFor(() => expect(table.querySelector('.dtbl-named:not(.dtbl-nil)')).toBeTruthy());
    for (const row of table.querySelectorAll('.dtbl-row')) {
      const shown = [...row.querySelectorAll('td')].filter((td) => !/dtbl-(ic|ck|aside|nil)|hide-phone/.test(td.className));
      // Every value of the card has its label, and the labels keep one order whatever a row leaves out.
      expect(shown.every((td) => td.classList.contains('dtbl-named'))).toBe(true);
      expect(shown.filter((td) => !td.classList.contains('dtbl-inl')).map((td) => td.querySelector('.dtbl-lbl')!.textContent!).every((l) => long.includes(l))).toBe(true);
      const labels = shown.map((td) => td.querySelector('.dtbl-lbl')!.textContent!);
      expect(labels).toEqual(order.filter((l) => labels.includes(l)));
    }
    cleanup();
  });
});
