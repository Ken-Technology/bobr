// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { PairedDiff, RunDiff } from './evals';
import { fixtures, runs } from './fixtures';

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures] });
const diffAnswer = (body: RunDiff): FixtureRoute => ({ method: 'GET', path: '/admin/v1/eval/runs/run-q2/diff', reply: () => ({ body }) });

describe('a run: the code diff', () => {
  // The gate reads the code score while a judge is below gate. The diff answer holds the code diff with the
  // held-out flips a person may see, which the stored summary never lists.
  it('shows the code diff of the diff answer with its flips', async () => {
    const d = runs['run-q2'].summary!.diffs![0];
    const code: PairedDiff = {
      ...d, diff: -0.1, low: -0.2, high: 0, holdout_flips: 3,
      flips: [
        { case_id: 'c05', split: 'dev', passes: 'variant:default' },
        { case_id: 'c09', split: 'holdout', passes: 'variant:default' },
      ],
    };
    at('#/evals/runs/run-q2', [diffAnswer({ diffs: [d], code_diffs: [code], pairwise: [] })]);
    const line = await screen.findByText('Code score -0.100 [-0.200, 0.000] on 33 cases');
    const card = line.closest('.card') as HTMLElement;
    const codeFlips = within(card).getByText('Code flips').closest('.ev-flips') as HTMLElement;
    for (const c of ['c05', 'c09']) {
      expect(within(codeFlips).getByRole('link', { name: c }).getAttribute('href')).toBe(`#/evals/runs/run-q2?case=${c}`);
    }
    expect(within(codeFlips).getAllByText('variant:default passes')).toHaveLength(2);
    expect(within(card).getByText('3 held-out code flips')).toBeTruthy();
  });

  it('shows no code diff when the answer has none', async () => {
    const d = runs['run-q2'].summary!.diffs![0];
    at('#/evals/runs/run-q2', [diffAnswer({ diffs: [d], code_diffs: [], pairwise: [] })]);
    await screen.findByText('variant:concise vs variant:default');
    expect(screen.queryByText(/^Code score /)).toBeNull();
    expect(screen.queryByText('Code flips')).toBeNull();
  });
});
