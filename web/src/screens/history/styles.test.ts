// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/history.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('history stylesheet', () => {
  it('draws a note as one quiet line, with no box', () => {
    expect(css).toMatch(/\.rg\.hs \.chg \.why\{margin-top:2px;padding:0;border-radius:0;background:none;box-shadow:none;font-size:12\.5px;color:var\(--muted\)\}/);
  });

  it('leaves the actor badge to the change rows, and sets no violet', () => {
    expect(css).not.toMatch(/avatar/);
    expect(css).not.toMatch(/violet/);
  });

  it("lines a block's Reverts up with a lone change's: its body takes the buttons' column", () => {
    expect(css).toMatch(/\.hs \.hs-block > div\{grid-column:2 \/ -1\}/);
    expect(css).toMatch(/\.hs \.hs-sub\{display:grid;grid-template-columns:minmax\(0,1fr\) auto;gap:12px;align-items:start;margin-top:10px;padding-top:10px;border-top:1px solid var\(--line\)\}/);
  });

  it("sets no color on the object's link, so the app's link look reaches it", () => {
    expect(css).toMatch(/\.hs \.hs-obj\{margin-bottom:2px;font-size:12\.5px;color:var\(--text\)\}/);
    expect(css).toMatch(/\.hs \.hs-obj \.hs-kind\{color:var\(--muted\)\}/);
    expect(css).not.toMatch(/\.hs-obj a\{|\.hs-obj \.mono,/);
  });

  it('sets the lede under the filter, and keeps 8px between the note and the change under it', () => {
    expect(css).toMatch(/\.hs \.hs-lede\{margin:0 0 12px;font-size:13px;color:var\(--muted\)\}/);
    expect(css).toMatch(/\.rg\.hs \.chg > div > \.meta:first-child\{margin-top:0\}/);
    expect(css).toMatch(/\.rg\.hs \.chg > div > \.hs-obj:not\(:first-child\),\.rg\.hs \.hs-set > div > \.what\{margin-top:8px\}/);
  });

  it("keeps an object's name whole unless it is longer than the line, and puts a block change's Revert under it on a phone", () => {
    expect(css).toMatch(/\.hs \.hs-obj > \.mono\{display:inline-block;max-width:100%\}/);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.rg\.hs \.hs-sub\{grid-template-columns:minmax\(0,1fr\);gap:6px\}/);
    expect(phone).toMatch(/\.rg\.hs \.hs-sub > \.rg-chg-acts\{grid-column:1;justify-self:start\}/);
    expect(phone).toMatch(/\.rg\.hs \.rg-chg-acts > \.btn\.gh:first-child\{margin-left:-9px\}/);
  });

  it('parts the meta line\'s words with a middle dot that ends a part, so a wrapped line never starts with one', () => {
    expect(css).toMatch(/\.hs \.chg \.meta > span:not\(:last-child\)::after\{content:"·";margin-left:8px;color:var\(--faint\)\}/);
    // The line wraps on a phone: a dot before a part would lead the next line there (". version 4").
    expect(css).not.toMatch(/::before\{content:"·"/);
  });
});
