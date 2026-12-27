// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboard's bar: one time range, one Group by and one filter for every chart of the dashboard.
import type { ReactElement } from 'react';
import { count, duration, money, utcStamp } from '../../lib/format';
import { type Filter, isFilterNumber } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Icon } from '../../ui/kit';
import { Popover } from '../../ui/Popover';
import { RangeChip } from '../../ui/RangeChip';
import { statusOf } from '../../ui/status';
import { Toolbar } from '../../ui/Toolbar';
import { rangeOf } from '../analytics/analytics';
import { type DashAddress, RANGE_OPTIONS } from './address';

const TEXT: Filter['op'][] = ['eq', 'prefix'];
const NUMBER: Filter['op'][] = ['gt', 'gte', 'lt', 'lte', 'eq'];
// A key as a label reads in sentence case: "cache_status" is "Cache status".
const sentence = (key: string) => key[0].toUpperCase() + key.slice(1).replace(/_/g, ' ');
// written is a number key's value as write puts it, as the cards write it; text that is no number (a term typed by
// hand) stays as typed. screens/traces/filterKeys.ts writes its fields the same way.
const written = (write: (n: number) => string) => (value: string) => (isFilterNumber(value) ? write(Number(value)) : value);
const text = (key: string, label = sentence(key)): FilterField => ({ key, label, ops: TEXT, negatable: true, many: true });
const number = (key: string, label: string, write: (n: number) => string = count): FilterField =>
  ({ key, label, ops: NUMBER, number: true, format: written(write) });

// DASH_FIELDS are the ledger keys "Add filter" offers, the common ones first. Any other key of the filter
// grammar still works typed into the address.
export const DASH_FIELDS: FilterField[] = [
  text('operation'), text('model'), text('vendor'), text('caller'),
  // The builder starts on the failed ones: that is the filter a person comes for. A chip reads "Status is Error".
  { key: 'status', label: 'Status', values: ['ok', 'error'], ops: ['eq'], negatable: true, first: 'error', format: (v) => statusOf(v).word },
  number('cost', 'Cost', money), number('latency', 'Latency', duration), number('tokens', 'Tokens'),
  text('group'), text('tenant'), text('cache_status'), text('finish_reason'), text('error_kind'), text('prompt'),
];

export interface GroupOption { value: string; label: string }

// GroupBy is the bar's Group by: a button that names the grouping (text and a chevron, no icon, as the mock's)
// and a menu of the others under one line that says what it does.
function GroupBy({ value, options, onChange }: { value: string; options: GroupOption[]; onChange(v: string): void }): ReactElement {
  const now = options.find((o) => o.value === value)?.label ?? value.replace(/_/g, ' ');
  return (
    <Popover label="Group every chart by" button={(b) => (
      <button type="button" className="btn out pick" {...b} aria-label={`Group by: ${now}`}>
        <span className="pick-v">Group by: {now}</span>
        <Icon name="chev" size={14} className="pick-chev" />
      </button>
    )}>
      {(close) => (
        <>
          <div className="pop-lbl">Group every chart by</div>
          {options.map((o) => {
            const on = o.value === value;
            return (
              <button key={o.value} type="button" className={on ? 'menu-row on' : 'menu-row'} data-autofocus={on ? '' : undefined}
                role="menuitemradio" aria-checked={on} onClick={() => { close(); onChange(o.value); }}>
                <span className="pop-t">{o.label}</span>
                {on && <Icon name="check" size={14} className="tick" />}
              </button>
            );
          })}
        </>
      )}
    </Popover>
  );
}

// DashRange is the dashboard's range chip: the bar's, and the open chart's own, which covers the bar on a phone.
// It offers the last hour too, and with onDates a custom range, From and To: a fixed window for the address.
export function DashRange({ address: a, onRange, onDates }: {
  address: DashAddress;
  onRange(range: string): void;
  onDates?(since: string, until: string): void;
}): ReactElement {
  // A fixed window in the address is one more row of the range menu, the one chosen.
  const dates = a.since && a.until ? `${utcStamp(a.since)} - ${utcStamp(a.until)}` : '';
  // The option carries its dates, so the closed chip shows them short ("Nov 10 to 12") and whole in its title.
  // So is a window the menu has no row for, which a saved view or an old address can bring ("90m", "14d").
  // The last hour is the chip's own row ("Last hour"), not one of these.
  const other = dates || a.range === '1h' || RANGE_OPTIONS.some((r) => r.value === a.range) ? [] : [{ value: a.range, label: `Last ${rangeOf(a.range).label}` }];
  const ranges = dates ? [...RANGE_OPTIONS, { value: 'dates', label: dates, since: a.since, until: a.until }] : [...RANGE_OPTIONS, ...other];
  return <RangeChip value={dates ? 'dates' : a.range} options={ranges} hour onCustom={onDates} onChange={(r) => r !== 'dates' && onRange(r)} />;
}

// DashBar draws the three controls. group is the grouping drawn now, one of groups' values; onRange, onDates,
// onGroup and onWhere say what the person picked, and the page writes the address.
export function DashBar({ address: a, group, groups, onRange, onDates, onGroup, onWhere }: {
  address: DashAddress;
  group: string;
  groups: GroupOption[];
  onRange(range: string): void;
  onDates?(since: string, until: string): void;
  onGroup(group: string): void;
  onWhere(where: string): void;
}): ReactElement {
  return (
    <Toolbar label="Dashboard" className="dash-tb">
      <DashRange address={a} onRange={onRange} onDates={onDates} />
      <GroupBy value={group} options={groups} onChange={onGroup} />
      <FilterBuilder fields={DASH_FIELDS} value={a.where} onChange={(w) => onWhere(w.trim())} />
    </Toolbar>
  );
}
