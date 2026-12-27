// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one y scale of the app's charts: from 0 to a round top, in equal round steps.

const STEPS = [1, 2, 2.5, 3, 4, 5, 6, 10];

// niceMax is the top of a y axis for values up to v: three round steps (1, 2, 2.5, 3, 4, 5 or 6 times a power
// of ten), the smallest that reach v, so the lines fill the plot. 951 gives 1200 (steps of 400), 176 gives 180
// and 7 gives 7.5. Nothing to reach gives 3.
export function niceMax(v: number): number {
  if (!(v > 0)) return 3;
  const raw = v / 3;
  const power = 10 ** Math.floor(Math.log10(raw));
  const unit = STEPS.find((s) => s * power >= raw * (1 - 1e-9)) ?? 10;
  const step = Number((unit * power).toPrecision(12));
  return Number((3 * step).toPrecision(12));
}

// axisTicks is the gridlines of an axis from 0 to max, n steps apart: n + 1 values. With a max from niceMax
// and three steps they are round.
export function axisTicks(max: number, n = 3): number[] {
  return Array.from({ length: n + 1 }, (_, i) => Number(((max * i) / n).toPrecision(12)));
}
