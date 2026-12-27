// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheet, without its comments.
async function sheet(file = 'list.css'): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const phone = (css: string) => css.slice(css.lastIndexOf('@media (max-width:767px)'));

describe('list.css: a link of the page takes the text colour, and the links of the kit keep theirs', () => {
  it('leaves a button that is a link and the quiet link of an empty list to the kit, so a filled one keeps its label', async () => {
    const css = await sheet();
    // "Send a call" is a filled link: in the text colour its label would be the colour of its fill.
    const rule = css.match(/\.tl a(?::not\([^)]*\))+\{color:inherit;text-decoration:none\}/)?.[0] ?? '';
    expect(rule).toContain(':not(.btn)');
    expect(rule).toContain(':not(.qlink)');
  });
});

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

  it('keeps the failed step beside an open trace, on the name\'s line and cut with an ellipsis', async () => {
    const css = await sheet();
    // Where it is drawn, a long step name is cut: the chip never takes the name's room.
    expect(css).toMatch(/\.tl \.tl-why\{[^}]*flex:none;max-width:180px;overflow:hidden;text-overflow:ellipsis/);
    // Beside an open trace it is the one fact that made the row worth opening: no rule there takes it away.
    expect(css).not.toMatch(/\[data-peek\][^{}]*\.tl-why[^{}]*\{[^}]*display:none/);
    // It stays on the row's line: the name's cell is a row there too, never a column, and the name and the chip
    // both give way, so neither pushes the other out.
    expect(css).not.toMatch(/\[data-peek\][^{}]*\.tl-name[^{}]*\{[^}]*flex-direction:column/);
    expect(css).toContain('.tl .peek-layout[data-peek] .tl-name > a{flex:0 1 auto;max-width:100%}');
    expect(css).toContain('.tl .peek-layout[data-peek] .tl-why{flex:0 1 auto;min-width:56px;max-width:100%}');
    // So a failed row is one line, as high as any other: only a row with text matches is two.
    expect(css).not.toMatch(/\.dtbl-row:has\([^)]*\.tl-why[^)]*\) > td\{vertical-align:top/);
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] .dtbl-row:has(.tl-matches) > td{vertical-align:top;line-height:20px}');
    expect(css).toContain('.tl .peek-layout[data-peek] .dtbl[aria-label="Traces"] .dtbl-row:has(.tl-matches) > .dtbl-ic > *{margin-top:2px}');
  });

  it('a phone row keeps the failed step: it starts the second line, before the measures', async () => {
    const css = phone(await sheet());
    // The one fact that makes a row worth opening is not hidden on the smallest screen.
    expect(await sheet()).not.toMatch(/\.tl-why[^{}]*\{[^}]*display:none/);
    // The name's cell gives its parts to the row: the name stays the first line, beside the time, and the chip is
    // a part of the second, where it comes before the measures' cells. What does not fit wraps to a third line.
    expect(css).toContain('.tl .dtbl-row:has(.tl-why) > .dtbl-title,.tl .dtbl-row .tl-name:has(.tl-why){display:contents}');
    expect(css).toContain('.tl .dtbl-row .tl-name:has(.tl-why) > a{order:1;flex:1 1 0}');
    expect(css).toContain('.tl .dtbl-row .tl-why{order:4;max-width:100%}');
    // Text matches keep a line of their own, between the name and the measures.
    expect(css).toContain('.tl .dtbl-row:has(.tl-why) .tl-matches{order:3;flex-basis:100%;margin-top:0}');
    // What those orders mean is the table's: a wrapping row whose first line is 1 and 2, the break 3, the cells 4.
    const kit = await sheet('../../styles/datatable.css');
    expect(kit).toMatch(/\.dtbl \.dtbl-row\{[^}]*display:flex;flex-wrap:wrap/);
    expect(kit).toMatch(/\.dtbl \.dtbl-row > \.dtbl-title\{[^}]*order:1;flex:1 1 0/);
    expect(kit).toMatch(/\.dtbl \.dtbl-row > \.dtbl-aside\{order:2/);
    expect(kit).toMatch(/\.dtbl \.dtbl-row::before\{content:"";order:3;flex-basis:100%/);
    expect(kit).toMatch(/\.dtbl \.dtbl-row > th,\.dtbl \.dtbl-row > td\{[^}]*order:4/);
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

  it('keeps no look of its own for what the kit draws: the empty state, the toolbar beside a peek, a column on one line', async () => {
    const css = await sheet();
    expect(css).not.toMatch(/\.empty \.link|tl-peeking/);
    // The list's cells stay on one line because its columns say nowrap (the kit's dtbl-nw), not because a rule
    // here finds the table by its name.
    expect(css).not.toMatch(/\[aria-label="Traces"\] :is\(th,td\)\{white-space:nowrap\}/);
    expect(css).not.toMatch(/\[aria-label="Traces"\][^{]*\{white-space:nowrap/);
  });

  it('pulls nothing past the content column, and keeps no rule of the old table, cards, totals or text', async () => {
    const css = await sheet();
    expect(css).not.toMatch(/margin:[^;}]*-\d/);
    expect(css).not.toMatch(/tl-section|tl-table|tl-card|tl-totals|tl-text|tl-bar|tl-more|tl-wrap/);
  });
});
