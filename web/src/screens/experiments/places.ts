// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A table or an axis writes its numbers with one count of decimals, so they line up: the count that gives its
// largest number three significant digits. Its costs read "$0.00423" and "$0.00041", not "$0.00423" next to
// "$0.0004102".

const formats = new Map<number, Intl.NumberFormat>();

// places is the decimals that write the largest magnitude of values with three significant digits: 5 for 0.0042
// ("0.00420"), 2 for 3.9 ("3.90"), 0 from 100 up ("1,235"). With no number but 0 it is 0.
export function places(values: (number | null | undefined)[]): number {
  let top = 0;
  for (const v of values) if (typeof v === 'number' && Number.isFinite(v)) top = Math.max(top, Math.abs(v));
  if (top === 0) return 0;
  // The exponent once rounded to three digits, so 0.0009996 counts as 0.00100.
  const exp = Number(top.toExponential(2).split('e')[1]);
  return Math.min(20, Math.max(0, 2 - exp));
}

// fixed writes n with exactly dp decimals and grouped thousands: "0.00041", "1,235".
export function fixed(n: number, dp: number): string {
  let f = formats.get(dp);
  if (!f) {
    f = new Intl.NumberFormat('en-US', { minimumFractionDigits: dp, maximumFractionDigits: dp });
    formats.set(dp, f);
  }
  return f.format(n);
}
