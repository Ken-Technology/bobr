// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one y label of the app's line charts.
import { count, duration, money, percent, sig4, tokens } from '../../lib/format';

// whole says v is a whole number, give or take what floating point leaves of a round step (0.0012 * 100).
const whole = (v: number) => Number.isInteger(Number(v.toPrecision(12)));

// axisText is a y label in a measure's unit, short: "$0", "$400", "$1.2k" for money (usd), "20%" for a
// ratio, "400 ms" or "1.2 s" for a duration (ms), and "0", "400", "1.2k" for anything else, a count.
// A label says its gridline's own value. The gridlines are round steps apart (ui/charts/scale.ts), and where the
// short form would round one away it is written with the digits it has: an error rate up to 0.12% reads "0%",
// "0.04%", "0.08%", "0.12%", where one decimal gives "0.0%", "0.1%" and "0.1%" again; steps of two and a half
// calls read "2.5", "5", "7.5". So no two gridlines of an axis have one label.
export function axisText(v: number, unit: string): string {
  if (unit === 'ratio') {
    const p = Number((v * 100).toPrecision(12));
    return whole(Math.abs(p) < 9.95 ? p * 10 : p) ? percent(v) : `${sig4(p)}%`;
  }
  if (unit === 'ms') {
    if (Math.round(v) < 1000) return whole(v) ? duration(v) : `${sig4(v)} ms`;
    const s = Number((v / 1000).toPrecision(12));
    return whole(s < 9.95 ? s * 10 : s) ? duration(v) : `${sig4(s)} s`;
  }
  if (unit !== 'usd') return v >= 1000 ? tokens(v) : whole(v) ? count(v) : sig4(v);
  if (v >= 1000) return '$' + tokens(v);
  if (Number.isInteger(v)) return '$' + count(v);
  // Whole cents, and an amount under a cent, are money's; a half cent keeps its digit.
  return Math.abs(v) < 0.01 || whole(v * 100) ? money(v) : '$' + sig4(v);
}
