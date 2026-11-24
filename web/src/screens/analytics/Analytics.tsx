// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics page: one measure broken down by one dimension over a time range, as a chart of the
// top series plus Others and a table under it. The view lives in the address, and each view sends two
// queries to POST /admin/v1/query: the series over time and the table's totals.
import { type ReactNode, useRef, useState } from 'react';
import { percent } from '../../lib/format';
import { navigate } from '../../shell/route';
import { Button, Card, EmptyState, ErrorState, PageHeader, Segmented } from '../../ui/kit';
import {
  buckets,
  BYS,
  formatValue,
  MEASURES,
  measureOf,
  OTHER,
  type QueryResult,
  type QuerySpec,
  type RangeName,
  RANGES,
  rangeOf,
  seriesFrom,
  specs,
  tableFrom,
  titleFor,
  useQuery,
  type View,
  viewFrom,
  viewQuery,
} from './analytics';
import { Chart } from './Chart';

// Shown is the last view the page answered, kept on screen while the next one loads.
interface Shown { view: View; spec: QuerySpec; series: QueryResult; table: QueryResult }

function go(v: View): void {
  const q = viewQuery(v);
  navigate('#/analytics' + (q ? '?' + q : ''));
}

export function Analytics({ query }: { query: URLSearchParams }) {
  const view = viewFrom(query);
  const id = viewQuery(view);
  // now moves only with the view or a refresh, so a re-render keeps the window and sends nothing new.
  const [fresh, setFresh] = useState(0);
  const clock = useRef<{ id: string; fresh: number; now: Date } | null>(null);
  if (clock.current?.id !== id || clock.current.fresh !== fresh) clock.current = { id, fresh, now: new Date() };
  const spec = specs(view, clock.current.now);
  const series = useQuery(spec.series);
  const table = useQuery(spec.table);
  // refresh asks both queries again over a window that ends now: two queries, as for a new view.
  const refresh = () => {
    setFresh((f) => f + 1);
    series.reload();
    table.reload();
  };
  const [pick, setPick] = useState<{ view: string; key: string } | null>(null);
  const selected = pick && pick.view === id ? pick.key : undefined;

  const last = useRef<Shown | null>(null);
  if (series.data && table.data) last.current = { view, spec: spec.series, series: series.data, table: table.data };
  const shown = last.current;

  const error = series.error ?? table.error;
  let body: ReactNode;
  if (error) {
    body = <ErrorState error={error} onRetry={() => { series.reload(); table.reload(); }} />;
  } else if (!shown) {
    body = <div className="an-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!shown.table.rows.length && !shown.series.rows.length) {
    body = (
      <EmptyState className="an-empty" title="No calls in this window" action={<Button size="sm" onClick={refresh}>Refresh</Button>}>
        Calls made through bobr show up here within a minute.
      </EmptyState>
    );
  } else {
    body = (
      <Answer
        shown={shown}
        stale={series.loading || table.loading}
        selected={selected}
        onSelect={(key) => setPick(key === selected ? null : { view: id, key })}
      />
    );
  }

  return (
    <div className="an">
      <PageHeader icon="chart" title={titleFor(view)} />
      <div className="scroll">
        <div className="content">
          <div className="an-bar">
            <Segmented<RangeName>
              label="Time range"
              value={view.range}
              options={RANGES.map((r) => ({ value: r.name, label: r.label }))}
              onChange={(range) => go({ ...view, range })}
            />
          </div>
          <Card>
            <div className="an-pick">
              <select
                className="input an-select"
                aria-label="Measure"
                value={view.measure}
                onChange={(e) => go({ ...view, measure: e.target.value })}
              >
                {MEASURES.map((m) => <option key={m.name} value={m.name}>{m.label}</option>)}
              </select>
              <span aria-hidden="true">by</span>
              <select
                className="input an-select"
                aria-label="Break down by"
                value={view.by}
                onChange={(e) => go({ ...view, by: e.target.value })}
              >
                {BYS.map((b) => <option key={b.name} value={b.name}>{b.label}</option>)}
              </select>
            </div>
            {body}
          </Card>
        </div>
      </div>
    </div>
  );
}

// Answer is the chart and the table of one answered view.
function Answer({ shown, stale, selected, onSelect }: {
  shown: Shown;
  stale: boolean;
  selected?: string;
  onSelect(key: string): void;
}) {
  const { view, spec } = shown;
  const m = measureOf(view.measure);
  const range = rangeOf(view.range);
  const by = BYS.find((b) => b.name === view.by)?.label ?? view.by;
  const bks = buckets(spec.since!, spec.until!, range.interval);
  const lines = seriesFrom(shown.series, bks);
  const rows = tableFrom(shown.table);
  // A table row wears its line's color when the chart draws it. A key past SERIES, which only a server
  // that answers more than limit keys sends, has no line: the chart adds it to Others, so its row has no
  // swatch and selecting it highlights no line. Task 20: fold it in the table too if that ever happens.
  const color = new Map(lines.map((s, i) => [s.key, s.key === OTHER ? 'an-other' : `an-s${i + 1}`]));

  return (
    <div className={stale ? 'an-answer an-stale' : 'an-answer'}>
      <Chart
        buckets={bks}
        series={lines}
        unit={m.unit}
        interval={range.interval}
        selected={selected}
        ariaLabel={`${titleFor(view)}, last ${range.label}`}
      />
      <div className="an-tablewrap">
        <table className="an-table">
          <thead>
            <tr>
              <th>{by.charAt(0).toUpperCase() + by.slice(1)}</th>
              <th>{m.label}</th>
              <th>Share</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const on = r.key === selected;
              return (
                <tr key={r.key} aria-selected={on} className={on ? 'on' : undefined} onClick={() => onSelect(r.key)}>
                  <td>
                    <button type="button" className={r.key === OTHER || r.key === '' ? 'an-key muted' : 'an-key mono'} aria-pressed={on} title={r.label}>
                      <i className={color.get(r.key) ?? 'an-none'} aria-hidden="true" />
                      <span>{r.label}</span>
                    </button>
                  </td>
                  <td>{formatValue(r.value, m.unit)}</td>
                  <td>{r.share === null ? '' : percent(r.share)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
}
