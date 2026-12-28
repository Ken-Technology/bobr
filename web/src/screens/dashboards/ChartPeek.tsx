// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A chart opened large, over its dashboard: the plot in its card, its series as a table that compares each with
// an earlier window, and the calls behind it. A line of the table chosen narrows the plot and the calls to it.
// Its card names the top keys and counts the rest; here every key has its line, in the plot and in the table, up to
// the most one answer names.
import { type ReactElement, type ReactNode, useState } from 'react';
import type { CallList } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { ChartCard } from '../../ui/ChartCard';
import { seriesClass } from '../../ui/charts/LineChart';
import { type Column, DataTable } from '../../ui/DataTable';
import { Icon, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { Peek } from '../../ui/Peek';
import { FAILED_CALLS, formatValue, OTHER } from '../analytics/analytics';
import { groupCalls } from '../calls/calls';
import { callColumns, callDay, callId, digitsOf } from '../calls/columns';
import { shareText } from '../spend/data';
import { DashChart, opensFailed } from './DashChart';
import { byWord, emptyOf, subtitleOf } from './DashGrid';
import { against, behind, type Open, peekRequests, type SeriesRow, seriesRows } from './peek';
import { type Scope, shapeOf } from './plan';
import { type ChartDef, type Dashboard, EVERY } from './presets';
import { headTotal } from './total';
import { useDashboard } from './useDashboard';

// The call list's columns the peek keeps, in the list's order.
const CALL_COLUMNS = ['status', 'operation', 'started', 'duration', 'cost', 'model', 'vendor'];
const LISTED = 20;
const callHref = (id: string) => href('calls', id);

export function ChartPeek({ dashboard: d, chart: c, scope, now, open, onOpen, onClose, onPrev, onNext, position, byLabel, words, controls, actions }: {
  dashboard: Pick<Dashboard, 'lead'>;
  chart: ChartDef;
  scope: Scope;
  now: Date;
  open: Open;
  onOpen(o: Open): void; // the person changed how it compares or ranks
  onClose(): void;
  onPrev?(): void;
  onNext?(): void;
  position?: string; // "2 of 6"
  byLabel?: string;
  words?: [now: string, before: string]; // how a comparison's legend names the range and the window before it
  controls?: ReactNode; // drawn over the plot
  actions?: ReactNode; // drawn in the peek's bar: the range chip, and what a chart of its own adds
}): ReactElement {
  const [picked, setPicked] = useState<string>();
  const p = peekRequests(d, c, scope, open);
  const { answerOf, reload } = useDashboard(p.requests.map((r) => (r.spec.by?.length ? { ...r, spec: { ...r.spec, limit: EVERY } } : r)));
  const series = answerOf(p.series);
  const table = answerOf(p.table);
  // The open chart always compares, so a chart that is not split has the line of the earlier window.
  const shape = series.data && shapeOf(c, { ...scope, compare: true }, series.data, p.buckets);
  const none = series.data !== undefined && series.data.rows.length === 0;
  const failed = series.error !== undefined && series.error !== null;
  const rows = table.data && !none ? seriesRows(c, scope, table.data) : [];
  const row = rows.find((r) => !r.all && r.key === picked);
  // What is behind the whole chart, and behind what is listed now: the chosen line's, else the chart's.
  const whole = shape && !none ? behind(c, shape, scope) : undefined;
  const list = shape && !none && row ? behind(c, shape, scope, { key: row.key, value: row.value }) : whole;
  // A chart of several measures has a line per measure, which is then the line's key.
  const several = (c.query.measures?.length ?? 0) > 1;
  // A list of failures says so on its link: it holds every call with an attempt that failed, more than an error rate
  // counts.
  const failing = opensFailed(c, several && row ? row.key : undefined) !== undefined;
  const calls = useApi<CallList>(list?.query ? '/admin/v1/calls' : null, list?.query && { ...list.query, limit: LISTED });
  const found = groupCalls(calls.data?.calls ?? []);
  const format = (v: number | null) => (shape ? formatValue(v, shape.unit) : '');
  // A split chart, and a chart of several measures, is named by the table under it: each line beside its swatch.
  const split = shape !== undefined && (shape.by !== undefined || several);
  // swatch is the color class of a line of the table: its series' in the plot, by its place there.
  const swatch = (key: string): string | undefined => {
    const i = shape && split ? shape.lines.findIndex((l) => l.key === key) : -1;
    return shape && i >= 0 ? seriesClass(shape.lines[i], i) : undefined;
  };
  // The keys the answer names, when it folded the rest into Others.
  const top = rows.some((r) => r.key === OTHER) ? rows.filter((r) => !r.all && r.key !== OTHER).length : 0;
  const by = shape?.by ? byWord(shape.by, byLabel) : 'series';
  const every: Column<SeriesRow>[] = [
    { key: 'key', header: by[0].toUpperCase() + by.slice(1),
      cell: (r) => {
        const sw = r.all ? undefined : swatch(r.key);
        return (
          <span className="dash-pk-name">
            {sw && <i className={`ch-sw ${sw}`} aria-hidden="true" />}
            {r.all ? <b className="dash-pk-all">{r.label}</b>
              : shape ? <a className="ent" href={behind(c, shape, scope, { key: r.key, value: r.value }).href} title={opensFailed(c, several ? r.key : undefined)}>{r.label}</a>
                : r.label}
          </span>
        );
      } },
    // A period total: a plain number at the right, and at the end of the name's line on a phone. A line with no
    // value has an empty cell, which the table draws as its dash.
    { key: 'value', header: 'Total', align: 'right', phone: 'end',
      cell: (r) => (r.value === null ? null : r.all ? <b className="dash-pk-all">{format(r.value)}</b> : format(r.value)) },
    { key: 'share', header: 'Share', align: 'right', phone: 'line', phoneLabel: true, cell: (r) => (r.share === null ? null : shareText(r.share, 1)) },
    { key: 'previous', header: 'Before', align: 'right', phone: 'hide', cell: (r) => (r.previous === undefined ? null : format(r.previous)) },
    { key: 'change', header: against(scope, open), align: 'right', phone: 'line', phoneLabel: true, cell: (r) => r.change || null },
  ];
  // A ratio, a percentile and a chart of several measures have no share of a whole. A share that rounds to nothing
  // reads "<0.1%", as on Spend.
  const columns = every.filter((col) => col.key !== 'share' || rows.some((r) => r.share !== null));

  return (
    <Peek title={c.title} size="wide" onClose={onClose} onPrev={onPrev} onNext={onNext} position={position} actions={actions} link>
      <div className="dash-pk-body">
        {controls}
        <ChartCard title={c.title} subtitle={subtitleOf(c, scope, byLabel)} loading={series.loading} error={series.error} onRetry={reload}
          empty={none ? emptyOf(c, scope) : undefined}
          total={shape && c.type !== 'number' && shape.total !== null ? headTotal(shape.total, shape.unit, opensFailed(c)) : undefined} totalHref={whole?.href}>
          {shape && (
            <DashChart chart={c} shape={shape} scope={scope} buckets={p.buckets} now={now} height={260} selected={row?.key}
              words={open.compare === 'week' ? [words?.[0] ?? 'This window', 'A week earlier'] : words}
              legend={split && !table.error ? false : undefined} />
          )}
        </ChartCard>

        {/* The head stays while the next answer loads, so the switch a person pressed keeps the focus. */}
        {!none && !failed && (
          <section className="dash-pk-sec" aria-label="Series">
            <div className="dash-pk-h">
              <h2>Series</h2>
              <span className="dash-pk-sub">{top > 0 ? `The top ${count(top)} and the rest` : ''}</span>
              <span className="dash-pk-ctl">
                <Segmented size="sm" label="Compare" value={open.compare} onChange={(compare) => onOpen({ ...open, compare })}
                  options={[{ value: 'previous', label: 'Window before' }, { value: 'week', label: 'Week earlier' }]} />
                <Segmented size="sm" label="Order" value={open.order} onChange={(order) => onOpen({ ...open, order })}
                  options={[{ value: 'value', label: 'Value' }, { value: 'change', label: 'Change' }]} />
              </span>
            </div>
            <ListBody className="card" label="Series" loading={table.loading} rows={4} error={table.error} onRetry={reload}>
              <DataTable label="Series" rows={rows} columns={columns} rowKey={(r) => (r.all ? ' all' : r.key)}
                activeKey={row?.key} onRowClick={(r) => setPicked(r.all || r.key === picked ? undefined : r.key)} />
            </ListBody>
          </section>
        )}

        {list && (
          <section className="dash-pk-sec" aria-label={list.traces ? 'Traces behind this chart' : 'Calls behind this chart'}>
            <div className="dash-pk-h">
              <h2>{list.traces ? 'Traces' : 'Calls'} behind {row ? row.label : 'this chart'}</h2>
              <span className="dash-pk-sub">{calls.data?.next_cursor ? `The first ${count(found.length)}` : ''}</span>
              <a className="qlink" href={list.href}>{list.traces ? 'See the traces' : failing ? `See all ${FAILED_CALLS}` : 'See all calls'}<Icon name="chevr" size={14} /></a>
            </div>
            {!list.traces && (
              // The call list's cells take their look from rules under the table itself (screens/calls/calls.css).
              <div className="dash-pk-calls">
                {/* count is given only as 0, for the empty state: a count over 0 would draw the list's footer. */}
                <ListBody className="card" label="Calls behind this chart" noun={['call', 'calls']} loading={calls.loading} rows={5} error={calls.error} onRetry={calls.reload}
                  count={found.length === 0 ? 0 : undefined}
                  empty={{ icon: 'calls', title: `No calls behind ${row ? row.label : 'this chart'}`, body: 'No call of the range matches what the chart counts.',
                    link: { label: 'Open the call list', href: list.href } }}>
                  {/* As in the call list: the calls sit under their day, so a start is its time alone, and a call's name
                      is its own link (the column's), so a press on the row opens the call. A row is one line, as there. */}
                  <DataTable label="Calls behind this chart" rows={found} rowKey={(g) => callId(g) || String(found.indexOf(g))}
                    groupBy={(g) => callDay(g, now)} onRowClick={(g) => { if (callId(g)) navigate(callHref(callId(g))); }}
                    columns={callColumns({ now, href: callHref, days: true, costDigits: digitsOf(found), oneLine: true }).filter((col) => CALL_COLUMNS.includes(col.key))} />
                </ListBody>
              </div>
            )}
          </section>
        )}
      </div>
    </Peek>
  );
}
