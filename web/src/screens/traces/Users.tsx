// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The users page, #/traces/users: the users of a time range, a table row each (two lines on a phone) that
// opens the user. Built as the sessions page is (Sessions.tsx): the Toolbar holds the range and the scope,
// then columns and row height, above the ListBody. The users route reads no filter and has nothing to
// search, so the toolbar has neither.
import type { ReactElement } from 'react';
import { ago, count, money } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { ListBody } from '../../ui/ListBody';
import { RangeChip } from '../../ui/RangeChip';
import { Toolbar } from '../../ui/Toolbar';
import { at, PAGE, RANGE_OPTIONS, rangeSince, type UserSummary, usePaged } from './list';
import { emptyOf, errorsCell, ErrorsMark, rangeOf, scopeHref, useMore } from './Sessions';
import { ScopeSwitch, useNow } from './TraceList';

export function Users({ query }: { query: URLSearchParams }): ReactElement {
  const range = rangeOf(query);
  const now = useNow(query.toString());
  const list = usePaged<UserSummary>('/admin/v1/users', { since: rangeSince(range, now), limit: PAGE }, 'users');
  const [density, setDensity] = useDensity('traces-users');
  const columns: Column<UserSummary>[] = [
    { key: 'status', header: <span className="tl-sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (u) => <ErrorsMark errors={u.errors} /> },
    { key: 'user', header: 'User', mono: true, hideable: false, cell: (u) => u.user_id },
    { key: 'traces', header: 'Traces', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => count(u.traces) },
    { key: 'sessions', header: 'Sessions', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => count(u.sessions) },
    { key: 'cost', header: 'Cost', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => money(u.cost_usd) },
    { key: 'errors', header: 'Errors', align: 'right', phone: 'line', phoneLabel: true, cell: (u) => errorsCell(u.errors) },
    { key: 'seen', header: 'Last seen', phone: 'end', cell: (u) => <span className="tl-muted" title={at(u.last_at)}>{ago(u.last_at, now)}</span> },
  ];
  const cols = useColumns('traces-users', columns);
  const more = useMore('Users', list);
  return (
    <div className="tl">
      <SectionHeader tab="traces" />
      <Toolbar label="Users" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <RangeChip label="Time range" value={range} options={RANGE_OPTIONS} onChange={(r) => navigate(scopeHref('users', { range: r }))} />
        <ScopeSwitch value="users" />
      </Toolbar>
      <ListBody label="Users" density={density}
        loading={list.loading && !list.rows.length}
        error={list.error} onRetry={list.retry}
        count={list.rows.length} empty={emptyOf('users', range)}
        onMore={list.next ? more : undefined} busy={list.loading}>
        {/* A later page may repeat a user, so a row is keyed by its place, not its id. */}
        <DataTable label="Users" rows={list.rows} columns={cols.columns} rowKey={(u) => String(list.rows.indexOf(u))}
          rowHref={(u) => href('traces', 'users', u.user_id)} stickyHeader density={density} />
      </ListBody>
    </div>
  );
}
