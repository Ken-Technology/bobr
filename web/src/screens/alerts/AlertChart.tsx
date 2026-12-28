// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An alert's chart of the last 24 hours: one line per series, by hour, and the threshold dashed across. The
// alert's peek draws it from the stored alert, and the alert's sheet from the draft, in its preview (Preview),
// both in a chart card: the query is asked again only when the measure, the filter or by change, and the
// threshold line follows the condition without one. The threshold is named in the legend under the plot, beside
// the lines, and not on its line. Under its card the preview says how often the rule would have fired in those
// 24 hours, read from the hours the chart draws, with a link to the calls of the last time.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { count, dateTime, timeOfDay } from '../../lib/format';
import { axisText } from '../../ui/charts/axis';
import { LineChart, seriesClass } from '../../ui/charts/LineChart';
import { ChartCard } from '../../ui/ChartCard';
import { Icon } from '../../ui/kit';
import { drillHref, FAILED_CALLS, listsFailed } from '../analytics/analytics';
import {
  type AlertSpec, buckets, chartQuery, countWords, firedRuns, firedWords, formatValue, iso, lastHourOpen, lastWords, type Line, MAX_LINES, MAX_SERIES, measureTitle,
  measureWords, MIN_CALLS, minutesOf, OVER, type QueryResult, seriesFrom, unitOf, valueText,
} from './alerts';

const HOUR = 3_600_000;
// What the legend calls the dashed last step of a line: the hour that still runs.
export const THIS_HOUR = 'This hour so far';

// lines are every series the rule watches, MAX_SERIES at most: the plot draws the first MAX_LINES of them, and the
// preview reads the rule against them all.
interface ChartAnswer { hours: string[]; open: boolean; lines?: Line[]; additive?: boolean; error?: unknown }

// useChart sends one query when it is drawn, and again only when the measure, filter or by change. null is the
// query still running, and a spec with no measure yet asks nothing.
function useChart(name: string, spec: AlertSpec): ChartAnswer | null {
  const [answer, setAnswer] = useState<ChartAnswer | null>(null);
  const key = JSON.stringify([name, spec.measure, spec.where ?? '', spec.by ?? '']);

  useEffect(() => {
    setAnswer(null);
    if (!spec.measure) return;
    let live = true;
    const q = chartQuery(spec, new Date());
    const hours = buckets(q.since!, q.until!);
    const open = lastHourOpen(hours, q.until!);
    api.send<QueryResult>('POST', '/admin/v1/query', q).then(
      (res) => live && setAnswer({ hours, open, lines: seriesFrom(res, hours, MAX_SERIES), additive: Boolean(res.columns.find((c) => c.kind === 'measure')?.additive) }),
      (error: unknown) => live && setAnswer({ hours, open, error }),
    );
    return () => {
      live = false;
    };
    // key holds what the query reads from spec, so it is asked again only when that changes.
  }, [key]);

  return answer;
}

// thresholdOf is the value the chart draws its threshold at, or undefined when it has no line to draw. With compare
// the threshold is a percent change. A point is one hour, so a measure that adds up (cost, calls, errors) reads
// against the threshold only when the rule counts an hour too; a rate or a percentile reads against it at any window.
function thresholdOf(spec: AlertSpec, additive: boolean): number | undefined {
  const hourly = !additive || minutesOf(spec.window) === 60;
  return spec.compare || !hourly ? undefined : spec.condition.value;
}

// Chart is the chart with its states: waiting, a failed query, no calls, the plot. errorText words the server's
// message when the query fails; the peek shows the message as it is. links false is for the chart of a draft,
// inside a form: it draws no link.
export function Chart({ name, spec, errorText = (m) => m, links }: {
  name: string;
  spec: AlertSpec;
  errorText?(message: string): string;
  links?: boolean;
}): ReactElement {
  return <Body spec={spec} answer={useChart(name, spec)} errorText={errorText} links={links} />;
}

function Body({ spec, answer, errorText, links }: { spec: AlertSpec; answer: ChartAnswer | null; errorText(message: string): string; links?: boolean }): ReactElement {
  if (!answer) return <div className="al-chart al-wait" />;
  if (answer.error) return <p className="al-chart al-msg">{answer.error instanceof ApiError ? errorText(answer.error.message) : 'The chart could not load.'}</p>;
  const lines = answer.lines ?? [];
  if (!lines.length) return <p className="al-chart al-msg">No calls in the last 24 hours.</p>;
  return <Plot spec={spec} hours={answer.hours} open={answer.open} lines={lines.slice(0, MAX_LINES)} additive={answer.additive ?? false} links={links} />;
}

// Plot is the kit's line chart with the alert's words: a line per series by hour and the threshold dashed
// across. With compare the threshold is a percent change, so there is no line to draw. A point is one hour, so
// a measure that adds up (cost, calls, errors) has its line only when the rule counts an hour too: against a
// window of 30 minutes an hour's sum says nothing, and a note says so. While the last hour
// still runs (open), each line's step into it is drawn dashed: that hour holds only part of its calls. The
// legend is this screen's, under the plot in the kit's own list: a swatch and a name per line (the kit's swatches:
// a dot each, or a stroke for a single line), then the threshold with its value, dashed as its line is, in the tone
// of the alert's severity: red for critical, amber for a warning. The
// plot's own threshold label is left empty, as the kit draws it on the line. The legend shows when the alert splits
// by a key, has a threshold or has a dashed step to explain ("This hour so far"); a single line with none of these
// is named by the card's title. A point's value in the tooltip is the measure's own, also
// with compare: a point on the line is not a percent change. The tooltip's heading carries the date: the chart
// spans 24 hours, so its first and its last hour are the same time of day. The chart has the table of its values,
// a row per hour, for a screen reader.
function Plot({ spec, hours, open, lines, additive, links }: {
  spec: AlertSpec;
  hours: string[];
  open: boolean;
  lines: Line[];
  additive: boolean;
  links?: boolean;
}) {
  const minutes = minutesOf(spec.window);
  const threshold = thresholdOf(spec, additive);
  // The threshold has the tone of the alert's severity: red for a critical alert, amber for a warning.
  const tone = spec.severity === 'critical' ? 'fail' : 'warn';
  const unit = unitOf(spec.measure);
  const series = lines.map((l) => ({ key: l.key, label: l.key || (spec.by ? '(none)' : measureWords(spec.measure)), points: l.values }));
  // One line is told by its stroke, several by their dots: as the kit's own legend draws them.
  const stroke = series.length === 1;
  // The hour that still runs holds only part of its calls, so the plot draws each line's step into it dashed. Where
  // a line has that step to draw, the legend says what it is, as the kit's own legend does: after a dashed swatch
  // in the one line's color, or in no line's color where every line has the step.
  const n = hours.length;
  const stepped = open && n > 1 && lines.some((l) => l.values[n - 1] !== null && l.values[n - 2] !== null);
  return (
    <div className="al-chart">
      <LineChart
        // The threshold is in the chart's name, for the table a screen reader gets: its own label is left empty.
        label={`${measureWords(spec.measure)} over the last 24 hours${threshold === undefined ? '' : `, with the threshold at ${valueText(threshold, spec)}`}`}
        series={series}
        buckets={hours}
        format={(v) => formatValue(v, spec.measure)}
        axis={(v) => axisText(v, unit)}
        tick={(b) => timeOfDay(b).slice(0, 5)}
        when={dateTime}
        table
        // No words on the line, where a series crosses them: the legend under the plot names the threshold.
        threshold={threshold === undefined ? undefined : { value: threshold, label: '', tone }}
        height={168}
        open={open}
        legend={false}
        links={links}
      />
      {(Boolean(spec.by) || threshold !== undefined || stepped) && (
        <ul className="ch-legend" aria-label="Legend">
          {series.map((s, i) => (
            <li key={s.key}>
              <i className={stroke ? `${seriesClass({}, i)} ch-sw ch-ln` : seriesClass({}, i)} />
              <span>{s.key || (spec.by ? s.label : measureTitle(spec.measure))}</span>
            </li>
          ))}
          {stepped && <li><i className={stroke ? `${seriesClass({}, 0)} al-step-k` : 'al-step-k'} /><span>{THIS_HOUR}</span></li>}
          {threshold !== undefined && <li><i className={tone === 'warn' ? 'al-thr-k al-thr-warn' : 'al-thr-k'} /><span>Threshold {valueText(threshold, spec)}</span></li>}
        </ul>
      )}
      {spec.compare && (
        <p className="note al-note">
          <Icon name="info" size={14} />
          <span>
            The threshold is a percent change against {spec.compare === 'week' ? 'the same window last week' : 'the previous window'}, so the
            chart has no threshold line.
          </span>
        </p>
      )}
      {!spec.compare && threshold === undefined && minutes !== undefined && (
        <p className="note al-note">
          <Icon name="info" size={14} />
          <span>Each point is an hour of {measureWords(spec.measure)} and the rule counts {lastWords(spec.window)}, so the chart has no threshold line.</span>
        </p>
      )}
    </div>
  );
}

// Fired says, under the preview's card, how often the rule would have fired in the 24 hours the chart shows: each
// run of hours over the threshold is one time. It names the last time, with its peak, and links to the calls of
// those hours, in a new tab so the draft stays as it is. It says nothing while the chart has no threshold to
// read against (a percent change, or a sum against a window that is not an hour), or no calls. While the last hour
// still runs it is left out for a measure that adds up: it holds only part of its sum. It reads every series the
// rule watches, not only the ones the chart draws, and applies the rule's minimum of calls as the server does: an
// hour with fewer decides nothing, and the line under "Would not have fired" names the minimum.
// firedIn is the times the rule would have fired in those hours, the threshold they were read against and the
// minimum of calls an hour needed; undefined while there is nothing to read against.
function firedIn(spec: AlertSpec, answer: ChartAnswer): { runs: ReturnType<typeof firedRuns>; threshold: number; min: number } | undefined {
  const threshold = thresholdOf(spec, answer.additive ?? false);
  if (answer.error || !answer.lines || threshold === undefined) return undefined;
  const { hours } = answer;
  const min = spec.min_calls ?? MIN_CALLS;
  // With no row in all 24 hours the server still reads a rule that has no by and no minimum: as 0, every pass. So
  // "Calls are under 1" fires on a project that sends nothing. Any other rule decides nothing then, and neither
  // does the preview.
  const silent = !answer.lines.length && !spec.by && min === 0;
  const lines = silent ? [{ key: '', values: hours.map(() => null), calls: hours.map(() => 0) }] : answer.lines;
  if (!lines.length) return undefined;
  return { threshold, min, runs: firedRuns(lines, hours, spec.condition, answer.additive && answer.open ? hours.length - 1 : hours.length, min, Boolean(spec.by)) };
}

function Fired({ spec, answer }: { spec: AlertSpec; answer: ChartAnswer }): ReactElement | null {
  const read = firedIn(spec, answer);
  if (!read) return null;
  const { runs, threshold, min } = read;
  const { hours } = answer;
  // The minimum counts what the measure is of: calls, or the traces or the spans of a measure of theirs.
  const enough = min > 0 && (answer.lines ?? []).some((l) => l.calls) ? ` with at least ${count(min)} ${countWords(spec.measure, min)}` : '';
  const than = `${OVER[spec.condition.op] ?? spec.condition.op} ${valueText(threshold, spec)}`;
  // The last time is the run that ended last; of two that ended together, the one that started first.
  const last = runs.reduce<(typeof runs)[number] | undefined>((l, r) => (!l || r.to > l.to || (r.to === l.to && r.from < l.from) ? r : l), undefined);
  const hm = (at: string) => timeOfDay(at).slice(0, 5);
  const until = last && iso(Date.parse(hours[last.to]) + HOUR);
  return (
    <>
      <h3 className="al-fired-h">{firedWords(runs.length)}</h3>
      {last && until ? (
        <>
          <p>
            In the last 24 hours, read by the hour. The last time was from {dateTime(hours[last.from])} to {hm(until)}
            {spec.by && last.key ? ` for ${last.key}` : ''}, with {measureWords(spec.measure)} at {valueText(last.peak, spec)} at its {spec.condition.op.startsWith('<') ? 'lowest' : 'peak'}.
          </p>
          <p className="al-fired-l">
            <a className="qlink" target="_blank" rel="noreferrer"
              href={drillHref({ where: spec.where, by: spec.by && last.key ? [spec.by] : [], keys: spec.by && last.key ? [last.key] : [], measure: spec.measure, since: hours[last.from], until })}>
              View the {listsFailed(spec.measure) ? FAILED_CALLS : 'calls'} from {hm(hours[last.from])} to {hm(until)}<Icon name="arrow" size={12} />
            </a>
          </p>
        </>
      ) : <p>No hour of the last 24{enough} was {than}.</p>}
    </>
  );
}

// Preview is the sheet's preview while an alert is written: the draft's chart of the last 24 hours in a chart
// card, and under it how often the rule would have fired (Fired). where is the filter the chart asks with: it
// follows the draft once the typing stops. The heading and the line under it are styled by the sheet, as the first
// things in its preview. onFired is told Fired's heading ("Would have fired twice") each time it changes, and
// undefined while there is none: the form says it under the rule on a phone, where the preview is far below.
export function Preview({ spec, where, onFired }: { spec: AlertSpec; where?: string; onFired?(words: string | undefined): void }): ReactElement {
  const full: AlertSpec = { ...spec, where, condition: spec.condition ?? ({ op: '>' } as AlertSpec['condition']) };
  const answer = useChart('', full);
  // The rule reads against the chart only once it has a number to compare with.
  const whole = Number.isFinite(full.condition.value);
  const read = spec.measure && answer && whole ? firedIn(full, answer) : undefined;
  const words = read ? firedWords(read.runs.length) : undefined;
  useEffect(() => onFired?.(words), [words, onFired]);
  return (
    <>
      <h3>Preview</h3>
      <p>The last 24 hours against this rule. A filter applies once you stop typing.</p>
      <ChartCard title={spec.measure ? `${measureTitle(spec.measure)} by hour` : 'No metric yet'} subtitle={where || 'Every call'}>
        {spec.measure ? (
          <Body spec={full} answer={answer} links={false} errorText={(m) => `The filter could not run: ${m}`} />
        ) : (
          <p className="al-chart al-msg">Pick a metric to see its chart.</p>
        )}
      </ChartCard>
      {spec.measure && answer && whole && <Fired spec={full} answer={answer} />}
    </>
  );
}
