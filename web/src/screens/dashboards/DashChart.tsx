// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One chart of a dashboard, drawn from its shape: a line plot, stacked bars, a bar list, a number or a table.
// Every name and number on it leads to the calls behind it. The card around it, the expanded chart and the
// preview of a chart being made all draw this.
import type { ReactElement } from 'react';
import { dateShort, timeOfDay } from '../../lib/format';
import { navigate } from '../../shell/route';
import { axisText } from '../../ui/charts/axis';
import { BarChart } from '../../ui/charts/BarChart';
import { BarList } from '../../ui/charts/BarList';
import { LineChart, type LineSeries } from '../../ui/charts/LineChart';
import { DataTable } from '../../ui/DataTable';
import { type Filter, parseTerm, splitTerms } from '../../ui/filter';
import { drillQuery, FAILED_CALLS, formatValue, type Interval, lastOpen, listsFailed, OTHER } from '../analytics/analytics';
import { traceDrillHref, traceMeasure } from '../traces/list';
import { callsHref } from './address';
import { type Scope, type Shape, whereOf } from './plan';
import type { ChartDef } from './presets';

// BEFORE is the key of the comparison line, the window before. It is no key of the answer, so nothing drills by it.
export const BEFORE = '_before';

// drillFor is the list behind a chart: its calls, or its traces for a trace measure. key narrows it to one
// line or row, bucket to one point's bucket. The Others line lists what the named keys leave.
export function drillFor(c: ChartDef, shape: Shape, scope: Scope, at: { key?: string; bucket?: string } = {}): string {
  const key = at.key === BEFORE ? undefined : at.key;
  const measures = c.query.measures?.length ? c.query.measures : ['calls'];
  // A chart of several measures has a series per measure: its key is a measure, not a value of a dimension.
  const many = measures.length > 1;
  const measure = many && key ? key : measures[0];
  const keyed = !many && shape.by !== undefined && key !== undefined;
  const where = whereOf(c, scope);
  const o = {
    by: keyed ? [shape.by!] : [],
    keys: keyed ? [key!] : [],
    measure,
    since: scope.since,
    until: scope.until,
    ...(at.bucket ? { bucket: { start: at.bucket, interval: scope.interval } } : {}),
  };
  if (traceMeasure(measure)) return traceDrillHref({ ...o, filters: splitTerms(where).map(parseTerm).filter((f): f is Filter => f !== undefined) });
  const named = [...shape.lines, ...shape.rows].map((x) => x.key).filter((k) => k !== OTHER);
  return callsHref(drillQuery({ ...o, where, others: [...new Set(named)] }));
}

// opensFailed is what the list behind a chart holds when that is not what the chart counts: the calls with a failed
// attempt, behind an error rate or a count of errors. measure is a line's own, in a chart of several.
export function opensFailed(c: ChartDef, measure: string = c.query.measures?.[0] ?? 'calls'): string | undefined {
  return listsFailed(measure) ? `Opens the ${FAILED_CALLS}` : undefined;
}

// day is a UTC day bucket as "Nov 23": dateShort reads local time, so it gets the local midnight of that UTC date.
function day(iso: string): string {
  const d = new Date(iso);
  return dateShort(new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).toISOString());
}
// tick is an x label, "14:00" for an hour in local time and "Nov 23" for a day; when is the reading's time.
const tick = (iso: string, i: Interval) => (i === 'hour' ? timeOfDay(iso).slice(0, 5) : day(iso));
const when = (iso: string, i: Interval) => (i === 'hour' ? `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}` : day(iso));
// A dimension as a column's header: "cache_status" is "Cache status".
const header = (by: string) => by[0].toUpperCase() + by.slice(1).replace(/_/g, ' ');

// RAW_IDS are the dimensions whose keys are raw ids, no names: a session's id, a run's, and a vendor's own id for
// a model. A bar list sets those in the code font, and every other key in the text face (docs/web.md, "A name").
const RAW_IDS: ReadonlySet<string> = new Set(['session_id', 'run', 'vendor_model']);

// words is how a comparison names the range and the window before it in the legend: ["Last 7 days", "Previous 7 days"].
export function DashChart({ chart: c, shape, scope, buckets, now, height = 150, words, selected, legend, links = true }: {
  chart: ChartDef;
  shape: Shape;
  scope: Scope;
  buckets: string[];
  now: Date;
  height?: number;
  words?: [now: string, before: string];
  selected?: string; // a series' key: it is drawn on top, the others faded
  legend?: boolean; // false leaves the plot's legend out, where a table under the plot names the series
  links?: boolean; // false draws no link and opens nothing on a press: a preview inside a form
}): ReactElement {
  const format = (v: number | null) => formatValue(v, shape.unit);
  if (c.type === 'line') {
    const measures = c.query.measures ?? [];
    // The measures of one chart that add up are the parts of its total: stacked bars, each part with its sum. So
    // are the keys of a chart that asks for bars (stacked), each key a part of the bucket's bar.
    const parts = measures.length > 1 && shape.additive;
    // One line with the window before beside it: named by its time, on a faint area, the dashed line after it.
    const compared = shape.before !== undefined && shape.lines.length === 1;
    // With nothing to split by, or one key against the window before, there are no parts to stack: it stays a line.
    const stacked = parts || (c.stacked === true && shape.additive && shape.by !== undefined && !compared);
    const series = shape.lines.map((l): LineSeries => ({
      ...l,
      ...(compared ? { label: words?.[0] ?? 'This window', fill: true } : {}),
      // A part says its measure's total over the range, the answer's own where the shape has it: the buckets of a count
      // of distinct calls do not add up to it.
      ...(parts ? { value: format(l.total !== undefined ? l.total : l.points.reduce<number>((s, v) => s + (v ?? 0), 0)) } : {}),
      // The name in the legend leads to the series' calls over the range, its row in the tooltip to its calls in that bucket.
      link: drillFor(c, shape, scope, { key: l.key }),
      linkTitle: opensFailed(c, measures.length > 1 ? l.key : undefined),
      href: (p) => drillFor(c, shape, scope, { key: l.key, bucket: p.bucket }),
    }));
    if (compared) {
      series.push({
        key: BEFORE, label: words?.[1] ?? 'The window before', tone: 'compare', points: shape.before!,
        ...(shape.previous === undefined ? {} : { value: format(shape.previous) }),
      });
    }
    const Plot = stacked ? BarChart : LineChart;
    // While its last bucket still runs the legend names the dashed step, and so the one line too, beside it.
    const open = lastOpen(buckets, scope.until, scope.interval, now);
    const named = legend ?? (shape.by !== undefined || series.length > 1 || open);
    return (
      <Plot label={c.title} height={height} series={series} buckets={buckets} format={format} axis={(v) => axisText(v, shape.unit)}
        tick={(b) => tick(b, scope.interval)} when={(b) => when(b, scope.interval)} open={open} now={now}
        // A chart whose names a table draws still says what its dashed step, or its lighter bar, is: the day that runs.
        legend={named || 'running'} selected={selected} links={links}
        tooltipHref={(p) => drillFor(c, shape, scope, { bucket: p.bucket })}
        tooltipLabel={() => (traceMeasure(measures[0] ?? '') ? 'View traces' : listsFailed(measures[0] ?? '') ? `View ${FAILED_CALLS}` : 'View calls')}
        onPoint={links ? (key, bucket) => navigate(drillFor(c, shape, scope, { key, bucket })) : undefined} />
    );
  }
  // A number, and a bar list or a table with nothing to split by, is the one value of the range; the faint dash
  // when the range has none.
  if (c.type === 'number' || !shape.by) return <p className={shape.total === null ? 'dash-num dash-none' : 'dash-num'}>{format(shape.total)}</p>;
  const by = shape.by;
  const rows = shape.rows.map((r) => ({ ...r, href: links ? drillFor(c, shape, scope, { key: r.key }) : undefined, title: opensFailed(c) }));
  // A row's name is a name, in the text face, a model's as an operation's or a vendor's: the bar list's rule. Only
  // the keys of a dimension of raw ids say they are one; "Others" is a word.
  if (c.type === 'bar') return <BarList label={c.title} format={format} rows={rows.map((r) => ({ ...r, mono: RAW_IDS.has(by) && r.key !== OTHER }))} />;
  return (
    <DataTable label={c.title} rows={rows} rowKey={(r) => r.key} columns={[
      { key: 'key', header: header(by), cell: (r) => (r.href ? <a className="ent" href={r.href} title={r.title}>{r.label}</a> : r.label) },
      // A period total: a plain number at the right, and at the end of the name's line on a phone. A key with no
      // value has an empty cell, which the table draws as its dash.
      { key: 'value', header: 'In this range', align: 'right', phone: 'end', cell: (r) => (r.value === null ? null : format(r.value)) },
    ]} />
  );
}
