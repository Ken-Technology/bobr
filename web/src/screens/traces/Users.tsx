// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The users page, #/traces/users: the users of a time range with their totals.
import { ago, count, money } from '../../lib/format';
import { href, navigate } from '../../shell/route';
import { PAGE, rangeSince, type UserSummary, usePaged } from './list';
import { rangeOf } from './Sessions';
import { Cards, Errors, IdLink, Paged, plural, RangePick, Table, TracesHeader, useNow } from './TraceList';

const userHref = (u: UserSummary) => href('traces', 'users', u.user_id);

export function Users({ query }: { query: URLSearchParams }) {
  const range = rangeOf(query);
  const now = useNow(query.toString());
  const list = usePaged<UserSummary>('/admin/v1/users', { since: rangeSince(range, now), limit: PAGE }, 'users');
  return (
    <div className="tl">
      <TracesHeader tab="users" />
      <div className="tl-bar">
        <RangePick value={range} onChange={(r) => navigate('#/traces/users' + (r === '24h' ? '' : `?range=${r}`))} />
      </div>
      <Paged list={list} empty="No users in this range">
        <Table label="Users" rows={list.rows} to={userHref} cols={[
          ['User', (u) => <IdLink kind="users" id={u.user_id} />], ['Traces', (u) => count(u.traces), 'r'],
          ['Sessions', (u) => count(u.sessions), 'r'], ['Cost', (u) => money(u.cost_usd), 'r'], ['Errors', (u) => <Errors n={u.errors} />, 'r'],
          ['Last seen', (u) => ago(u.last_at, now), 'tl-muted'],
        ]} />
        <Cards label="User cards" rows={list.rows} to={userHref} head={(u) => <><b className="mono">{u.user_id}</b>{money(u.cost_usd)}</>}
          facts={(u) => [plural(u.traces, 'trace'), plural(u.sessions, 'session'), plural(u.errors, 'error'), ago(u.last_at, now)]} />
      </Paged>
    </div>
  );
}
