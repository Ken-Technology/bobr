// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// No stylesheet of these screens gives the kit's page column (.content, styles/kit.css) another width: a page that
// needs the full width asks the kit for it (content wide). Spend > Overview does: it has a toolbar under its header,
// so its body starts at the toolbar's left edge, 20px, at every width, and its own class (sp-col) only brings it up
// under the toolbar.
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

  it("starts Spend > Overview's column at its toolbar's left edge", async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const strip = (text: string) => text.replace(/\/\*[\s\S]*?\*\//g, '');
    // The column is the kit's wide one: no width of its own, and the kit's gutters at its sides.
    const tsx = fs.readFileSync(`${dir}/Spend.tsx`, 'utf8');
    expect(tsx).toMatch(/className=\{state \? 'content wide sp-col sp-state' : 'content wide sp-col'\}/);
    const kit = strip(fs.readFileSync(`${dir}/../../styles/kit.css`, 'utf8'));
    const bar = strip(fs.readFileSync(`${dir}/../../styles/toolbar.css`, 'utf8'));
    expect(kit).toMatch(/\.content\.wide\{max-width:none\}/);
    // Those gutters are the toolbar's left edge, on a wide screen and on a phone: the left length of each padding.
    const left = (css: string, rule: RegExp) => [...css.matchAll(rule)].map((m) => {
      const lengths = m[1].trim().split(/\s+/);
      return lengths[lengths.length === 4 ? 3 : Math.min(1, lengths.length - 1)];
    });
    const column = left(kit, /\.content\{[^}]*padding:([^;}]*)/g);
    expect(column).toHaveLength(2); // 20px, and 16px on a phone
    expect(left(bar, /\.tb\{[^}]*padding:([^;}]*)/g)).toEqual(column);
    // The screen's sheet only sets how far under the toolbar the page starts, at every width.
    const rules = [...strip(fs.readFileSync(`${dir}/spend.css`, 'utf8')).matchAll(/\.spend \.sp-col\{([^}]*)\}/g)].map((m) => m[1]);
    expect(rules).toEqual(['padding-top:8px']);
  });
});
