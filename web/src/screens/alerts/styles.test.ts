// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
let form = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/alerts.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  form = fs.readFileSync(`${dir}/alert-form.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('alerts stylesheet', () => {
  it('draws a scope as words on the line, with no box that could cut a descender', () => {
    // The kind is in the secondary tone; the name after it takes the row's own face and color.
    expect(css).toMatch(/\.al \.al-scope-k\{color:var\(--muted\)\}/);
    expect(css).toMatch(/\.al \.al-scope\{white-space:nowrap\}/);
    // The old chip cut its text in a block 22px high (al-where): no rule of it is left.
    expect(css).not.toMatch(/al-where/);
    // A filter as written is cut at its end only, on the line's own height.
    expect(css).toMatch(/\.al \.al-scope-f\{display:inline-block;max-width:240px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:bottom;line-height:inherit\}/);
    // In the opened alert it has the panel's width, and wraps.
    expect(css).toMatch(/\.al \.al-kv \.al-scope-f\{display:inline;max-width:none;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it('writes Muted as a plain word in the secondary tone', () => {
    expect(css).toMatch(/\.al \.al-muted\{font-size:12\.5px;font-weight:400;color:var\(--muted\);white-space:nowrap\}/);
    expect(css).not.toMatch(/\.al-muted\{[^}]*background/);
  });

  it('writes "Inbox only" as plain words in the secondary tone, with no outline', () => {
    expect(css).toMatch(/\.al \.al-inbox\{color:var\(--muted\);white-space:nowrap\}/);
  });

  it('gives the dashed step of the hour that still runs a dashed swatch: the line\'s color, or the secondary tone', () => {
    expect(css).toMatch(/\.al \.al-chart i\.al-step-k\{[^}]*background:repeating-linear-gradient\(90deg,var\(--c,var\(--muted\)\) 0 4px,transparent 4px 7px\)\}/);
  });

  it("gives the threshold's entry of the legend the dashed red swatch of its line", () => {
    expect(css).toMatch(/\.al \.al-chart i\.al-thr-k\{[^}]*background:repeating-linear-gradient\(90deg,var\(--series-fail\) 0 4px,transparent 4px 7px\)\}/);
  });

  it("restyles no part of the kit's charts or chips: the legend and the chips are drawn with the kit's classes as they are", () => {
    expect(css).not.toMatch(/\.(ch-[\w-]+|chip|chips)\b/);
  });

  it('folds the channels after the first into the "+1" chip only where the row has no room for them', () => {
    // Off by default: a wide window and a phone's row draw every channel.
    expect(css).toMatch(/\.al \.al-chans > \.al-rest\{display:none\}/);
    const fold = css.slice(css.indexOf('@media (min-width:768px) and (max-width:1359px)'));
    expect(fold).toMatch(/^@media \(min-width:768px\) and \(max-width:1359px\)\{\s*\.al \.al-chans > :nth-child\(n\+2\):not\(\.al-rest\)\{display:none\}\s*\.al \.al-chans > \.al-rest\{display:inline-flex\}\s*\}/);
  });

  it('lets the rule give way from the phone\'s width up to 1359px, so the table is never wider than its page', () => {
    // A table reads a cell with max-width 0 as needing no room: the rule takes what the other columns leave.
    const narrow = css.split('@media (min-width:768px) and (max-width:1359px){').slice(1).map((x) => x.split('@media')[0]).join('');
    expect(narrow).toMatch(/\.al \.peek-list td:has\(> \.dtbl-cut\)\{width:100%;min-width:180px;max-width:0\}/);
  });

  it('on a phone ends the scope\'s line with the value, and gives the rule and the channels a line of their own', () => {
    const phone = css.split('@media (max-width:767px){')[1].split('@media')[0];
    expect(phone).toMatch(/\.al \.peek-list td:has\(> \.dtbl-cut\)\{flex:0 0 100%\}/);
    // The scope grows, so the value after it ends at the row's right edge.
    expect(phone).toMatch(/\.al \.peek-list td:has\(\.al-scope\)\{flex:1 1 auto;min-width:148px\}/);
    // The channels ask for more than a scope of that least width leaves, so they never join its line, and for no
    // more than a value before them does.
    expect(phone).toMatch(/\.al \.peek-list td:has\(\.al-tells\)\{flex:1 1 calc\(100% - 140px\)\}/);
  });

  it('ends every value of the list on one edge: the note first, then the chip', () => {
    expect(css).toMatch(/\.al \.al-value\{display:inline-flex;align-items:center;gap:6px;white-space:nowrap;vertical-align:middle\}/);
    // The note keeps no margin of its own that would push the chip off the edge.
    expect(css).not.toMatch(/\.al \.al-sub\{[^}]*margin/);
  });

  it('puts mute and disable at the end of the line that says the state, and the last change on one line that wraps whole', () => {
    expect(css).toMatch(/\.al \.al-acts-top\{margin-left:auto\}/);
    expect(css).toMatch(/\.al \.al-change\{[^}]*white-space:nowrap\}/);
    expect(css).toMatch(/\.al \.al-last\{display:inline-flex;flex-wrap:wrap;[^}]*\}/);
  });

  it('leaves "Custom rule" to the kit, which gives it the border of the templates: no rule here names a card', () => {
    expect(form).not.toMatch(/\.(tcard|tpl)\b/);
    expect(form).not.toContain('aria-labelledby');
  });

  it('keeps the rule on one line beside the preview: selects as wide as their choice, the window one joined field', () => {
    expect(form).toMatch(/\.al \.al-sent \.sel-in\{flex:none;width:calc\(var\(--al-w,8\) \* 1ch \+ 28px\);/);
    expect(form).toMatch(/\.al \.al-span > \.sel-in\{margin-left:-1px;border-radius:0 8px 8px 0\}/);
    // A change is a percent, in a field as wide as any percent's: no rule widens it for words after the number.
    expect(form).not.toContain('data-unit="change"');
    // The sentence's words are the size of its fields' text.
    expect(form).toMatch(/\.al \.al-sent\{[^}]*font-size:13px\}/);
    // A phone's letters are larger: there a select is as wide as its options.
    const phone = form.slice(form.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.al \.al-sent \.sel-in\{width:auto\}/);
  });

  it('breaks the rule on a phone after the comparison, so the value and the window share the second line', () => {
    const phone = form.slice(form.indexOf('@media (max-width:767px)'));
    // The words before the comparison and its select take the first line whole: the window is never alone under it.
    expect(phone).toContain('.al .al-cond > .al-grp{flex:0 0 100%}');
    expect(form.slice(0, form.indexOf('@media (max-width:767px)'))).not.toContain('.al .al-cond > .al-grp');
  });

  it("leaves the Metric switch on a phone to the kit, which keeps it one row that scrolls sideways: no grid of its own", () => {
    expect(form).not.toMatch(/\.al \.al-metric\{[^}]*display:grid/);
    expect(form).not.toContain('grid-template-columns:repeat(3');
  });

  it('colors with the tokens only', () => {
    expect(css).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(/);
    expect(form).not.toMatch(/#[0-9a-fA-F]{3,8}\b|rgba?\(/);
  });
});
