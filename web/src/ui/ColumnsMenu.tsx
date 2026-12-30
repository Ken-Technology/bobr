// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ColumnsMenu is the columns button of a list's toolbar: a popover that lists each column with a box, ticked when
// the column is shown. A fixed column is listed, ticked, and cannot change. A long list gets a search field, and a
// table with no columns says so. The caller keeps which columns are hidden (ui/columns.ts does, per list). "Reset
// columns" is offered while a column is hidden, or, when the caller says so with changed, while the choice differs
// from how the list starts: a list may start with columns off, and those are no choice to undo. A column the table
// leaves out because the window is too narrow for it (DataTable's Column.from, given here as from) is listed with
// "Hidden at this width" and a box that is off and cannot change: the tick a person gave it is back with the room.
// LayoutMenu is the button after it, the last of the toolbar: the list's row height, comfortable or compact, which
// ui/columns.ts's useDensity keeps per list and DataTable's density prop draws.
// Neither is drawn in a phone's toolbar row: every row is the phone row there, with no columns to pick, and the
// toolbar's end box, empty, is not drawn either (styles/toolbar.css). The row height is drawn in the toolbar's
// Filters sheet, as a switch under its name (ui/Toolbar.tsx, InFilters).
import { type ReactElement, useContext, useRef, useState } from 'react';
import { count } from '../lib/format';
import { useUnder } from '../lib/useMedia';
import { usePhone } from '../lib/usePhone';
import type { Density } from './columns';
import { ICONS } from './icons';
import { Button, Icon, IconButton, type IconName, Segmented } from './kit';
import { Popover } from './Popover';
import { InFilters } from './Toolbar';

export interface ColumnsMenuProps {
  columns: { key: string; label: string; fixed?: boolean; from?: number }[]; // from: the window width the table draws the column from
  hidden: ReadonlySet<string>;
  changed?: boolean; // the choice differs from how the list starts; unset, a hidden column is a change
  onToggle(key: string): void;
  onReset(): void;
}

// The columns icon arrives with the refreshed icon set; until it is there the table icon stands in.
const ICON = ('columns' in ICONS ? 'columns' : 'table') as string as IconName;
// SEARCH_FROM is how many columns make a search field worth its line.
const SEARCH_FROM = 9;

// List is the popover's body, a component of its own so the search starts empty each time the menu opens.
function List({ columns, hidden, changed, onToggle, onReset, off }: ColumnsMenuProps & { off: number }) {
  const [q, setQ] = useState('');
  const box = useRef<HTMLDivElement>(null);
  const want = q.trim().toLowerCase();
  const shown = columns.filter((c) => c.label.toLowerCase().includes(want));
  // The columns the window is too narrow for: the table leaves them out whatever their box says.
  const under = useUnder(columns.flatMap((c) => (c.from === undefined ? [] : [c.from])));
  const narrow = (c: { from?: number }) => c.from !== undefined && under.has(c.from);
  return (
    <div className="cols" ref={box}>
      {columns.length >= SEARCH_FROM && (
        <label className="cols-q">
          <Icon name="search" size={14} />
          <input type="search" value={q} placeholder="Search columns" aria-label="Search columns" onChange={(e) => setQ(e.target.value)} />
        </label>
      )}
      <ul className="cols-list">
        {shown.map((c) => (narrow(c) ? (
          <li key={c.key}>
            <label className="cols-row fixed">
              <span>{c.label}</span>
              <span className="cols-why">Hidden at this width</span>
              <input type="checkbox" className="pop-row" checked={false} disabled />
            </label>
          </li>
        ) : (
          <li key={c.key}>
            <label className={c.fixed ? 'cols-row fixed' : 'cols-row'}>
              <span>{c.label}</span>
              <input type="checkbox" className="pop-row" checked={c.fixed || !hidden.has(c.key)} disabled={c.fixed} onChange={() => onToggle(c.key)} />
            </label>
          </li>
        )))}
      </ul>
      {!shown.length && <p className="cols-none">{columns.length ? 'No column matches.' : 'No columns.'}</p>}
      <div className="cols-foot">
        <Button size="xs" variant="ghost" disabled={!(changed ?? off > 0)} onClick={() => {
          onReset();
          // The button is about to be disabled, and a disabled button hears no key: the focus goes back up the list.
          box.current?.querySelector<HTMLElement>('input:not(:disabled)')?.focus();
        }}>Reset columns</Button>
      </div>
    </div>
  );
}

export function ColumnsMenu(p: ColumnsMenuProps): ReactElement | null {
  const phone = usePhone();
  // Only this table's own columns count: a list of several tables keeps the hidden keys of all of them.
  const off = p.columns.filter((c) => !c.fixed && p.hidden.has(c.key)).length;
  if (phone) return null;
  return (
    <Popover label="Columns" role="dialog" align="end" className="cols-wrap" button={(b) => (
      <IconButton icon={ICON} label={off ? `Columns, ${count(off)} hidden` : 'Columns'} {...b} />
    )}>
      <List {...p} off={off} />
    </Popover>
  );
}

const DENSITIES: { value: Density; label: string }[] = [{ value: 'comfortable', label: 'Comfortable' }, { value: 'compact', label: 'Compact' }];

// LayoutMenu is the row-height button of a list's toolbar, after the columns menu: its name and title say the
// height the list has, and its menu offers the two, the one in use ticked.
export function LayoutMenu({ density, onDensity }: { density: Density; onDensity(d: Density): void }): ReactElement | null {
  const phone = usePhone();
  const inFilters = useContext(InFilters);
  const now = DENSITIES.find((d) => d.value === density) ?? DENSITIES[0];
  // A phone's row has no room for it. In the toolbar's Filters sheet it is drawn whole: its name and the two
  // heights as a switch, since a phone row is closer or wider with it too.
  if (phone && inFilters) {
    return (
      <>
        <div className="tbs-l">Row height</div>
        <Segmented label="Row height" value={now.value} options={DENSITIES} onChange={onDensity} />
      </>
    );
  }
  if (phone) return null;
  return (
    <Popover label="Row height" role="menu" align="end" button={(b) => <IconButton icon="rows" label={`Row height: ${now.label}`} {...b} />}>
      {(close) => (
        <>
          <div className="pop-lbl" role="presentation">Row height</div>
          {DENSITIES.map((d) => {
            const on = d.value === now.value;
            return (
              <button key={d.value} type="button" role="menuitemradio" aria-checked={on} className={on ? 'menu-row on' : 'menu-row'}
                data-autofocus={on ? '' : undefined} onClick={() => { close(); onDensity(d.value); }}>
                <span className="pop-t">{d.label}</span>
                {on && <Icon name="check" size={14} className="tick" />}
              </button>
            );
          })}
        </>
      )}
    </Popover>
  );
}
