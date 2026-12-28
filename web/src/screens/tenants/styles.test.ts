// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/tenants.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('tenants stylesheet', () => {
  const phone = () => css.slice(css.indexOf('@media (max-width:767px)'));

  it("leaves the second line of a key's and a pick's phone row to the kit (DataTable's twoLine)", () => {
    // A key has no page of its own: its last error, its mode and its buttons are read here or nowhere. The
    // tables ask the kit for the second line, and the sheet has no rule of its own for a table's row.
    expect(css).not.toMatch(/tn-rows2/);
    expect(css).not.toMatch(/\.dtbl/);
    expect(phone()).not.toMatch(/dtbl-row|dtbl-aside|dtbl-lbl/);
  });

  it('writes the kind of thing a pick or an override applies to in grey words, as the Budgets list writes a scope', async () => {
    expect(css).toContain('.tn .tn-k{font-size:12.5px;color:var(--muted)}');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    expect(fs.readFileSync(`${dir}/../budgets/budgets.css`, 'utf8')).toContain('.bud .bud-k{font-size:12.5px;color:var(--muted)}');
  });

  it('gives the quota tile twice a figure\'s width only when it holds a quota, and styles the row by its own class', () => {
    // Five even tiles; the fifth is wide only around a quota's line, not around the one word "None".
    expect(css).toMatch(/\.tn \.tn-tiles\{grid-template-columns:repeat\(5,minmax\(0,1fr\)\)\}/);
    expect(css).toMatch(/@media \(min-width:1100px\)\{\s*\.tn \.tn-tiles:has\(> \.tn-quota\)\{grid-template-columns:repeat\(4,minmax\(0,1fr\)\) minmax\(0,2fr\)\}/);
    // The row of tiles is the kit's (cards.css): this sheet names its own class on it.
    expect(css).not.toMatch(/\.tiles[\s{,.:>]/);
  });

  it('writes why a mark is red or amber as an alert writes "Muted": the same size, weight and tone', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const muted = /\.al \.al-muted(\{[^}]*\})/.exec(fs.readFileSync(`${dir}/../alerts/alerts.css`, 'utf8'))![1];
    expect(/\.tn \.tn-why(\{[^}]*\})/.exec(css)![1]).toBe(muted);
  });

  it('colors nothing itself and names no kit mark or chip', () => {
    expect(css).not.toMatch(/var\(--(red|amber|green|violet)/);
    expect(css).not.toMatch(/\.(si|si-w|chip)[\s{,.:>]/);
  });
});
