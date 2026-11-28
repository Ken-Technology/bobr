// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One alert's panel: its state and rule, its details, a 24-hour chart with the threshold, its
// events, and for the change role mute, disable and edit. Every write is a PUT of the whole
// object with a reason (writeAlert); Edit reads the object again and opens the registry's editor
// on it, and closing the editor reloads the list and the events.
import { type FormEvent, useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { count, dateShort, duration, money, percent, timeOfDay, tokens } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { Button, EmptyState, Field, Panel, Pill, Status } from '../../ui/kit';
import { headerProblem } from '../registry/registry';
import { SpecEditor } from '../registry/SpecEditor';
import {
  type AlertEvent, type AlertEventList, type AlertSpec, type AlertStatus, buckets, chartQuery, EVENTS_PAGE, iso, isMuted, lastHourOpen,
  type Line, MAX_ALERTS, measureWords, MIN_CALLS, MUTE_HOURS, niceMax, objectPath, type QueryResult, ruleText, seriesFrom, unitOf, valueText,
  windowWords, stateOf, writeAlert, writeError,
} from './alerts';

const HOUR = 3_600_000;
const NO_REASON = 'Say why you make this change.';
const STATES: Record<string, string> = { ok: 'OK', pending: 'Pending', firing: 'Firing', resolved: 'Resolved' };

// when is a time as "Nov 25, 14:03", in local time.
const when = (t: string) => `${dateShort(t)}, ${timeOfDay(t).slice(0, 5)}`;

// State is the state word with its dot, and Muted beside it while muted: the table's and the panel's.
export function State({ a, now }: { a: AlertStatus; now: Date }) {
  const s = stateOf(a, now);
  return (
    <span className="al-state">
      <Status tone={s.tone}>{s.text}</Status>
      {s.muted && <Pill tone="amber">Muted</Pill>}
    </span>
  );
}

export function AlertPanel({ name, alert, loaded, onClose, onChanged }: {
  name: string;
  alert?: AlertStatus;
  loaded: boolean; // the list answered, so a missing alert does not exist
  onClose(): void;
  onChanged(): void; // reloads the list
}) {
  const changer = can(useSession(), 'change');
  // editing is the alert object as read when Edit was clicked: the list's version may be old.
  const [editing, setEditing] = useState<ApiObject | null>(null);
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => {
    onChanged();
    setTick((t) => t + 1);
  }, [onChanged]);

  if (editing && alert) {
    // The registry's rules sit under .rg; display: contents keeps the wrapper out of the layout.
    // Closing reloads too: after a 409 the editor says to close it and open it again.
    const close = () => {
      setEditing(null);
      reload();
    };
    return (
      <div className="rg" style={{ display: 'contents' }}>
        <SpecEditor kind="alert" object={editing} onClose={close} onSaved={reload} />
      </div>
    );
  }

  return (
    <Panel title={name} onClose={onClose} className="al-panel">
      {!alert ? (
        loaded && <EmptyState title={`No alert named ${name}.`} />
      ) : (
        <>
          <Summary a={alert} />
          {changer && <Actions a={alert} onDone={reload} onEdit={setEditing} />}
          <h3 className="al-h">Last 24 hours</h3>
          <Chart name={alert.name} spec={alert.spec} />
          <h3 className="al-h">Events</h3>
          <Events name={alert.name} spec={alert.spec} tick={tick} />
        </>
      )}
    </Panel>
  );
}

function Summary({ a }: { a: AlertStatus }) {
  const s = a.spec;
  const now = new Date();
  const details: [string, string][] = [
    ['Filter', s.where || 'every call'],
    ['By', s.by || 'one series'],
    ['Minimum calls', String(s.min_calls ?? MIN_CALLS)],
    ['Holds for', s.for ? windowWords(s.for) : 'fires at once'],
    ['Repeats', s.repeat ? `every ${windowWords(s.repeat).replace(/^1 /, '')}` : 'never'],
    ['Notifies', s.notify?.length ? s.notify.join(', ') : 'no channel'],
  ];
  return (
    <>
      <div className="al-top">
        <State a={a} now={now} />
        {s.severity === 'critical' ? <Pill className="al-red">Critical</Pill> : <Pill>Warning</Pill>}
      </div>
      <p className="al-words">{ruleText(s)}</p>
      {a.where_error && <p className="al-bad" role="alert">The filter does not parse: {a.where_error}</p>}
      {a.over_limit && <p className="al-note">Not evaluated: only the first {MAX_ALERTS} alerts by name are checked</p>}
      {isMuted(s, now) && <p className="al-note">Muted until {when(s.muted_until!)}: {s.mute_reason || 'no reason given'}</p>}
      <ul className="al-dl" aria-label="Details">
        {details.map(([k, v]) => (
          <li key={k}><span>{k}</span><span className={k === 'Filter' && s.where ? 'mono' : undefined}>{v}</span></li>
        ))}
      </ul>
    </>
  );
}

interface Act { title: string; change(reason: string): Partial<AlertSpec> }

// Actions are mute, unmute, disable, enable and edit. Each write asks for a reason first. Edit
// reads the alert object and hands it on, so the editor starts from its current version.
function Actions({ a, onDone, onEdit }: { a: AlertStatus; onDone(): void; onEdit(o: ApiObject): void }) {
  const [act, setAct] = useState<Act | null>(null);
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [failed, setFailed] = useState<string>();
  const [busy, setBusy] = useState(false);

  const open = (next: Act) => {
    setAct(next);
    setReason('');
    setProblem(undefined);
    setFailed(undefined);
  };

  async function save(e: FormEvent) {
    e.preventDefault();
    const p = reason.trim() ? headerProblem(reason) : NO_REASON;
    setProblem(p);
    if (p || !act) return;
    setBusy(true);
    setFailed(undefined);
    try {
      await writeAlert(a.name, act.change(reason.trim()), reason.trim());
      setAct(null);
      onDone();
    } catch (err) {
      setFailed(writeError(err));
      if (err instanceof ApiError && err.status === 409) onDone();
    } finally {
      setBusy(false);
    }
  }

  async function edit() {
    setFailed(undefined);
    try {
      onEdit(await api.get<ApiObject>(objectPath(a.name)));
    } catch (err) {
      setFailed(writeError(err));
    }
  }

  const muted = isMuted(a.spec, new Date());
  return (
    <div className="al-actions">
      <div className="al-acts">
        {muted ? (
          <Button size="sm" onClick={() => open({ title: 'Unmute', change: () => ({ muted_until: null, mute_reason: '' }) })}>Unmute</Button>
        ) : (
          MUTE_HOURS.map((h) => (
            <Button
              key={h}
              size="sm"
              onClick={() => open({
                title: `Mute for ${h} hour${h === 1 ? '' : 's'}`,
                change: (r) => ({ muted_until: iso(Date.now() + h * HOUR), mute_reason: r }),
              })}
            >
              Mute {h} h
            </Button>
          ))
        )}
        {a.spec.disabled ? (
          <Button size="sm" onClick={() => open({ title: 'Enable', change: () => ({ disabled: false }) })}>Enable</Button>
        ) : (
          <Button size="sm" onClick={() => open({ title: 'Disable', change: () => ({ disabled: true }) })}>Disable</Button>
        )}
        <Button size="sm" onClick={() => void edit()}>Edit</Button>
      </div>
      {act && (
        <form className="al-form" aria-label={act.title} onSubmit={(e) => void save(e)}>
          <p className="al-form-t">{act.title}</p>
          <Field label="Reason" error={problem}>
            <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
          </Field>
          <div className="al-acts">
            <Button type="submit" size="sm" variant="primary" disabled={busy}>Save</Button>
            <Button size="sm" variant="ghost" onClick={() => setAct(null)}>Cancel</Button>
          </div>
        </form>
      )}
      {failed && <p className="al-bad" role="alert">{failed}</p>}
    </div>
  );
}

interface ChartAnswer { hours: string[]; open: boolean; lines?: Line[]; error?: unknown }

// Chart sends one query when the panel opens, and again only when the measure, filter or by change.
function Chart({ name, spec }: { name: string; spec: AlertSpec }) {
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
  if (answer.error) return <p className="al-chart al-msg">{answer.error instanceof ApiError ? answer.error.message : 'The chart could not load.'}</p>;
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

interface Page { events: AlertEvent[]; more: boolean; loading: boolean; error?: unknown }

// Events are the newest 20 changes, then 20 more each time, before the last one shown.
function Events({ name, spec, tick }: { name: string; spec: AlertSpec; tick: number }) {
  const [page, setPage] = useState<Page>({ events: [], more: false, loading: true });
  const seq = useRef(0);

  const load = useCallback((before?: number) => {
    const id = ++seq.current;
    setPage((p) => ({ ...p, loading: true, error: undefined }));
    api.get<AlertEventList>(`/admin/v1/alerts/${encodeURIComponent(name)}/events`, { limit: EVENTS_PAGE, before }).then(
      (res) => {
        if (seq.current !== id) return;
        const got = res.events ?? [];
        setPage((p) => ({ events: before === undefined ? got : [...p.events, ...got], more: got.length >= EVENTS_PAGE, loading: false }));
      },
      (error: unknown) => seq.current === id && setPage((p) => ({ ...p, loading: false, error })),
    );
  }, [name]);

  useEffect(() => {
    load();
    return () => {
      seq.current++;
    };
  }, [load, tick]);

  const last = page.events.at(-1);
  return (
    <>
      {page.events.length > 0 && (
        <ol className="al-events" aria-label="Events">
          {page.events.map((e) => (
            <li key={e.id} className="al-ev">
              <div className="al-ev1">
                <span className="al-when">{when(e.at)}</span>
                {spec.by && <span className="mono">{e.series || '(none)'}</span>}
                <span>{STATES[e.from] ?? e.from} to {STATES[e.to] ?? e.to}</span>
              </div>
              <div className="al-ev2">{valueText(e.value, spec)} against {valueText(e.threshold, spec)}</div>
              {Object.keys(e.channels ?? {}).length > 0 && (
                <div className="al-ev3">
                  {Object.entries(e.channels).map(([ch, said]) => (
                    <span key={ch} className={said && said !== 'ok' ? 'al-ch al-warn' : 'al-ch'}>{said ? `${ch}: ${said}` : ch}</span>
                  ))}
                </div>
              )}
            </li>
          ))}
        </ol>
      )}
      {!page.loading && !page.error && !page.events.length && <p className="al-msg">No state changes yet.</p>}
      {page.error !== undefined && (
        <p className="al-bad">{page.error instanceof ApiError ? page.error.message : 'The events could not load.'}</p>
      )}
      {page.more && last && (
        <div className="al-more">
          <Button size="sm" disabled={page.loading} onClick={() => load(last.id)}>{page.loading ? 'Loading' : 'Load more'}</Button>
        </div>
      )}
    </>
  );
}
