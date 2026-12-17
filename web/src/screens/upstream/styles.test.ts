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

  it('stacks a rule choice, and each heading over its note, on a phone', () => {
    const phone = css.slice(css.indexOf('@media (max-width:640px)'));
    expect(phone).toMatch(/\.up \.up-rules \.seg\{display:flex;flex-direction:column;align-items:stretch;gap:2px;border-radius:10px;overflow:visible\}/);
    expect(phone).toMatch(/\.up \.up-rules \.seg button\{justify-content:flex-start;height:36px;padding:0 12px;border-radius:8px;white-space:normal;text-align:left\}/);
    expect(phone).toMatch(/\.up \.card-h\{flex-wrap:wrap\}/);
    expect(phone).toMatch(/\.up \.card-h > \.up-hint\{flex-basis:100%\}/);
  });

  it("keeps the vendors' switch and Check now at the right of their heading on a phone", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:640px)'));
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

  it('gives Last 30 days room for one or two lines, taken from When', () => {
    expect(css).toMatch(/\.up \.up-rules tbody th\{font-weight:500;width:28%\}/);
    expect(css).toMatch(/\.up \.up-rules \.up-n\{width:32%;font-size:13px\}/);
  });

  it("sets a vendor's own rule in the text color, heavier than one that follows the project", () => {
    expect(css).toMatch(/\.up \.up-own\{color:var\(--text\);font-weight:500\}/);
  });
});
