// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { count, delta, money } from '../lib/format';
import { kit } from './cards.kit';
import source from './cards.kit.tsx?raw';

const entry = (start: string) => kit.find((e) => e.title.startsWith(start))!;

describe('the kit page\'s cards', () => {
  it('writes every change with lib/format.ts, none by hand', () => {
    // A signed number in a string is one written by hand: '-4.0%', '+0.6 pt'.
    expect(source.match(/['"`][+\-\u2212]\d[^'"`]*['"`]/g) ?? []).toEqual([]);
    render(<>{entry('StatTile: a link').render()}</>);
    expect(screen.getByText(delta(-0.04)).tagName).toBe('B');
    expect(screen.getByText(delta(0.061)).tagName).toBe('B');
  });

  it('shows tiles with numbers too long for a narrow tile, whole in their tooltips', () => {
    render(<>{entry('StatTile: long numbers').render()}</>);
    expect(screen.getByTitle(count(12345678901))).toBeTruthy();
    expect(screen.getByTitle(money(1234567.89))).toBeTruthy();
    expect(screen.getByRole('group', { name: (name) => name.endsWith(`vs ${money(1098312.07)}`) })).toBeTruthy();
  });

  it('shows a radio card and a template card with a word longer than the card', () => {
    render(<>{entry('RadioCards and TemplateGrid: a word longer').render()}</>);
    expect(screen.getByRole('radio', { name: 'Webhook' })).toBeTruthy();
    expect(screen.getAllByRole('button').length).toBeGreaterThan(0);
  });
});
