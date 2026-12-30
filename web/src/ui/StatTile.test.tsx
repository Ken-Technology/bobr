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

  it('takes a tooltip for its note: a second fact that does not take the note\'s line, in the tile\'s name too', () => {
    const { rerender } = render(<StatTile label="Error rate" value="2.3%" delta={{ text: '-10.7%' }} hint="vs the 7 days before" note="2.6% before" noteTitle="587 calls with a failed attempt" href="#/calls" />);
    const tile = screen.getByRole('link', { name: 'Error rate, 2.3%, -10.7%, vs the 7 days before, 2.6% before, 587 calls with a failed attempt' });
    const note = [...tile.querySelectorAll<HTMLElement>('.tile-d')].at(-1)!;
    expect(note.textContent).toBe('2.6% before');
    expect(note.title).toBe('587 calls with a failed attempt');
    // Without a note there is no line to hold it, and it is not said; without it the note has no tooltip.
    rerender(<StatTile label="Error rate" value="2.3%" noteTitle="587 calls with a failed attempt" />);
    expect(screen.getByRole('group', { name: 'Error rate, 2.3%' }).querySelector('[title="587 calls with a failed attempt"]')).toBeNull();
    rerender(<StatTile label="Error rate" value="2.3%" note="2.6% before" />);
    expect(screen.getByRole('group').querySelector<HTMLElement>('.tile-d')!.hasAttribute('title')).toBe(false);
  });

  it('draws its note on the change\'s line when told to, by classes of its own parts, and is as it was when not', async () => {
    const { rerender } = render(<StatTile label="Calls" value="12,580" delta={{ text: '\u22123.5%', tone: 'neutral' }} note="13,040 before" noteTitle="Compared with the 7 days before" noteBeside href="#/calls" />);
    const tile = screen.getByRole('link', { name: 'Calls, 12,580, \u22123.5%, 13,040 before, Compared with the 7 days before' });
    expect(tile.className).toBe('tile beside');
    // The same two lines in the same order: the sheet puts them on one row, with the dot after the change.
    expect([...tile.querySelectorAll('.tile-d')].map((l) => l.textContent)).toEqual(['\u22123.5%', '13,040 before']);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8');
    expect(css).toContain('.tile.beside > :not(.tile-d){flex:0 0 100%}');
    expect(css).toContain('.tile.beside > .tile-d:not(:last-child)::after{content:"\\00b7"}');
    // A tile with nothing to show keeps its faint dash, and one that loads its skeleton.
    rerender(<StatTile label="Calls" value={NONE} noteBeside />);
    expect(screen.getByRole('group').className).toBe('tile blank beside');
    // Without the prop the tile has no such class, whatever else it is given.
    rerender(<StatTile label="Calls" value="12,580" delta={{ text: '\u22123.5%' }} note="13,040 before" />);
    expect(screen.getByRole('group').className).toBe('tile');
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

  it('draws every change by one rule, and a note as a caption line like the first, so four tiles in a row read alike', async () => {
    render(<StatTile label="Error rate" value="2.5%" delta={{ text: '\u22120.9%' }} hint="vs the 7 days before" note="708 calls with a failed attempt" href="#/calls?failed=1" />);
    const tile = screen.getByRole('link', { name: 'Error rate, 2.5%, \u22120.9%, vs the 7 days before, 708 calls with a failed attempt' });
    // The first line is the change and what it is against, as in every other tile; the note is the line under it.
    expect([...tile.querySelectorAll('.tile-d')].map((l) => l.textContent)).toEqual(['\u22120.9%vs the 7 days before', '708 calls with a failed attempt']);
    expect(tile.querySelector('.tile-d b')!.textContent).toBe('\u22120.9%');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8');
    // One rule for every change: medium, in the text's second color, and a color only for what the caller says it means.
    expect(css).toContain('.tile-d b{font-weight:500;color:var(--text-2)}');
    expect(css.match(/\.tile-d b[^{]*\{/g)).toEqual(['.tile-d b{', '.tile-d b.good{', '.tile-d b.bad{']);
    // Both caption lines are one line high at least, so a tile with a change and one with a hint alone are level.
    expect(css).toMatch(/\.tile-d\{[^}]*min-height:19px;font-size:12\.5px;color:var\(--muted\)/);
  });

  it('shows a hint without a change', () => {
    render(<StatTile label="Spend" value="$0.00" hint="No calls yet today" />);
    expect(screen.getByRole('group', { name: 'Spend, $0.00, No calls yet today' }).querySelector('.tile-d')!.textContent).toBe('No calls yet today');
  });

  it('has a second caption line for what its link holds, under a change that stays bold', () => {
    const { rerender } = render(<StatTile label="Error rate" value="2.5%" delta={{ text: '-0.1%', tone: 'ok' }} hint="vs the 7 days before" note="96 calls with a failed attempt" href="#/calls" />);
    const tile = screen.getByRole('link', { name: 'Error rate, 2.5%, -0.1%, vs the 7 days before, 96 calls with a failed attempt' });
    const lines = [...tile.querySelectorAll('.tile-d')];
    expect(lines.map((l) => l.textContent)).toEqual(['-0.1%vs the 7 days before', '96 calls with a failed attempt']);
    expect(lines[0].querySelector('b')!.className).toBe('good');
    // While it loads there is no line of its own either: the skeleton is the tile's.
    rerender(<StatTile label="Error rate" value="" note="96 calls with a failed attempt" loading />);
    expect(screen.getByRole('group').querySelector('.tile-d')).toBeNull();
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
