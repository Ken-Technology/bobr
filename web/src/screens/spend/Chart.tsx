// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The daily spend chart, drawn by the kit's line chart: the shown month as the first series, with a faint area
// under it, and the month before as the dashed gray comparison, both by day of the month, with the legend under
// the plot. In the running month the chart ends today, and today, a day still open, is drawn as the kit draws an
// open bucket: joined by a dashed segment and read as "so far". A running day with nothing spent yet is not a
// point: joined to the whole days before it, its $0 would draw as a fall to zero in the first hours of every UTC
// day, which reads as spend that stopped. The month's line then ends at the day before, the month before keeps its
// line through the same day, and a line of words under the plot says it: "Nothing spent yet today (Dec 28, UTC)."
// A day opens its calls, by a press on the plot or by the link in the reading, which the keyboard reaches too.
// Spend.tsx sets it in the kit's chart card.
import { useMemo } from 'react';
import { money } from '../../lib/format';
import { LineChart } from '../../ui/charts/LineChart';
import { axisFormat, niceMax } from './data';

export interface ChartProps {
  days: number; // days in the shown month
  start?: Date; // the month's first moment: with it a point is a time, so the kit names the open one "Today so far"
  current: number[]; // dollars per day, index 0 is day 1; only the days that have passed
  previous: number[]; // the previous month's dollars per day
  label: (day: number) => string; // "Nov 23"
  previousLabel: (day: number) => string; // "Oct 23"
  monthName: string; // "November"
  previousName: string; // "October"
  today?: number; // the current month's day number, for "so far"
  ariaLabel: string;
  onOpen?: (day: number) => void; // a click on a day; a touch screen's second tap on it
  dayHref?: (day: number) => string; // where the reading's link leads for a day: its calls
}

const DAY = 86_400_000;

export function Chart({ days, start, current, previous, label, monthName, previousName, today, ariaLabel, onOpen, dayHref }: ChartProps) {
  // The running month draws the days that have passed, today last; a past month all its days.
  const n = today === undefined ? days : Math.min(days, Math.max(1, current.length));
  const from = start?.getTime();
  const buckets = useMemo(() => Array.from({ length: n }, (_, i) => (from === undefined ? String(i + 1) : new Date(from + i * DAY).toISOString())), [n, from]);
  const dayOf = (bucket: string) => buckets.indexOf(bucket) + 1;
  // Today still runs when the month's last day drawn is today; with nothing spent in it yet it has no point.
  const running = today !== undefined && today === n;
  const nothingYet = running && !((current[n - 1] ?? 0) > 0);
  const cur = buckets.map((_, i) => (nothingYet && i === n - 1 ? null : current[i] ?? 0));
  // The month before may be shorter: it has no point on a day it does not have.
  const prev = buckets.map((_, i) => (i < previous.length ? previous[i] : null));
  // The y labels in one precision, the one the scale's step needs: "$0.001", never "$0.00".
  const { top, step } = niceMax(Math.max(0, ...[...cur, ...prev].map((v) => v ?? 0)));
  return (
    <>
      <LineChart label={ariaLabel} format={money} axis={axisFormat(step, top)} buckets={buckets} height={236}
        open={running && !nothingYet} tick={(b) => label(dayOf(b))}
        series={[
          { key: 'cur', label: monthName, points: cur, fill: true },
          { key: 'prev', label: previousName, points: prev, tone: 'compare' },
        ]}
        tooltipHref={dayHref && ((p) => dayHref(p.index + 1))}
        onPoint={onOpen && ((_series, bucket) => onOpen(dayOf(bucket)))} />
      {nothingYet && <p className="sp-today">Nothing spent yet today ({label(n)}, UTC).</p>}
    </>
  );
}
