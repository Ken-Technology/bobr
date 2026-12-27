// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Meter } from './Meter';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const fill = (el: HTMLElement) => el.querySelector<HTMLElement>('.meter-fill')!;

describe('Meter', () => {
  it('is a meter a screen reader reads by its label and its value, filled to its share', () => {
    render(<Meter value={412} max={1000} label="support-bot quota used" />);
    const meter = screen.getByRole('meter', { name: 'support-bot quota used' });
    expect([meter.getAttribute('aria-valuenow'), meter.getAttribute('aria-valuemin'), meter.getAttribute('aria-valuemax')]).toEqual(['412', '0', '1000']);
    expect(meter.className).toBe('meter');
    expect(fill(meter).style.width).toBe('41.2%');
    // The fill is drawn, not read: the meter's own name and value say it.
    expect(fill(meter).getAttribute('aria-hidden')).toBe('true');
  });

  it('counts a share of 1 unless max says otherwise, and never draws past its ends', () => {
    const { rerender } = render(<Meter value={0.25} label="Used" />);
    const meter = screen.getByRole('meter', { name: 'Used' });
    expect(meter.getAttribute('aria-valuemax')).toBe('1');
    expect(fill(meter).style.width).toBe('25%');
    rerender(<Meter value={1.4} label="Used" />);
    expect(fill(meter).style.width).toBe('100%');
    // Past the limit the reader still gets the true value.
    expect(meter.getAttribute('aria-valuenow')).toBe('1.4');
    rerender(<Meter value={-3} label="Used" />);
    expect(fill(meter).style.width).toBe('0%');
    rerender(<Meter value={5} max={0} label="Used" />);
    expect(fill(meter).style.width).toBe('0%');
    rerender(<Meter value={Number.NaN} label="Used" />);
    expect(fill(meter).style.width).toBe('0%');
    expect(meter.getAttribute('aria-valuenow')).toBe('0');
  });

  it('takes its tone from the kit\'s status tones, and is plain without one', async () => {
    const { rerender } = render(<Meter value={0.9} label="Used" />);
    const meter = screen.getByRole('meter', { name: 'Used' });
    expect(meter.hasAttribute('data-tone')).toBe(false);
    for (const tone of ['ok', 'warn', 'fail', 'run', 'off', 'none'] as const) {
      rerender(<Meter value={0.9} tone={tone} label="Used" />);
      expect(meter.getAttribute('data-tone')).toBe(tone);
    }
    const css = await sheet('parts.css');
    // Red is failing, amber a warning, green running or passing; the rest is the neutral fill. Tokens only.
    expect(css).toContain('.meter[data-tone="fail"] > .meter-fill{background:var(--red-dot)}');
    expect(css).toContain('.meter[data-tone="warn"] > .meter-fill{background:var(--amber-dot)}');
    expect(css).toContain('.meter[data-tone="ok"] > .meter-fill,.meter[data-tone="run"] > .meter-fill{background:var(--green-dot)}');
    expect(css).toContain('.meter{position:relative;display:block;width:100%;height:6px;border-radius:99px;background:var(--track)}');
    expect(css).not.toMatch(/\.meter[^{]*\{[^}]*#[0-9a-f]{3,6}/i);
  });

  it('draws a thin bar when asked, a tick at each mark, and passes other props on', () => {
    render(<Meter value={0.5} label="Budget used" size="sm" marks={[0.8, 0.95, 2]} className="mine" title="50% used" />);
    const meter = screen.getByRole('meter', { name: 'Budget used' });
    expect(meter.className).toBe('meter sm mine');
    expect(meter.title).toBe('50% used');
    // A mark past the end is not drawn.
    expect([...meter.querySelectorAll<HTMLElement>('.meter-mark')].map((m) => [m.style.left, m.getAttribute('aria-hidden')])).toEqual([['80%', 'true'], ['95%', 'true']]);
  });
});
