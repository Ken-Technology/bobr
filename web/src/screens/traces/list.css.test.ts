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

  it('leaves the failed step out where the row has no room for it: beside an open trace, and on a phone', async () => {
    const css = await sheet();
    // Where it is drawn, a long step name is cut: the chip never takes the name's room.
    expect(css).toMatch(/\.tl \.tl-why\{[^}]*flex:none;max-width:180px;overflow:hidden;text-overflow:ellipsis/);
    expect(css).toContain('.tl .peek-layout[data-peek] .tl-why{display:none}');
    expect(phone(css)).toContain('.tl .tl-why{display:none}');
  });

  it('keeps no look of its own for what the kit draws: the empty state, the toolbar beside a peek', async () => {
    const css = await sheet();
    expect(css).not.toMatch(/\.empty \.link|tl-peeking/);
  });
});
