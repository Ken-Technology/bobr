// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One user's page, #/traces/users/<user_id>: their totals, a link to their traces, and their sessions.
import { count, money } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { ErrorState, PageHeader } from '../../ui/kit';
import { termOf } from '../analytics/analytics';
import { at, listHref, type UserDetail } from './list';
import { SessionTable, Totals } from './Sessions';
import { useNow } from './TraceList';

const CRUMBS = [{ label: 'Users', href: '#/traces/users' }];

export function User({ id }: { id: string }) {
  const { data, error, reload } = useApi<UserDetail>(`/admin/v1/users/${encodeURIComponent(id)}`);
  const now = useNow(id);
  let body;
  if (error) {
    body = <ErrorState error={error} onRetry={reload} />;
  } else if (!data) {
    body = <div className="tl-wait" aria-busy="true" aria-label="Loading" />;
  } else {
    const u = data.user;
    body = (
      <div className="scroll">
        <div className="content">
          <Totals items={[
            ['Traces', count(u.traces)], ['Sessions', count(u.sessions)], ['Cost', money(u.cost_usd)], ['Errors', count(u.errors)],
            ['First seen', at(u.first_at)], ['Last seen', at(u.last_at)],
          ]} />
          <h2 className="tl-head">
            Sessions
            <a href={listHref({ q: termOf({ key: 'user', op: 'eq', values: [id] }) })}>Traces of this user</a>
          </h2>
          <div className="tl-section"><SessionTable rows={data.sessions} now={now} /></div>
        </div>
      </div>
    );
  }
  return (
    <div className="tl">
      <PageHeader icon="hist" title={id} crumbs={CRUMBS} />
      {body}
    </div>
  );
}
