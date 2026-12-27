// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An alert's chart of the last 24 hours: one line per series, by hour, and the threshold dashed across. The
// alert's peek draws it from the stored alert, and the alert's sheet from the draft, in its preview (Preview),
// both in a chart card: the query is asked again only when the measure, the filter or by change, and the
// threshold line follows the condition without one.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { dateTime, timeOfDay } from '../../lib/format';
import { axisText } from '../../ui/charts/axis';
import { LineChart } from '../../ui/charts/LineChart';
import { ChartCard } from '../../ui/ChartCard';
import { Icon } from '../../ui/kit';
import {
  type AlertSpec, buckets, chartQuery, formatValue, lastHourOpen, lastWords, type Line, measureTitle, measureWords, minutesOf, type QueryResult,
  seriesFrom, unitOf, valueText,
} from './alerts';

interface ChartAnswer { hours: string[]; open: boolean; lines?: Line[]; additive?: boolean; error?: unknown }

// Chart sends one query when it is drawn, and again only when the measure, filter or by change. errorText
// words the server's message when the query fails; the peek shows the message as it is. links false is for the
// chart of a draft, inside a form: it draws no link.
export function Chart({ name, spec, errorText = (m) => m, links }: {
  name: string;
  spec: AlertSpec;
  errorText?(message: string): string;
  links?: boolean;
}): ReactElement {
  const [answer, setAnswer] = useState<ChartAnswer | null>(null);
  const key = JSON.stringify([name, spec.measure, spec.where ?? '', spec.by ?? '']);

  useEffect(() => {
    let live = true;
    const q = chartQuery(spec, new Date());
    const hours = buckets(q.since!, q.until!);
    const open = lastHourOpen(hours, q.until!);
    setAnswer(null);
    api.send<QueryResult>('POST', '/admin/v1/query', q).then(
      (res) => live && setAnswer({ hours, open, lines: seriesFrom(res, hours), additive: Boolean(res.columns.find((c) => c.kind === 'measure')?.additive) }),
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
  return <Plot spec={spec} hours={answer.hours} open={answer.open} lines={lines} additive={answer.additive ?? false} links={links} />;
}

// Plot is the kit's line chart with the alert's words: a line per series by hour and the threshold dashed
// across. With compare the threshold is a percent change, so there is no line to draw. A point is one hour, so
// a measure that adds up (cost, calls, errors) has its line only when the rule counts an hour too: against a
// window of 30 minutes an hour's sum says nothing, and a note says so. While the last hour
// still runs (open), each line's step into it is drawn dashed: that hour holds only part of its calls. The
// legend shows only when the alert splits by a key; without one the single line is named by the measure. A
// point's value in the tooltip is the measure's own, also with compare: a point on the line is not a
// percent change. The tooltip's heading carries the date: the chart spans 24 hours, so its first and its last
// hour are the same time of day. The chart has the table of its values, a row per hour, for a screen reader.
function Plot({ spec, hours, open, lines, additive, links }: {
  spec: AlertSpec;
  hours: string[];
  open: boolean;
  lines: Line[];
  additive: boolean;
  links?: boolean;
}) {
  // A point is one hour. A measure that adds up (cost, calls) reads against the threshold only when the rule
  // counts an hour too; a rate or a percentile reads against it at any window.
  const minutes = minutesOf(spec.window);
  const hourly = !additive || minutes === 60;
  const threshold = spec.compare || !hourly ? undefined : spec.condition.value;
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
        when={dateTime}
        table
        threshold={threshold === undefined ? undefined : { value: threshold, label: `Threshold ${valueText(threshold, spec)}` }}
        height={168}
        open={open}
        legend={Boolean(spec.by)}
        links={links}
      />
      {spec.compare && (
        <p className="note">
          <Icon name="info" size={14} />
          <span>
            The threshold is a percent change against {spec.compare === 'week' ? 'the same window last week' : 'the previous window'}, so the
            chart has no threshold line.
          </span>
        </p>
      )}
      {!spec.compare && !hourly && minutes !== undefined && (
        <p className="note">
          <Icon name="info" size={14} />
          <span>Each point is an hour of {measureWords(spec.measure)} and the rule counts {lastWords(spec.window)}, so the chart has no threshold line.</span>
        </p>
      )}
    </div>
  );
}

// Preview is the sheet's preview while an alert is written: the draft's chart of the last 24 hours in a chart
// card. where is the filter the chart asks with: it follows the draft once the typing stops. The heading and
// the line under it are styled by the sheet, as the first things in its preview.
export function Preview({ spec, where }: { spec: AlertSpec; where?: string }): ReactElement {
  return (
    <>
      <h3>Preview</h3>
      <p>The last 24 hours against this rule. A filter applies once you stop typing.</p>
      <ChartCard className="al-prev" title={spec.measure ? `${measureTitle(spec.measure)} by hour` : 'No metric yet'} subtitle={where || 'Every call'}>
        {spec.measure ? (
          <Chart name="" links={false} spec={{ ...spec, where, condition: spec.condition ?? ({ op: '>' } as AlertSpec['condition']) }}
            errorText={(m) => `The filter could not run: ${m}`} />
        ) : (
          <p className="al-chart al-msg">Pick a metric to see its chart.</p>
        )}
      </ChartCard>
    </>
  );
}
