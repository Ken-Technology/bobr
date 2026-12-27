// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Progress } from './Progress';

const fill = (bar: HTMLElement) => (bar.firstElementChild as HTMLElement).style.width;

describe('Progress', () => {
  it('is a progress bar named by its label, with its value and its max for a screen reader, filled that far', () => {
    render(<Progress value={38} max={100} label="Rows done" id="p1" className="wide" />);
    const bar = screen.getByRole('progressbar', { name: 'Rows done' });
    expect(['aria-valuemin', 'aria-valuemax', 'aria-valuenow'].map((a) => bar.getAttribute(a))).toEqual(['0', '100', '38']);
    expect(fill(bar)).toBe('38%');
    expect([bar.id, bar.className]).toEqual(['p1', 'prog wide']);
  });

  it('counts to 100 unless a max is said, and fills by the share of the max', () => {
    const { rerender } = render(<Progress value={25} label="Quota used" />);
    expect(screen.getByRole('progressbar').getAttribute('aria-valuemax')).toBe('100');
    rerender(<Progress value={3} max={12} label="Rows done" />);
    expect(fill(screen.getByRole('progressbar'))).toBe('25%');
  });

  it('holds a value inside its track: none under zero, all of it over the max, and nothing with no max to fill', () => {
    const { rerender } = render(<Progress value={-4} max={10} label="Rows done" />);
    const bar = screen.getByRole('progressbar');
    expect([bar.getAttribute('aria-valuenow'), fill(bar)]).toEqual(['0', '0%']);
    rerender(<Progress value={14} max={10} label="Rows done" />);
    expect([bar.getAttribute('aria-valuenow'), fill(bar)]).toEqual(['10', '100%']);
    rerender(<Progress value={3} max={0} label="Rows done" />);
    expect([bar.getAttribute('aria-valuenow'), bar.getAttribute('aria-valuemax'), fill(bar)]).toEqual(['0', '0', '0%']);
    rerender(<Progress value={Number.NaN} max={10} label="Rows done" />);
    expect([bar.getAttribute('aria-valuenow'), fill(bar)]).toEqual(['0', '0%']);
  });

  it('is a neutral 6px track: the bar says how much, not how it goes', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/kit-more.css`, 'utf8');
    expect(css).toContain('.prog{display:block;flex:1 1 60px;min-width:60px;height:6px;border-radius:6px;background:var(--track);overflow:hidden}');
    expect(css).toContain('.prog > i{display:block;height:100%;border-radius:6px;background:var(--text-2)}');
  });
});
