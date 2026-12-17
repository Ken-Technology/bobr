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

  it('sets the cost of a price change in the text color, under the sentence', () => {
    expect(css).toMatch(/\.ib \.ib-cost\{margin-top:3px;font-size:13px;font-weight:500;line-height:1\.5;color:var\(--text\)\}/);
  });

  it("puts a row's buttons on one line under its sentence on a phone, with no Action label, and names the tick-all box", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-card \.dtbl-row > td:last-child\{display:block;margin-top:6px\}/);
    expect(phone).toMatch(/\.ib \.ib-card \.dtbl-row > td:last-child > \.dtbl-lbl\{display:none\}/);
    expect(phone).toMatch(/\.ib \.ib-acts\{flex-wrap:wrap;justify-content:flex-start;gap:8px\}/);
    expect(phone).toMatch(/\.ib \.ib-card \.dtbl-hd::after\{content:"Select all";font-size:12\.5px;color:var\(--muted\)\}/);
  });

  it('leaves inline links to the kit', () => {
    expect(css).not.toMatch(/\.ib-unrouted a\{/);
    expect(css).toMatch(/\.ib \.ib-unrouted \.link\{font-size:inherit\}/);
  });
});
