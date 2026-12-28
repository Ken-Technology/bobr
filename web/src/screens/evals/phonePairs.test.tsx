// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The phone card of the lists of evals and experiments: one shape in every one of them (phone-pairs.css).
import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as datasetFixtures } from '../datasets/fixtures';
import { fixtures as experimentFixtures } from '../experiments/fixtures';
import { fixtures as judgeFixtures } from '../judges/fixtures';
import { fixtures } from './fixtures';

const LISTS: { hash: string; label: string; routes: FixtureRoute[]; order: string[] }[] = [
  { hash: '#/evals', label: 'Runs', routes: fixtures, order: ['Status', 'Suite', 'Result', 'Cost', 'Duration'] },
  { hash: '#/suites', label: 'Suites', routes: [...fixtures, ...judgeFixtures], order: ['Operation', 'Last result'] },
  { hash: '#/judges', label: 'Judges', routes: judgeFixtures, order: ['Status', 'Runs on', 'Against the bar'] },
  { hash: '#/datasets', label: 'Datasets', routes: datasetFixtures, order: ['Kind', 'Operation or rubric', 'Cases', 'Dev', 'Held out'] },
  { hash: '#/experiments', label: 'Experiments', routes: experimentFixtures, order: ['State', 'Operation', 'Phase', 'Split', 'Primary metric', 'Result'] },
];

afterEach(() => vi.unstubAllGlobals());

describe('a phone card of a list', () => {
  it.each(LISTS)('is the name, then every value after its label, in one order: $label', async ({ hash, label, routes, order }) => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    renderWithApp({ routes, hash });
    const table = await screen.findByRole('table', { name: label });
    expect(table.closest('.lbody')!.classList.contains('phone-pairs')).toBe(true);
    await waitFor(() => expect(table.querySelector('.dtbl-named:not(.dtbl-nil)')).toBeTruthy());
    for (const row of table.querySelectorAll('.dtbl-row')) {
      const shown = [...row.querySelectorAll('td')].filter((td) => !/dtbl-(ic|ck|aside|nil)|hide-phone/.test(td.className));
      // Every value of the card has its label, and the labels keep one order whatever a row leaves out.
      expect(shown.every((td) => td.classList.contains('dtbl-named'))).toBe(true);
      const labels = shown.map((td) => td.querySelector('.dtbl-lbl')!.textContent!);
      expect(labels).toEqual(order.filter((l) => labels.includes(l)));
    }
    cleanup();
  });
});
