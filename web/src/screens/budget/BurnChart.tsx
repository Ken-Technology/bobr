// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The burn chart: a bucket's cumulative spend in the current window against its limit, as the kit's line chart
// draws it. The spend is the first series, with a light area under it, and the forecast a dashed line from now, in
// the muted gray of a comparison. The limit is the chart's threshold, red for a budget that blocks and amber for one
// that does not (soft). Each level the budget alerts at is a level line under it: flat, dashed and in the muted
// gray, as the kit draws a line to compare with, named in the legend with its percent ("Alert at 80%") and read
// with its amount at every moment. The room from the first alert mark up to the limit is not shaded: the kit's
// band has no entry in the legend, so a grey band across the plot read as data. The first series is named by what
// the budget counts: dollars are spent, calls and tokens used. The kit reads a moment under the pointer, on a
// touch screen and from the keyboard, draws the legend, and keeps the hidden table of the values for a screen
// reader.
import { dateShort, timeOfDay } from '../../lib/format';
import { axisText } from '../../ui/charts/axis';
import { LineChart, type LineSeries } from '../../ui/charts/LineChart';
import { type BudgetMetric, dateTime, share, usedWord } from '../budgets/budgets';
import { amountOf, burnSeries, DAY, type Point } from './budget';

export interface BurnChartProps {
  points: Point[]; // the spend so far, in time order, ending at now
  forecast: Point[] | null; // from now on, dashed
  start: number; // the window's start, ms
  end: number; // where the time axis ends, ms
  limit: number;
  soft?: boolean; // the limit stops nothing: its line is amber, not red
  alertAt: number[]; // the shares of the limit that alert: each under the limit is a dashed level line
  metric?: BudgetMetric;
  ariaLabel: string;
}

// alertLevels are the shares a chart draws a level line for: each one once, lowest first, and none at or past the
// limit, which has its own line.
export function alertLevels(alertAt: number[]): number[] {
  return [...new Set(alertAt)].filter((f) => f > 0 && f < 1).sort((a, b) => a - b);
}

export function BurnChart({ points, forecast, start, end, limit, soft, alertAt, metric, ariaLabel }: BurnChartProps) {
  const burn = burnSeries(points, forecast, start, end);
  // A moment is a bucket of the chart, named by its time: the axis writes its date, or its time of day when the
  // window spans two days or less, and the reading its date and time.
  const short = end - start <= 2 * DAY;
  const series: LineSeries[] = [
    { key: 'spent', label: usedWord(metric), points: burn.spent, fill: true },
    ...(forecast ? [{ key: 'forecast', label: 'Forecast', points: burn.forecast, tone: 'compare' as const }] : []),
    ...alertLevels(alertAt).map((f) => ({ key: `alert-${f}`, label: `Alert at ${share(f)}`, points: burn.times.map(() => f * limit), tone: 'compare' as const })),
  ];
  return (
    <LineChart
      label={ariaLabel}
      series={series}
      buckets={burn.times.map((t) => new Date(t).toISOString())}
      format={(v) => amountOf(metric, v)}
      axis={(v) => axisText(v, metric ?? 'usd')}
      tick={(iso) => (short ? timeOfDay(iso).slice(0, 5) : dateShort(iso))}
      when={dateTime}
      threshold={{ value: limit, label: `Limit ${amountOf(metric, limit)}`, tone: soft ? 'warn' : 'fail' }}
    />
  );
}
