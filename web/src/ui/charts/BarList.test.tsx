// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { money } from '../../lib/format';
import { BarList } from './BarList';

const ROWS = [
  { key: 'fake-a', label: 'fake-a', value: 1902.4, href: '#/vendors/fake-a' },
  { key: 'fake-b', label: 'fake-b', value: 951.2 },
  { key: 'fake-c', label: 'fake-c', value: 0 },
];

describe('BarList', () => {
  it('is a named list with a row per key, in the order given: its name, a bar, its value', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    const items = within(screen.getByRole('list', { name: 'Spend by vendor' })).getAllByRole('listitem');
    expect(items.map((li) => li.querySelector('.hb-l')!.textContent)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(items.map((li) => li.querySelector('.hb-v')!.textContent)).toEqual(['$1,902.40', '$951.20', '$0.00']);
  });

  it('sizes each bar by its share of the largest value, and draws none for nothing', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    const bars = [...screen.getByRole('list').querySelectorAll('li')].map((li) => (li.querySelector('.hb-t') as HTMLElement | null)?.style.width);
    expect(bars).toEqual(['100%', '50%', undefined]);
  });

  it('links a name that has an address', () => {
    render(<BarList label="Spend by vendor" rows={ROWS} format={money} />);
    expect(screen.getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(screen.queryByRole('link', { name: 'fake-b' })).toBeNull();
  });

  it('draws an empty list for no rows', () => {
    render(<BarList label="Spend by vendor" rows={[]} format={money} />);
    expect(screen.getByRole('list', { name: 'Spend by vendor' }).childElementCount).toBe(0);
  });
});
