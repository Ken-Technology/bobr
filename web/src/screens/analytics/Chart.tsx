// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics chart: the kit's line plot with this screen's words. One line per series over the
// buckets, the top series in the series colors and Others dashed and muted; a last bucket still open is
// joined by a dashed segment; hovering shows every series' value at a bucket; a click on a point calls
// onPoint with its series and its bucket.
import { dateShort, timeOfDay } from '../../lib/format';
import { axisText } from '../../ui/charts/axis';
import { LineChart } from '../../ui/charts/LineChart';
import { formatValue, type Interval, labelFor, OTHER, type Series, type Unit } from './analytics';

export interface ChartProps {
  buckets: string[]; // bucket starts, RFC 3339
  series: Series[]; // at most 8 plus Others, in rank order
  unit: Unit;
  interval: Interval;
  selected?: string; // a key the table selected: its line is drawn on top, the others faded
  open?: boolean; // the last bucket has not ended: its value is so far
  ariaLabel: string;
  onPoint?(seriesKey: string, bucketStart: string): void;
}

// day is a UTC day bucket as "Nov 23": dateShort reads local time, so it gets the local midnight of that UTC date.
function day(iso: string): string {
  const d = new Date(iso);
  return dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
}

// tick is an x label: "14:00" for an hour, in local time, and "Nov 23" for a day, its UTC date.
function tick(iso: string, interval: Interval): string {
  return interval === 'hour' ? timeOfDay(iso).slice(0, 5) : day(iso);
}

// when is the tooltip's time: "Nov 23, 14:00" for an hour, in local time, and "Nov 23" for a day.
function when(iso: string, interval: Interval): string {
  return interval === 'hour' ? `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}` : day(iso);
}

export function Chart({ buckets, series, unit, interval, selected, open, ariaLabel, onPoint }: ChartProps) {
  // Nothing to draw is nothing at all, as the plot has it: no empty place for a chart.
  if (!series.length || !buckets.length) return null;
  return (
    <div className="an-chart">
      <LineChart
        label={ariaLabel}
        series={series.map((s) => ({ key: s.key, label: labelFor(s.key), points: s.values, tone: s.key === OTHER ? 'other' as const : undefined }))}
        buckets={buckets}
        format={(v) => formatValue(v, unit)}
        axis={(v) => axisText(v, unit)}
        tick={(b) => tick(b, interval)}
        when={(b) => when(b, interval)}
        selected={selected}
        open={open}
        onPoint={onPoint}
      />
    </div>
  );
}
