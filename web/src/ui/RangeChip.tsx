// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RangeChip is a list's time range: a button that shows the chosen range and a popover with the others. custom is
// the caller's own from and to, drawn under the list; a custom that draws nothing (false, null, '') is none. A value
// that is not among the options is shown as it is: the caller's text for a custom range ("1 Dec to 7 Dec"). With no
// value the chip shows its label alone. A row too long for the panel ends in an ellipsis, with all of it as its title.
// The closed chip cuts a preset at its width, and never a custom range: an option that carries its dates (since,
// until) is shown short, "Dec 21 to 27", and the caller's own text whole, each with the whole text as the chip's
// title. Beside an open peek the chip is hidden, as the rest of a toolbar but its search (class pk-hide).
import type { ReactElement, ReactNode } from 'react';
import { utcStamp } from '../lib/format';
import { Icon } from './kit';
import { Popover } from './Popover';

// stampOf is a time as its day and its minute, in UTC, with its date to tell two days apart: ["Dec 26", "10:00",
// "2026-12-26"]. undefined for text that is no time.
function stampOf(iso: string | undefined): [string, string, string] | undefined {
  if (!iso || Number.isNaN(new Date(iso).getTime())) return undefined;
  const [day, time] = utcStamp(iso).split(', ');
  return [day, time, new Date(iso).toISOString().slice(0, 10)];
}

// shortRange is a custom range as the closed chip has room for, in UTC as the lists write their times: "Dec 26,
// 10:00 to 12:00" within one day, "Dec 21 to 27" for whole days of one month, "Dec 21 to Jan 3" of two, "Since
// Dec 21" and "Until Dec 27" with one end. Days apart with a time of day keep both stamps, or an hour over
// midnight would read as two days. '' when there is nothing to write: no end, or one that is no time.
export function shortRange(since?: string, until?: string): string {
  const a = stampOf(since);
  const b = stampOf(until);
  if ((since && !a) || (until && !b)) return '';
  const one = (word: string, [day, time]: [string, string, string]) => `${word} ${time === '00:00' ? day : `${day}, ${time}`}`;
  if (!a || !b) return a ? one('Since', a) : b ? one('Until', b) : '';
  if (a[2] === b[2]) return `${a[0]}, ${a[1]} to ${b[1]}`;
  if (a[1] !== '00:00' || b[1] !== '00:00') return `${a[0]}, ${a[1]} to ${b[0]}, ${b[1]}`;
  // The month once, within one month of one year: "Dec 27" is then "27".
  return `${a[0]} to ${a[2].slice(0, 7) === b[2].slice(0, 7) ? b[0].split(' ')[1] : b[0]}`;
}

export function RangeChip({ value, options, onChange, custom, label = 'Time range' }: {
  value: string;
  options: { value: string; label: string; since?: string; until?: string }[];
  onChange(v: string): void;
  custom?: ReactNode;
  label?: string;
}): ReactElement {
  const chosen = options.find((o) => o.value === value);
  const text = chosen?.label ?? value;
  // What the closed chip shows: a range with dates short, anything else as it is.
  const short = (chosen && shortRange(chosen.since, chosen.until)) || text;
  // A custom range is never cut: the option with dates, or the caller's own text.
  const whole = text !== '' && (!chosen || short !== text);
  // With fields under the list the panel is a dialog, and its rows are plain buttons.
  const menu = custom === undefined || custom === null || custom === '' || typeof custom === 'boolean';
  return (
    <Popover label={label} role={menu ? 'menu' : 'dialog'} className="pk-hide" button={(b) => (
      <button type="button" className="btn out pick" {...b} aria-label={text ? `${label}: ${text}` : label} title={whole ? text : undefined}>
        <Icon name="cal" size={14} />
        <span className={whole ? 'pick-v whole' : 'pick-v'}>{short || label}</span>
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => (
        <>
          {options.map((o) => {
            const on = o.value === value;
            return (
              <button key={o.value} type="button" className={on ? 'menu-row on' : 'menu-row'} data-autofocus={on ? '' : undefined} title={o.label}
                role={menu ? 'menuitemradio' : undefined} aria-checked={menu ? on : undefined} aria-pressed={menu ? undefined : on}
                onClick={() => { close(); onChange(o.value); }}>
                <span className="pop-t">{o.label}</span>
                {on && <Icon name="check" size={14} className="tick" />}
              </button>
            );
          })}
          {!menu && (
            <>
              {options.length > 0 && <div className="pop-sep" role="separator" />}
              <div className="pop-custom">{custom}</div>
            </>
          )}
        </>
      )}
    </Popover>
  );
}
