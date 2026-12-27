// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The rest of a chart: the series its legend does not name, under one name, "5 others".
import { count } from '../../lib/format';
import type { LineSeries } from './Plot';

// Rest is what a chart's maker knows of its rest. For a measure that adds up (sums) the rest is one series, the
// one with tone other: names are the keys added up in it, when they are all known, and places every key in the
// order of its rank, so a key keeps its color in a chart that skips one before it. A rate or a percentile does not
// add up: its rest stays the series it is, past the first top of them, each drawn thin and gray.
export type Rest = { sums: true; names?: string[]; places: string[] } | { sums: false; top: number };

// Folded is a chart's series as it draws them, each named one in the color of its place, the rest last. names are
// the keys in the rest, and apart is what the legend calls a rest of several series.
export interface Folded { series: LineSeries[]; names: string[]; apart?: string }

const others = (n: number) => `${count(n)} other${n === 1 ? '' : 's'}`;

// foldRest names the rest by its count. Where the measure does not add up it also picks the rest: the series past
// the top, and one with no value at all, which has no line to name. A zero there is a reading of its own. The
// selected series, one that says its value and a comparison are never in it.
export function foldRest(series: LineSeries[], rest: Rest, selected?: string): Folded {
  if (rest.sums) {
    // A rest whose keys are not all known keeps the name it came with.
    return {
      series: series.map((s, i) => (s.tone === 'other' && rest.names ? { ...s, label: others(rest.names.length) }
        : s.tone ? s : { ...s, color: s.color ?? (rest.places.includes(s.key) ? rest.places.indexOf(s.key) : i) })),
      names: rest.names ?? [],
    };
  }
  const placed = series.map((s, i): LineSeries => (s.tone ? s : { ...s, color: s.color ?? i }));
  const free = placed.filter((s) => !s.tone && s.value === undefined && s.key !== selected);
  const has = (s: LineSeries) => s.points.some((v) => v !== null && Number.isFinite(v));
  const top = free.some(has) ? free.filter(has).slice(0, rest.top) : free;
  const named = placed.filter((s) => (free.includes(s) ? top.includes(s) : s.tone !== 'other'));
  const apart = placed.filter((s) => !named.includes(s)).map((s): LineSeries => ({ ...s, tone: 'other' }));
  // A rest the answer came with is more keys than anyone counted.
  const came = series.find((s) => s.tone === 'other');
  return { series: [...named, ...apart], names: apart.map((s) => s.label), ...(apart.length ? { apart: came?.label ?? others(apart.length) } : {}) };
}
