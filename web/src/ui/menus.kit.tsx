// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "menus": the popover, the time range chip and the columns menu, closed and open. Only one
// popover is open at a time, so the address names the one to open: #/kit/menus?open=range.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { ColumnsMenu } from './ColumnsMenu';
import { useColumns } from './columns';
import type { Column } from './DataTable';
import { Button, Icon } from './kit';
import { Popover } from './Popover';
import { RangeChip } from './RangeChip';

// Auto opens the popover inside it when the address ends in ?open=<id>, for a screenshot of the open state.
function Auto({ id, note, children }: { id: string; note: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const open = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open');
    if (open === id) box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.click();
  }, [id]);
  return (
    <div className="kit-it" ref={box} style={{ minHeight: 44, alignItems: 'flex-start' }}>
      {children}
      <small>{note} (open: ?open={id})</small>
    </div>
  );
}

const RANGES = [['1h', 'Last hour'], ['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days']]
  .map(([value, label]) => ({ value, label }));

// The custom range is a page's own: two date fields on one line and Apply, which goes under them when the panel
// is too narrow for the three.
function Range({ custom, value: first = custom ? '1 Dec to 7 Dec' : '24h', options = RANGES }: { custom?: boolean; value?: string; options?: typeof RANGES }) {
  const [value, setValue] = useState(first);
  return (
    <RangeChip value={value} options={options} onChange={setValue}
      custom={custom && (
        <>
          <input className="input" type="date" aria-label="From" defaultValue="2026-12-01" />
          <input className="input" type="date" aria-label="To" defaultValue="2026-12-07" />
          <Button size="sm" onClick={() => setValue('1 Dec to 7 Dec')}>Apply</Button>
        </>
      )} />
  );
}

// A label a person typed, too long for the panel.
const LONG = [...RANGES, { value: 'long', label: 'Since support.reply moved from fake-a to large-1 and the nightly comparison against the older version began' }];

interface Row { name: string }
const cell = () => null;
const COLS: Column<Row>[] = ['Name', 'Model', 'Vendor', 'Took', 'Tokens', 'Cost'].map((header) => ({ key: header.toLowerCase(), header, cell }));
const MANY: Column<Row>[] = [...COLS, ...['Status', 'Started', 'Tenant', 'Operation'].map((header) => ({ key: header.toLowerCase(), header, cell }))];

// Cols is one table's toolbar corner: the menu, and the columns the table would draw.
function Cols({ list, all }: { list: string; all: Column<Row>[] }) {
  const { columns, menu } = useColumns(list, all);
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 10 }}>
      <span style={{ fontSize: 12.5, color: 'var(--muted)' }}>{columns.map((c) => c.key).join(' · ')}</span>
      <ColumnsMenu {...menu} />
    </span>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Popover',
    render: () => (
      <div className="kit-row">
        <Auto id="popover" note="a menu: a group label, rows, a chosen row, a disabled row, a separator">
          <Popover label="Group by" button={(b) => <Button {...b}>Group by</Button>}>
            {(close) => (
              <>
                <div className="pop-lbl" role="presentation">Group by</div>
                <button type="button" role="menuitem" className="menu-row on" data-autofocus="" onClick={close}><span className="pop-t">Operation</span><Icon name="check" size={14} className="tick" /></button>
                <button type="button" role="menuitem" className="menu-row" onClick={close}>Model</button>
                <button type="button" role="menuitem" className="menu-row" disabled>Tenant</button>
                <div className="pop-sep" role="separator" />
                <button type="button" role="menuitem" className="menu-row" onClick={close}><Icon name="x" size={14} />No grouping</button>
              </>
            )}
          </Popover>
        </Auto>
        <Auto id="popover-end" note="hung from the button's right edge (align end)">
          <Popover label="More" align="end" button={(b) => <Button variant="ghost" {...b}>More</Button>}>
            {(close) => <button type="button" role="menuitem" className="menu-row" onClick={close}>Export as CSV</button>}
          </Popover>
        </Auto>
      </div>
    ),
  },
  {
    title: 'RangeChip',
    render: () => (
      <div className="kit-row">
        <Auto id="range" note="the chosen range on the chip; the list with a tick on it"><Range /></Auto>
        <Auto id="range-custom" note="a custom range: the caller's text on the chip, its fields under the list"><Range custom /></Auto>
        <Auto id="range-long" note="a row too long for the panel ends in an ellipsis; its title has all of it"><Range value="long" options={LONG} /></Auto>
        <Auto id="range-none" note="no range chosen: the label alone"><Range value="" /></Auto>
      </div>
    ),
  },
  {
    title: 'ColumnsMenu',
    render: () => (
      <>
        <div className="kit-row">
          <Auto id="columns" note="six columns; Name is the title and cannot be hidden"><Cols list="kit-menus" all={COLS} /></Auto>
          <Auto id="columns-shared" note="a second table of the same list: hide a column in one and both change"><Cols list="kit-menus" all={COLS} /></Auto>
        </div>
        <div className="kit-row">
          <Auto id="columns-many" note="ten columns: a search field first"><Cols list="kit-menus-many" all={MANY} /></Auto>
        </div>
      </>
    ),
  },
];
