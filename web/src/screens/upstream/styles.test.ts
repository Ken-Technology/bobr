// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/upstream.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe('upstream stylesheet', () => {
  it('leaves inline links to the kit', () => {
    expect(css).not.toMatch(/\.up-foot a\{/);
    expect(css).toMatch(/\.up \.up-foot \.link\{font-size:inherit\}/);
  });

  it("sets a vendor's own rule in the text color, heavier than one that follows the project", () => {
    expect(css).toMatch(/\.up \.up-own\{color:var\(--text\);font-weight:500\}/);
  });
});
