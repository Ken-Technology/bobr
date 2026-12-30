// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One alert's peek, beside the list. From the top: its state and severity, with mute and disable for the change
// role at the end of that line (Mute is one menu of the three spans); its rule as a sentence; a 24-hour chart with
// the threshold; its details; its events. The details start with what the alert's row showed, under the list's own
// names and drawn by the same parts (cells.tsx): the value now with its count of series, the last change, the scope
// and the channels. The last change says which state it left and which it entered, and the value at that moment,
// from the newest event; each event says the same of its own change. Its bar has Copy link, as every peek has, and
// Edit. Every write is a PUT of the whole object with an optional note (writeAlert), and ends in a toast that says
// what it did. Edit reads the object again and opens the alert form (AlertEditor) over the peek; a save reloads the
// list and the events, and Delete, in the form's More menu, closes the peek. The page keeps the Edit sheet in the
// address (editing and onEditing), so a reload opens it again; without them the peek keeps it itself.
import { type FormEvent, type ReactNode, useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { code } from '../../lib/describeChange';
import { ago, count, dateTime } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { ChangeLine } from '../../ui/ChangeLine';
import { ChartCard } from '../../ui/ChartCard';
import { Chip } from '../../ui/Chip';
import { Section } from '../../ui/form';
import { Button, EmptyState, Icon } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Peek } from '../../ui/Peek';
import { Popover } from '../../ui/Popover';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { KeyValues } from '../../ui/ValueRows';
import { headerProblem } from '../registry/registry';
import { Chart } from './AlertChart';
import { AlertEditor } from './AlertForm';
import {
  type AlertEvent, type AlertEventList, type AlertSpec, type AlertStatus, countWords, EVENTS_PAGE, iso, isMuted, lastChange, MAX_ALERTS, measureTitle, MIN_CALLS,
  MUTE_HOURS, objectPath, sentence, stateOf, stateWord, valueText, windowWords, worstSeries, writeAlert, writeError,
} from './alerts';
import { Channels, type ChannelTypes, Scope, useChannelTypes, Value, ValueChip } from './cells';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

// State is the alert's state as its mark and its words, "Firing, muted" while it is muted: the state is said once,
// in plain words beside its mark, and no pill repeats it. The words are printed, so StatusMark hides the mark from
// a screen reader.
function State({ a, now }: { a: AlertStatus; now: Date }) {
  const s = stateOf(a, now);
  return <StatusMark value={s.status} label={s.muted ? `${s.text}, muted` : s.text} word />;
}

export function AlertPanel({ name, alert, loaded, position, onPrev, onNext, onClose, onChanged, editing, onEditing, channelTypes }: {
  name: string;
  alert?: AlertStatus;
  loaded: boolean; // the list answered, so a missing alert does not exist
  position?: string; // "2 of 7" among the rows the list shows
  onPrev?(): void;
  onNext?(): void;
  onClose(): void;
  onChanged(): void; // reloads the list
  // The Edit sheet as the page keeps it, in the address: editing says it is open, and onEditing is told when Edit
  // opens it (true) and when it closes (false). settled says the sheet leaves nothing to come back to (the alert
  // was saved, or could not be read), so the page takes its address out of the history. Without them the peek
  // keeps the sheet itself.
  editing?: boolean;
  onEditing?(open: boolean, settled?: boolean): void;
  // Each channel's type, as the list read them for its chips; without it the peek reads them itself.
  channelTypes?: ChannelTypes;
}) {
  const changer = can(useSession(), 'change');
  const read = useChannelTypes();
  const types = channelTypes ?? read;
  const [own, setOwn] = useState(false);
  const wanted = changer && alert !== undefined && (editing ?? own);
  const setWanted = useCallback((open: boolean, settled?: boolean) => (onEditing ? onEditing(open, settled) : setOwn(open)), [onEditing]);
  // object is the alert as read when its sheet opened: the list's version may be old. unread is why it could
  // not be read; the sheet then stays shut and the peek says so.
  const [object, setObject] = useState<ApiObject | null>(null);
  const [unread, setUnread] = useState<string>();
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => {
    onChanged();
    setTick((t) => t + 1);
  }, [onChanged]);
  const state = alert && stateOf(alert, new Date());
  // The setter is read through a ref: the page hands a new one at each draw, and the alert is read once per opening.
  const close = useRef(setWanted);
  close.current = setWanted;
  useEffect(() => {
    if (!wanted) {
      setObject(null);
      return;
    }
    let live = true;
    setUnread(undefined);
    api.get<ApiObject>(objectPath(name)).then(
      (o) => live && setObject(o),
      (err: unknown) => {
        if (!live) return;
        setUnread(writeError(err));
        close.current(false, true);
      },
    );
    return () => {
      live = false;
    };
  }, [wanted, name]);

  return (
    <>
      <Peek title={name} onClose={onClose} onPrev={onPrev} onNext={onNext} position={position} className="al-panel"
        // The peek copies the page's address, which holds the open alert and the list's filter, and says so.
        link
        status={state && <StatusMark value={state.status} label={state.muted ? `${state.text}, muted` : state.text} />}
        // Edit is the peek's own action, in its bar: the body's buttons are the quick ones, mute and disable.
        menu={changer && alert ? [{ key: 'edit', label: 'Edit', run: () => setWanted(true) }] : undefined}>
        {!alert ? (
          loaded && (
            <EmptyState gone icon="bell" title={`No alert named ${name}`} action={<Button size="sm" onClick={onClose}>Back to alerts</Button>}>
              It may have been renamed or deleted.
            </EmptyState>
          )
        ) : (
          <Opened a={alert} types={types} changer={changer} unread={unread} tick={tick} onDone={reload} />
        )}
      </Peek>
      {/* The alert form is a modal sheet over the peek. After a 409 it offers the latest version itself. A save
          tells the page first (settled), so the close that follows it finds nothing left to leave. */}
      {wanted && object && (
        <AlertEditor object={object} onClose={() => setWanted(false)}
          onSaved={() => {
            reload();
            setWanted(false, true);
          }}
          onDeleted={() => {
            onChanged();
            onClose();
          }} />
      )}
    </>
  );
}

// Opened is the body of an alert that exists. The events are read here, once: the list of them is the page's last
// part, and the newest one says what the last change was.
function Opened({ a, types, changer, unread, tick, onDone }: {
  a: AlertStatus; types: ChannelTypes; changer: boolean; unread?: string; tick: number; onDone(): void;
}) {
  const s = a.spec;
  const now = new Date();
  const muted = isMuted(s, now);
  const events = useEvents(a.name, tick);
  const actions = useActions(a, onDone);
  return (
    <>
      <div className="al-top">
        <State a={a} now={now} />
        <Chip>{s.severity === 'critical' ? 'Critical' : 'Warning'}</Chip>
        {changer && actions.buttons}
      </div>
      {changer && actions.form}
      <p className="al-words">{sentence(s)}</p>
      {/* The kit's note lines: a warning for a filter the alert cannot run with, a plain one for the rest. */}
      {(a.where_error || a.over_limit || muted) && (
        <div className="al-notes">
          {a.where_error && <p className="note warn" role="alert"><Icon name="warn" size={14} /><span>The filter does not parse: {a.where_error}</span></p>}
          {a.over_limit && <p className="note"><Icon name="info" size={14} /><span>Not evaluated: only the first {MAX_ALERTS} alerts by name are checked</span></p>}
          {muted && <p className="note"><Icon name="info" size={14} /><span>Muted until {dateTime(s.muted_until!)}: {s.mute_reason || 'no reason given'}</span></p>}
        </div>
      )}
      {unread && <p className="field-err al-err" role="alert">{unread}</p>}
      {/* The chart sits in the kit's chart card, as the sheet's preview does, over the rule's rows. */}
      <ChartCard title={`${measureTitle(s.measure)} by hour`} subtitle="The last 24 hours">
        <Chart name={a.name} spec={s} />
      </ChartCard>
      <Details a={a} types={types} newest={events.page.events[0]} />
      <Section className="al-sec" title="Events">
        <Events spec={s} {...events} />
      </Section>
    </>
  );
}

// LastChange is when the alert's state last changed. With the newest event of that moment it says the change
// itself: the state left, the state entered and the value then, as the event's own line does. Within a day the time
// reads as the row's did ("1 h ago"), with the minute in its tooltip; older, ago is a date already.
function LastChange({ at, event, spec, now }: { at: string; event?: AlertEvent; spec: AlertSpec; now: Date }) {
  const recent = now.getTime() - Date.parse(at) < DAY;
  // The newest event is this change when it is of the same minute: the list answers a little before the events.
  const change = event && Math.abs(Date.parse(event.at) - Date.parse(at)) < 60_000 ? event : undefined;
  return (
    <span className="al-last">
      {change && (
        <span className="al-change">
          {stateWord(change.from)} to {stateWord(change.to)} at <ValueChip value={change.value} spec={spec} />
        </span>
      )}
      <time dateTime={at} title={recent ? dateTime(at) : undefined} className={change ? 'al-at' : undefined}>
        {recent ? (change ? ago(at, now) : <>{ago(at, now)}<span className="al-at">{dateTime(at)}</span></>) : dateTime(at)}
      </time>
    </span>
  );
}

function Details({ a, types, newest }: { a: AlertStatus; types: ChannelTypes; newest?: AlertEvent }) {
  const s = a.spec;
  const now = new Date();
  const last = lastChange(a.states ?? []);
  const details: [string, ReactNode][] = [
    // What the row showed, under the list's names: an alert with no series has neither a value nor a last change.
    ...(worstSeries(a.states ?? []) ? [['Value', <Value a={a} named />] as [string, ReactNode]] : []),
    ...(last ? [['Last change', <LastChange at={last} event={newest} spec={s} now={now} />] as [string, ReactNode]] : []),
    ['Scope', <Scope where={s.where} />],
    ['By', s.by || 'one series'],
    // What the minimum counts: calls, or the traces or the spans of a measure of theirs.
    [`Minimum ${countWords(s.measure)}`, count(s.min_calls ?? MIN_CALLS)],
    ['Holds for', s.for ? windowWords(s.for) : 'fires at once'],
    ['Repeats', s.repeat ? `every ${windowWords(s.repeat).replace(/^1 /, '')}` : 'never'],
    // Each channel opens in Settings > Notifications: a channel has no page of its own.
    ['Channels', <Channels names={s.notify ?? []} types={types} wrap />],
  ];
  return <KeyValues plain className="al-kv" aria-label="Details" rows={details} />;
}

// done is what the toast says once the write is saved, the alert's name in backticks: "Muted the alert `x` for 1 hour."
interface Act { title: string; done: string; change(reason: string): Partial<AlertSpec> }

// useActions are mute, unmute, disable and enable, as two parts of the alert's first lines: the buttons, at the end
// of the line that says its state, and under it the form of the one picked. Mute is one button over a menu of the
// spans (1, 4 and 24 hours), not a button for each. Each write takes an optional note first, and a toast says what
// it did. The note's Save is an outline button: the page's one filled button is New alert, in its header.
function useActions(a: AlertStatus, onDone: () => void): { buttons: ReactNode; form: ReactNode } {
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
      toast({ message: <ChangeLine text={act.done} /> });
      onDone();
    } catch (err) {
      setFailed(writeError(err));
      if (err instanceof ApiError && err.status === 409) onDone();
    } finally {
      setBusy(false);
    }
  }

  const muted = isMuted(a.spec, new Date());
  const named = `the alert ${code(a.name)}`;
  const mute = (h: number): Act => {
    const span = `${h} hour${h === 1 ? '' : 's'}`;
    return {
      title: `Mute for ${span}`,
      done: `Muted ${named} for ${span}.`,
      // The note is the mute's reason when there is one; an empty note sends none.
      change: (r) => ({ muted_until: iso(Date.now() + h * HOUR), mute_reason: r || undefined }),
    };
  };
  const buttons = (
    <div className="al-acts al-acts-top">
      {muted ? (
        <Button size="sm" onClick={() => open({ title: 'Unmute', done: `Unmuted ${named}.`, change: () => ({ muted_until: null, mute_reason: '' }) })}>Unmute</Button>
      ) : (
        <Popover label="Mute for" role="menu" button={(b) => (
          <button type="button" className="btn out sm pick" {...b}>
            Mute
            <Icon name="chev" size={14} className="pick-chev" />
          </button>
        )}>
          {(close) => (
            <>
              <div className="pop-lbl" role="presentation">Mute for</div>
              {MUTE_HOURS.map((h) => (
                <button key={h} type="button" className="menu-row" role="menuitem"
                  onClick={() => {
                    close();
                    open(mute(h));
                  }}>
                  <span className="pop-t">{h} hour{h === 1 ? '' : 's'}</span>
                </button>
              ))}
            </>
          )}
        </Popover>
      )}
      {a.spec.disabled ? (
        <Button size="sm" onClick={() => open({ title: 'Enable', done: `Turned on ${named}.`, change: () => ({ disabled: false }) })}>Enable</Button>
      ) : (
        <Button size="sm" onClick={() => open({ title: 'Disable', done: `Turned off ${named}.`, change: () => ({ disabled: true }) })}>Disable</Button>
      )}
    </div>
  );
  const form = (act || failed) && (
    <div className="al-actions">
      {act && (
        <form className="al-form" aria-label={act.title} onSubmit={(e) => void save(e)}>
          <p className="al-form-t">{act.title}</p>
          <NoteField value={reason} onChange={setReason} error={problem} />
          <div className="al-acts">
            <Button type="submit" size="sm" disabled={busy}>Save</Button>
            <Button size="sm" variant="ghost" onClick={() => setAct(null)}>Cancel</Button>
          </div>
        </form>
      )}
      {failed && <p className="field-err al-err" role="alert">{failed}</p>}
    </div>
  );
  return { buttons, form };
}

interface Page { events: AlertEvent[]; more: boolean; loading: boolean; error?: unknown }

// useEvents reads the newest 20 changes, then 20 more each time load is asked for the ones before an id.
function useEvents(name: string, tick: number): { page: Page; load(before?: number): void } {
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

  return { page, load };
}

// Events are the changes as useEvents read them, the newest first. Each is one change of one series: the mark of
// the state it entered, "<from> to <to>" in plain words, the series when the alert splits, and the time at the
// row's end; under it the value at that moment, as the chip the list draws, against the threshold, and what each
// channel answered. The chip is plain: the mark has said the state, and red is for what fails now.
function Events({ spec, page, load }: { spec: AlertSpec; page: Page; load(before?: number): void }) {
  const last = page.events.at(-1);
  return (
    <>
      {page.events.length > 0 && (
        <ol className="al-events" aria-label="Events">
          {page.events.map((e) => (
            <li key={e.id} className="al-ev">
              <div className="al-ev1">
                {/* The words are printed, so the mark is hidden from a screen reader. */}
                <StatusMark value={e.to} of="alert" size={14} word={`${stateWord(e.from)} to ${stateWord(e.to)}`} className="al-ev-c" />
                {/* A series is a name (a vendor, an operation) in the text face; only a model's id is in the code font. */}
                {spec.by && <span className={spec.by === 'model' ? 'mono al-ev-s' : 'al-ev-s'}>{e.series || '(none)'}</span>}
                <time className="al-when al-ev-t" dateTime={e.at}>{dateTime(e.at)}</time>
              </div>
              <div className="al-ev2">
                <ValueChip value={e.value} spec={spec} />
                <span>against {valueText(e.threshold, spec)}</span>
                {Object.entries(e.channels ?? {}).map(([ch, said]) => (
                  <span key={ch} className={said && said !== 'ok' ? 'al-ch al-warn' : 'al-ch'}>{said ? `${ch}: ${said}` : ch}</span>
                ))}
              </div>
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
        <p className="field-err al-err">{page.error instanceof ApiError ? page.error.message : 'The events could not load.'}</p>
      )}
      {page.more && last && (
        <div className="al-more">
          <Button size="sm" disabled={page.loading} onClick={() => load(last.id)}>{page.loading ? 'Loading' : 'Load more'}</Button>
        </div>
      )}
    </>
  );
}
