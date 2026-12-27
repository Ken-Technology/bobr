// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ColumnsMenu is the columns button of a list's toolbar: a popover that lists each column with a box, ticked when
// the column is shown. A fixed column is listed, ticked, and cannot change. A long list gets a search field, and a
// table with no columns says so. The caller keeps which columns are hidden (ui/columns.ts does, per list).
import { type ReactElement, useRef, useState } from 'react';
import { count } from '../lib/format';
import { ICONS } from './icons';
import { Button, Icon, IconButton, type IconName } from './kit';
import { Popover } from './Popover';

export interface ColumnsMenuProps {
  columns: { key: string; label: string; fixed?: boolean }[];
  hidden: ReadonlySet<string>;
  onToggle(key: string): void;
  onReset(): void;
}

// The columns icon arrives with the refreshed icon set; until it is there the table icon stands in.
const ICON = ('columns' in ICONS ? 'columns' : 'table') as string as IconName;
// SEARCH_FROM is how many columns make a search field worth its line.
const SEARCH_FROM = 9;

// List is the popover's body, a component of its own so the search starts empty each time the menu opens.
function List({ columns, hidden, onToggle, onReset, off }: ColumnsMenuProps & { off: number }) {
  const [q, setQ] = useState('');
  const box = useRef<HTMLDivElement>(null);
  const want = q.trim().toLowerCase();
  const shown = columns.filter((c) => c.label.toLowerCase().includes(want));
  return (
    <div className="cols" ref={box}>
      {columns.length >= SEARCH_FROM && (
        <label className="cols-q">
          <Icon name="search" size={14} />
          <input type="search" value={q} placeholder="Search columns" aria-label="Search columns" onChange={(e) => setQ(e.target.value)} />
        </label>
      )}
      <ul className="cols-list">
        {shown.map((c) => (
          <li key={c.key}>
            <label className={c.fixed ? 'cols-row fixed' : 'cols-row'}>
              <span>{c.label}</span>
              <input type="checkbox" className="pop-row" checked={c.fixed || !hidden.has(c.key)} disabled={c.fixed} onChange={() => onToggle(c.key)} />
            </label>
          </li>
        ))}
      </ul>
      {!shown.length && <p className="cols-none">{columns.length ? 'No column matches.' : 'No columns.'}</p>}
      <div className="cols-foot">
        <Button size="xs" variant="ghost" disabled={!off} onClick={() => {
          onReset();
          // The button is about to be disabled, and a disabled button hears no key: the focus goes back up the list.
          box.current?.querySelector<HTMLElement>('input:not(:disabled)')?.focus();
        }}>Reset columns</Button>
      </div>
    </div>
  );
}

export function ColumnsMenu(p: ColumnsMenuProps): ReactElement {
  // Only this table's own columns count: a list of several tables keeps the hidden keys of all of them.
  const off = p.columns.filter((c) => !c.fixed && p.hidden.has(c.key)).length;
  return (
    <Popover label="Columns" role="dialog" align="end" className="cols-wrap" button={(b) => (
      <IconButton icon={ICON} label={off ? `Columns, ${count(off)} hidden` : 'Columns'} {...b} />
    )}>
      <List {...p} off={off} />
    </Popover>
  );
}
