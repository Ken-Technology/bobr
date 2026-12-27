// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';

let css = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  css = fs.readFileSync(`${dir}/agent.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
});

describe("an agent page's stylesheet", () => {
  it('holds the words for a screen reader in their own line of "What it may do"', () => {
    // ", not allowed" is position: absolute (.sr). With no positioned box round it inside the page's scroller, main
    // is its box: main then held 885px more than it shows on a phone, under overflow: hidden.
    expect(css).toMatch(/\.agp \.agp-may li\{[^}]*position:relative/);
  });
});
