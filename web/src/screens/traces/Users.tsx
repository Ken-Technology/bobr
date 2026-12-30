// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The users page, #/traces/users: the users of a time range, a table row each (two lines on a phone) that
// opens the user. Built as the sessions page is (Sessions.tsx): the header keeps "Send a call", the Toolbar
// holds the scope, the trace list's saved views, the range, the search and Add filter, then columns and row
// height, above the ListBody; a phone has the search and Filters, with the rest in the Filters sheet. The users
// route reads no filter, so the search and every key of Add
// filter are read off the rows in the browser (useScopeList, Sessions.tsx). A row's status is the worst of the user's
// traces, as the trace list marks them (scopeStatus.tsx).
import type { ReactElement } from 'react';
import { ago, count, money, totalDecimals } from '../../lib/format';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { CostChip } from '../../ui/Chip';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { isFilterNumber } from '../../ui/filter';
import { ListBody } from '../../ui/ListBody';
import type { ListField } from '../../ui/listTools';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { SendCall } from '../calls/SendCall';
import { at, type UserSummary } from './list';
import { errorsCell, ErrorsMark, SCOPE_HELP, TraceViews, useScopeList } from './Sessions';
import { ScopeSwitch } from './TraceList';

const NUMBER: ListField<UserSummary>['ops'] = ['gt', 'gte', 'lt', 'lte', 'eq'];
const number = (key: string, label: string, get: (u: UserSummary) => number, write: (n: number) => string = count): ListField<UserSummary> =>
  ({ key, label, ops: NUMBER, number: true, format: (v) => (isFilterNumber(v) ? write(Number(v)) : v), get });

// USER_FIELDS are the keys the users list's "Add filter" offers: the totals on a row, the failed ones first.
export const USER_FIELDS: ListField<UserSummary>[] = [
  number('errors', 'Errors', (u) => u.errors), number('cost', 'Cost', (u) => u.cost_usd, money),
  number('traces', 'Traces', (u) => u.traces), number('sessions', 'Sessions', (u) => u.sessions),
];
const userText = (u: UserSummary) => [u.user_id];

export function Users({ query }: { query: URLSearchParams }): ReactElement {
  const l = useScopeList<UserSummary>('users', query, { path: '/admin/v1/users', fields: USER_FIELDS, local: USER_FIELDS, text: userText, id: (u) => u.user_id });
  const [density, setDensity] = useDensity('traces-users');
  // What a user cost is a total over the range. Every one of the column has one precision: the kit's totalDecimals
  // over the users shown.
  const costDigits = totalDecimals(l.rows.map((u) => u.cost_usd));
  const columns: Column<UserSummary>[] = [
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (u) => <ErrorsMark errors={u.errors} {...l.failing(u)} /> },
    { key: 'user', header: 'User', mono: true, hideable: false, cell: (u) => u.user_id },
    { key: 'traces', header: 'Traces', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => count(u.traces) },
    { key: 'sessions', header: 'Sessions', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => count(u.sessions) },
    // The errors are a plain number too. The cost is a measure: the kit's chip at the right of its column, as on
    // the sessions list beside this one.
    { key: 'cost', header: 'Cost', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => <CostChip usd={u.cost_usd} digits={costDigits} /> },
    { key: 'errors', header: 'Errors', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => errorsCell(u.errors) },
    { key: 'seen', header: 'Last seen', phone: 'end', cell: (u) => <span className="tl-muted" title={at(u.last_at)}>{ago(u.last_at, l.now)}</span> },
  ];
  const cols = useColumns('traces-users', columns);
  return (
    <div className="tl">
      <SectionHeader tab="traces" actions={l.send ? <SendCall header /> : undefined} />
      <Toolbar label="Users" {...l.scope} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <TraceViews />
        <RangeChip label="Time range" {...l.chip} />
        <ScopeSwitch value="users" />
        <SearchField {...l.search} placeholder="Search users" help={SCOPE_HELP} />
        <FilterBuilder label="Add filter" {...l.builder} />
      </Toolbar>
      <ListBody label="Users" density={density} {...l.body}>
        {/* A later page may repeat a user, so a row is keyed by its place, not its id. */}
        <DataTable label="Users" rows={l.rows} columns={cols.columns} rowKey={(u) => String(l.rows.indexOf(u))}
          rowHref={(u) => href('traces', 'users', u.user_id)} stickyHeader density={density} />
      </ListBody>
    </div>
  );
}
