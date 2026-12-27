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

// lab is a color in CIELAB: its lightness, 0 to 100, and its two color axes.
function lab(c: number[]): number[] {
  const [r, g, b] = c.map((x) => (x / 255 <= 0.04045 ? x / 255 / 12.92 : ((x / 255 + 0.055) / 1.055) ** 2.4));
  const f = (t: number) => (t > 0.008856 ? Math.cbrt(t) : 7.787 * t + 16 / 116);
  const [x, y, z] = [f((0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047), f(0.2126 * r + 0.7152 * g + 0.0722 * b), f((0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883)];
  return [116 * y - 16, 500 * (x - y), 200 * (y - z)];
}

// apart is how far two places on the color wheel are, 0 to 180.
const apart = (a: number, b: number) => Math.min(Math.abs(a - b), 360 - Math.abs(a - b));

const SERIES = [1, 2, 3, 4, 5, 6, 7, 8].map((i) => `--series-${i}`);
// The colors that mean something: failing, warning or stale, passing or running, and selection.
const RESERVED = ['--series-fail', '--series-ok', '--red', '--red-dot', '--amber', '--amber-dot', '--green', '--green-dot', '--violet', '--violet-2'];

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

  it('starts the series with ink, keeps red and green for failing and passing, and leaves the surfaces as they were', async () => {
    const css = await sheet('tokens.css');
    expect(css.match(/--series-1:var\(--text-2\);/g)).toHaveLength(2);
    expect(css.match(/--series-other:var\(--faint\);/g)).toHaveLength(2);
    expect(css.match(/--series-fail:var\(--red-dot\);/g)).toHaveLength(2);
    // Passing is the theme's green, darkened in the light theme to show on the well.
    expect(css).toContain('--series-ok:color-mix(in srgb,var(--green-dot) 40%,var(--green));');
    expect(css).toContain('--series-ok:var(--green-dot);');
    expect(css).toContain('--canvas:#f5f5f5;--surface:#ffffff;--raised:#ffffff;--well:#f7f7f7;');
    expect(css).toContain('--canvas:#141210;--surface:#1e1916;--raised:#2a241f;--well:#191512;');
  });

  it('sets tabular numerals where numbers line up, and not on the body, where they widen every hyphen', async () => {
    const css = await sheet('tokens.css');
    const body = /\nbody\{([^}]*)\}/.exec(css)![1];
    expect(body).not.toContain('tabular-nums');
    expect(body).not.toContain('"tnum"');
    // Inter's alternate one stays everywhere.
    expect(body).toContain('font-feature-settings:"cv11" 1');
    const numeric = /\n([^{}\n]*)\{font-variant-numeric:tabular-nums\}/.exec(css)![1].split(',');
    // A number cell, a table's right-aligned column, a stat tile, a chart card's total, and a chart's axes and values:
    // a name in a tooltip or a legend keeps its own hyphen.
    for (const sel of ['.num', 'td.r', 'th.r', '.dtbl .r', '.tile', '.cc-v', '.ch-plot', '.ch-tip b', '.ch-pin b', '.ch-lv', '.hb-v']) {
      expect(numeric, sel).toContain(sel);
    }
  });

  it('draws the dark theme\'s failing chip in the brighter red, on a box that stands off the surface', async () => {
    const { light, dark } = await themes();
    expect([dark['--red'], dark['--red-bg']]).toEqual(['#ff8f85', '#42231f']);
    // The dot, and so a failing series, keeps its red; the light theme keeps all three.
    expect(dark['--red-dot']).toBe('#f07171');
    expect([light['--red'], light['--red-dot'], light['--red-bg']]).toEqual(['#c42b1c', '#dc2626', '#fde8e4']);
    const box = rgb(dark['--red-bg'], dark);
    expect(contrast(rgb(dark['--red'], dark), box)).toBeGreaterThan(6);
    expect(contrast(box, rgb(dark['--surface'], dark))).toBeGreaterThan(1.2);
  });

  it('is where the dark panel takes its surface from', async () => {
    const css = await sheet('kit.css');
    expect(css).toContain('.dark .panel{background:var(--sheet)}');
    expect((await themes()).dark['--sheet']).toBe('#221d19');
  });
});

describe('the series colors', () => {
  it('are data colors only: ink, then the hues of the design (blue, teal, magenta, slate), then moss, deep blue and plum', async () => {
    const { light, dark } = await themes();
    expect(SERIES.map((t) => light[t])).toEqual(['var(--text-2)', '#3b6fd4', '#1f9d8b', '#b8479a', '#6b7a8f', '#6b8e23', '#144d7c', '#7b2565']);
    expect(SERIES.map((t) => dark[t])).toEqual(['var(--text-2)', '#7ea2ee', '#5fc4b6', '#d58cc6', '#9aa8ba', '#a9c25a', '#3c79b8', '#a85a97']);
  });

  it('are never mixed from violet, amber, red or green', async () => {
    for (const [theme, tokens] of Object.entries(await themes())) {
      for (const t of SERIES) expect(tokens[t], `${t} in the ${theme} theme`).not.toMatch(/violet|amber|red|green|color-mix/);
    }
  });

  it('show on every surface a chart sits on: at least 3:1 against the well, a card, a sheet and the tooltip, in both themes', async () => {
    for (const [theme, tokens] of Object.entries(await themes())) {
      for (const ground of ['--well', '--surface', '--sheet', '--raised']) {
        for (const t of [...SERIES, '--series-other', '--series-ok', '--series-fail']) {
          expect(contrast(rgb(tokens[t], tokens), rgb(tokens[ground], tokens)), `${t} on ${ground} in the ${theme} theme`).toBeGreaterThanOrEqual(3);
        }
      }
    }
  });

  it('keep every hue 25 degrees of the color wheel or more from failing, passing, red, amber, green and violet', async () => {
    for (const [theme, tokens] of Object.entries(await themes())) {
      for (const t of SERIES) {
        const c = rgb(tokens[t], tokens);
        const [, a, b] = lab(c);
        // Ink and slate are grays: a gray has no hue to hold apart.
        if (Math.hypot(a, b) < 20) continue;
        for (const tone of RESERVED) {
          expect(apart(hue(c), hue(rgb(tokens[tone], tokens))), `${t} from ${tone} in the ${theme} theme`).toBeGreaterThanOrEqual(25);
        }
      }
    }
  });

  it('hold apart: neighbors by 30 degrees of hue or a clear step of lightness, and every two by what an eye tells', async () => {
    for (const [theme, tokens] of Object.entries(await themes())) {
      const colors = SERIES.map((t) => rgb(tokens[t], tokens));
      colors.forEach((c, i) => {
        if (i > 0) {
          const [step, turn] = [Math.abs(lab(c)[0] - lab(colors[i - 1])[0]), apart(hue(c), hue(colors[i - 1]))];
          expect(turn >= 30 || step >= 15, `${SERIES[i - 1]} and ${SERIES[i]} in the ${theme} theme: ${turn.toFixed(0)} degrees, ${step.toFixed(0)} of lightness`).toBe(true);
        }
        for (let j = 0; j < i; j++) {
          const [p, q] = [lab(c), lab(colors[j])];
          expect(Math.hypot(p[0] - q[0], p[1] - q[1], p[2] - q[2]), `${SERIES[j]} and ${SERIES[i]} in the ${theme} theme`).toBeGreaterThanOrEqual(18);
        }
      });
    }
  });

  it('reads a token, a mix and a ratio as a browser does', () => {
    const tokens = { '--a': '#000000', '--b': '#ffffff', '--c': 'color-mix(in srgb,var(--a) 25%,var(--b))' };
    expect(rgb('var(--c)', tokens)).toEqual([191.25, 191.25, 191.25]);
    expect(contrast(rgb('var(--a)', tokens), rgb('var(--b)', tokens))).toBeCloseTo(21, 5);
    expect([hue([255, 0, 0]), hue([0, 255, 0]), hue([0, 0, 255])]).toEqual([0, 120, 240]);
    expect(lab([255, 255, 255])[0]).toBeCloseTo(100, 1);
    expect(apart(350, 10)).toBe(20);
  });
});

describe('the trace timeline', () => {
  it('draws its bars in the ink of the first series, not in the violet of selection', async () => {
    const css = await sheet('../screens/traces/traces.css');
    expect(css).toContain('.traces-page .tv-tm-bar{position:absolute;top:0;bottom:0;border-radius:3px;background:var(--series-1)}');
    expect(css).not.toMatch(/\.tv-tm-bar\{[^}]*violet/);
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
