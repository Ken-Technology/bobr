// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/upstream.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('upstream stylesheet', () => {
  it('leaves inline links to the kit', () => {
    expect(css).not.toMatch(/\.up-foot a\{/);
    expect(css).toMatch(/\.up \.up-foot \.link\{font-size:inherit\}/);
  });

  it("sets the intro in the size of every page's intro, 13px", () => {
    expect(css).toMatch(/\.up \.up-lede\{margin:0;font-size:13px;color:var\(--muted\);max-width:72ch;line-height:1\.5\}/);
  });

  it('writes the counts of the last 30 days as links in the weight of their line, and breaks no link inside itself', () => {
    // The kit's inline link is heavier than its sentence; a row of three counts read as three bold words.
    expect(css).toMatch(/\.up \.up-rules-t \.up-n \.link\{font-size:inherit;font-weight:400\}/);
    // "1 closed by bobr" wraps as a whole, before or after it: never between its words.
    expect(css).toMatch(/\.up \.up-n \.link,\.up \.up-foot \.link\{white-space:nowrap\}/);
  });

  it('switches to its phone layout where the shell does, at 767px, and nowhere else', () => {
    expect(css.match(/@media \(max-width:\d+px\)/g)).toEqual(['@media (max-width:767px)', '@media (max-width:767px)']);
    expect(css).not.toMatch(/640px/);
  });

  it('stacks a rule choice, and each heading over its note, on a phone', () => {
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.up \.up-rules-t \.dtbl-row > td:has\(\.seg\)\{flex:1 0 100%\}/);
    expect(phone).toMatch(/\.up \.up-rules-t \.seg\{display:flex;flex-direction:column;align-items:stretch;gap:2px;border-radius:10px;overflow:visible\}/);
    expect(phone).toMatch(/\.up \.up-rules-t \.seg button\{justify-content:flex-start;height:36px;padding:0 12px;border-radius:8px;white-space:normal;text-align:left\}/);
    expect(phone).toMatch(/\.up \.card-h\{flex-wrap:wrap\}/);
    expect(phone).toMatch(/\.up \.card-h > \.up-hint\{flex-basis:100%\}/);
    // The retirement row's "Not counted" says nothing on a phone.
    expect(phone).toMatch(/\.up \.up-rules-t \.dtbl-row > td:has\(\.up-skip\)\{display:none\}/);
  });

  it("keeps the vendors' switch and Check now at the right of their heading on a phone", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.up \.up-h\{align-items:flex-start\}/);
    expect(phone).toMatch(/\.up \.up-hl\{flex-direction:column;align-items:flex-start;gap:2px\}/);
    expect(phone).toMatch(/\.up \.up-ends\{display:flex;gap:8px\}/);
  });

  it('fixes the column widths of "Where bobr looks" on a wide screen, so both tables share one grid', () => {
    // The grid's fixed columns take 732px: from 1200px wide the details column keeps at least 176px of the card.
    expect(css).toMatch(/@media \(min-width:1200px\)\{\.up \.up-src \.dtbl\{table-layout:fixed\}\}/);
    expect(css).not.toMatch(/@media \(min-width:768px\)\{\.up \.up-src \.dtbl\{table-layout:fixed\}\}/);
    // A narrower window sizes each table by its words, so the details column never shrinks to nothing under its
    // neighbours and the table never scrolls sideways.
    expect(css).toMatch(/@media \(min-width:768px\) and \(max-width:1199px\)\{\.up \.up-src \.dtbl col\{width:auto !important\}\}/);
    // Check now is wider than its column's padded box: it keeps to the right edge, as the heading's does.
    expect(css).toMatch(/@media \(min-width:768px\)\{\.up \.up-src \.dtbl td\.r > \.dtbl-v\{display:flex;justify-content:flex-end\}\}/);
  });

  it("draws the project's rules with the kit's table: no table rules of its own", () => {
    expect(css).not.toMatch(/\.up-rules[ {,]|\.up-wrap|\.up-lbl|border-collapse/);
    expect(css).toMatch(/\.up \.up-rules-t \.up-when\{font-weight:500;white-space:normal\}/);
  });

  it("sets a vendor's own rule in the text color, heavier than one that follows the project", () => {
    expect(css).toMatch(/\.up \.up-own\{color:var\(--text\);font-weight:500\}/);
  });
});
