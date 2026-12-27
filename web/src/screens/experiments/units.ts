// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A metric's unit, from its name, and its values and changes written in it: the experiment page's tables and the
// result card write numbers the same way.
import { count, delta, duration, NONE, sig4 } from '../../lib/format';
import { fixed } from './places';

const fin = (v: number | null | undefined): v is number => typeof v === 'number' && Number.isFinite(v);

// Values. A metric's unit comes from its name.
export type Unit = 'usd' | 'ms' | 'pct' | 'count' | 'num';
const DURATIONS = ['latency_p50', 'latency_p95', 'ttft_p95'];
const RATES = ['error_rate', 'fallback_rate', 'cache_read_share', 'response_cache_hit_rate'];

export function unitOf(metric: string): Unit {
  if (metric.startsWith('cost')) return 'usd';
  if (metric.endsWith('_ms') || DURATIONS.includes(metric)) return 'ms';
  if (RATES.includes(metric) || metric.startsWith('outcome:')) return 'pct';
  if (metric.endsWith('_tokens')) return 'count';
  return 'num';
}

// body writes a in its unit. A cost or a plain number has dp decimals, one count for the numbers written side by side
// (see places): "$0.00423" and "$0.00041".
function body(unit: Unit, a: number, dp: number): string {
  switch (unit) {
    case 'usd': return '$' + fixed(a, dp);
    case 'ms': return duration(a);
    case 'pct': return (a * 100).toFixed(1) + '%';
    case 'count': return count(a);
    default: return fixed(a, dp);
  }
}

// MINUS is the minus sign every number of the app is written with, read off lib/format's delta: a hyphen is for
// names. A negative value or change here has it, as the percent beside it does.
export const MINUS = delta(-1)[0];
// signed puts sign before text, unless text rounds to zero: -0.12 ms is "0 ms", not "−0 ms".
const signed = (sign: string, text: string) => (/[1-9]/.test(text) ? sign + text : text);
// value is a metric's value in its unit; change is a difference, with its sign. Missing is the table's dash.
export const value = (metric: string, dp: number, v?: number) => (fin(v) ? signed(v < 0 ? MINUS : '', body(unitOf(metric), Math.abs(v), dp)) : NONE);
export const change = (metric: string, dp: number, v?: number) =>
  (fin(v) ? signed(v > 0 ? '+' : v < 0 ? MINUS : '', body(unitOf(metric), Math.abs(v), dp)) : NONE);
// sig4Change is lib/format's sig4 of a change, its sign the minus sign: "−0.0038", "+144", "0".
export const sig4Change = (v: number) => sig4(v, true).replace(/^-/, MINUS);
// minusSigns writes the minus sign for a hyphen that stands before a number in words bobr's server wrote ("is
// -2.7% (95% interval -8.1% to +2.7%)"): one that starts the words or follows a space or an opening bracket, and
// is followed by a digit, a dollar sign or a decimal point. A hyphen inside a name (low-thinking, large-1) follows
// a letter and stays.
export const minusSigns = (words: string) => words.replace(/(^|[\s([])-(?=[\d$.])/g, `$1${MINUS}`);
