// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/review.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('review stylesheet', () => {
  const wide = () => css.slice(css.indexOf('@media (min-width:768px)'), css.indexOf('@media (max-width:767px)'));
  const phone = () => css.slice(css.indexOf('@media (max-width:767px)'));

  it('draws a row as the inbox draws an item: a regular sentence, muted lines, the buttons in a column of one width at the right end', () => {
    expect(css).toMatch(/\.rv \.rv-what\{min-width:0;font-weight:400\}/);
    expect(css).toMatch(/\.rv \.rv-sentence\{color:var\(--text\);line-height:1\.5;overflow-wrap:anywhere\}/);
    expect(css).toMatch(/\.rv \.rv-sub\{margin-top:2px;font-size:12\.5px;line-height:1\.5;color:var\(--muted\);overflow-wrap:anywhere\}/);
    expect(css).toMatch(/\.rv \.rv-acts\{display:flex;gap:6px;justify-content:flex-start;white-space:nowrap\}/);
    // No grid of its own, no pill and no color of its own: the table lays the row out and the kit colors it.
    expect(css).not.toMatch(/grid-template-columns:128px/);
    expect(css).not.toMatch(/rv-kind|rv-red|rv-err|rv-item|rv-btns/);
    expect(css).not.toMatch(/var\(--(red|amber|green|violet)/);
  });

  it('sets sentences and their lines in proportional figures, so a hyphen takes its own width', () => {
    expect(css).toMatch(/\.rv \.rv-sentence,\.rv \.rv-line,\.rv \.rv-sub\{font-variant-numeric:normal;font-feature-settings:"cv11" 1\}/);
  });

  it('keeps an id in a row\'s text whole: it wraps as one piece, never at its hyphen', () => {
    // "nimbus/cirrus-" / "1" on a phone: a hyphen is a place a line may break. An inline block goes to the next line
    // whole, and one longer than the line still breaks inside it, so nothing runs out of the row.
    expect(css).toMatch(/\.rv \.rv-whole\{display:inline-block;max-width:100%\}/);
    // Never nowrap: an id may be as long as two lines, and it must still wrap inside the row then.
    expect(css).not.toMatch(/\.rv \.rv-whole\{[^}]*white-space:nowrap/);
  });

  it('counts the Show switch in the look of the inbox\'s count', () => {
    expect(css).toMatch(/\.rv \.rv-n\{margin-left:6px;font-size:12\.5px;font-weight:400;color:var\(--faint\);font-variant-numeric:tabular-nums\}/);
    expect(css).toMatch(/\.rv \.seg button\.on \.rv-n\{color:var\(--muted\)\}/);
  });

  it('reads a wide row from its first line: the mark and the buttons sit on the sentence\'s first line', () => {
    expect(wide()).toMatch(/\.rv \.rv-list \.dtbl-row > th,\.rv \.rv-list \.dtbl-row > td\{vertical-align:top;padding-top:10px;padding-bottom:10px\}/);
    expect(wide()).toMatch(/\.rv \.rv-list \.dtbl-row > \.dtbl-ic\{padding-top:12px\}/);
    expect(wide()).toMatch(/\.rv \.rv-list \.dtbl-row \.rv-acts\{width:\d+px;margin-top:-4px\}/);
  });

  it('starts the form under a row at the sentence\'s left edge, and ends it with its buttons at the right', () => {
    expect(css).toMatch(/\.rv \.rv-form\{display:flex;flex-direction:column;gap:14px;padding:4px 20px 16px 46px\}/);
    expect(css).toMatch(/\.rv \.rv-ends\{display:flex;justify-content:flex-end;gap:8px\}/);
    expect(phone()).toMatch(/\.rv \.rv-form\{padding:2px 16px 14px\}/);
    expect(phone()).toMatch(/\.rv \.rv-fields\{grid-template-columns:1fr\}/);
  });

  it('wraps a row\'s buttons from the sentence\'s left edge on a phone, and keeps the day a model retires', () => {
    expect(phone()).toMatch(/\.rv \.rv-acts\{flex-wrap:wrap;justify-content:flex-start\}/);
    expect(phone()).not.toMatch(/rv-date/);
    expect(phone()).not.toMatch(/display:none/);
  });
});
