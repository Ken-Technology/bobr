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

  it('colors nothing itself and names no kit mark or chip', () => {
    expect(css).not.toMatch(/var\(--(red|amber|green|violet)/);
    expect(css).not.toMatch(/\.(si|si-w|chip)[\s{,.:>]/);
  });
});
