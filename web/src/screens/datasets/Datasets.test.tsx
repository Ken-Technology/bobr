// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { fixtures } from './fixtures';

const empty: FixtureRoute = { method: 'GET', path: '/admin/v1/eval/datasets', reply: () => ({ body: { datasets: [] } }) };

const failing: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/eval/datasets',
  reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
};

describe('datasets', () => {
  it('lists the datasets with their counts by side', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/datasets' });

    const gold = (await screen.findByText('support-gold')).closest('.ds-tr')!;
    expect(gold.textContent).toContain('support.reply');
    expect(gold.textContent).toContain('40 cases');
    expect(gold.textContent).toContain('34 dev');
    expect(gold.textContent).toContain('6 held out');

    const labels = screen.getByText('labels.helpful').closest('.ds-tr')!;
    expect(labels.textContent).toContain('labels');
    expect(labels.textContent).toContain('15 dev');
    expect(labels.textContent).toContain('19 held out');
    // A phone shows the counts by side on a second line under the name.
    expect(labels.querySelector('.ds-sub')!.textContent).toBe('15 dev · 19 held out');
    expect(calls.some((c) => c.path === '/admin/v1/eval/datasets')).toBe(true);
  });

  it('says how to create the first dataset when there is none', async () => {
    renderWithApp({ routes: [empty], hash: '#/datasets' });
    expect(await screen.findByText('No datasets yet')).toBeTruthy();
    expect(screen.getByText('Create one with bobr dataset create <name> --op <operation>.')).toBeTruthy();
  });

  it('shows the error with a retry', async () => {
    renderWithApp({ routes: [failing], hash: '#/datasets' });
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
