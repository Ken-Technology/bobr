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

  it('gives every actor the same grey badge, never violet', () => {
    expect(css).toMatch(/\.rg\.hs \.chg \.avatar\.ag,\.rg\.hs \.chg \.avatar\.sys\{background:var\(--sel\);box-shadow:none;color:var\(--muted\)\}/);
    expect(css).not.toMatch(/violet/);
  });

  it("sets no color on the object's link, so the app's link look reaches it", () => {
    expect(css).toMatch(/\.hs \.hs-obj\{margin-bottom:2px;font-size:12\.5px;color:var\(--text\)\}/);
    expect(css).toMatch(/\.hs \.hs-obj \.hs-kind\{color:var\(--muted\)\}/);
    expect(css).not.toMatch(/\.hs-obj a\{|\.hs-obj \.mono,/);
  });

  it('parts the meta line\'s words with a middle dot', () => {
    expect(css).toMatch(/\.hs \.chg \.meta > span \+ span::before\{content:"·";margin-right:8px;color:var\(--faint\)\}/);
  });
});
