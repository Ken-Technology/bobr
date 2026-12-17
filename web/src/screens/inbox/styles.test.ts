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

  it('colors only the names that are not links, so a link keeps the app\'s link look', () => {
    expect(css).toMatch(/\.ib \.ib-meta \.mono\{font-size:11\.8px\}/);
    expect(css).toMatch(/\.ib \.ib-meta \.mono:not\(\.ent\)\{color:var\(--text-2\)\}/);
    expect(css).toMatch(/\.ib \.ib-names\{color:var\(--text-2\)\}/);
    expect(css).not.toMatch(/\.ent\s*[,{]/); // no rule styles a link itself
  });

  it('sets the cost of a price change in the text color, under the sentence', () => {
    expect(css).toMatch(/\.ib \.ib-cost\{margin-top:3px;font-size:13px;font-weight:500;line-height:1\.5;color:var\(--text\)\}/);
  });
});
