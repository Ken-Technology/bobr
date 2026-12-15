// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// DateRange is a button that shows a range and opens a popover to change it: the presets on the left,
// and two months of calendar with From and To fields, a line that says how many days and what they
// are compared with, Cancel and Apply. A preset applies on its click and closes the popover; days picked
// or typed (Custom) change nothing before Apply. Days after max (default today)
// cannot be picked. In the calendar the arrows move by a day and a week and Enter picks a day; Escape
// closes the popover. On a phone the popover is a sheet with one month. narrow, for a drawer or another
// place narrower than the popover, draws one month under a row of presets, opens under the button's left
// edge and scrolls itself into view. Inside a dialog it is narrow by itself, so the popover stays inside the
// dialog's box, and Escape closes the popover before the dialog. A modal Panel is as tall as the window, so
// there the popover lies over the fields under it; a Dialog is only as tall as what it holds, so there the
// popover opens in its flow, under the button, and the dialog grows to hold it (on a phone it stays a sheet).
import { type FocusEvent, type KeyboardEvent, type ReactElement, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { addDays, custom, dayLong, days, isoDay, label, monthName, parseDay, type Preset, PRESET_LABELS, PRESETS, previous, type Range,
  resolve, span } from '../lib/range';
import { usePhone } from '../lib/usePhone';
import { Button, Field, Icon } from './kit';
import '../styles/daterange.css';

const WIDTH = 716; // the popover's width beside a wide trigger, as daterange.css sets it
const WEEKDAYS = ['Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa', 'Su'];
const STEP: Record<string, number> = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 };

// first is the first day of day's month; moved is the first day of the month n months later.
const first = (day: string) => `${day.slice(0, 8)}01`;
function moved(month: string, n: number): string {
  const d = new Date(`${month}T00:00:00Z`);
  return isoDay(new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + n, 1)));
}

export function DateRange({ value, onChange, today, presets = PRESETS, max, compare = true, narrow = false }: {
  value: Range;
  onChange(r: Range): void;
  today?: Date;
  presets?: Preset[];
  max?: string;
  compare?: boolean;
  narrow?: boolean;
}): ReactElement {
  const now = today ?? new Date();
  const [open, setOpen] = useState(false);
  const [side, setSide] = useState<'left' | 'right'>('right');
  // host: the button sits in a dialog, whose box would clip the wide popover: a Dialog, or a modal Panel
  // (any other role="dialog"). Read when it opens.
  const [host, setHost] = useState<'dialog' | 'panel' | null>(null);
  const slim = narrow || host !== null;
  const flow = open && host === 'dialog';
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const id = useId();

  const close = () => {
    setOpen(false);
    button.current?.focus();
  };

  // A click outside closes it, as Cancel does.
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  // It opens toward the side with room: under the trigger's left edge, or its right edge near the window's.
  useLayoutEffect(() => {
    const r = button.current?.getBoundingClientRect();
    if (open && r) setSide(slim || r.left + WIDTH + 16 <= window.innerWidth ? 'left' : 'right');
  }, [open]);

  const onKeyDown = (e: KeyboardEvent) => {
    if (open && e.key === 'Escape') {
      e.stopPropagation(); // a panel under it stays open
      close();
    }
  };
  // Tabbing out of it closes it too, so it never stays open behind the focus, out of Escape's reach. A
  // click on its own text moves the focus to nothing (no relatedTarget) and keeps it open.
  const onBlur = (e: FocusEvent) => {
    const to = e.relatedTarget as Node | null;
    if (open && to && !box.current?.contains(to)) setOpen(false);
  };

  const dates = value.preset === 'custom' ? '' : span(value.since, value.until);
  return (
    <div className={`drp-wrap${flow ? ' flow' : ''}`} ref={box} onKeyDown={onKeyDown} onBlur={onBlur}>
      <button
        ref={button}
        type="button"
        className="btn out sm drp-btn"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => {
          const d = button.current?.closest('[role="dialog"]');
          setHost(!d ? null : d.classList.contains('dlg') ? 'dialog' : 'panel');
          setOpen(!open);
        }}
      >
        <Icon name="cal" size={14} />
        <span className="drp-l">{label(value)}</span>
        {dates && <span className="drp-d hide-phone">{dates}</span>}
        <Icon name="chev" size={14} className="drp-chev" />
      </button>
      {open && (
        <Picker
          id={id}
          side={side}
          value={value}
          now={now}
          presets={presets}
          max={max ?? isoDay(now)}
          compare={compare}
          narrow={slim}
          flow={flow}
          onCancel={close}
          onApply={(r) => {
            close();
            onChange(r);
          }}
        />
      )}
    </div>
  );
}

function Picker({ id, side, value, now, presets, max, compare, narrow, flow, onCancel, onApply }: {
  id: string;
  side: 'left' | 'right';
  value: Range;
  now: Date;
  presets: Preset[];
  max: string;
  compare: boolean;
  narrow: boolean;
  flow: boolean;
  onCancel(): void;
  onApply(r: Range): void;
}) {
  const phone = usePhone();
  const pop = useRef<HTMLDivElement>(null);
  const today = isoDay(now);
  const [draft, setDraft] = useState<Range>(value);
  const [pending, setPending] = useState<string | null>(null); // the first day picked, before the second
  const [hover, setHover] = useState<string | null>(null);
  const [focus, setFocus] = useState(value.until > max ? max : value.until); // the calendar's tab stop
  const [view, setView] = useState(first(focus)); // the right month, or a phone's only one
  const start = useRef<HTMLButtonElement>(null);
  const months = useRef<HTMLDivElement>(null);
  const arrowed = useRef(false); // an arrow moved the tab stop: move the focus to it once drawn

  useEffect(() => {
    // Narrow, it opens inside a scrolling drawer: the drawer scrolls to show it whole, Apply included.
    if (narrow && !phone) pop.current?.scrollIntoView?.({ block: 'nearest' });
    start.current?.focus({ preventScroll: narrow && !phone });
  }, []);
  useEffect(() => {
    if (!arrowed.current) return;
    arrowed.current = false;
    months.current?.querySelector<HTMLButtonElement>(`[data-day="${focus}"]`)?.focus();
  }, [focus, view]);

  const shown = phone || narrow ? [view] : [moved(view, -1), view];
  const visible = (day: string) => shown.includes(first(day));
  const stop = visible(focus) ? focus : shown[0];
  const n = days(draft);
  const before = previous(draft);

  const show = (r: Range) => {
    setDraft(r);
    setPending(null);
    setHover(null);
    setFocus(r.until);
    if (!visible(r.since) || !visible(r.until)) setView(first(r.until));
  };
  // A preset is a whole range, so it applies at once; Custom stays open for the two days.
  const pickPreset = (p: Preset) => (p === 'custom' ? show({ ...draft, preset: 'custom' }) : onApply(resolve(p, now)));
  const pickDay = (day: string) => {
    setFocus(day);
    if (pending === null) {
      setPending(day);
      setHover(day);
      setDraft({ ...draft, preset: 'custom' });
    } else {
      setDraft(custom(pending, day));
      setPending(null);
      setHover(null);
    }
  };
  const onArrow = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = STEP[e.key];
    const from = (e.target as HTMLElement).dataset.day;
    if (step === undefined || !from) return;
    e.preventDefault();
    const next = addDays(from, step);
    if (next > max) return;
    arrowed.current = true;
    setFocus(next);
    if (pending !== null) setHover(next);
    if (!visible(next)) setView(next < shown[0] ? moved(first(next), shown.length - 1) : first(next));
  };

  // The days drawn as the range: while one end is picked, from it to the day under the pointer.
  const a = pending ?? draft.since;
  const b = pending === null ? draft.until : (hover ?? pending);
  const lo = a < b ? a : b;
  const hi = a < b ? b : a;
  const said = draft.preset === 'month' ? 'the same days of the month before'
    : before.until === addDays(draft.since, -1) && days(before) === n ? `the ${n === 1 ? 'day' : `${n} days`} before` : 'the month before';

  const month = (m: string, i: number) => {
    const lead = (new Date(`${m}T00:00:00Z`).getUTCDay() + 6) % 7; // Monday first
    const count = days({ since: m, until: addDays(moved(m, 1), -1) });
    const cells = [];
    for (let d = 1; d <= count; d++) {
      const day = addDays(m, d - 1);
      const col = (lead + d - 1) % 7;
      const inside = day >= lo && day <= hi;
      const c = ['cal-d'];
      if (col === 0 || d === 1) c.push('rs');
      if (col === 6 || d === count) c.push('re');
      if (day > max) c.push('fut');
      if (day === today) c.push('today');
      if (inside) c.push(pending === null ? 'in' : 'pv');
      if (pending === null ? day === lo : day === pending) c.push('a');
      if (pending === null ? day === hi : day === pending) c.push('b');
      if (compare && pending === null && day >= before.since && day <= before.until) {
        c.push('cmp');
        if (day === before.since) c.push('ca');
        if (day === before.until) c.push('cb');
      }
      cells.push(
        <button
          key={day}
          type="button"
          className={c.join(' ')}
          style={d === 1 ? { gridColumnStart: lead + 1 } : undefined}
          data-day={day}
          disabled={day > max}
          tabIndex={day === stop ? 0 : -1}
          aria-label={dayLong(day)}
          aria-pressed={pending === null ? inside : day === pending}
          aria-current={day === today ? 'date' : undefined}
          onClick={() => pickDay(day)}
          onMouseEnter={() => pending !== null && setHover(day)}
        >
          <span>{d}</span>
        </button>,
      );
    }
    const earlier = i === 0;
    const later = i === shown.length - 1;
    return (
      <div className="cal" key={m}>
        <div className="cal-h">
          {earlier ? (
            <button type="button" className="ibtn cal-prev" aria-label="Earlier month" onClick={() => setView(moved(view, -1))}>
              <Icon name="chevr" size={14} />
            </button>
          ) : <span className="cal-gap" />}
          <span className="cal-m">{monthName(m)}</span>
          {later ? (
            <button type="button" className="ibtn" aria-label="Later month" disabled={moved(view, 1) > max} onClick={() => setView(moved(view, 1))}>
              <Icon name="chevr" size={14} />
            </button>
          ) : <span className="cal-gap" />}
        </div>
        <div className="cal-g" role="group" aria-label={monthName(m)}>
          {WEEKDAYS.map((w) => <span key={w} className="cal-wd" aria-hidden="true">{w}</span>)}
          {cells}
        </div>
      </div>
    );
  };

  return (
    <>
      <div className="drp-scrim" onMouseDown={onCancel} />
      <div id={id} ref={pop} className={`drp ${side}${narrow ? ' narrow' : ''}${flow ? ' flow' : ''}`} role="dialog" aria-label="Date range">
        <div className="drp-pre" role="group" aria-label="Presets">
          {presets.map((p, i) => {
            const on = p === draft.preset;
            const r = p === 'custom' ? null : resolve(p, now);
            return (
              <button
                key={p}
                ref={on || (i === 0 && !presets.includes(draft.preset)) ? start : undefined}
                type="button"
                className={on ? 'on' : undefined}
                aria-pressed={on}
                onClick={() => pickPreset(p)}
              >
                {PRESET_LABELS[p]}
                <small>{r ? span(r.since, r.until) : 'Pick two days'}</small>
              </button>
            );
          })}
        </div>
        <div className="drp-main">
          <div className="drp-io">
            <DayField label="From" day={draft.since} max={max} onDay={(d) => show(custom(d, draft.until))} />
            <span className="drp-dash" aria-hidden="true">-</span>
            <DayField label="To, included" day={draft.until} max={max} onDay={(d) => show(custom(draft.since, d))} />
          </div>
          <div className="drp-months" ref={months} onKeyDown={onArrow}>{shown.map(month)}</div>
          <div className="drp-f">
            <div className="drp-cmp" aria-live="polite">
              {pending !== null ? 'Pick the last day.' : (
                <>
                  <b>{n === 1 ? '1 day' : `${n} days`}</b>
                  {compare ? <>, compared with {span(before.since, before.until)}, {said}.</> : '.'}
                </>
              )}
              {compare && pending === null && (
                <div className="drp-key" aria-hidden="true"><span><i />Showing</span><span><i className="c" />Compared with</span></div>
              )}
            </div>
            <span className="sp" />
            <Button variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
            <Button variant="primary" size="sm" disabled={pending !== null} onClick={() => onApply(draft)}>Apply</Button>
          </div>
        </div>
      </div>
    </>
  );
}

// DayField is a typed day, "Nov 3, 2026" or "2026-11-03", read on Enter or when it loses the focus. A
// day after max reads as max; text that is no day goes back to the day it held.
function DayField({ label: text, day, max, onDay }: { label: string; day: string; max: string; onDay(day: string): void }) {
  const [typed, setTyped] = useState(dayLong(day));
  useEffect(() => setTyped(dayLong(day)), [day]);
  const commit = () => {
    const d = parseDay(typed);
    if (d === null) setTyped(dayLong(day));
    else if ((d > max ? max : d) !== day) onDay(d > max ? max : d);
    else setTyped(dayLong(day));
  };
  return (
    <Field label={text} className="drp-field">
      <input
        className="input"
        value={typed}
        autoComplete="off"
        spellCheck={false}
        onChange={(e) => setTyped(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            commit();
          }
        }}
      />
    </Field>
  );
}
