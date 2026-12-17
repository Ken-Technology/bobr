// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/changes.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('change rows stylesheet', () => {
  it('draws Route after this change as a link on the meta line', () => {
    expect(css).toMatch(/\.rg \.chg \.rg-route-link\{padding:0;border:0;background:none;font-family:inherit;font-size:12\.5px;cursor:pointer\}/);
  });

  it('rings every actor badge, its glyph in the secondary text color, never violet', () => {
    expect(css).toMatch(/\.rg \.chg \.avatar\.who\{background:transparent;box-shadow:inset 0 0 0 1px var\(--line\);color:var\(--muted\)\}/);
    expect(css).not.toMatch(/violet/);
  });

  it('keeps a name in a change sentence whole unless it is longer than the line', () => {
    expect(css).toMatch(/\.rg \.chg \.what \.mono\{display:inline-block;max-width:100%\}/);
  });

  it("sets the catalog's link in the meta line's size", () => {
    expect(css).toMatch(/\.rg \.chg \.meta \.link\{font-size:inherit\}/);
  });

  it("turns a quiet button's word to the text color on focus, as on hover", () => {
    expect(css).toMatch(/\.rg \.chg \.btn\.gh:focus-visible\{color:var\(--text\)\}/);
  });
});
