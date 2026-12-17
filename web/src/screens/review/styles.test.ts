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
  it('sizes the buttons column to its buttons', () => {
    expect(css).toMatch(/\.rv \.rv-row\{display:grid;grid-template-columns:128px minmax\(0,1fr\) 72px auto;/);
  });

  it('draws failing test calls red, on the kit\'s neutral pill', () => {
    expect(css).toMatch(/\.rv \.rv-kind\.rv-red\{background:var\(--red-bg\);color:var\(--red\)\}/);
  });

  it('puts the shared-catalog mark on the id line', () => {
    expect(css).toMatch(/\.rv \.rv-idline\{display:flex;flex-wrap:wrap;align-items:baseline;gap:6px;min-width:0\}/);
  });
});
