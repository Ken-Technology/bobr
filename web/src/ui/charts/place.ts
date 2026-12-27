// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// How high the label of a line across a plot sits: over the line's end, clear of the series.

// Run is an unbroken stretch of a series' line, as the plot draws it: its points, left to right.
export type Run = [x: number, y: number][];

// What an 11px label takes over its baseline and under it, with the room it keeps from a series.
const UP = 11;
const DOWN = 4;
// The highest baseline: a label there still ends inside a chart card's own margin.
const TOP = 4;

// isClear says that no series passes through a label with its baseline at y, from one place of the x axis to another.
export function isClear(y: number, from: number, to: number, runs: Run[]): boolean {
  return runs.every((run) => run.slice(1).every(([x2, y2], i) => {
    const [x1, y1] = run[i];
    if (x2 <= from || x1 >= to || x2 === x1) return true;
    // How high and how low this piece of the series comes between the two places.
    const at = (x: number) => y1 + ((y2 - y1) * (x - x1)) / (x2 - x1);
    const [a, b] = [at(Math.max(x1, from)), at(Math.min(x2, to))];
    return Math.max(a, b) < y - UP || Math.min(a, b) > y + DOWN;
  }));
}

// labelY is the baseline of a label that lies over a line from one place of the x axis to another: 4px over the
// line, or the first height over that where no series passes through the label. With none, 4px over the line.
export function labelY(line: number, from: number, to: number, runs: Run[]): number {
  for (let y = line - 4; y >= TOP; y -= 1) if (isClear(y, from, to, runs)) return y;
  return line - 4;
}
