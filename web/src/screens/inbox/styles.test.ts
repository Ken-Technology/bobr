// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/inbox.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('inbox stylesheet', () => {
  it('sets sentences in proportional figures, so a hyphen or a digit takes its own width', () => {
    expect(css).toMatch(/\.ib \.ib-title,\.ib \.ib-meta,\.ib \.ib-cost,\.ib \.ib-unrouted\{font-variant-numeric:normal;font-feature-settings:"cv11" 1\}/);
  });

  it('keeps tabular figures in the When column, which lines its times up', () => {
    const rules = css.match(/[^{}]+\{[^}]*\}/g) ?? [];
    expect(rules.filter((r) => r.includes('ib-when') && /font-(variant-numeric|feature-settings)/.test(r))).toEqual([]);
  });

  it('colors only the names that are not links, so a link keeps the app\'s link look', () => {
    expect(css).toMatch(/\.ib \.ib-meta \.mono\{font-size:11\.8px\}/);
    expect(css).toMatch(/\.ib \.ib-meta \.mono:not\(\.ent\)\{color:var\(--text-2\)\}/);
    expect(css).toMatch(/\.ib \.ib-names\{color:var\(--text-2\)\}/);
    expect(css).not.toMatch(/\.ent\s*[,{]/); // no rule styles a link itself
  });

  it('draws a failing pill in the red of an error, on the kit\'s neutral pill', () => {
    expect(css).toMatch(/\.ib \.pill\.ib-red\{background:var\(--red-bg\);color:var\(--red\)\}/);
  });

  it('sets the cost of a price change in the text color, under the sentence', () => {
    expect(css).toMatch(/\.ib \.ib-cost\{margin-top:3px;font-size:13px;font-weight:500;line-height:1\.5;color:var\(--text\)\}/);
  });

  it("puts a row's buttons on one line under its sentence on a phone, with no Action label, and leaves \"Select all\" to the table", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-card \.dtbl-row > td:last-child\{display:block;margin-top:6px\}/);
    expect(phone).toMatch(/\.ib \.ib-card \.dtbl-row > td:last-child > \.dtbl-lbl\{display:none\}/);
    expect(phone).toMatch(/\.ib \.ib-acts\{flex-wrap:wrap;justify-content:flex-start;gap:8px 12px\}/);
    expect(phone).toMatch(/\.ib \.ib-acts \.btn\.gh\{padding-left:0;padding-right:0\}/);
    // The table names its header box itself (styles/datatable.css): a second "Select all" from this sheet stood beside it.
    expect(css).not.toContain('Select all');
  });

  it("lines a row's When, buttons and tick box up with its first line on a wide screen", () => {
    const wide = css.slice(css.indexOf('@media (min-width:768px)'));
    expect(wide).toMatch(/\.ib \.ib-card \.dtbl-row > th,\.ib \.ib-card \.dtbl-row > td\{vertical-align:top;padding-top:10px;padding-bottom:10px\}/);
    expect(wide).toMatch(/\.ib \.ib-card \.dtbl-row \.ib-acts\{margin-top:-4px\}/);
    expect(wide).toMatch(/\.ib \.ib-card \.dtbl-row > \.dtbl-ck input\{margin-top:3px\}/);
  });

  it('puts the kind menu at the end of the chip row, under it on a phone', () => {
    expect(css).toMatch(/\.ib \.ib-kf\{display:flex;align-items:center;gap:8px;margin-left:auto;font-size:12\.5px;color:var\(--muted\)\}/);
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-kf\{margin-left:0;width:100%\}/);
  });

  it('floats the time to the top right of a row on a phone, and pushes Dismiss to the end of the buttons', () => {
    expect(css).toMatch(/\.ib \.ib-at\{float:right;margin-left:12px;line-height:21px\}/);
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-acts > \.btn\.gh:not\(:first-child\)\{margin-left:auto\}/);
  });

  it('leaves inline links to the kit', () => {
    expect(css).not.toMatch(/\.ib-unrouted a\{/);
    expect(css).toMatch(/\.ib \.ib-unrouted \.link\{font-size:inherit\}/);
  });
});
