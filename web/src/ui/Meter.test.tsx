// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { Meter, MeterKey } from './Meter';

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

  it('shows how far past its limit a bar is when asked (limit): the bar is all that was used, and the limit a mark in it', () => {
    const { rerender } = render(<Meter value={1.3} label="metered-op used" limit="7 calls" ticks={[{ at: 0.5, title: 'Alerts at 50% of the limit' }, { at: 0.8 }]} />);
    const meter = screen.getByRole('meter', { name: 'metered-op used' });
    // The bar is still full, and stands for the 130% that was used: the limit's mark is as far in from the end as
    // the budget is over, and the alert marks move in with it.
    expect(meter.querySelector<HTMLElement>('.mtr-fill')!.style.width).toBe('100%');
    const cap = meter.querySelector<HTMLElement>('.mtr-cap')!;
    expect([Math.round(parseFloat(cap.style.left)), cap.title]).toEqual([77, 'The limit, 7 calls']);
    expect([...meter.querySelectorAll<HTMLElement>('.mtr-tick')].map((t) => Math.round(parseFloat(t.style.left)))).toEqual([38, 62]);
    // A screen reader is told the real share, as always.
    expect([meter.getAttribute('aria-valuenow'), meter.getAttribute('aria-valuetext')]).toEqual(['130', '130%']);
    // limit alone, with no words for it, names the mark plainly.
    rerender(<Meter value={1.03} label="metered-op used" limit />);
    expect([Math.round(parseFloat(meter.querySelector<HTMLElement>('.mtr-cap')!.style.left)), meter.querySelector<HTMLElement>('.mtr-cap')!.title]).toEqual([97, 'The limit']);
    // At the limit or under it the end of the bar is the limit: no mark, and the ticks where they always were.
    rerender(<Meter value={1} label="metered-op used" limit="7 calls" ticks={[{ at: 0.5 }]} />);
    expect(meter.querySelector('.mtr-cap')).toBeNull();
    expect(meter.querySelector<HTMLElement>('.mtr-tick')!.style.left).toBe('50%');
    // Past four times the limit the bar grows no further: the mark stays a quarter in.
    rerender(<Meter value={9} label="metered-op used" limit />);
    expect(meter.querySelector<HTMLElement>('.mtr-cap')!.style.left).toBe('25%');
  });

  it('keeps a bar past its limit plain without limit: full, no mark, the ticks where they were', () => {
    render(<Meter value={1.3} label="ci-bot quota used" ticks={[{ at: 0.8 }]} />);
    const meter = screen.getByRole('meter', { name: 'ci-bot quota used' });
    expect(meter.querySelector('.mtr-cap')).toBeNull();
    expect(meter.querySelector<HTMLElement>('.mtr-tick')!.style.left).toBe('80%');
  });

  it('tints past a mark on a bar past its limit as it does under it: the mark moves in with the bar', () => {
    render(<Meter value={1.25} label="tenant-b cap used" limit mark={0.8} markTone="fail" />);
    const fills = [...screen.getByRole('meter', { name: 'tenant-b cap used' }).querySelectorAll<HTMLElement>('.mtr-fill')];
    expect(fills.map((f) => [f.className, f.style.width])).toEqual([['mtr-fill fail', '100%'], ['mtr-fill', '64%']]);
  });

  it('gives a tick that says what it marks a wider target for a pointer, and the limit\'s mark too', async () => {
    const css = await sheet();
    // A tick is 1.5px wide: its tooltip is reached from 12px around it, 20px high, with no element of its own.
    expect(css).toContain('.mtr-tick[title]::after,.mtr-cap::after{content:"";position:absolute;top:-4px;bottom:-4px;left:-5px;right:-5px}');
    // The limit's mark is the text's own color, a little taller and wider than a tick, so it reads on any fill.
    expect(css).toContain('.mtr-cap{position:absolute;top:-4px;bottom:-4px;width:2px;margin-left:-1px;border-radius:1px;background:var(--text)}');
  });

  it('has a key to its marks, for a header or a page to show once: a thin tick is an alert, the thick one the limit', async () => {
    const { container, rerender } = render(<MeterKey />);
    const key = container.querySelector('.mtr-key')!;
    // The key explains shapes to an eye: a screen reader has each bar's share in words and each mark's tooltip.
    expect(key.getAttribute('aria-hidden')).toBe('true');
    expect([...key.children].map((c) => [c.tagName, c.className, c.getAttribute('data-word')])).toEqual([['I', 'mtr-ka', 'alert'], ['I', 'mtr-kl', 'limit']]);
    // Its words are drawn by the stylesheet, so a header that holds the key still reads as its own word alone.
    expect(key.textContent).toBe('');
    const css = await sheet();
    expect(css).toContain('.mtr-key > i::after{content:attr(data-word)}');
    // The marks of the key are the bar's: the tick's width and strength, and the limit's.
    expect(css).toContain('.mtr-ka::before{width:1.5px;height:12px;opacity:.45}');
    expect(css).toContain('.mtr-kl::before{width:2px;height:14px}');
    // A caller words a mark its own way, or leaves one out; a class of its own is kept.
    rerender(<MeterKey alert="alert at 80%" limit={false} className="mine" />);
    const own = container.querySelector('.mtr-key')!;
    expect(own.className).toBe('mtr-key mine');
    expect([...own.children].map((c) => c.getAttribute('data-word'))).toEqual(['alert at 80%']);
    // A table writes a column's header before a phone card's value too: the key is the head's alone.
    expect(css).toContain('.dtbl-lbl .mtr-key{display:none}');
  });
});
