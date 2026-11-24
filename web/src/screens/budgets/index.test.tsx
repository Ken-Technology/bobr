// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import * as budgets from './index';
import * as capacity from '../capacity/index';

describe('budgets placeholders', () => {
  it('put Budgets at order 12 and Capacity at order 14 in the sidebar', () => {
    expect(budgets.nav.map((e) => [e.path, e.label, e.icon, e.order])).toEqual([['budgets', 'Budgets', 'budget', 12]]);
    expect(capacity.nav.map((e) => [e.path, e.label, e.icon, e.order])).toEqual([['capacity', 'Capacity', 'gauge', 14]]);
  });

  it('render the Budgets empty state', () => {
    render(<>{budgets.screens[0].render([], new URLSearchParams())}</>);
    expect(screen.getByRole('heading', { name: 'Budgets' })).toBeTruthy();
    expect(screen.getByText('No budgets yet')).toBeTruthy();
  });

  it('render the Capacity empty state', () => {
    render(<>{capacity.screens[0].render([], new URLSearchParams())}</>);
    expect(screen.getByRole('heading', { name: 'Capacity' })).toBeTruthy();
    expect(screen.getByText('No pools yet')).toBeTruthy();
  });
});
