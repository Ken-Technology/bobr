// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { NONE } from '../lib/format';
import { StatTile } from './StatTile';

describe('StatTile', () => {
  it('is a link to its dashboard, named by all it says', () => {
    render(<StatTile label="Spend" value="$512.40" delta={{ text: '-4.0%' }} hint="vs $533.75" href="#/dashboards/cost" />);
    const tile = screen.getByRole('link', { name: 'Spend, $512.40, -4.0%, vs $533.75' });
    expect(tile.getAttribute('href')).toBe('#/dashboards/cost');
    expect(tile.querySelector('.tile-v')!.textContent).toBe('$512.40');
    expect(tile.querySelector('.tile-l svg')).toBeTruthy();
    // The change comes first, then what it is against.
    expect(tile.querySelector('.tile-d')!.textContent).toBe('-4.0%vs $533.75');
  });

  it('is a group, with no arrow, when it leads nowhere', () => {
    render(<StatTile label="Calls" value="3,902" />);
    const tile = screen.getByRole('group', { name: 'Calls, 3,902' });
    expect(tile.querySelector('.tile-l svg')).toBeNull();
    expect(tile.querySelector('.tile-d')).toBeNull();
    expect(tile.classList.contains('empty')).toBe(false);
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('draws a number that is not there faint', () => {
    render(<StatTile label="p95 latency" value={NONE} hint="No calls yet today" />);
    expect(screen.getByRole('group', { name: /^p95 latency/ }).className).toBe('tile empty');
  });

  it('colors a change by what it means: green for good, red for bad, plain otherwise', () => {
    const { rerender } = render(<StatTile label="Error rate" value="1.8%" delta={{ text: '+0.6 pt', tone: 'fail' }} />);
    expect(screen.getByText('+0.6 pt').className).toBe('bad');
    rerender(<StatTile label="p95 latency" value="4.2 s" delta={{ text: '-0.3 s', tone: 'ok' }} />);
    expect(screen.getByText('-0.3 s').className).toBe('good');
    rerender(<StatTile label="Calls" value="3,902" delta={{ text: '+6.1%', tone: 'neutral' }} />);
    expect(screen.getByText('+6.1%').className).toBe('');
  });

  it('shows a hint without a change', () => {
    render(<StatTile label="Spend" value="$0.00" hint="No calls yet today" />);
    expect(screen.getByRole('group', { name: 'Spend, $0.00, No calls yet today' }).querySelector('.tile-d')!.textContent).toBe('No calls yet today');
  });

  it('says it is loading and shows no number until it has one', () => {
    render(<StatTile label="Spend" value="" delta={{ text: '-4.0%' }} hint="vs $533.75" href="#/dashboards/cost" loading />);
    const tile = screen.getByRole('link', { name: 'Spend, loading' });
    expect(tile.getAttribute('aria-busy')).toBe('true');
    expect(tile.querySelector('.tile-v')).toBeNull();
    expect(tile.querySelector('.tile-load')).toBeTruthy();
    expect(screen.queryByText('-4.0%')).toBeNull();
  });
});
