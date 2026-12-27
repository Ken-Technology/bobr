// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RangeChip is a list's time range: a button that shows the chosen range and a popover with the others. custom is
// the caller's own from and to, drawn under the list. A value that is not among the options is shown as it is: the
// caller's text for a custom range ("1 Dec to 7 Dec").
import type { ReactElement, ReactNode } from 'react';
import { Icon } from './kit';
import { Popover } from './Popover';

export function RangeChip({ value, options, onChange, custom, label = 'Time range' }: {
  value: string;
  options: { value: string; label: string }[];
  onChange(v: string): void;
  custom?: ReactNode;
  label?: string;
}): ReactElement {
  const text = options.find((o) => o.value === value)?.label ?? value;
  // With fields under the list the panel is a dialog, and its rows are plain buttons.
  const menu = custom === undefined || custom === null;
  return (
    <Popover label={label} role={menu ? 'menu' : 'dialog'} button={(b) => (
      <button type="button" className="btn out pick" {...b} aria-label={`${label}: ${text}`}>
        <Icon name="cal" size={14} />
        <span className="pick-v">{text}</span>
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => (
        <>
          {options.map((o) => {
            const on = o.value === value;
            return (
              <button key={o.value} type="button" className={on ? 'menu-row on' : 'menu-row'} data-autofocus={on ? '' : undefined}
                role={menu ? 'menuitemradio' : undefined} aria-checked={menu ? on : undefined} aria-pressed={menu ? undefined : on}
                onClick={() => {
                  close();
                  onChange(o.value);
                }}>
                {o.label}
                {on && <Icon name="check" size={14} className="tick" />}
              </button>
            );
          })}
          {!menu && (
            <>
              <div className="pop-sep" />
              <div className="pop-custom">{custom}</div>
            </>
          )}
        </>
      )}
    </Popover>
  );
}
