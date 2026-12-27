// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { NONE } from '../lib/format';
import { ICONS } from './icons';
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

  it('marks a link with the chevron the sheet shows on hover and focus, never with the leaves-the-app arrow', () => {
    render(<StatTile label="Spend" value="$512.40" href="#/dashboards/cost" />);
    const go = screen.getByRole('link').querySelector('.tile-l svg')!;
    expect(go.classList.contains('go')).toBe(true);
    const drawn = `d="${go.querySelector('path')!.getAttribute('d')}"`;
    expect(go.querySelectorAll('path')).toHaveLength(1);
    expect(ICONS.chevr).toContain(drawn);
    // The arrow that leaves the app is one of the icons, and a tile does not take it.
    expect(ICONS.ext).not.toContain(drawn);
  });

  it('carries its whole number in a tooltip, and tells the sheet how long it is so a long one is drawn smaller', () => {
    const { rerender } = render(<StatTile label="Tokens" value="12,345,678,901" hint="vs $1,098,312.07" />);
    const value = screen.getByRole('group').querySelector<HTMLElement>('.tile-v')!;
    expect(value.title).toBe('12,345,678,901');
    // Eleven digits and three commas; a comma, a point or a space is half a digit wide.
    expect(value.style.getPropertyValue('--ch')).toBe('12.5');
    rerender(<StatTile label="Spend" value="$512.40" />);
    expect(value.style.getPropertyValue('--ch')).toBe('6.5');
    expect(value.title).toBe('$512.40');
  });

  it('is a group, with no arrow, when it leads nowhere', () => {
    render(<StatTile label="Calls" value="3,902" />);
    const tile = screen.getByRole('group', { name: 'Calls, 3,902' });
    expect(tile.querySelector('.tile-l svg')).toBeNull();
    expect(tile.querySelector('.tile-d')).toBeNull();
    expect(tile.className).toBe('tile');
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('draws a number that is not there faint', () => {
    render(<StatTile label="p95 latency" value={NONE} hint="No calls yet today" />);
    expect(screen.getByRole('group', { name: /^p95 latency/ }).className).toBe('tile blank');
  });

  it('colors a change by what it means: green for good, red for bad, plain otherwise', () => {
    const { rerender } = render(<StatTile label="Error rate" value="1.8%" delta={{ text: '+0.6 pt', tone: 'fail' }} />);
    expect(screen.getByText('+0.6 pt').className).toBe('bad');
    rerender(<StatTile label="p95 latency" value="4.2 s" delta={{ text: '-0.3 s', tone: 'ok' }} />);
    expect(screen.getByText('-0.3 s').className).toBe('good');
    rerender(<StatTile label="Calls" value="3,902" delta={{ text: '+6.1%', tone: 'neutral' }} />);
    expect(screen.getByText('+6.1%').className).toBe('');
  });

  it('has a second caption line when given a note, so the change keeps the first line to itself with the one weight every change has', async () => {
    render(<StatTile label="Error rate" value="2.5%" delta={{ text: '\u22120.9%' }} hint="vs the 7 days before" note="708 calls with a failed attempt" href="#/calls?failed=1" />);
    const tile = screen.getByRole('link', { name: 'Error rate, 2.5%, \u22120.9%, vs the 7 days before, 708 calls with a failed attempt' });
    // The first line is the change and what it is against, as in every other tile; the note is the line under it.
    expect(tile.querySelector('.tile-d')!.textContent).toBe('\u22120.9%vs the 7 days before');
    expect(tile.querySelector('.tile-d b')!.textContent).toBe('\u22120.9%');
    expect(tile.querySelector('.tile-d + .tile-n')!.textContent).toBe('708 calls with a failed attempt');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8');
    // One rule for every change: medium, in the text's second color, and a color only for what the caller says it means.
    expect(css).toContain('.tile-d b{font-weight:500;color:var(--text-2)}');
    // The note is a caption line as the first is: the same size, color and line height.
    expect(css).toContain('.tile-n{min-height:19px;font-size:12.5px;color:var(--muted);overflow-wrap:anywhere}');
    // The tiles of a row are equally high, and in a row where one has a note every tile keeps its number and its
    // change on the same lines: what a tile without a note has spare is under its change.
    expect(css).toContain('.tiles{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:12px}');
  });

  it('draws no second line without a note, nor while it loads, and a note alone sits under the number', () => {
    const { rerender } = render(<StatTile label="Calls" value="14,049" delta={{ text: '+8.1%' }} hint="vs the 7 days before" />);
    expect(screen.getByRole('group').querySelector('.tile-n')).toBeNull();
    rerender(<StatTile label="Calls" value="" note="708 calls with a failed attempt" loading />);
    expect(screen.getByRole('group', { name: 'Calls, loading' }).querySelector('.tile-n')).toBeNull();
    rerender(<StatTile label="Calls" value="14,049" note="708 calls with a failed attempt" />);
    const tile = screen.getByRole('group', { name: 'Calls, 14,049, 708 calls with a failed attempt' });
    expect(tile.querySelector('.tile-d')).toBeNull();
    expect(tile.querySelector('.tile-v + .tile-n')!.textContent).toBe('708 calls with a failed attempt');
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

  it('colors the value itself when told its tone, and leaves it the text\'s color with none', async () => {
    const { rerender } = render(<StatTile label="Savings" value="-$12.40" tone="fail" hint="Batch cost more than live calls" />);
    const value = () => screen.getByRole('group', { name: /^Savings/ }).querySelector('.tile-v')!;
    expect(value().className).toBe('tile-v fail');
    rerender(<StatTile label="Savings" value="$48.10" tone="ok" />);
    expect(value().className).toBe('tile-v ok');
    rerender(<StatTile label="Savings" value="$0.00" tone="warn" />);
    expect(value().className).toBe('tile-v warn');
    rerender(<StatTile label="Savings" value="$48.10" />);
    expect(value().className).toBe('tile-v');
    // Red is failing, amber a warning and green passing, from the tokens.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8');
    expect(css).toContain('.tile-v.fail{color:var(--red)}');
    expect(css).toContain('.tile-v.warn{color:var(--amber)}');
    expect(css).toContain('.tile-v.ok{color:var(--green)}');
  });
});
