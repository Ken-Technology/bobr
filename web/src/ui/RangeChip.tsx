// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RangeChip is a list's time range: a button that shows the chosen range and a popover with the others. It is a
// MenuChip with a calendar, which draws the button, the rows and the tick. custom is the caller's own from and
// to, drawn under the list; a custom that draws nothing (false, null, '') is none. A value
// that is not among the options is shown as it is: the caller's text for a custom range ("1 Dec to 7 Dec"). With no
// value the chip shows its label alone. A row too long for the panel ends in an ellipsis, with all of it as its title.
// The closed chip cuts a preset at its width, and never a custom range: an option that carries its dates (since,
// until, the first moment left out) is shown short, "Dec 21 to 27" (with its year when it is not this year's), and
// the caller's own text whole, each with the whole text as the chip's title. Beside an open peek the chip is hidden,
// as the rest of a toolbar but its search (class pk-hide).
// Among the actions of a peek's bar (a chart opened large) it stays in the bar at desktop widths, and its menu is
// kept inside the peek, which clips it (Popover's room). On a phone it takes the line under the title, where the id
// and the time are, as it is as wide as its value and the title would be left a few letters (styles/peek.css).
// size sm is the small chip, for a peek's bar.
//
// Two choices are the chip's own, each asked for by a prop, so a screen that passes neither has the list it gave.
// hour offers "Last hour" (the value 1h) as the first row, unless the list has a row with that value. onCustom
// offers a custom range: a last row, "Custom range", that opens two date-time fields under the list, From and To,
// and Apply. The times are in UTC, as the lists write theirs, and start from the dates of the chosen option when it
// carries them. Apply hands both over as the address holds them ("2026-12-26T10:00:00Z"); the caller writes its
// address and lists the range as an option with its dates, as it does for dates a chart brought. A range needs a
// start and a later end: Apply says under the field what is missing. With the fields open the panel is a dialog.
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { utcStamp } from '../lib/format';
import { Button, Field, Icon } from './kit';
import { MenuChip } from './MenuChip';
import '../styles/rangechip.css';

// DAY is a day in milliseconds.
const DAY = 86_400_000;

// stampOf is a time as its day and its minute, in UTC, with its date to tell two days apart: ["Dec 26", "10:00",
// "2026-12-26"]. undefined for text that is no time.
function stampOf(iso: string | undefined): [string, string, string] | undefined {
  if (!iso || Number.isNaN(new Date(iso).getTime())) return undefined;
  const [day, time] = utcStamp(iso).split(', ');
  return [day, time, new Date(iso).toISOString().slice(0, 10)];
}

// shortRange is a custom range as the closed chip has room for, in UTC as the lists write their times: "Dec 26,
// 10:00 to 12:00" within one day, "Dec 21 to 27" for whole days of one month, "Nov 21 to Dec 3" of two, "Since
// Dec 21" and "Until Dec 27" with one end. Days apart with a time of day keep both stamps, or an hour over
// midnight would read as two days. until is the first moment left out, as the lists ask for it ("started before
// this time"): whole days from Dec 21 until Dec 28, 00:00 hold nothing of Dec 28, so their last day is the day
// before, "Dec 21 to 27", and one whole day is that day alone, "Dec 26". The year is left out only for a range
// inside the current year (now's, in UTC): ends in two years each say theirs, "Dec 21, 2025 to Dec 21, 2026",
// and one other year is said once, with the last date, "Dec 21 to 27, 2025". '' when there is nothing to write:
// no end, or one that is no time.
export function shortRange(since?: string, until?: string, now: Date = new Date()): string {
  const a = stampOf(since);
  const b = stampOf(until);
  if ((since && !a) || (until && !b)) return '';
  type Stamp = [string, string, string];
  const yearOf = (s: Stamp) => s[2].slice(0, 4);
  const thisYear = Number.isNaN(now.getTime()) ? '' : now.toISOString().slice(0, 4);
  const day = (s: Stamp, year: boolean) => (year ? `${s[0]}, ${yearOf(s)}` : s[0]);
  const one = (word: string, s: Stamp) => `${word} ${day(s, yearOf(s) !== thisYear)}${s[1] === '00:00' ? '' : `, ${s[1]}`}`;
  if (!a || !b) return a ? one('Since', a) : b ? one('Until', b) : '';
  // Whole days, the first before the last: z is the last day in the range, the one before until.
  const days = a[1] === '00:00' && b[1] === '00:00' && a[2] < b[2];
  const z = days ? stampOf(new Date(Date.parse(until!) - DAY).toISOString())! : b;
  const apart = yearOf(a) !== yearOf(z); // each end says its year
  const last = apart || yearOf(z) !== thisYear; // the last date says the year
  if (a[2] === z[2]) return days ? day(a, last) : `${day(a, last)}, ${a[1]} to ${z[1]}`;
  if (!days) return `${day(a, apart)}, ${a[1]} to ${day(z, last)}, ${z[1]}`;
  // The month once, within one month of one year: "Dec 27" is then "27".
  const end = a[2].slice(0, 7) === z[2].slice(0, 7) ? z[0].split(' ')[1] : z[0];
  return `${day(a, apart)} to ${end}${last ? `, ${yearOf(z)}` : ''}`;
}

// fieldOf is a time as a date-time field holds it, in UTC to the minute: "2026-12-26T10:00". '' for none.
function fieldOf(iso: string | undefined): string {
  return iso && !Number.isNaN(Date.parse(iso)) ? new Date(iso).toISOString().slice(0, 16) : '';
}

// isoOf is a date-time field's value, read in UTC, as an address holds a time: "2026-12-26T10:00:00Z". undefined
// for an empty field or one that holds no time.
function isoOf(field: string): string | undefined {
  const t = Date.parse(`${field.length === 16 ? `${field}:00` : field}Z`);
  return field === '' || Number.isNaN(t) ? undefined : new Date(t).toISOString().replace(/\.\d{3}Z$/, 'Z');
}

// CustomRange is the two fields and Apply. It opens with the focus on From. Enter in a field applies.
function CustomRange({ since, until, onApply }: { since?: string; until?: string; onApply(since: string, until: string): void }): ReactElement {
  const [from, setFrom] = useState(fieldOf(since));
  const [to, setTo] = useState(fieldOf(until));
  // What Apply found missing, and in which field.
  const [bad, setBad] = useState<{ in: 'from' | 'to'; text: string } | null>(null);
  const start = useRef<HTMLInputElement>(null);
  const end = useRef<HTMLInputElement>(null);
  useEffect(() => start.current?.focus(), []);
  const apply = () => {
    const [a, b] = [isoOf(from), isoOf(to)];
    const lacks = !a ? { in: 'from' as const, text: 'Pick a start.' } : !b ? { in: 'to' as const, text: 'Pick an end.' }
      : b <= a ? { in: 'to' as const, text: 'Pick an end after the start.' } : null;
    setBad(lacks);
    if (lacks) (lacks.in === 'from' ? start : end).current?.focus();
    else onApply(a!, b!);
  };
  return (
    <div className="rng-custom" onKeyDown={(e) => {
      if (e.key !== 'Enter' || !(e.target instanceof HTMLInputElement)) return;
      e.preventDefault();
      apply();
    }}>
      <Field label="From" error={bad?.in === 'from' ? bad.text : undefined}>
        <input ref={start} className="input" type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />
      </Field>
      <Field label="To" error={bad?.in === 'to' ? bad.text : undefined}>
        <input ref={end} className="input" type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />
      </Field>
      <div className="rng-foot">
        <span>Times are in UTC</span>
        <Button size="sm" onClick={apply}>Apply</Button>
      </div>
    </div>
  );
}

export function RangeChip({ value, options, onChange, custom, label = 'Time range', size, hour, onCustom }: {
  value: string;
  options: { value: string; label: string; since?: string; until?: string }[];
  onChange(v: string): void;
  custom?: ReactNode;
  label?: string;
  size?: 'md' | 'sm';
  hour?: boolean;
  onCustom?(since: string, until: string): void;
}): ReactElement {
  // Whether the custom range's fields are open; a menu that closes folds them again.
  const [fields, setFields] = useState(false);
  const all = hour && !options.some((o) => o.value === '1h') ? [{ value: '1h', label: 'Last hour' }, ...options] : options;
  const chosen = all.find((o) => o.value === value);
  const text = chosen?.label ?? value;
  // What the closed chip shows: a range with dates short, anything else as it is.
  const short = (chosen && shortRange(chosen.since, chosen.until)) || text;
  // A custom range is never cut: the option with dates, or the caller's own text.
  const whole = text !== '' && (!chosen || short !== text);
  // With fields under the list the panel is a dialog, and its rows are plain buttons.
  const own = !(custom === undefined || custom === null || custom === '' || typeof custom === 'boolean');
  const below = own ? <div className="pop-custom">{custom}</div> : !onCustom ? undefined : (close: () => void) => (fields
    ? <CustomRange since={chosen?.since} until={chosen?.until} onApply={(since, until) => { close(); onCustom(since, until); }} />
    : <button type="button" role="menuitem" className="menu-row" onClick={() => setFields(true)}><Icon name="cal" size={14} />Custom range</button>);
  return (
    <MenuChip className="pk-hide" icon="cal" bare label={label} value={value} options={all} onChange={onChange} size={size} text={short} whole={whole}
      below={below} dialog={own || (!!onCustom && fields)} onOpenChange={(open) => !open && setFields(false)} />
  );
}
