// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "menus": the popover, the menu chip, the time range chip and the columns menu, closed and
// open. Only one popover is open at a time, so the address names the one to open: #/kit/menus?open=range. The
// row-height menu is last: #/kit/menus?open=layout.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { utcStamp } from '../lib/format';
import { ColumnsMenu, LayoutMenu } from './ColumnsMenu';
import { useColumns, useDensity } from './columns';
import type { Column } from './DataTable';
import { Button, Icon } from './kit';
import { MenuChip } from './MenuChip';
import { Popover } from './Popover';
import { RangeChip } from './RangeChip';

// Auto opens the popover inside it when the address ends in ?open=<id>, for a screenshot of the open state. then
// is a row to press once it is open: the one that opens the range chip's own fields.
function Auto({ id, note, then, children }: { id: string; note: string; then?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const open = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open');
    if (open !== id) return;
    box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.click();
    if (then) window.setTimeout(() => [...(box.current?.querySelectorAll<HTMLElement>('.pop .menu-row') ?? [])].find((r) => r.textContent === then)?.click(), 0);
  }, [id, then]);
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
function Range({ custom, value: first = custom ? '1 Dec to 7 Dec' : '24h', options = RANGES }: {
  custom?: boolean; value?: string; options?: { value: string; label: string; since?: string; until?: string }[];
}) {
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

// Own is a chip with the two choices that are the chip's own: the last hour, which this list of days lacks, and a
// custom range. The page keeps the dates Apply hands it and lists them as the chosen option, as a list does.
function Own({ size }: { size?: 'sm' }) {
  const [value, setValue] = useState('7d');
  const [dates, setDates] = useState<{ since: string; until: string }>();
  const options = dates ? [...RANGES.slice(1), { value: 'dates', label: `${utcStamp(dates.since)} - ${utcStamp(dates.until)}`, ...dates }] : RANGES.slice(1);
  return (
    <RangeChip size={size} value={value} options={options} hour onChange={(v) => v !== 'dates' && setValue(v)}
      onCustom={(since, until) => {
        setDates({ since, until });
        setValue('dates');
      }} />
  );
}

const GROUPS = [['none', 'Nothing'], ['operation', 'Operation'], ['model', 'Model'], ['vendor', 'Vendor'], ['caller', 'Caller']]
  .map(([value, label]) => ({ value, label }));

// Group is a toolbar's picker for one of a few values: the dashboards' Group by.
function Group({ size, start = 'operation', heading }: { size?: 'sm'; start?: string; heading?: string }) {
  const [value, setValue] = useState(start);
  return <MenuChip label="Group by" heading={heading} size={size} value={value} options={GROUPS} onChange={setValue} />;
}

// A drill-through from a chart: the page lists its dates as an option that carries them, and the closed chip shows
// them short and whole.
const DRILL = [...RANGES, { value: 'dates', label: 'Dec 26, 10:00 - Dec 26, 12:00', since: '2026-12-26T10:00:00Z', until: '2026-12-26T12:00:00Z' }];
// Whole days end at the first moment left out: the chip writes the last day the range holds, Dec 27.
const WEEK = [...RANGES, { value: 'dates', label: 'Dec 21, 00:00 - Dec 28, 00:00', since: '2026-12-21T00:00:00Z', until: '2026-12-28T00:00:00Z' }];

// A label a person typed, too long for the panel.
const LONG = [...RANGES, { value: 'long', label: 'Since support.reply moved from fake-a to large-1 and the nightly comparison against the older version began' }];

interface Row { name: string }
const cell = () => null;
const COLS: Column<Row>[] = ['Name', 'Model', 'Vendor', 'Took', 'Tokens', 'Cost'].map((header) => ({ key: header.toLowerCase(), header, cell }));
const MANY: Column<Row>[] = [...COLS, ...['Status', 'Started', 'Tenant', 'Operation'].map((header) => ({ key: header.toLowerCase(), header, cell }))];

// START has two columns that are off until a person ticks them: a wide list starts with the columns that fit.
const START: Column<Row>[] = [...COLS, { key: 'trace', header: 'Trace id', cell, hidden: true }, { key: 'tenant', header: 'Tenant', cell, hidden: true }];

// Rows is a table's row-height button, and the height the table would draw.
function Rows() {
  const [density, setDensity] = useDensity('kit-menus');
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 10 }}>
      <span style={{ fontSize: 12.5, color: 'var(--muted)' }}>{density}</span>
      <LayoutMenu density={density} onDensity={setDensity} />
    </span>
  );
}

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
    title: 'MenuChip: a chip that opens a menu, with its label, the chosen value and a chevron',
    render: () => (
      <div className="kit-row">
        <Auto id="chip" note="the label and the value on the chip; the choices under a line that says what they do, the chosen one ticked"><Group heading="Group every chart by" /></Auto>
        <Auto id="chip-plain" note="no line over the choices"><Group start="model" /></Auto>
        <Auto id="chip-sm" note="small, for a peek's bar (size sm)"><Group size="sm" start="vendor" /></Auto>
        <Auto id="chip-other" note="a value that is no choice is shown as it is"><Group start="cache_status" /></Auto>
      </div>
    ),
  },
  {
    title: 'RangeChip',
    render: () => (
      <>
        <div className="kit-row">
          <Auto id="range" note="the chosen range on the chip; the list with a tick on it"><Range /></Auto>
          <Auto id="range-custom" note="a custom range: the caller's text on the chip, its fields under the list"><Range custom /></Auto>
          <Auto id="range-long" note="a row too long for the panel ends in an ellipsis; its title has all of it"><Range value="long" options={LONG} /></Auto>
          <Auto id="range-none" note="no range chosen: the label alone"><Range value="" /></Auto>
        </div>
        <div className="kit-row">
          <Auto id="range-dates" note="dates from a chart: short on the chip and never cut, the whole text as its title and in the list"><Range value="dates" options={DRILL} /></Auto>
          <Auto id="range-week" note="whole days: the month once, and the last day the range holds, not the midnight it stops at"><Range value="dates" options={WEEK} /></Auto>
        </div>
        <div className="kit-row">
          <Auto id="range-own" note="the chip's own choices (hour, onCustom): Last hour first, Custom range last"><Own /></Auto>
          <Auto id="range-fields" then="Custom range" note="Custom range opens From and To, in UTC, and Apply; a range needs a start and a later end"><Own /></Auto>
          <Auto id="range-sm" note="small, for a peek's bar (size sm)"><Own size="sm" /></Auto>
        </div>
      </>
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
          <Auto id="columns-start" note="two columns start hidden (Column.hidden): they are off until ticked here, and Reset columns, offered only once a choice differs from the start, brings that start back"><Cols list="kit-menus-start" all={START} /></Auto>
        </div>
      </>
    ),
  },
  {
    title: 'LayoutMenu',
    render: () => (
      <div className="kit-row">
        <Auto id="layout" note="the row height of a list, kept per list beside its columns: comfortable or compact"><Rows /></Auto>
      </div>
    ),
  },
];
