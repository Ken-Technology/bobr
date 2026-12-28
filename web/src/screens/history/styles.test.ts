// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/history.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('history stylesheet', () => {
  it('leaves the toolbar, the table, the list body and the peek to the kit', () => {
    // Every rule sits under the screen's root and names a class of its own or a part it puts in a cell.
    const selectors = css.replace(/@media[^{]*\{/g, '').split('}').map((r) => r.split('{')[0].trim()).filter(Boolean).flatMap((s) => s.split(','));
    expect(selectors.filter((s) => !s.trim().startsWith('.hs'))).toEqual([]);
    expect(css).not.toMatch(/\.(tb|srch|lbody|dtbl-hd|dtbl-band|panel|pk-[a-z]+)\s*\{/);
    // The old cards and their rows are gone.
    expect(css).not.toMatch(/\.chg|\.rg\b|hs-(bar|lede|block|sub|set)\b/);
  });

  it('sets no color of its own: no violet, red, amber or green, only the text tokens and the code font', () => {
    expect(css).not.toMatch(/violet|--red|--amber|--green|#[0-9a-f]{3,8}\b/i);
    expect([...new Set([...css.matchAll(/var\((--[a-z-]+)\)/g)].map((m) => m[1]))].sort()).toEqual(['--line', '--muted']);
  });

  it("draws the actor's badge as a ring, never the kit's filled disc, which is the color of a selection", () => {
    expect(css).toMatch(/\.hs \.hs-by \.avatar\{width:20px;height:20px;font-size:9px;background:transparent;box-shadow:inset 0 0 0 1px var\(--line\);color:var\(--muted\)\}/);
  });

  it("gives a change's sentence the room its row has: each cell is cut at its column, never at a width of its own", () => {
    expect(css).toMatch(/\.hs \.hs-line\{display:-webkit-box;[^}]*-webkit-line-clamp:2;/);
    expect(css).toMatch(/\.hs \.hs-obj\{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap\}/);
    // The table is laid out by its columns' widths, and the sentence's column is the one with none: it gets the rest.
    expect(css).toMatch(/@media \(min-width:768px\)\{[\s\S]*\.hs \.peek-layout:not\(\[data-peek\]\) \.dtbl\{table-layout:fixed;min-width:940px\}/);
    expect(css.replace(/@media[\s\S]*/, '')).not.toMatch(/\.hs-(line|obj|by)[^{}]*\{[^}]*max-width:\d/);
  });

  it("leaves the icon's column to the kit: no width of its own, which kept the room of a tick box the list does not have", () => {
    // The kit's list puts a status that stands first at the list's edge, in 36px (styles/listbody.css), also in a
    // table laid out by its columns' widths, as this one is.
    expect(css.replace(/\/\*[\s\S]*?\*\//g, '')).not.toMatch(/\.dtbl-iccol/);
  });

  it("draws the fields a change changed with the kit's ChangeDiff: no diff rules of its own", () => {
    expect(css.replace(/\/\*[\s\S]*?\*\//g, '')).not.toMatch(/hs-diff|cdiff/);
  });

  it('lets the object and who made the change wrap in the peek', () => {
    expect(css).toMatch(/\.hs \.hs-by > span:last-child\{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap\}/);
    expect(css).toMatch(/\.hs \.hs-peek \.hs-obj,\.hs \.hs-peek \.hs-by > span:last-child\{overflow:visible;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it("keeps a phone row to two lines: the object and who made the change share the second, at the shell's 767px", () => {
    expect([...new Set([...css.matchAll(/@media \(([^)]*)\)/g)].map((m) => m[1]))]).toEqual(['min-width:768px', 'max-width:767px']);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.hs \.dtbl-row > td:has\(\.hs-obj\)\{flex:0 1 auto;max-width:60%\}/);
    expect(phone).toMatch(/\.hs \.dtbl-row > td:has\(\.hs-by\)\{flex:1 1 0\}/);
  });
});
