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

  it('sets the cost of a price change in the text color, under the sentence', () => {
    expect(css).toMatch(/\.ib \.ib-cost\{margin-top:3px;font-size:13px;font-weight:500;line-height:1\.5;color:var\(--text\)\}/);
  });

  it("wraps a row's buttons under its sentence on a phone, from the sentence's left edge, and leaves \"Select all\" to the table", () => {
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.ib \.ib-acts\{flex-wrap:wrap;justify-content:flex-start\}/);
    expect(phone).toMatch(/\.ib \.ib-list \.dtbl-ck ~ td:last-child\{padding-left:24px\}/);
    // The table names its header box itself (styles/datatable.css): a second "Select all" from this sheet stood beside it.
    expect(css).not.toContain('Select all');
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

  it("sets a count on the switch as the Budgets switch sets its own, and leaves a tab's count to the shell", () => {
    // One space before it, the label's size and weight, faint, and muted on the chip that is on (budgets.css, .bud-n).
    expect(css).toMatch(/\.ib \.ib-n\{color:var\(--faint\);font-variant-numeric:tabular-nums\}/);
    expect(css).toMatch(/\.ib \.seg button\.on \.ib-n\{color:var\(--muted\)\}/);
    expect(css).not.toMatch(/\.tab\b/);
  });

  it('writes why Apply is off over the docked bar, in the muted text of a note', () => {
    expect(css).toMatch(/\.ib \.ib-why\{flex:none;margin:0;padding:8px 20px;border-top:1px solid var\(--line\);font-size:13px;line-height:1\.5;color:var\(--muted\)\}/);
  });

  it("sets a row's last line, its group and time, muted under its details", () => {
    expect(css).toMatch(/\.ib \.ib-sub\{margin-top:2px;font-size:12\.5px;line-height:1\.5;color:var\(--muted\)\}/);
  });

  it('leaves inline links and hidden text to the kit', () => {
    expect(css).not.toMatch(/\.ib-unrouted (a|\.link|\.qlink)/);
    expect(css).not.toMatch(/clip-path|\.sr\b/);
  });

  it('starts every rule with a class of its own, or the dialog and the drawer its parts are drawn in', () => {
    const selectors = (css.match(/[^{}]+(?=\{)/g) ?? []).flatMap((s) => s.split(',')).map((s) => s.trim()).filter((s) => s && !s.startsWith('@'));
    expect(selectors.filter((s) => !/^(\.ib[ .{]|\.ib$|\.ib-next|\.dlg\.ib-fix |\.bulk-dr \.ib-)/.test(s))).toEqual([]);
    expect(css).not.toMatch(/\.(chip|si|tb|srch|fbld|fchip|lbody|toast|pop|hc)\b/);
  });
});
