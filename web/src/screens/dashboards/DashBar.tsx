// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboard's bar: one time range, one Group by and one filter for every chart of the dashboard.
import { type ReactElement, useState } from 'react';
import { count, duration, money, utcStamp } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { type Filter, isFilterNumber, splitTerms } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { MenuChip } from '../../ui/MenuChip';
import { RangeChip } from '../../ui/RangeChip';
import { Sheet } from '../../ui/Sheet';
import { statusOf } from '../../ui/status';
import { InFilters, Toolbar } from '../../ui/Toolbar';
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

// GroupBy is the bar's Group by: the kit's menu chip, which names the grouping (text and a chevron, no icon, as
// the mock's) over a menu of the others under one line that says what it does. A grouping the bar has no row
// for (an address may name any dimension) is one more row, in words, the chosen one.
function GroupBy({ value, options, onChange }: { value: string; options: GroupOption[]; onChange(v: string): void }): ReactElement {
  const rows = options.some((o) => o.value === value) ? options : [...options, { value, label: value.replace(/_/g, ' ') }];
  return <MenuChip label="Group by" heading="Group every chart by" value={value} options={rows} onChange={onChange} />;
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
//
// On a phone the row is the range and one button, Filters, as a list's toolbar is its search and Filters: the
// button counts the filter's terms and opens the kit's sheet with Group by and Add filter, each applied as it
// changes. (The kit's toolbar folds itself only around a search, and this bar has none.)
export function DashBar({ address: a, group, groups, onRange, onDates, onGroup, onWhere }: {
  address: DashAddress;
  group: string;
  groups: GroupOption[];
  onRange(range: string): void;
  onDates?(since: string, until: string): void;
  onGroup(group: string): void;
  onWhere(where: string): void;
}): ReactElement {
  const phone = usePhone();
  const [open, setOpen] = useState(false);
  const range = <DashRange address={a} onRange={onRange} onDates={onDates} />;
  const by = <GroupBy value={group} options={groups} onChange={onGroup} />;
  const filter = <FilterBuilder fields={DASH_FIELDS} value={a.where} onChange={(w) => onWhere(w.trim())} />;
  if (!phone) return <Toolbar label="Dashboard" className="dash-tb">{range}{by}{filter}</Toolbar>;
  const set = splitTerms(a.where).length;
  return (
    <>
      <Toolbar label="Dashboard" className="dash-tb">
        {range}
        <Button icon="filter" className="dash-f" aria-haspopup="dialog" aria-expanded={open} aria-label={set ? `Filters, ${count(set)} set` : 'Filters'} onClick={() => setOpen(true)}>
          Filters
          {set > 0 && <span className="tb-fn">{count(set)}</span>}
        </Button>
      </Toolbar>
      {open && (
        <Sheet title="Filters" className="tbs" done="Done" initialFocus="title" onClose={() => setOpen(false)}
          more={<Button disabled={set === 0} onClick={() => onWhere('')}>Clear filters</Button>}>
          <InFilters.Provider value>
            <div className="tbs-in" role="group" aria-label="Dashboard">
              <div className="tbs-row"><div className="tb-p">{by}</div></div>
              <div className="tbs-row">
                <div className="tbs-l">Filters</div>
                <div className="tb-p">{filter}</div>
              </div>
            </div>
          </InFilters.Provider>
        </Sheet>
      )}
    </>
  );
}
