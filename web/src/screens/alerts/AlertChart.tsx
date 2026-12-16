// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An alert's chart of the last 24 hours: one line per series, by hour, and the threshold dashed across. The
// alert's panel draws it from the stored alert, and the alert form from the draft, as a live preview: the
// query is asked again only when the measure, the filter or by change, and the threshold line follows the
// condition without one.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, duration, money, percent, timeOfDay, tokens } from '../../lib/format';
import {
  type AlertSpec, buckets, chartQuery, lastHourOpen, type Line, measureWords, niceMax, type QueryResult, seriesFrom, unitOf, valueText,
} from './alerts';

interface ChartAnswer { hours: string[]; open: boolean; lines?: Line[]; error?: unknown }

// Chart sends one query when it is drawn, and again only when the measure, filter or by change. errorText
// words the server's message when the query fails; the panel shows the message as it is.
export function Chart({ name, spec, errorText = (m) => m }: { name: string; spec: AlertSpec; errorText?(message: string): string }): ReactElement {
  const [answer, setAnswer] = useState<ChartAnswer | null>(null);
  const key = JSON.stringify([name, spec.measure, spec.where ?? '', spec.by ?? '']);

  useEffect(() => {
    let live = true;
    const q = chartQuery(spec, new Date());
    const hours = buckets(q.since!, q.until!);
    const open = lastHourOpen(hours, q.until!);
    setAnswer(null);
    api.send<QueryResult>('POST', '/admin/v1/query', q).then(
      (res) => live && setAnswer({ hours, open, lines: seriesFrom(res, hours) }),
      (error: unknown) => live && setAnswer({ hours, open, error }),
    );
    return () => {
      live = false;
    };
    // key holds what the query reads from spec, so it is asked again only when that changes.
  }, [key]);

  if (!answer) return <div className="al-chart al-wait" />;
  if (answer.error) return <p className="al-chart al-msg">{answer.error instanceof ApiError ? errorText(answer.error.message) : 'The chart could not load.'}</p>;
  const lines = answer.lines ?? [];
  if (!lines.length) return <p className="al-chart al-msg">No calls in the last 24 hours.</p>;
  return <Plot spec={spec} hours={answer.hours} open={answer.open} lines={lines} />;
}

const W = 400;
const H = 168;
const L = 48;
const R = 8;
const T = 12;
const B = 22;

// axis is a y label in the measure's unit, short: "$1.2k", "40%", "820 ms", "1.2k".
function axis(v: number, measure: string): string {
  switch (unitOf(measure)) {
    case 'ratio':
      return percent(v);
    case 'ms':
      return duration(v);
    case 'usd':
      return v >= 1000 ? `$${tokens(v)}` : Number.isInteger(v) ? `$${count(v)}` : money(v);
    default:
      return v >= 1000 ? tokens(v) : count(v);
  }
}

// path draws values as one line, broken where a value is missing; a lone point is a dot.
function path(values: (number | null)[], x: (i: number) => number, y: (v: number) => number): string {
  let out = '';
  let pen = false;
  values.forEach((v, i) => {
    if (v === null) {
      pen = false;
      return;
    }
    const p = `${x(i).toFixed(1)},${y(v).toFixed(1)}`;
    out += pen ? `L${p}` : `M${p}${(values[i + 1] ?? null) === null ? 'h0' : ''}`;
    pen = true;
  });
  return out;
}

// Plot is the hand-drawn chart: a line per series and the threshold dashed across. With compare
// the threshold is a percent change, so there is no line to draw. While the last hour still runs
// (open), each line's step into it is drawn dashed: that hour holds only part of its calls.
function Plot({ spec, hours, open, lines }: { spec: AlertSpec; hours: string[]; open: boolean; lines: Line[] }) {
  const threshold = spec.compare ? undefined : spec.condition.value;
  const values = lines.flatMap((l) => l.values).filter((v): v is number => v !== null);
  const { top, step } = niceMax(Math.max(0, ...values, threshold ?? 0));
  const n = hours.length;
  const x = (i: number) => L + (i * (W - L - R)) / Math.max(1, n - 1);
  const y = (v: number) => T + (1 - v / top) * (H - T - B);
  const ticks = [...new Set([0, Math.floor((n - 1) / 2), n - 1])];
  const label = threshold === undefined ? '' : `Threshold ${valueText(threshold, spec)}`;
  return (
    <div className="al-chart">
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`${measureWords(spec.measure)} over the last 24 hours`}>
        {[0, step, 2 * step, top].map((v) => (
          <g key={v}>
            <line className="al-grid" x1={L} x2={W - R} y1={y(v)} y2={y(v)} />
            <text x={L - 8} y={y(v) + 3.5} textAnchor="end">{axis(v, spec.measure)}</text>
          </g>
        ))}
        {ticks.map((i) => (
          <text key={i} x={x(i)} y={H - 6} textAnchor={i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle'}>{timeOfDay(hours[i]).slice(0, 5)}</text>
        ))}
        {threshold !== undefined && (
          <g className="al-thr">
            <line x1={L} x2={W - R} y1={y(threshold)} y2={y(threshold)} strokeDasharray="5 4" aria-label={label} />
            {/* At the left end: the live lines end on the right, where they would cross the label. */}
            <text x={L} y={y(threshold) - 4} textAnchor="start">{label}</text>
          </g>
        )}
        {lines.map((l, i) => {
          const cls = `al-line al-s${i + 1}`;
          if (!open || l.values[n - 1] === null) return <path key={l.key} className={cls} data-series={l.key} d={path(l.values, x, y)} />;
          return (
            <g key={l.key}>
              <path className={cls} data-series={l.key} d={path(l.values.map((v, j) => (j < n - 1 ? v : null)), x, y)} />
              <path className={`${cls} al-open`} d={path(l.values.map((v, j) => (j >= n - 2 ? v : null)), x, y)}><title>This hour so far</title></path>
            </g>
          );
        })}
      </svg>
      {spec.compare && (
        <p className="al-note">
          The threshold is a percent change against {spec.compare === 'week' ? 'the same window last week' : 'the previous window'}, so the
          chart has no threshold line.
        </p>
      )}
      {spec.by && (
        <ul className="al-legend" aria-label="Legend">
          {lines.map((l, i) => <li key={l.key}><i className={`al-s${i + 1}`} />{l.key || '(none)'}</li>)}
        </ul>
      )}
    </div>
  );
}
