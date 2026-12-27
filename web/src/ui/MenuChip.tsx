// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// MenuChip is a chip that opens a menu: its label, the chosen value and a chevron ("Group by: Operation"), and
// under it the choices, the chosen one ticked and focused. It is a toolbar's picker for one of a few values, and
// what RangeChip is built on. A screen reader hears the label and the value on the chip, and a menu of radio
// items; the keyboard is the Popover's: Enter or Space opens it, the arrows move between the choices, Enter
// picks, Escape closes it and gives the focus back to the chip.
//
// A value that is no choice is shown as it is, and no value shows the label alone. heading is a line over the
// choices that says what the choice does ("Group every chart by"), and names the menu. icon is drawn before the
// words. bare shows the value without the label, for a chip whose icon says what it is (a time range); the name
// a screen reader hears keeps the label. text is what the closed chip shows in the value's place (a range's
// short dates); whole keeps it from being cut at the chip's width, and both give the chip the value as its title.
// size sm is the small chip of a peek's bar. below is drawn under the choices after a separator: more rows, or
// fields, and it may be a function that is handed the way to close the menu. dialog says the panel holds fields:
// it is then a dialog, and its choices plain buttons that say which one is pressed.
import type { ReactElement, ReactNode } from 'react';
import type { IconName } from './icons';
import { Icon } from './kit';
import { Popover } from './Popover';

export interface MenuChoice<T extends string = string> { value: T; label: string }

export function MenuChip<T extends string = string>({ label, value, options, onChange, icon, size = 'md', heading, bare, text, whole, below, dialog, className, onOpenChange }: {
  label: string;
  value: T | '';
  options: MenuChoice<T>[];
  onChange(v: T): void;
  icon?: IconName;
  size?: 'md' | 'sm';
  heading?: string;
  bare?: boolean;
  text?: string;
  whole?: boolean;
  below?: ReactNode | ((close: () => void) => ReactNode);
  dialog?: boolean;
  className?: string;
  onOpenChange?(open: boolean): void;
}): ReactElement {
  const words = options.find((o) => o.value === value)?.label ?? value;
  const shown = text || words;
  const menu = !dialog;
  return (
    <Popover label={heading ?? label} role={menu ? 'menu' : 'dialog'} className={className} onOpenChange={onOpenChange} button={(b) => (
      <button type="button" className={size === 'sm' ? 'btn out sm pick' : 'btn out pick'} {...b} aria-label={words ? `${label}: ${words}` : label}
        title={words && (whole || shown !== words) ? words : undefined}>
        {icon && <Icon name={icon} size={14} />}
        <span className={whole ? 'pick-v whole' : 'pick-v'}>{!shown ? label : bare ? shown : `${label}: ${shown}`}</span>
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => (
        <>
          {heading && <div className="pop-lbl" role="presentation">{heading}</div>}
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
          {below !== undefined && below !== null && below !== false && (
            <>
              {options.length > 0 && <div className="pop-sep" role="separator" />}
              {typeof below === 'function' ? below(close) : below}
            </>
          )}
        </>
      )}
    </Popover>
  );
}
