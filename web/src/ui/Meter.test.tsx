// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Meter } from './Meter';

// sheet reads meter.css without its comments: jsdom applies no stylesheet, so a test of the look reads the rules.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/meter.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('Meter', () => {
  it('is a meter a screen reader reads: what is measured, and the share in words', () => {
    render(<Meter value={0.82} label="quota.caller.ci-bot used" />);
    const m = screen.getByRole('meter', { name: 'quota.caller.ci-bot used' });
    expect([m.className, m.getAttribute('aria-valuemin'), m.getAttribute('aria-valuemax'), m.getAttribute('aria-valuenow'), m.getAttribute('aria-valuetext')])
      .toEqual(['mtr', '0', '100', '82', '82%']);
    expect((m.querySelector('.mtr-fill') as HTMLElement).style.width).toBe('82%');
  });

  it('is full past its limit, and empty under nothing, and still says the real share', () => {
    const { rerender } = render(<Meter value={63.1} label="Spend used" text="6,310% used" />);
    const m = screen.getByRole('meter', { name: 'Spend used' });
    expect((m.querySelector('.mtr-fill') as HTMLElement).style.width).toBe('100%');
    expect([m.getAttribute('aria-valuenow'), m.getAttribute('aria-valuetext')]).toEqual(['6310', '6,310% used']);
    rerender(<Meter value={-0.2} label="Spend used" />);
    expect((m.querySelector('.mtr-fill') as HTMLElement).style.width).toBe('0%');
    rerender(<Meter value={Number.NaN} label="Spend used" />);
    expect([(m.querySelector('.mtr-fill') as HTMLElement).style.width, m.getAttribute('aria-valuenow'), m.getAttribute('aria-valuetext')]).toEqual(['0%', '0', '0%']);
  });

  it('takes a tone, a size and ticks with what each marks', () => {
    render(<Meter value={0.9} label="Budget used" tone="warn" size="sm" className="mine"
      ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }, { at: 1.4 }]} />);
    const m = screen.getByRole('meter', { name: 'Budget used' });
    expect(m.className).toBe('mtr sm mine');
    expect(m.querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
    // A tick past the bar's end is not drawn.
    const ticks = [...m.querySelectorAll<HTMLElement>('.mtr-tick')];
    expect(ticks.map((t) => [t.style.left, t.title])).toEqual([['80%', 'Alerts at 80% of the limit']]);
  });

  it('counts a value against max when the caller holds a count and its limit', () => {
    const { rerender } = render(<Meter value={412} max={1000} label="support-bot quota used" />);
    const m = screen.getByRole('meter', { name: 'support-bot quota used' });
    expect((m.querySelector('.mtr-fill') as HTMLElement).style.width).toBe('41.2%');
    expect([m.getAttribute('aria-valuemax'), m.getAttribute('aria-valuenow'), m.getAttribute('aria-valuetext')]).toEqual(['100', '41', '41%']);
    // A limit of nothing is an empty bar, not a division by zero.
    rerender(<Meter value={5} max={0} label="support-bot quota used" />);
    expect([(m.querySelector('.mtr-fill') as HTMLElement).style.width, m.getAttribute('aria-valuenow')]).toEqual(['0%', '0']);
  });

  it("takes its tone from the kit's status tones: green for passing and running, grey for off and none", async () => {
    const { rerender } = render(<Meter value={0.5} label="Cases passed" />);
    const fill = screen.getByRole('meter', { name: 'Cases passed' }).querySelector('.mtr-fill')!;
    const drawn = (tone: 'ok' | 'run' | 'warn' | 'fail' | 'off' | 'none') => {
      rerender(<Meter value={0.5} label="Cases passed" tone={tone} />);
      return fill.className;
    };
    expect((['ok', 'run', 'warn', 'fail', 'off', 'none'] as const).map(drawn))
      .toEqual(['mtr-fill ok', 'mtr-fill ok', 'mtr-fill warn', 'mtr-fill fail', 'mtr-fill', 'mtr-fill']);
    expect(await sheet()).toContain('.mtr-fill.ok{background:var(--green-dot)}');
  });

  it('draws grey, amber for a warning and red for failing, from the tokens, 6px high or 4px small', async () => {
    const css = await sheet();
    expect(css).toContain('.mtr{position:relative;display:block;height:6px;border-radius:99px;background:var(--track)}');
    expect(css).toContain('.mtr.sm{height:4px}');
    expect(css).toContain('.mtr-fill{position:absolute;left:0;top:0;bottom:0;border-radius:99px;background:var(--text-2)}');
    expect(css).toContain('.mtr-fill.warn{background:var(--amber-dot)}');
    expect(css).toContain('.mtr-fill.fail{background:var(--red-dot)}');
    expect(css).not.toMatch(/#[0-9a-f]{3,8}\b|rgb\(/i);
  });

  it('tints only the part past a mark: the fill is grey up to it and in the mark\'s tone from there', () => {
    const { rerender } = render(<Meter value={0.82} label="Budget used" mark={0.8} markTone="warn" ticks={[{ at: 0.8 }]} />);
    const m = screen.getByRole('meter', { name: 'Budget used' });
    const fills = () => [...m.querySelectorAll<HTMLElement>('.mtr-fill')].map((f) => [f.className, f.style.width]);
    // The whole share in amber, and over it the share up to the mark in the grey: one bar, one track.
    expect(fills()).toEqual([['mtr-fill warn', '82%'], ['mtr-fill', '80%']]);
    expect([m.getAttribute('aria-valuenow'), m.querySelectorAll('.mtr-tick').length]).toEqual(['82', 1]);
    // A fill that has not reached the mark is not tinted at all.
    rerender(<Meter value={0.5} label="Budget used" mark={0.8} markTone="warn" />);
    expect(fills()).toEqual([['mtr-fill', '50%']]);
    // Past its limit the bar is full, red from the mark on.
    rerender(<Meter value={1.3} label="Budget used" mark={0.8} markTone="fail" />);
    expect(fills()).toEqual([['mtr-fill fail', '100%'], ['mtr-fill', '80%']]);
    // A mark at nothing tints the whole fill, and the part before a mark keeps the bar's own tone.
    rerender(<Meter value={0.4} label="Budget used" mark={0} markTone="fail" />);
    expect(fills()).toEqual([['mtr-fill fail', '40%']]);
    rerender(<Meter value={0.9} label="Budget used" tone="ok" mark={0.5} markTone="warn" />);
    expect(fills()).toEqual([['mtr-fill warn', '90%'], ['mtr-fill ok', '50%']]);
    // A tone with no color of its own, or a mark with no tone, changes nothing.
    rerender(<Meter value={0.9} label="Budget used" mark={0.5} markTone="none" />);
    expect(fills()).toEqual([['mtr-fill', '90%']]);
    rerender(<Meter value={0.9} label="Budget used" mark={0.5} />);
    expect(fills()).toEqual([['mtr-fill', '90%']]);
  });
});
