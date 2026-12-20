// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// The screens of Spend, Evals, Judges and Prompts > Variables keep the kit's page width (.content, styles/kit.css), so
// every page body starts at the same left edge as Spend > Overview's.
const DIRS = ['spend', 'budgets', 'budget', 'keys', 'tenants', 'evals', 'judges', 'prompt-variables'];

describe('page edge', () => {
  it('leaves the kit page width alone on these screens', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readdirSync(path: string): string[]; readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const wide: string[] = [];
    for (const d of DIRS) {
      for (const f of fs.readdirSync(`${dir}/../${d}`).filter((n) => n.endsWith('.css'))) {
        const css = fs.readFileSync(`${dir}/../${d}/${f}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
        for (const m of css.matchAll(/([^{}]*\.(?:content|ev-content))\{[^}]*max-width[^}]*\}/g)) wide.push(`${d}/${f}: ${m[1].trim()}`);
      }
    }
    expect(wide).toEqual([]);
  });
});
