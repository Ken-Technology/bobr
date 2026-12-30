// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one y label of the app's line charts.
import { count, duration, money, percent, sig4, tokens } from '../../lib/format';

// whole says v is a whole number, give or take what floating point leaves of a round step (0.0012 * 100).
const whole = (v: number) => Number.isInteger(Number(v.toPrecision(12)));

// axisNow is the gridlines of the axis a chart is wording right now (onAxis), and nothing at any other time.
let axisNow: readonly number[] | undefined;

// onAxis runs word with ticks as the axis being worded: every axisText in it that is given no ticks of its own
// words its value as one gridline of that axis. A chart (ui/charts/Plot.tsx) words its y labels inside it, so a
// screen's axis={(v) => axisText(v, unit)} writes one unit and one precision down the whole axis without knowing
// the other gridlines. It is one pass with no waiting in it; the axis that was being worded before is put back.
export function onAxis<T>(ticks: readonly number[], word: () => T): T {
  const was = axisNow;
  axisNow = ticks;
  try {
    return word();
  } finally {
    axisNow = was;
  }
}

// decimalsOf is how many decimals write x whole, four at most: 2.5 has one, 0.04 two.
function decimalsOf(x: number): number {
  let d = 0;
  while (d < 4 && !whole(x * 10 ** d)) d++;
  return d;
}

// fixedTo is sig4's digits of x with d decimals, zeros added: 5 with one decimal is "5.0".
function fixedTo(x: number, d: number): string {
  const text = sig4(Number(x.toPrecision(12)));
  if (d === 0) return text;
  const [int, frac = ''] = text.split('.');
  return `${int}.${frac.padEnd(d, '0')}`;
}

// BIG is the units a count or an amount is cut to, by the axis's longest reach.
const BIG: [number, string][] = [[1e9, 'B'], [1e6, 'M'], [1e3, 'k']];

// NB is the no-break space lib/format.ts puts between a duration's number and its unit: an axis label is the same text.
const NB = '\u00a0';

// onOneAxis words v as one gridline among ticks. The axis has one unit, the one its longest reach is written in:
// seconds from one second up, and for a count or an amount thousands, millions or billions when every gridline
// over zero is a thousand or more. It has one precision: the decimals that reach has in the app's own short form
// (lib/format.ts: one under 10 s and under 10%, cents for an amount that is not whole dollars), or as many as its
// finest gridline needs. Zero is a bare 0 in the unit: "0 s", "0%", "$0", and "0" under "1.5k".
function onOneAxis(v: number, unit: string, ticks: readonly number[]): string {
  const reach = Math.max(...ticks.map((t) => Math.abs(t)).filter(Number.isFinite), Math.abs(v));
  let [scale, before, after, least] = [1, '', '', 0];
  if (unit === 'ratio') [scale, after, least] = [0.01, '%', reach * 100 < 9.95 ? 1 : 0];
  else if (unit === 'ms') {
    if (Math.round(reach) < 1000) after = `${NB}ms`;
    else [scale, after, least] = [1000, `${NB}s`, reach / 1000 < 9.95 ? 1 : 0];
  } else {
    if (unit === 'usd') before = '$';
    // An axis with a gridline under a thousand is short enough whole: "500", "1,000", "1,500", not "0.5k".
    const lowest = Math.min(...ticks.map((t) => Math.abs(t)).filter((t) => t > 0 && Number.isFinite(t)), reach);
    const big = lowest >= 1000 ? BIG.find(([size]) => reach >= size) : undefined;
    if (big) [scale, after] = big;
  }
  const to = (t: number) => Number((t / scale).toPrecision(12));
  // A k or an M is a way to write a long number, no unit of the measure: zero has none.
  if (to(v) === 0) return `${before}0${unit === 'ratio' || unit === 'ms' ? after : ''}`;
  const finest = Math.max(0, ...ticks.filter(Number.isFinite).map((t) => decimalsOf(to(t))), decimalsOf(to(v)));
  // An amount under a thousand dollars that is not whole on every line has its cents on every line.
  const cents = unit === 'usd' && after === '' && finest > 0 ? 2 : 0;
  return `${v < 0 ? '-' : ''}${before}${fixedTo(Math.abs(to(v)), Math.max(least, finest, cents))}${after}`;
}

// axisText is a y label in a measure's unit, short: "$0", "$400", "$1.2k" for money (usd), "20%" for a
// ratio, "400 ms" or "1.2 s" for a duration (ms), and "0", "400", "1.2k" for anything else, a count.
// A label says its gridline's own value. The gridlines are round steps apart (ui/charts/scale.ts), and where the
// short form would round one away it is written with the digits it has: an error rate up to 0.12% reads "0%",
// "0.04%", "0.08%", "0.12%", where one decimal gives "0.0%", "0.1%" and "0.1%" again; steps of two and a half
// calls read "2.5", "5", "7.5". So no two gridlines of an axis have one label.
//
// ticks are the gridlines of the axis v is on: with them, and inside onAxis (which is where a chart calls this),
// the whole axis is written in one unit and one precision, "0 s" under "2.0 s" and "5%" between "10%" and "0%"
// (onOneAxis). Without them a value is worded alone, as above.
export function axisText(v: number, unit: string, ticks: readonly number[] | undefined = axisNow): string {
  if (ticks?.length) return onOneAxis(v, unit, ticks);
  if (unit === 'ratio') {
    const p = Number((v * 100).toPrecision(12));
    return whole(Math.abs(p) < 9.95 ? p * 10 : p) ? percent(v) : `${sig4(p)}%`;
  }
  if (unit === 'ms') {
    if (Math.round(v) < 1000) return whole(v) ? duration(v) : `${sig4(v)}${NB}ms`;
    const s = Number((v / 1000).toPrecision(12));
    return whole(s < 9.95 ? s * 10 : s) ? duration(v) : `${sig4(s)}${NB}s`;
  }
  if (unit !== 'usd') return v >= 1000 ? tokens(v) : whole(v) ? count(v) : sig4(v);
  if (v >= 1000) return '$' + tokens(v);
  if (Number.isInteger(v)) return '$' + count(v);
  // Whole cents, and an amount under a cent, are money's; a half cent keeps its digit.
  return Math.abs(v) < 0.01 || whole(v * 100) ? money(v) : '$' + sig4(v);
}
