// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The total in a card's header: the value of the range. A count of a million or more is written short, with
// four digits and its unit ("724.9M", "1.235B"), so it reads beside an axis that says "6M"; the whole number is
// its title. An amount of a million or more is short too ("$1.2M", lib/format.ts writes it), with the whole
// amount, cents and all, in its title. Every other value is written whole, as the lists write it.
import type { ReactNode } from 'react';
import { compactMoney, sig4 } from '../../lib/format';
import { formatValue, type Unit } from '../analytics/analytics';

const MILLION = 1e6;
const BILLION = 1e9;

// shortCount is a count of a million or more in four digits: "70.47M", "308.3M", "1.235B". Under a million it
// is nothing: the count is short enough whole. Four digits round 999,960,000 up to a thousand millions, which
// is written as the billion it is.
export function shortCount(n: number): string | undefined {
  const a = Math.abs(n);
  if (a < MILLION) return undefined;
  return a < 999.95 * MILLION ? `${sig4(n / MILLION)}M` : `${sig4(n / BILLION)}B`;
}

// headTotal is what a card's header shows for v in unit.
export function headTotal(v: number, unit: Unit): ReactNode {
  const whole = formatValue(v, unit);
  const short = unit === 'count' ? shortCount(v) : unit === 'usd' ? compactMoney(v) : undefined;
  return short && short !== whole ? <span title={whole}>{short}</span> : whole;
}
