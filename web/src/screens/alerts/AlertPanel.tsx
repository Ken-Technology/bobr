// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One alert's peek, beside the list: its state and rule, its details, a 24-hour chart with the threshold, its
// events, and for the change role mute, disable and edit. Every write is a PUT of the whole
// object with an optional note (writeAlert). Edit reads the object again and opens the alert form (AlertEditor)
// over the peek; a save reloads the list and the events, and Delete, in the form's More menu, closes the peek.
import { type FormEvent, Fragment, type ReactNode, useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { dateShort, timeOfDay } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { Button, EmptyState } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { headerProblem } from '../registry/registry';
import { Chart } from './AlertChart';
import { AlertEditor } from './AlertForm';
import {
  type AlertEvent, type AlertEventList, type AlertSpec, type AlertStatus, EVENTS_PAGE, iso, isMuted, MAX_ALERTS, MIN_CALLS, MUTE_HOURS,
  objectPath, sentence, valueText, windowWords, stateOf, writeAlert, writeError,
} from './alerts';

const HOUR = 3_600_000;
const STATES: Record<string, string> = { ok: 'OK', pending: 'Pending', firing: 'Firing', resolved: 'Resolved' };

// when is a time as "Nov 25, 14:03", in local time.
const when = (t: string) => `${dateShort(t)}, ${timeOfDay(t).slice(0, 5)}`;

// State is the alert's state as its mark and its word, and Muted beside it while muted. The word is printed, so
// StatusMark hides the mark from a screen reader.
function State({ a, now }: { a: AlertStatus; now: Date }) {
  const s = stateOf(a, now);
  return (
    <>
      <StatusMark value={s.status} label={s.text} word />
      {s.muted && <Chip tone="warn">Muted</Chip>}
    </>
  );
}

export function AlertPanel({ name, alert, loaded, position, onPrev, onNext, onClose, onChanged }: {
  name: string;
  alert?: AlertStatus;
  loaded: boolean; // the list answered, so a missing alert does not exist
  position?: string; // "2 of 7" among the rows the list shows
  onPrev?(): void;
  onNext?(): void;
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
  const state = alert && stateOf(alert, new Date());

  return (
    <>
      <Peek title={name} onClose={onClose} onPrev={onPrev} onNext={onNext} position={position} className="al-panel"
        status={state && <StatusMark value={state.status} label={state.muted ? `${state.text}, muted` : state.text} />}>
        {!alert ? (
          loaded && (
            <EmptyState icon="bell" title={`No alert named ${name}.`} action={<Button size="sm" onClick={onClose}>Back to alerts</Button>}>
              It may have been renamed or deleted.
            </EmptyState>
          )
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
      </Peek>
      {/* The alert form is a modal sheet over the peek. After a 409 it offers the latest version itself. */}
      {editing && alert && (
        <AlertEditor object={editing} onClose={() => setEditing(null)} onSaved={reload}
          onDeleted={() => {
            onChanged();
            onClose();
          }} />
      )}
    </>
  );
}

function Summary({ a }: { a: AlertStatus }) {
  const s = a.spec;
  const now = new Date();
  const notify = s.notify ?? [];
  const details: [string, ReactNode][] = [
    ['Filter', s.where || 'every call'],
    ['By', s.by || 'one series'],
    ['Minimum calls', String(s.min_calls ?? MIN_CALLS)],
    ['Holds for', s.for ? windowWords(s.for) : 'fires at once'],
    ['Repeats', s.repeat ? `every ${windowWords(s.repeat).replace(/^1 /, '')}` : 'never'],
    // Each channel opens Settings > Notifications: a channel has no page of its own.
    ['Notifies', notify.length ? notify.map((c, i) => <Fragment key={c}>{i > 0 && ', '}<a className="ent" href={href('channels')}>{c}</a></Fragment>) : 'Inbox only'],
  ];
  return (
    <>
      <div className="al-top">
        <State a={a} now={now} />
        <Chip>{s.severity === 'critical' ? 'Critical' : 'Warning'}</Chip>
      </div>
      <p className="al-words">{sentence(s)}</p>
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

// Actions are mute, unmute, disable, enable and edit. Each write takes an optional note first. Edit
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
    const p = reason.trim() ? headerProblem(reason) : undefined;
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
                // The note is the mute's reason when there is one; an empty note sends none.
                change: (r) => ({ muted_until: iso(Date.now() + h * HOUR), mute_reason: r || undefined }),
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
          <NoteField value={reason} onChange={setReason} error={problem} />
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
      {!page.loading && !page.error && !page.events.length && (
        <EmptyState className="sm" icon="hist" title="No state changes yet">
          A line is added here each time this alert starts or stops firing.
        </EmptyState>
      )}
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
