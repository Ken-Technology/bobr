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

  it("keeps tabular figures in a row's time, as the kit sets them", () => {
    const rules = css.match(/[^{}]+\{[^}]*\}/g) ?? [];
    expect(rules.filter((r) => r.includes('ib-when') && /font-(variant-numeric|feature-settings)/.test(r))).toEqual([]);
  });

  it('colors only the names that are not links, so a link keeps the app\'s link look', () => {
    expect(css).toMatch(/\.ib \.ib-meta \.mono\{font-size:11\.8px\}/);
    expect(css).toMatch(/\.ib \.ib-meta \.mono:not\(\.ent\)\{color:var\(--text-2\)\}/);
    expect(css).toMatch(/\.ib \.ib-names\{color:var\(--text-2\)\}/);
    expect(css).not.toMatch(/\.ent\s*[,{]/); // no rule styles a link itself
  });

  it("makes a row's sentence its one heavier line, and the cost under it regular", () => {
    // The sentence is the headline. The line under it was the heavier one and read first.
    expect(css).toMatch(/\.ib \.ib-title\{color:var\(--text\);font-weight:500;line-height:1\.5;overflow-wrap:anywhere\}/);
    expect(css).toMatch(/\.ib \.ib-cost\{margin-top:3px;font-size:13px;font-weight:400;line-height:1\.5;color:var\(--text-2\)\}/);
    const rules = css.match(/[^{}]+\{[^}]*\}/g) ?? [];
    const heavy = rules.filter((r) => /\.ib \.ib-(cost|meta|marks|sub|k|names)\b/.test(r) && /font-weight:(5|6|7)00/.test(r));
    expect(heavy).toEqual([]);
  });

  it("wraps a row's buttons under its sentence on a phone, from the sentence's left edge, and leaves \"Select all\" to the table", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-acts\{flex-wrap:wrap;justify-content:flex-start\}/);
    expect(phone).toMatch(/\.ib \.ib-list \.dtbl-ck ~ td:last-child\{padding-left:24px\}/);
    // The table names its header box itself (styles/datatable.css): a second "Select all" from this sheet stood beside it.
    expect(css).not.toContain('Select all');
  });

  it('keeps three buttons on one line of a phone: closer, narrower, and the last one ending at the row\'s edge', () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-acts:has\(> :nth-child\(3\)\)\{gap:4px\}/);
    expect(phone).toMatch(/\.ib \.ib-acts:has\(> :nth-child\(3\)\) > \*\{padding-inline:8px\}/);
    expect(phone).toMatch(/\.ib \.ib-acts > :nth-child\(3\):last-child\{margin-right:-8px\}/);
  });

  it("lines a row's mark, buttons and tick box up with its first line on a wide screen", () => {
    const wide = css.slice(css.indexOf('@media (min-width:768px)'), css.lastIndexOf('@media (max-width:767px)'));
    expect(wide).toMatch(/\.ib \.ib-list \.dtbl-row > th,\.ib \.ib-list \.dtbl-row > td\{vertical-align:top;padding-top:10px;padding-bottom:10px\}/);
    expect(wide).toMatch(/\.ib \.ib-list \.dtbl-row > \.dtbl-ic\{padding-top:12px\}/);
    expect(wide).toMatch(/\.ib \.ib-list \.dtbl-row \.ib-acts\{margin-top:-4px\}/);
    expect(wide).toMatch(/\.ib \.ib-list \.dtbl-row > \.dtbl-ck input\{margin-top:3px\}/);
  });

  it('repaints no button: a box that asks for outlines gets outline buttons from its actions', () => {
    expect(css).not.toMatch(/\.btn\b/);
    expect(css).not.toContain('ib-outline');
  });

  it("leaves a count on the switch to the kit (Segmented's count), and a tab's count to the shell", () => {
    expect(css).not.toMatch(/\.ib-n\b|\.seg\b/);
    expect(css).not.toMatch(/\.tab\b/);
  });

  it("leaves why Apply is off to the kit's bar, which says it in words under its buttons", () => {
    expect(css).not.toMatch(/\.ib-why\b|\.bulk-why\b|\.bulk-bar\b/);
  });

  it("sets a row's last line, its group and time, muted under its details", () => {
    expect(css).toMatch(/\.ib \.ib-sub\{margin-top:2px;font-size:12\.5px;line-height:1\.5;color:var\(--muted\)\}/);
  });

  it('leaves inline links and hidden text to the kit', () => {
    expect(css).not.toMatch(/\.ib-unrouted (a|\.link|\.qlink)/);
    expect(css).not.toMatch(/clip-path|\.sr\b/);
  });

  it('cuts no label on a phone: its three tabs fit the screen, and the groups wrap in the Filters sheet', async () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib header\.hdr \.hdr-bar > \.sec-tabs\{gap:10px;padding-right:6px\}/);
    // The sheet is the kit's toolbar's, and a switch wraps in every sheet (styles/sheet.css): no rule of the inbox's.
    expect(css).not.toContain('ib-fs');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    expect(fs.readFileSync(`${dir}/../../styles/sheet.css`, 'utf8')).toContain('.sht .seg{flex:0 1 auto;flex-wrap:wrap;min-width:0;max-width:100%;border-radius:16px;overflow:visible}');
  });

  it('starts every rule with a class of its own, or the dialog and the drawer its parts are drawn in', () => {
    const selectors = (css.match(/[^{}]+(?=\{)/g) ?? []).flatMap((s) => s.split(',')).map((s) => s.trim()).filter((s) => s && !s.startsWith('@'));
    expect(selectors.filter((s) => !/^(\.ib[ .{]|\.ib$|\.ib-next|\.dlg\.ib-fix |\.bulk-dr \.ib-)/.test(s))).toEqual([]);
    expect(css).not.toMatch(/\.(chip|si|tb|srch|fbld|fchip|lbody|toast|pop|hc)\b/);
  });
});
