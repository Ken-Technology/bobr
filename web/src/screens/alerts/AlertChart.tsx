// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An alert's chart of the last 24 hours: one line per series, by hour, and the threshold dashed across. The
// alert's panel draws it from the stored alert, and the alert form from the draft, as a live preview: the
// query is asked again only when the measure, the filter or by change, and the threshold line follows the
// condition without one.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { dateShort, timeOfDay } from '../../lib/format';
import { axisText } from '../../ui/charts/axis';
import { LineChart } from '../../ui/charts/LineChart';
import {
  type AlertSpec, buckets, chartQuery, formatValue, lastHourOpen, type Line, measureWords, type QueryResult, seriesFrom, unitOf, valueText,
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

// Plot is the kit's line chart with the alert's words: a line per series by hour and the threshold dashed
// across. With compare the threshold is a percent change, so there is no line to draw. While the last hour
// still runs (open), each line's step into it is drawn dashed: that hour holds only part of its calls. The
// legend shows only when the alert splits by a key; without one the single line is named by the measure. A
// point's value in the tooltip is the measure's own, also with compare: a point on the line is not a
// percent change. The tooltip's heading carries the date: the chart spans 24 hours, so its first and its last
// hour are the same time of day. The chart stands outside a chart card, so it asks for the table of its values
// itself (table): a row per hour, for a screen reader.
function Plot({ spec, hours, open, lines }: { spec: AlertSpec; hours: string[]; open: boolean; lines: Line[] }) {
  const threshold = spec.compare ? undefined : spec.condition.value;
  const unit = unitOf(spec.measure);
  return (
    <div className="al-chart">
      <LineChart
        label={`${measureWords(spec.measure)} over the last 24 hours`}
        series={lines.map((l) => ({ key: l.key, label: l.key || (spec.by ? '(none)' : measureWords(spec.measure)), points: l.values }))}
        buckets={hours}
        format={(v) => formatValue(v, spec.measure)}
        axis={(v) => axisText(v, unit)}
        tick={(b) => timeOfDay(b).slice(0, 5)}
        when={(b) => `${dateShort(b)}, ${timeOfDay(b).slice(0, 5)}`}
        table
        threshold={threshold === undefined ? undefined : { value: threshold, label: `Threshold ${valueText(threshold, spec)}` }}
        height={168}
        open={open}
        legend={Boolean(spec.by)}
      />
      {spec.compare && (
        <p className="al-note">
          The threshold is a percent change against {spec.compare === 'week' ? 'the same window last week' : 'the previous window'}, so the
          chart has no threshold line.
        </p>
      )}
    </div>
  );
}
