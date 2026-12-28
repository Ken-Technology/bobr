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
  '--red-chip', '--red-chip-bg',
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

  it('sets tabular numerals on a number cell and a time, and not on the body or a whole table, where they widen every hyphen', async () => {
    const css = await sheet('tokens.css');
    const body = /\nbody\{([^}]*)\}/.exec(css)![1];
    expect(body).not.toContain('tabular-nums');
    expect(body).not.toContain('"tnum"');
    // Inter's alternate one stays everywhere.
    expect(body).toContain('font-feature-settings:"cv11" 1');
    const numeric = /\n([^{}\n]*)\{font-variant-numeric:tabular-nums\}/.exec(css)![1].split(',');
    // A number cell (a DataTable's right-aligned column, also where it is drawn as a card on a phone, and the end
    // cell of a phone row), a count, a number field and a time.
    expect(numeric).toEqual(['.num', '[class*="-num"]', '.dtbl .r', '.dtbl-aside', '.nv .count', '.bulk-n', '.numf', 'time']);
    // Not every cell of a table: a cell that names something ("needs 11 more held-out labels", "default 80 /
    // low-thinking 20") drew its hyphen as wide as a figure, with a gap at each side. Not a chip, and not the value
    // of a key: a URL or a name there keeps its own hyphen.
    for (const sel of ['table td', 'table th', '.dtbl-v', '.kv dd', '.chip', 'body']) expect(numeric, sel).not.toContain(sel);
    expect(css.replace(/\/\*[\s\S]*?\*\//g, '')).not.toMatch(/(^|[,}\n])\s*table (td|th)[^{]*\{[^}]*tabular-nums/);
    expect(await sheet('chip.css')).toMatch(/\.chip\{[^}]*font-variant-numeric:normal\}/);
    // Numbers, not names, in a number column too: a row's name (its title cell) and a pill in a cell keep the
    // proportional figures and the narrow hyphen. The rule comes after the one above; a time inside a name is
    // still named by the rule above.
    const names = /\n([^{}\n]*)\{font-variant-numeric:normal\}/.exec(css.slice(css.indexOf('{font-variant-numeric:tabular-nums}')))![1].split(',');
    expect(names).toEqual(['table .dtbl-title', 'table .pill']);
    for (const sel of ['.dtbl .r', '.dtbl-aside', 'time']) expect(names, sel).not.toContain(sel);
    // A newer part says so in its own sheet: a stat tile, a chart card's total, a chart's axes and values. A name
    // in a tooltip or a legend keeps its own hyphen.
    const cards = await sheet('cards.css');
    expect(cards).toContain('.tile-v,.tile-d{font-variant-numeric:tabular-nums}');
    expect(cards).toMatch(/\.cc-v\{[^}]*font-variant-numeric:tabular-nums\}/);
    expect(await sheet('charts.css')).toContain('.ch-plot text,.ch-tip b,.ch-pin b,.ch-tip-a,.ch-more,.ch-lv,.hb-v{font-variant-numeric:tabular-nums}');
  });

  it('keeps the numbers of the older screens in line, where a table is drawn as a grid of boxes', async () => {
    // With the numerals off the body, the Calls list, the Spend breakdown and its figures, the Cache list and a
    // tenant's tables lost theirs: none of them is a table in the page. One rule names their number cells, and an axis of any plot.
    const css = await sheet('tokens.css');
    const rules = [...css.matchAll(/\n([^{}\n]*)\{font-variant-numeric:tabular-nums\}/g)].map((m) => m[1].split(','));
    expect(rules).toHaveLength(2);
    expect(rules[1]).toEqual(['.pstats', '.spend-bd .tr > :nth-child(n+2)', '.stat', '.tn-tr > .tn-r', 'svg text']);
    // A name's own cell, the first of a row, keeps its hyphen.
    for (const sel of rules[1]) expect(sel).not.toMatch(/^\.(tr|tn-tr)$/);
    // The rule named four more parts that nothing draws any longer: the old Calls list's grid (.ctr > .r,
    // .ctr > .c-time), and a card's row and figure (.cr-tr, .cr-fig .val). No sheet and no screen names them now.
    for (const dead of ['.ctr', '.c-time', '.cr-tr', '.cr-fig']) expect(css, dead).not.toMatch(new RegExp(`\\${dead}(?![\\w-])`));
  });

  it("styles the heading of a sheet's preview and not the title of a chart card drawn in it", async () => {
    // The preview beside a form is a heading, a line under it and a card. The card's own title is an h3 too, and
    // is the card's: the aside's rule reaches its own heading only, as its rule for the line does.
    const css = await sheet('sheet.css');
    expect(css).toContain('.sht-aside > h3{margin:0;font-size:14px;font-weight:600}');
    expect(css).toContain('.sht-aside > p{');
    expect(css).not.toMatch(/\.sht-aside h3/);
    expect(await sheet('cards.css')).toMatch(/\.cc-t h3\{/);
  });

  it('keeps the dark red of the design, and raises only the failing chip and the red pill', async () => {
    const { light, dark } = await themes();
    // The design's reds: text and marks, the dot and so a failing series, and the box behind red text.
    expect([dark['--red'], dark['--red-dot'], dark['--red-bg']]).toEqual(['#f07171', '#f07171', '#2c1812']);
    expect([light['--red'], light['--red-dot'], light['--red-bg']]).toEqual(['#c42b1c', '#dc2626', '#fde8e4']);
    // The chip's own pair: the theme's red in the light theme, brighter on a box that stands off the surface in
    // the dark one.
    expect([light['--red-chip'], light['--red-chip-bg']]).toEqual(['var(--red)', 'var(--red-bg)']);
    expect([dark['--red-chip'], dark['--red-chip-bg']]).toEqual(['#ff8f85', 'color-mix(in srgb,#ff5a50 16%,transparent)']);
    const box = rgb('color-mix(in srgb,#ff5a50 16%,var(--surface))', dark);
    expect(box.map(Math.round)).toEqual([66, 35, 31]);
    expect(contrast(rgb(dark['--red-chip'], dark), box)).toBeGreaterThan(6);
    expect(contrast(box, rgb(dark['--surface'], dark))).toBeGreaterThan(1.2);
    const chip = await sheet('chip.css');
    expect(chip).toContain('.chip.fail{background:var(--red-chip-bg);color:var(--red-chip)}');
    expect(chip).not.toContain('.dark .chip.fail');
    // The red pill: the design's .pill.rd, and a screen's own red pill (al-red, ib-red, exp-red) in the dark theme.
    expect(chip).toContain('.pill.rd{background:var(--red-chip-bg);color:var(--red-chip)}');
    expect(await sheet('tokens.css')).toContain('.dark .pill{--red:var(--red-chip);--red-bg:var(--red-chip-bg)}');
    // The failing status mark keeps the theme's red.
    expect(chip).toContain('.si[data-tone="fail"]{background:var(--red)}');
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
    expect(css).toContain('.ch-other,.ch-compare{--c:var(--series-other)}');
    expect(css).toContain('.ch-ok{--c:var(--series-ok)}');
    expect(css).toContain('.ch-fail{--c:var(--series-fail)}');
    expect(css).toContain('.ch-line{fill:none;stroke:var(--c);stroke-width:2;stroke-linejoin:round;stroke-linecap:round;transition:opacity 150ms var(--ease)}');
  });

  it('draws the rest thin and solid, a comparison thin and dashed, and a color used a second time dashed', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-line.ch-other,.ch-line.ch-compare{stroke-width:1.5}');
    expect(css).toContain('.ch-line.ch-compare{stroke-dasharray:4 4}');
    expect(css).toContain('.ch-line.ch-rep{stroke-dasharray:7 4}');
    expect(css).not.toMatch(/\.ch-line\.ch-other\{[^}]*dasharray/);
    expect(css).toContain('.ch-area{fill:var(--c);stroke:none;opacity:.06}');
  });

  it('draws the threshold red and dashed, and a bar in the first series color, red when it is failing', async () => {
    const css = await sheet('charts.css');
    // One red in a plot: the threshold and a failing series take the same token.
    expect(css).toContain('.ch-thr line{stroke:var(--series-fail);stroke-width:1.5;stroke-dasharray:5 4}');
    // The label is ringed in the color under the chart: it ends at the right, where the series cross it.
    expect(css).toContain('.ch-plot .ch-thr text{fill:var(--series-fail);font-weight:500;paint-order:stroke;stroke:var(--ch-ground,var(--surface));stroke-width:3px;stroke-linejoin:round}');
    expect(css).toContain('.ch-fail{--c:var(--series-fail)}');
    expect(css).not.toMatch(/\.ch[\w-]*[^{}]*\{[^}]*var\(--red\)/);
    expect(css).toMatch(/\.hb-t\{[^}]*background:var\(--series-1\)/);
    expect(css).toContain('.hb-t.fail{background:var(--series-fail)}');
  });

  it('draws a value alone as a filled dot in its series color, faded with its line', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-dot{fill:var(--c);transition:opacity 150ms var(--ease)}');
    expect(css).toContain('.ch-dot.ch-faded{opacity:.18}');
  });

  it('writes the axes in the muted text, and marks the bucket read with a dashed hairline and a ringed dot per series', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-plot text{font-family:var(--sans);font-size:11px;fill:var(--muted)}');
    expect(css).toContain('.ch-hair{stroke:var(--line-strong);stroke-width:1;stroke-dasharray:3 3;pointer-events:none}');
    // The ring is the color of what the chart sits on: a chart card says so (--ch-ground), elsewhere there is none.
    expect(css).toContain('.ch-mark{fill:var(--c);stroke:var(--ch-ground,transparent);stroke-width:2;pointer-events:none}');
    expect(await sheet('cards.css')).toMatch(/\.cc\{[^}]*--ch-ground:var\(--well\)/);
  });

  it('shows the keyboard where it is on the plot', async () => {
    expect(await sheet('charts.css')).toContain('.ch-plot svg:focus-visible{outline:2px solid var(--focus);outline-offset:2px}');
  });

  it('stacks bars in their series color, steps the bars not read back, and tones the dark theme\'s bars down with their legend dots', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.ch-bars{fill:var(--c)}');
    expect(css).toContain('.ch-bar.ch-dim{opacity:.35}');
    expect(css).toContain('.dark .ch-b .ch-bars:not(.ch-fail):not(.ch-other),.dark .ch-b .ch-legend i:not(.ch-fail):not(.ch-other),.dark .hb-t:not(.fail){opacity:.85}');
  });

  it('holds the tooltip to 280px and cuts a long name with an ellipsis, never its value', async () => {
    const css = await sheet('charts.css');
    expect(css).toMatch(/\.ch-tip\{[^}]*min-width:180px;max-width:280px;/);
    // A flex box draws no ellipsis, so the name is a block.
    expect(css).toContain('.ch-tip .r span,.ch-pin .r span{display:block;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.ch-tip .r b,.ch-pin .r b{flex:none;font-weight:500;color:var(--text);white-space:nowrap}');
  });

  it('puts the day and the way to its calls on the tooltip\'s first line, and lets only a tooltip with links take the pointer', async () => {
    const css = await sheet('charts.css');
    const tip = /\.ch-tip\{([^}]*)\}/.exec(css)![1];
    expect(tip).toContain('display:grid;grid-template-columns:minmax(0,1fr) auto;');
    expect(tip).toContain('pointer-events:none;');
    expect(tip).toContain('font-size:12.5px;color:var(--text-2);');
    expect(css).toContain('.ch-tip.act{pointer-events:auto}');
    expect(css).toMatch(/\.ch-tip \.d\{grid-column:1;grid-row:1;[^}]*font-size:12px;font-weight:500;line-height:20px;color:var\(--muted\)/);
    expect(css).toMatch(/\.ch-tip-a\{grid-column:2;grid-row:1;[^}]*height:20px;/);
    // The room LineChart counts on: 21px a line.
    expect(css).toMatch(/\.ch-tip \.r\{grid-column:1 \/ -1;[^}]*height:21px;/);
    expect(css).toContain('.ch-tip a.r:hover,.ch-tip a.r:focus-visible{background:var(--hover)}');
  });

  it('pins a touch reading in a box of its own, each line a finger high, the way to the calls last', async () => {
    const css = await sheet('charts.css');
    const pin = /\.ch-pin\{([^}]*)\}/.exec(css)![1];
    expect(pin).toContain('display:flex;flex-direction:column;margin-top:10px;');
    expect(pin).toContain('background:var(--surface);box-shadow:inset 0 0 0 1px var(--line);');
    expect(css).toMatch(/\.ch-pin \.r\{[^}]*min-height:28px/);
    // A row that is a link is under a finger: 36px.
    expect(css).toContain('.ch-pin a.r{min-height:36px}');
    expect(css.indexOf('.ch-pin a.r{min-height:36px}')).toBeGreaterThan(css.indexOf('.ch-pin .r{'));
    expect(css).toMatch(/\.ch-pin \.ch-tip-a\{order:1;[^}]*height:44px;[^}]*border-top:1px solid var\(--line\)/);
  });

  it('draws the legend flush left, 12px under the plot, with round dots; lines for a chart told by its stroke; a ring for a color used again', async () => {
    const css = await sheet('charts.css');
    expect(css).toMatch(/\.ch-legend\{display:flex;flex-wrap:wrap;gap:4px 12px;margin:12px 0 0;padding:0;list-style:none;font-size:12px;color:var\(--text-2\)\}/);
    expect(css).toMatch(/\.ch-tip i,\.ch-pin i,\.ch-legend i\{[^}]*width:8px;height:8px;border-radius:99px;background:var\(--c,transparent\)/);
    expect(css).toContain('.ch i.ch-ln{width:12px;height:2px;border-radius:2px}');
    expect(css).toMatch(/\.ch i\.ch-compare\.ch-ln\{[^}]*repeating-linear-gradient\(90deg,var\(--c\) 0 4px,transparent 4px 7px\)/);
    expect(css).toContain('.ch i.ch-rep{background:none;box-shadow:inset 0 0 0 2px var(--c)}');
    // A long name with no spaces wraps inside the card.
    expect(css).toContain('.ch-legend li > span{min-width:0;overflow-wrap:anywhere}');
    // The series with no line to see are one muted count at the end.
    expect(css).toContain('.ch-legend li.ch-fold{color:var(--muted);white-space:nowrap}');
  });

  it('hides the table of values and the spoken reading from the eye only', async () => {
    expect(await sheet('charts.css')).toContain('.ch-sr{position:absolute;width:1px;height:1px;margin:-1px;padding:0;border:0;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
  });

  it('makes a bar list row one hit area with a hover fill and a chevron, 28px high, the name narrower on a phone', async () => {
    const css = await sheet('charts.css');
    expect(css).toContain('.hbars{display:grid;grid-template-columns:auto minmax(0,1fr) auto 20px;gap:0 10px;align-items:center;margin:0;padding:0;list-style:none;font-size:12.5px}');
    expect(css).toContain('.hb-row{display:grid;grid-column:1 / -1;grid-template-columns:subgrid;align-items:center;min-height:28px;margin:0 -8px;padding:0 8px;border-radius:6px;color:inherit}');
    expect(css).toContain('.hbars.tall .hb-row{min-height:32px}');
    expect(css).toContain('a.hb-row:hover{background:var(--hover)}');
    expect(css).toContain('a.hb-row:hover .go,a.hb-row:focus-visible .go{opacity:1}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.hb-l{max-width:110px}');
  });

  it('takes every color from a token', async () => {
    const css = await sheet('charts.css');
    expect(css.match(/#[0-9a-fA-F]{3,8}\b|rgba?\(/g) ?? []).toEqual([]);
  });
});
