// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';

// jsdom lays nothing out, so these read the stylesheets, without their comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const NEW = [
  '--series-1', '--series-2', '--series-3', '--series-4', '--series-5', '--series-6', '--series-7', '--series-8',
  '--series-other', '--series-ok', '--series-fail', '--scrim', '--sheet',
];

describe('tokens.css', () => {
  it('has every chart, scrim and sheet token in both themes', async () => {
    const css = await sheet('tokens.css');
    const light = css.slice(css.indexOf(':root{'), css.indexOf('.dark{'));
    const dark = css.slice(css.indexOf('.dark{'), css.indexOf('}', css.indexOf('.dark{')));
    for (const t of NEW) {
      expect(light, `${t} in the light theme`).toContain(`${t}:`);
      expect(dark, `${t} in the dark theme`).toContain(`${t}:`);
    }
  });

  it('starts the series with ink, keeps red and green for failing and passing, and changes no token it had', async () => {
    const css = await sheet('tokens.css');
    expect(css).toContain('--series-1:var(--text-2);');
    expect(css).toContain('--series-other:var(--faint);--series-ok:var(--green-dot);--series-fail:var(--red-dot);');
    expect(css).toContain('--canvas:#f5f5f5;--surface:#ffffff;--raised:#ffffff;--well:#f7f7f7;');
    expect(css).toContain('--canvas:#141210;--surface:#1e1916;--raised:#2a241f;--well:#191512;');
  });
});

describe('charts.css', () => {
  it('colors a series from its token, by place or by tone', async () => {
    const css = await sheet('charts.css');
    for (let i = 1; i <= 8; i++) expect(css).toContain(`.ch-s${i}{--c:var(--series-${i})}`);
    expect(css).toContain('.ch-other{--c:var(--series-other)}');
    expect(css).toContain('.ch-ok{--c:var(--series-ok)}');
    expect(css).toContain('.ch-fail{--c:var(--series-fail)}');
    expect(css).toContain('.ch-line{fill:none;stroke:var(--c);stroke-width:2;stroke-linejoin:round;stroke-linecap:round;transition:opacity 150ms var(--ease)}');
  });

  it('draws the threshold red and dashed, and a bar in the first series color', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-thr line{stroke:var(--red);stroke-width:1.5;stroke-dasharray:5 4}');
    expect(css).toMatch(/\.hb-t\{[^}]*background:var\(--series-1\)/);
  });

  it('takes every color from a token', async () => {
    const css = await sheet('charts.css');
    expect(css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? []).toEqual([]);
  });
});
