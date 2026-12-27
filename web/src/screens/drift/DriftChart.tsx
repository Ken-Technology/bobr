// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The drift chart of one question: the kit's line chart, with per vendor its daily value as a line over its
// baseline band (the baseline plus and minus the threshold) and a ring on each day flagged shift. Every card
// spans the same days, and a vendor takes its series color by its place among every vendor of the answer, so
// it keeps its color from card to card. The legend names the vendors and says what the bands are; the screen
// draws the daily numbers as a table of its own, so the chart writes no hidden one.
import { dateShort, sig4, twoDecimals } from '../../lib/format';
import { ChartFrame } from '../../ui/charts/frame';
import { LineChart, type LineSeries } from '../../ui/charts/LineChart';
import { band, type DriftGroup } from './drift';

const DAY = 86_400_000;

export const dayNumber = (day: string) => Math.round(Date.parse(`${day}T00:00:00Z`) / DAY);
const isoDay = (n: number) => new Date(n * DAY).toISOString().slice(0, 10);
// short is a day as "Nov 26"; dateShort reads local time, so it gets local noon of that day.
export const short = (day: string) => dateShort(`${day}T12:00:00`);

// DriftChart draws group over range, the first and last day numbers every card shares. vendors is every
// vendor of the answer, sorted: a vendor's place in it picks its color.
export function DriftChart({ group, threshold, range, vendors }: { group: DriftGroup; threshold: number; range: [number, number]; vendors: string[] }) {
  // A bucket per day of the range: a day with no row, or with no value, is a gap in the line, and a day with
  // no baseline a gap in the band.
  const days = Array.from({ length: Math.max(1, range[1] - range[0] + 1) }, (_, i) => isoDay(range[0] + i));
  // A boolean's or a choice's value runs from 0 to 1, and so does its band. A score's is a mean level index,
  // and a kind this app does not know may hold any number: their band is not clipped.
  const score = group.kind !== 'boolean' && group.kind !== 'choice';
  const series: LineSeries[] = group.series.map((s) => {
    const at = new Map(s.points.map((p) => [p.day, p]));
    return {
      key: s.vendor,
      label: s.vendor,
      color: Math.max(0, vendors.indexOf(s.vendor)),
      points: days.map((d) => at.get(d)?.value ?? null),
      band: days.map((d) => band(at.get(d)?.baseline ?? null, threshold, score ? Infinity : 1)),
    };
  });
  const marks = group.series.flatMap((s) => s.points
    .filter((p) => p.value !== null && p.flags.includes('shift'))
    .map((p) => ({ x: p.day, series: s.vendor, label: `Shift: ${s.vendor}` })));
  const n = series.length;

  return (
    <div className="dr-chart">
      {/* The chart shares the card's body with the flags beside it, so it is not the plot the card stretches to its
          own height: it keeps the height it asks for, as a chart on its own does. */}
      <ChartFrame.Provider value={false}>
        <LineChart label={`Daily value of ${group.question} for ${n} ${n === 1 ? 'vendor' : 'vendors'}`} series={series} buckets={days}
          format={twoDecimals} axis={sig4} tick={short} marks={marks} bandsLabel={`Baseline ± ${threshold}`} table={false} />
      </ChartFrame.Provider>
    </div>
  );
}
