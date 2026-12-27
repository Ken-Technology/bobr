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

// themes reads tokens.css into each theme's tokens, the dark theme over the light one's.
async function themes(): Promise<Record<'light' | 'dark', Record<string, string>>> {
  const css = await sheet('tokens.css');
  const read = (block: string) => Object.fromEntries([...block.matchAll(/(--[\w-]+):([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
  const light = read(css.slice(css.indexOf(':root{'), css.indexOf('.dark{')));
  return { light, dark: { ...light, ...read(css.slice(css.indexOf('.dark{'), css.indexOf('}', css.indexOf('.dark{')))) } };
}

// rgb is a token's color: a hex, another token, or a color-mix in srgb of two of those.
function rgb(value: string, tokens: Record<string, string>): number[] {
  const v = value.trim();
  const hex = /^#([0-9a-f]{6})$/i.exec(v);
  if (hex) return [0, 2, 4].map((i) => parseInt(hex[1].slice(i, i + 2), 16));
  const token = /^var\((--[\w-]+)\)$/.exec(v);
  if (token) return rgb(tokens[token[1]], tokens);
  const mix = /^color-mix\(in srgb,(.+?) (\d+)%,(.+)\)$/.exec(v);
  if (!mix) throw new Error(`cannot read the color ${v}`);
  const [a, b, p] = [rgb(mix[1], tokens), rgb(mix[3], tokens), Number(mix[2]) / 100];
  return a.map((c, i) => c * p + b[i] * (1 - p));
}

// contrast is the WCAG contrast ratio of two colors, 1 to 21.
function contrast(a: number[], b: number[]): number {
  const lum = (c: number[]) => {
    const [r, g, bl] = c.map((x) => (x / 255 <= 0.03928 ? x / 255 / 12.92 : ((x / 255 + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// hue is a color's place on the color wheel, 0 to 360: red 0, green 120, blue 240.
function hue([r, g, b]: number[]): number {
  const [max, min] = [Math.max(r, g, b), Math.min(r, g, b)];
  if (max === min) return 0;
  const h = max === r ? (g - b) / (max - min) : max === g ? 2 + (b - r) / (max - min) : 4 + (r - g) / (max - min);
  return (h * 60 + 360) % 360;
}

const SERIES = [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `--series-${i}`);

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
    expect(css.match(/--series-other:var\(--faint\);/g)).toHaveLength(2);
    expect(css.match(/--series-fail:var\(--red-dot\);/g)).toHaveLength(2);
    // Passing is the theme's green, darkened in the light theme to show on the well.
    expect(css).toContain('--series-ok:color-mix(in srgb,var(--green-dot) 40%,var(--green));');
    expect(css).toContain('--series-ok:var(--green-dot);');
    expect(css).toContain('--canvas:#f5f5f5;--surface:#ffffff;--raised:#ffffff;--well:#f7f7f7;');
    expect(css).toContain('--canvas:#141210;--surface:#1e1916;--raised:#2a241f;--well:#191512;');
  });
});

describe('the series colors', () => {
  it('show on the well: every one is at least 3:1 against it, in both themes', async () => {
    for (const [theme, tokens] of Object.entries(await themes())) {
      const well = rgb(tokens['--well'], tokens);
      for (const t of [...SERIES, '--series-other', '--series-ok', '--series-fail']) {
        expect(contrast(rgb(tokens[t], tokens), well), `${t} on the well in the ${theme} theme`).toBeGreaterThanOrEqual(3);
      }
    }
  });

  it('keep 7 and 8 a sixth of the color wheel or more from failing, passing, red, amber and green, and from each other', async () => {
    const apart = (a: number, b: number) => Math.min(Math.abs(a - b), 360 - Math.abs(a - b));
    for (const [theme, tokens] of Object.entries(await themes())) {
      const of = (t: string) => hue(rgb(tokens[t], tokens));
      for (const t of ['--series-7', '--series-8']) {
        for (const tone of ['--series-fail', '--series-ok', '--red', '--red-dot', '--amber', '--amber-dot', '--green', '--green-dot']) {
          expect(apart(of(t), of(tone)), `${t} from ${tone} in the ${theme} theme`).toBeGreaterThanOrEqual(60);
        }
      }
      expect(apart(of('--series-7'), of('--series-8')), `--series-7 from --series-8 in the ${theme} theme`).toBeGreaterThanOrEqual(60);
    }
  });

  it('reads a token, a mix and a ratio as a browser does', () => {
    const tokens = { '--a': '#000000', '--b': '#ffffff', '--c': 'color-mix(in srgb,var(--a) 25%,var(--b))' };
    expect(rgb('var(--c)', tokens)).toEqual([191.25, 191.25, 191.25]);
    expect(contrast(rgb('var(--a)', tokens), rgb('var(--b)', tokens))).toBeCloseTo(21, 5);
    expect([hue([255, 0, 0]), hue([0, 255, 0]), hue([0, 0, 255])]).toEqual([0, 120, 240]);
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

  it('draws a value alone as a filled dot in its series color, faded with its line', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-dot{fill:var(--c);transition:opacity 150ms var(--ease)}');
    expect(css).toContain('.ch-dot.ch-faded{opacity:.18}');
  });

  it('holds the tooltip to 280px and cuts a long name with an ellipsis, never its value', async () => {
    const css = await sheet('charts.css');
    expect(css).toMatch(/\.ch-tip\{[^}]*min-width:180px;max-width:280px;/);
    // A flex box draws no ellipsis, so the name is a block.
    expect(css).toContain('.ch-tip .r span{display:block;min-width:0;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.ch-tip .r b{flex:none;font-weight:500;white-space:nowrap}');
  });

  it('takes every color from a token', async () => {
    const css = await sheet('charts.css');
    expect(css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? []).toEqual([]);
  });
});
