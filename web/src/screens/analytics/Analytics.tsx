// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics page: one measure broken down by one dimension over a time range, as a chart of the
// top series plus Others and a table under it (a list on a phone). The header holds the views menu,
// titled after the view the page shows, and Save; the bar holds the filter, the range and compare. The
// view lives in the address, and each view sends two queries to POST /admin/v1/query: the series over
// time and the table's totals. A row or a chart point drills through to the call list.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client';
import { percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, EmptyState, ErrorState, Icon, Segmented } from '../../ui/kit';
import { byFor, bysOf, TRACE_BYS, TRACE_MEASURES, traceDrillHref, traceMeasure, traceSpecs, traceView } from '../traces/list';
import {
  buckets,
  BYS,
  changeText,
  columnOf,
  drillHref,
  fixView,
  formatValue,
  grainFor,
  type Interval,
  lastOpen,
  MEASURES,
  measureOf,
  openSaved,
  OTHER,
  type QueryResult,
  type QuerySpec,
  RANGES,
  rangeText,
  saveQuery,
  seriesFrom,
  specs,
  tableFrom,
  titleOf,
  useQuery,
  type View,
  viewFrom,
  type ViewList,
  viewQuery,
} from './analytics';
import { Chart } from './Chart';
import { SaveView, ViewsMenu } from './ViewsMenu';
import { WhereBar } from './WhereBar';

// Shown is the last view the page answered, kept on screen while the next one loads or is refused.
interface Shown { view: View; spec: QuerySpec; series: QueryResult; table: QueryResult }

function go(v: View): void {
  const q = viewQuery(v);
  navigate('#/analytics' + (q ? '?' + q : ''));
}

const COMPARE = [{ value: 'off', label: 'Off' }, { value: 'previous', label: 'Previous' }, { value: 'week', label: 'Last week' }];
const ORDER = [{ value: 'value', label: 'Value' }, { value: 'change', label: 'Change' }];

export function Analytics({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const view = traceView(viewFrom(query), query);
  const id = viewQuery(view);
  // now moves only with the view or a refresh, so a re-render keeps the window and sends nothing new.
  const [fresh, setFresh] = useState(0);
  const clock = useRef<{ id: string; fresh: number; now: Date } | null>(null);
  if (clock.current?.id !== id || clock.current.fresh !== fresh) clock.current = { id, fresh, now: new Date() };
  const now = clock.current.now;
  const spec = traceSpecs(specs(view, now), view.measure);
  const series = useQuery(spec.series);
  const table = useQuery(spec.table);
  const list = useApi<ViewList>('/admin/v1/views');
  const all = list.data?.views;
  const views = (all ?? []).filter((v) => v.page === 'analytics');
  // Each time the list comes, a view named in the address opens as the server runs it (or is dropped when
  // there is none), so a link that names a view without its pickers draws no answer as another measure.
  const shownView = useRef(view);
  shownView.current = view;
  useEffect(() => {
    const fix = all && fixView(shownView.current, all);
    if (fix) go(fix);
  }, [all]);
  const [menu, setMenu] = useState<'views' | 'save' | null>(null);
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

  // change sets part of the view and closes a saved view, so the page sends its whole query again.
  const change = (patch: Partial<View>) => go({ ...view, view: undefined, ...patch });

  const error = series.error ?? table.error;
  // A query the server refuses (400, a filter it cannot read) keeps the last answer, its message under the filter.
  const refused = error instanceof ApiError && error.status === 400 && shown ? error.message : undefined;
  let body: ReactNode;
  if (error && !refused) {
    body = <ErrorState error={error} onRetry={() => { series.reload(); table.reload(); }} />;
  } else if (!shown) {
    body = <div className="an-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!shown.table.rows.length && !shown.series.rows.length) {
    // A filter that matches nothing says so and offers to clear it, rather than reading as an empty window.
    // A trace or span measure counts the traces apps send, not the calls made through bobr.
    const what = traceMeasure(shown.view.measure) ? 'traces' : 'calls';
    body = shown.view.where ? (
      <EmptyState className="an-empty" title={`No ${what} match these filters`}
        action={<Button size="sm" onClick={() => change({ where: undefined })}>Clear filters</Button>} />
    ) : what === 'traces' ? (
      <EmptyState className="an-empty" title="No traces in this window" action={<Button size="sm" onClick={refresh}>Refresh</Button>}>
        Traces your apps send to bobr show up here.
      </EmptyState>
    ) : (
      <EmptyState className="an-empty" title="No calls in this window" action={<Button size="sm" onClick={refresh}>Refresh</Button>}>
        Calls made through bobr show up here within a minute.
      </EmptyState>
    );
  } else {
    body = (
      <Answer
        shown={shown}
        title={titleOf(shown.view, views)}
        now={now}
        stale={series.loading || table.loading}
        selected={selected}
        onSelect={(key) => setPick(key === selected ? null : { view: id, key })}
      />
    );
  }

  const toggle = (m: 'views' | 'save') => setMenu(menu === m ? null : m);
  const custom = view.since !== undefined || !RANGES.some((r) => r.name === view.range);
  return (
    <div className="an">
      <SectionHeader
        tab="dashboards"
        actions={
          <>
            <button type="button" className="an-views" aria-haspopup="dialog" aria-expanded={menu === 'views'} onClick={() => toggle('views')}>
              {titleOf(view, views)}
              <Icon name="chev" size={14} />
            </button>
            <Button size="sm" aria-expanded={menu === 'save'} onClick={() => toggle('save')}>Save</Button>
          </>
        }
      />
      {menu && <div className="an-scrim" onClick={() => setMenu(null)} />}
      {menu === 'views' && (
        <ViewsMenu
          views={views}
          me={me}
          canChange={can(session, 'change')}
          error={list.error}
          current={view.view}
          onPick={(v) => {
            setMenu(null);
            go(openSaved(v, all ?? [], view));
          }}
          onDeleted={(v) => {
            list.reload();
            if (v.name === view.view) go({ ...view, view: undefined });
          }}
          onClose={() => setMenu(null)}
        />
      )}
      {menu === 'save' && (
        <SaveView
          views={all ?? []}
          me={me}
          canChange={can(session, 'change')}
          query={saveQuery(view)}
          onSaved={(name) => {
            setMenu(null);
            list.reload();
            go({ ...view, view: name });
          }}
          onClose={() => setMenu(null)}
        />
      )}
      <div className="scroll">
        <div className="content">
          <div className="an-bar">
            <WhereBar where={view.where ?? ''} filters={shown?.table.filters ?? []} error={refused} onApply={(w) => change({ where: w.trim() ? w : undefined })} />
            <div className="an-switches">
              <Segmented<string>
                label="Time range"
                value={custom ? '' : view.range}
                options={RANGES.map((r) => ({ value: r.name, label: r.label }))}
                onChange={(range) => go({ ...view, range, since: undefined, until: undefined })}
              />
              {custom && <span className="an-range" title="The range of the view">{rangeText(view, now)}</span>}
              <Segmented<string>
                label="Compare"
                value={view.compare ?? 'off'}
                options={COMPARE}
                onChange={(c) => change(c === 'previous' || c === 'week' ? { compare: c } : { compare: undefined, order: undefined })}
              />
              {view.compare && (
                <Segmented<string>
                  label="Order"
                  value={view.order ?? 'value'}
                  options={ORDER}
                  onChange={(o) => change({ order: o === 'change' ? 'change' : undefined })}
                />
              )}
            </div>
          </div>
          <Card>
            <div className="an-pick">
              <select
                className="input an-select"
                aria-label="Measure"
                value={view.measure}
                onChange={(e) => change({ measure: e.target.value, grain: grainFor(view.grain, e.target.value), by: byFor(e.target.value, view.by) })}
              >
                {MEASURES.map((m) => <option key={m.name} value={m.name}>{m.label}</option>)}
                {TRACE_MEASURES.map((m) => <option key={m.name} value={m.name}>{m.label}</option>)}
              </select>
              <span aria-hidden="true">by</span>
              <select
                className="input an-select"
                aria-label="Break down by"
                value={view.by}
                onChange={(e) => change({ by: e.target.value })}
              >
                {(bysOf(view.measure) || BYS).map((b) => <option key={b.name} value={b.name}>{b.label}</option>)}
              </select>
            </div>
            {body}
          </Card>
        </div>
      </div>
    </div>
  );
}

// Answer is the chart and the table (a list on a phone) of one answered view.
function Answer({ shown, title, now, stale, selected, onSelect }: {
  shown: Shown;
  title: string;
  now: Date;
  stale: boolean;
  selected?: string;
  onSelect(key: string): void;
}) {
  const { view, spec } = shown;
  const m = measureOf(view.measure);
  const col = columnOf(shown.table, view.measure);
  // An answer whose column names no unit falls back to the measure's: measureOf knows only task 20's,
  // so a trace or span measure takes its unit from the trace catalog.
  const named = shown.table.columns.some((c) => c.kind === 'measure' && c.name === view.measure && c.unit);
  const { additive } = col;
  const unit = named ? col.unit : traceMeasure(view.measure)?.unit ?? col.unit;
  const interval = spec.interval as Interval;
  const by = [...BYS, ...TRACE_BYS].find((b) => b.name === view.by)?.label ?? view.by;
  const bks = buckets(spec.since!, spec.until!, interval);
  const lines = seriesFrom(shown.series, bks);
  const rows = tableFrom(shown.table, additive);
  const compare = view.compare !== undefined;
  // A table row wears its line's color when the chart draws it. A key the chart has no line for (ordered
  // by change, a key outside the top SERIES by value; or a key past SERIES from a server that answers more
  // than limit keys) is in the chart's Others, so its row has no swatch and selecting it highlights no line.
  const color = new Map(lines.map((s, i) => [s.key, s.key === OTHER ? 'an-other' : `an-s${i + 1}`]));
  // drill opens the call list of a key, narrowed to a bucket for a chart point; a trace or span measure's
  // opens the trace list.
  const trace = traceMeasure(view.measure) !== undefined;
  const drill = (key: string, bucket?: string) => {
    const o = { by: [view.by], keys: [key], measure: view.measure, since: spec.since!, until: spec.until!,
      bucket: bucket ? { start: bucket, interval } : undefined };
    navigate(trace ? traceDrillHref({ ...o, filters: shown.table.filters }) : drillHref({ ...o, where: view.where }));
  };
  const viewCalls = (key: string) => (
    <Button size="xs" className="an-drill" onClick={(e) => { e.stopPropagation(); drill(key); }}>{trace ? 'View traces' : 'View calls'}</Button>
  );

  return (
    <div className={stale ? 'an-answer an-stale' : 'an-answer'}>
      <Chart
        buckets={bks}
        series={lines}
        unit={unit}
        interval={interval}
        selected={selected}
        open={lastOpen(bks, spec.until!, interval, now)}
        ariaLabel={`${title}, ${rangeText(view, now)}`}
        onPoint={(key, bucket) => drill(key, bucket)}
      />
      <div className="an-tablewrap">
        <table className="an-table">
          <thead>
            <tr>
              <th>{by.charAt(0).toUpperCase() + by.slice(1)}</th>
              <th>{m.label}</th>
              {compare && <th>Previous</th>}
              {compare && <th>Change</th>}
              <th>Share</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const on = r.key === selected;
              return (
                <tr key={r.key} aria-selected={on} className={on ? 'on' : undefined} onClick={() => onSelect(r.key)}>
                  <td>
                    <div className="an-keycell">
                      <button type="button" className={r.key === OTHER || r.key === '' ? 'an-key muted' : 'an-key mono'} aria-pressed={on} title={r.label}>
                        <i className={color.get(r.key) ?? 'an-none'} aria-hidden="true" />
                        <span>{r.label}</span>
                      </button>
                      {on && viewCalls(r.key)}
                    </div>
                  </td>
                  <td>{formatValue(r.value, unit)}</td>
                  {compare && <td>{r.previous === undefined ? '' : formatValue(r.previous, unit)}</td>}
                  {compare && <td>{changeText(r)}</td>}
                  <td>{r.share === null ? '' : percent(r.share)}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <ul className="an-list" aria-label="Rows">
        {rows.map((r) => {
          const on = r.key === selected;
          return (
            <li key={r.key} className={on ? 'on' : undefined}>
              <button type="button" className="an-item" aria-pressed={on} onClick={() => onSelect(r.key)}>
                <i className={color.get(r.key) ?? 'an-none'} aria-hidden="true" />
                <span className={r.key === OTHER || r.key === '' ? 'an-k muted' : 'an-k mono'}>{r.label}</span>
                <span className="an-v">{formatValue(r.value, unit)}</span>
                {compare && <span className="an-c">{changeText(r)}</span>}
              </button>
              {on && viewCalls(r.key)}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
