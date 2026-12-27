// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet, without its comments.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/list.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const phone = (css: string) => css.slice(css.lastIndexOf('@media (max-width:767px)'));

describe('list.css: what the trace list puts in a cell stays inside it', () => {
  it('cuts a long name with an ellipsis, so it cannot push the other columns off the screen', async () => {
    const css = await sheet();
    expect(css).toContain('.tl .tl-name > a{min-width:0;max-width:320px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}');
    // On a phone the name has the room the time leaves.
    expect(phone(css)).toContain('.tl .tl-name > a{max-width:100%}');
  });

  it('never draws a match chip wider than its row: the step name is cut inside the chip, the side stays whole', async () => {
    const css = await sheet();
    expect(css).toContain('.tl .tl-matches a{display:inline-flex;min-width:0;max-width:100%}');
    expect(css).toContain('.tl .tl-m{flex:0 1 auto;min-width:0;max-width:100%}');
    expect(css).toContain('.tl .tl-m-n{min-width:0;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.tl .tl-m-s{flex:none}');
    // A phone has no 440px to give: the chips have the row's width.
    expect(phone(css)).toContain('.tl .tl-matches{max-width:100%}');
  });

  it('keeps the failed step beside an open trace, under the name; only a phone row leaves it out', async () => {
    const css = await sheet();
    // Where it is drawn, a long step name is cut: the chip never takes the name's room.
    expect(css).toMatch(/\.tl \.tl-why\{[^}]*flex:none;max-width:180px;overflow:hidden;text-overflow:ellipsis/);
    // Beside an open trace it is the one fact that made the row worth opening: no rule there takes it away.
    expect(css).not.toMatch(/\[data-peek\][^{}]*\.tl-why[^{}]*\{[^}]*display:none/);
    // It goes under the name, so the name keeps the whole line, and neither is wider than the column.
    expect(css).toContain('.tl .peek-layout[data-peek] .tl-name{flex-direction:column;align-items:flex-start;gap:3px}');
    expect(css).toContain('.tl .peek-layout[data-peek] :is(.tl-name > a,.tl-why){max-width:100%}');
    expect(phone(css)).toContain('.tl .tl-why{display:none}');
    // The row is then two lines, as one with text matches is: the status mark and the time stay on the first,
    // beside the name.
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] .dtbl-row:has(.tl-why,.tl-matches) > td{vertical-align:top;line-height:20px}');
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] .dtbl-row:has(.tl-why,.tl-matches) > .dtbl-ic > *{margin-top:2px}');
  });

  it('beside an open trace Started is a small time at the right, so the name has the room', async () => {
    const css = await sheet();
    const from = css.indexOf('@media (min-width:768px){\n');
    const wide = css.slice(from, css.indexOf('\n}', from));
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] :is(th,td):has(.tl-at){padding-left:2px;padding-right:12px;text-align:right}');
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] td:has(.tl-at){font-size:12px}');
    // Only on a wide screen: a phone has no list beside its trace.
    expect(wide).toContain(':has(.tl-at){padding-left:2px');
  });

  it('keeps no look of its own for what the kit draws: the empty state, the toolbar beside a peek', async () => {
    const css = await sheet();
    expect(css).not.toMatch(/\.empty \.link|tl-peeking/);
  });

  it('pulls nothing past the content column, and keeps no rule of the old table, cards, totals or text', async () => {
    const css = await sheet();
    expect(css).not.toMatch(/margin:[^;}]*-\d/);
    expect(css).not.toMatch(/tl-section|tl-table|tl-card|tl-totals|tl-text|tl-bar|tl-more|tl-wrap/);
  });
});
