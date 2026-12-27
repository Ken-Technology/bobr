// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A switch of choices in a field keeps its own width: kit.css says so once (.field > .seg), for every form. A
// screen that writes the rule again for its own field holds a second copy that the next change to the kit's
// leaves behind. This reads every screen's stylesheet as text and fails on one, with its file and line.
import { describe, expect, it } from 'vitest';

interface Fs {
  readFileSync(path: string, encoding: 'utf8'): string;
  readdirSync(path: string, options: { recursive: true }): string[];
}

// A rule whose selector ends in a field's own switch (.field > .seg, .x-field > .seg) and that sets what the
// kit's rule sets.
const COPY = /field\s*>\s*\.seg\s*(?:,[^{}]*)?\{[^}]*\b(?:align-self:\s*flex-start|max-width:\s*100%)/g;

// sheets is every stylesheet under src/<folder>, as [its path under src, its text].
async function sheets(folder: string): Promise<[string, string][]> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as Fs;
  const src = `${(import.meta as ImportMeta & { dirname: string }).dirname}/..`;
  return fs.readdirSync(`${src}/${folder}`, { recursive: true })
    .map((p) => `${folder}/${p.replace(/\\/g, '/')}`)
    .filter((p) => p.endsWith('.css'))
    .sort()
    .map((p) => [p, fs.readFileSync(`${src}/${p}`, 'utf8')]);
}

describe('a switch in a field', () => {
  it('keeps its own width by the kit\'s rule', async () => {
    const kit = (await sheets('styles')).find(([path]) => path === 'styles/kit.css')![1];
    expect(kit).toContain('.field > .seg{align-self:flex-start;max-width:100%}');
  });

  it('has no second copy of that rule in a screen\'s stylesheet', async () => {
    const all = await sheets('screens');
    expect(all.length).toBeGreaterThan(20);
    const found = all.flatMap(([path, text]) => [...text.matchAll(COPY)].map((m) => `${path}:${text.slice(0, m.index).split('\n').length}`));
    expect(found).toEqual([]);
  });
});
