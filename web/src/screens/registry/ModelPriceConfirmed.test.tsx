// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';
import { UNCONFIRMED_TEXT } from './ModelsBulk';

const copied: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/model',
  reply: () => ({ body: [{
    project: 'demo', kind: 'model', name: 'small-1-1214', version: 1, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com',
    spec: { types: ['chat'], price: { input: 0.2, output: 0.8, source: 'carried' }, route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'small-1-1214' }] }] },
  }] }),
};

describe('a price not confirmed on the model page', () => {
  it('marks the Price card and says why', async () => {
    renderWithApp({ routes: [copied, ...fixtures], hash: '#/models/small-1-1214' });
    const card = (await screen.findByRole('heading', { name: 'Price' })).closest('.card') as HTMLElement;
    expect(within(card).getByText('Price not confirmed')).toBeTruthy();
    expect(within(card).getByText(UNCONFIRMED_TEXT)).toBeTruthy();
  });

  it('says nothing of it for a price set by hand', async () => {
    renderWithApp({ routes: fixtures, hash: '#/models/large-1' });
    const card = (await screen.findByRole('heading', { name: 'Price' })).closest('.card') as HTMLElement;
    expect(within(card).queryByText('Price not confirmed')).toBeNull();
  });
});
