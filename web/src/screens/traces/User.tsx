// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One user's page, #/traces/users/<user_id>: their totals as tiles, their facts, a link to their traces,
// and their sessions as a table in a card. The user's status and each session's are the worst of their traces,
// as the trace list marks them: the user's failing traces are read for it (scopeStatus.tsx).
import { costDecimals, count, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { termOf } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import { KeyValues } from '../../ui/ValueRows';
import { at, listHref, type UserDetail } from './list';
import { useFailing } from './scopeStatus';
import { ErrorsMark, sessionColumns, SessionTable } from './Sessions';
import { useNow } from './TraceList';

const CRUMBS = [{ label: 'Users', href: '#/traces/users' }];

export function User({ id }: { id: string }) {
  const { data, error, reload } = useApi<UserDetail>(`/admin/v1/users/${encodeURIComponent(id)}`);
  const now = useNow(id);
  // The user's traces in the trace list, from their first time on: the list's own range is 24 hours.
  const traces = (more = '') => listHref({ q: termOf({ key: 'user', op: 'eq', values: [id] }) + more, since: data?.user.first_at });
  // The failing traces while the user was active, which is the time the server sums the user and the sessions
  // over: once for the user's own status, by its user, and once for the sessions' in the table, by their session,
  // whoever's trace it is, as a session's count holds them all. Neither asks anything while nothing failed.
  const window = data ? { since: data.user.first_at, until: new Date(Date.parse(data.user.last_at) + 1).toISOString() } : {};
  const own = useFailing('user_id', window, data ? [{ id, errors: data.user.errors }] : []);
  const inSessions = useFailing('session_id', window, (data?.sessions ?? []).map((s) => ({ id: s.session_id, errors: s.errors })));
  let body;
  if (error) {
    body = <ErrorState own error={error} onRetry={reload} />;
  } else if (!data) {
    body = <div className="tl-wait" aria-busy="true" aria-label="Loading" />;
  } else {
    const u = data.user;
    body = (
      <div className="scroll">
        <div className="content">
          <div className="tiles tl-tiles">
            <StatTile label="Traces" value={count(u.traces)} href={u.traces > 0 ? traces() : undefined} />
            <StatTile label="Sessions" value={count(u.sessions)} />
            <StatTile label="Cost" value={money(u.cost_usd)} />
            <StatTile label="Errors" value={count(u.errors)} href={u.errors > 0 ? traces(' status:error') : undefined} />
          </div>
          <KeyValues plain className="tl-facts" rows={[['First seen', at(u.first_at)], ['Last seen', at(u.last_at)]]} />
          <h2 className="tl-head">Sessions</h2>
          <Card className="tl-block">
            {/* Every session here is this user's: the User column would repeat the page's title. */}
            <SessionTable rows={data.sessions} empty={(
              <EmptyState icon="hist" title="No sessions for this user" action={<Button size="sm" href={traces()}>Traces of this user</Button>}>
                Their traces were sent without a session id.
              </EmptyState>
            )} columns={sessionColumns(now, (s) => inSessions({ id: s.session_id, errors: s.errors }), costDecimals(data.sessions.map((s) => s.cost_usd))).filter((c) => c.key !== 'user')} />
          </Card>
        </div>
      </div>
    );
  }
  return (
    <div className="tl">
      <PageHeader icon="user" title={id} label={id} crumbs={CRUMBS} status={data && <ErrorsMark errors={data.user.errors} {...own({ id, errors: data.user.errors })} word />}
        actions={data && <Button size="sm" href={traces()}>Traces of this user</Button>} />
      {body}
    </div>
  );
}
