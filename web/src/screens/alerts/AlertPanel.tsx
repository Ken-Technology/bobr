// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One alert's peek, beside the list: its state and rule, its details, a 24-hour chart with the threshold, its
// events, and for the change role mute and disable in its body and Edit in its bar. Its details start with what
// the alert's row showed, under the list's own names and drawn by the same parts (cells.tsx): the value now with
// its count of series, the last change, the scope and the channels. Its bar has Copy link, as every peek has. Every
// write is a PUT of the whole object with an optional note (writeAlert), and ends in a toast that says what it did. Edit reads the
// object again and opens the alert form (AlertEditor) over the peek; a save reloads the list and the events, and
// Delete, in the form's More menu, closes the peek. The page keeps the Edit sheet in the address (editing and
// onEditing), so a reload opens it again; without them the peek keeps it itself.
import { type FormEvent, type ReactNode, useCallback, useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { code } from '../../lib/describeChange';
import { ago, dateTime } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { ChangeLine } from '../../ui/ChangeLine';
import { ChartCard } from '../../ui/ChartCard';
import { Chip } from '../../ui/Chip';
import { Section } from '../../ui/form';
import { Button, EmptyState, Icon } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { KeyValues } from '../../ui/ValueRows';
import { headerProblem } from '../registry/registry';
import { Chart } from './AlertChart';
import { AlertEditor } from './AlertForm';
import {
  type AlertEvent, type AlertEventList, type AlertSpec, type AlertStatus, EVENTS_PAGE, iso, isMuted, lastChange, MAX_ALERTS, measureTitle, MIN_CALLS,
  MUTE_HOURS, objectPath, sentence, stateOf, stateWord, valueText, windowWords, worstSeries, writeAlert, writeError,
} from './alerts';
import { Channels, type ChannelTypes, Scope, useChannelTypes, Value } from './cells';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;

// copyLink puts the page's address, which holds the open alert and the list's filter, on the clipboard and answers
// the clipboard's promise: the peek says "Copied the link." or that it could not (ui/Peek.tsx, onCopyLink).
const copyLink = () => navigator.clipboard.writeText(location.href);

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
      <Peek title={name} onClose={onClose} onPrev={onPrev} onNext={onNext} position={position} className="al-panel" onCopyLink={copyLink}
        status={state && <StatusMark value={state.status} label={state.muted ? `${state.text}, muted` : state.text} />}
        // Edit is the peek's own action, in its bar: the body's buttons are the quick ones, mute and disable.
        actions={changer && alert && <Button size="sm" onClick={() => setWanted(true)}>Edit</Button>}>
        {!alert ? (
          loaded && (
            <EmptyState gone icon="bell" title={`No alert named ${name}`} action={<Button size="sm" onClick={onClose}>Back to alerts</Button>}>
              It may have been renamed or deleted.
            </EmptyState>
          )
        ) : (
          <>
            <Summary a={alert} types={types} />
            {unread && <p className="field-err al-err" role="alert">{unread}</p>}
            {changer && <Actions a={alert} onDone={reload} />}
            {/* The chart sits in the kit's chart card, as the sheet's preview does. */}
            <ChartCard title={`${measureTitle(alert.spec.measure)} by hour`} subtitle="The last 24 hours">
              <Chart name={alert.name} spec={alert.spec} />
            </ChartCard>
            <Section className="al-sec" title="Events">
              <Events name={alert.name} spec={alert.spec} tick={tick} />
            </Section>
          </>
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

function Summary({ a, types }: { a: AlertStatus; types: ChannelTypes }) {
  const s = a.spec;
  const now = new Date();
  const muted = isMuted(s, now);
  const last = lastChange(a.states ?? []);
  const details: [string, ReactNode][] = [
    // What the row showed, under the list's names: an alert with no series has neither a value nor a last change.
    ...(worstSeries(a.states ?? []) ? [['Value', <Value a={a} />] as [string, ReactNode]] : []),
    // Within a day it reads as the row did ("1 h ago"), with the minute after it; older, ago is a date already.
    ...(last ? [['Last change', (
      <time dateTime={last}>
        {now.getTime() - Date.parse(last) < DAY ? <>{ago(last, now)}<span className="al-at">{dateTime(last)}</span></> : dateTime(last)}
      </time>
    )] as [string, ReactNode]] : []),
    ['Scope', <Scope where={s.where} />],
    ['By', s.by || 'one series'],
    ['Minimum calls', String(s.min_calls ?? MIN_CALLS)],
    ['Holds for', s.for ? windowWords(s.for) : 'fires at once'],
    ['Repeats', s.repeat ? `every ${windowWords(s.repeat).replace(/^1 /, '')}` : 'never'],
    // Each channel opens Settings > Notifications: a channel has no page of its own.
    ['Channels', <Channels names={s.notify ?? []} types={types} wrap />],
  ];
  return (
    <>
      <div className="al-top">
        <State a={a} now={now} />
        <Chip>{s.severity === 'critical' ? 'Critical' : 'Warning'}</Chip>
      </div>
      <p className="al-words">{sentence(s)}</p>
      {/* The kit's note lines: a warning for a filter the alert cannot run with, a plain one for the rest. */}
      {(a.where_error || a.over_limit || muted) && (
        <div className="al-notes">
          {a.where_error && <p className="note warn" role="alert"><Icon name="warn" size={14} /><span>The filter does not parse: {a.where_error}</span></p>}
          {a.over_limit && <p className="note"><Icon name="info" size={14} /><span>Not evaluated: only the first {MAX_ALERTS} alerts by name are checked</span></p>}
          {muted && <p className="note"><Icon name="info" size={14} /><span>Muted until {dateTime(s.muted_until!)}: {s.mute_reason || 'no reason given'}</span></p>}
        </div>
      )}
      <KeyValues plain className="al-kv" aria-label="Details" rows={details} />
    </>
  );
}

// done is what the toast says once the write is saved, the alert's name in backticks: "Muted the alert `x` for 1 hour."
interface Act { title: string; done: string; change(reason: string): Partial<AlertSpec> }

// Actions are mute, unmute, disable and enable. Each write takes an optional note first, and a toast says what
// it did. The note's Save is an outline button: the page's one filled button is New alert, in its header.
function Actions({ a, onDone }: { a: AlertStatus; onDone(): void }) {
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
  return (
    <div className="al-actions">
      <div className="al-acts">
        {muted ? (
          <Button size="sm" onClick={() => open({ title: 'Unmute', done: `Unmuted ${named}.`, change: () => ({ muted_until: null, mute_reason: '' }) })}>Unmute</Button>
        ) : (
          MUTE_HOURS.map((h) => {
            const span = `${h} hour${h === 1 ? '' : 's'}`;
            return (
              <Button
                key={h}
                size="sm"
                onClick={() => open({
                  title: `Mute for ${span}`,
                  done: `Muted ${named} for ${span}.`,
                  // The note is the mute's reason when there is one; an empty note sends none.
                  change: (r) => ({ muted_until: iso(Date.now() + h * HOUR), mute_reason: r || undefined }),
                })}
              >
                Mute {h} h
              </Button>
            );
          })
        )}
        {a.spec.disabled ? (
          <Button size="sm" onClick={() => open({ title: 'Enable', done: `Turned on ${named}.`, change: () => ({ disabled: false }) })}>Enable</Button>
        ) : (
          <Button size="sm" onClick={() => open({ title: 'Disable', done: `Turned off ${named}.`, change: () => ({ disabled: true }) })}>Disable</Button>
        )}
      </div>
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
                <span className="al-when">{dateTime(e.at)}</span>
                {/* A series is a name (a vendor, an operation) in the text face; only a model's id is in the code font. */}
                {spec.by && <span className={spec.by === 'model' ? 'mono' : undefined}>{e.series || '(none)'}</span>}
                <span>{stateWord(e.from)} to {stateWord(e.to)}</span>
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
