// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one y label of the app's line charts.
import { count, duration, money, percent, tokens } from '../../lib/format';

// axisText is a y label in a measure's unit, short: "$0", "$400", "$1.2k" for money (usd), "20%" for a
// ratio, "400 ms" or "1.2 s" for a duration (ms), and "0", "400", "1.2k" for anything else, a count.
export function axisText(v: number, unit: string): string {
  if (unit === 'ratio') return percent(v);
  if (unit === 'ms') return duration(v);
  if (unit !== 'usd') return v >= 1000 ? tokens(v) : count(v);
  if (v >= 1000) return '$' + tokens(v);
  return Number.isInteger(v) ? '$' + count(v) : money(v);
}
