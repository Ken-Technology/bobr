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

  it("keeps the second line of a key's and a pick's phone row, which the kit's brief table would drop", () => {
    // A key has no page of its own: its last error, its mode and its buttons are read here or nowhere. So the
    // row wraps again, its cells come back after the break, and each says its label.
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-row\{flex-wrap:wrap;min-height:0;padding:11px 16px 12px;gap:6px 8px\}/);
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-row::before\{display:block\}/);
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-row > td\{order:4\}/);
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-row > \.dtbl-aside\{order:2;color:var\(--muted\);font-size:12\.5px\}/);
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-row:has\(\.dtbl-after\) > td:not\(\.dtbl-ic\):not\(\.dtbl-aside\):not\(\.dtbl-nil\)\{display:inline-flex\}/);
    expect(phone()).toMatch(/\.tn \.tn-rows2 \.dtbl\.brief \.dtbl-named > \.dtbl-lbl\{position:static;width:auto;height:auto;overflow:visible;clip-path:none\}/);
    // Only on a phone: a wide brief table is the kit's as it is.
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).not.toMatch(/tn-rows2/);
  });

  it('colors nothing itself and names no kit mark or chip', () => {
    expect(css).not.toMatch(/var\(--(red|amber|green|violet)/);
    expect(css).not.toMatch(/\.(si|si-w|chip)[\s{,.:>]/);
  });
});
