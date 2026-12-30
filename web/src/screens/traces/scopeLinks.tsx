// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// UserLink and SessionLink are how the trace pages name a user and a session wherever one is not the row's own
// title: in a cell of the trace list, in a trace's totals, in the bar of the trace open beside its list, on a
// session's page. Each is the kit's entity link (the id in the code font, a link to the record's page), with the
// kit's hover card. With variant "tag" it is the record's chip, the kind's icon and the id, as the other records of a
// trace are drawn (its operation, its model), and its name says the kind the icon shows. The kit has no card of its
// own for these two kinds, so the card is drawn here, from the kit's HoverCard: the record's totals over all time,
// read when the card opens and not before, and the ways on (its page, its traces). A session's card says its status
// too, the worst of its traces (worstStatus), as its row and its page do.
import type { AnchorHTMLAttributes, ReactElement, ReactNode } from 'react';
import { count, money, oneCost } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { entityHref, EntityLink } from '../../ui/EntityLink';
import { termOf } from '../../ui/filter';
import { HoverCard, type HoverCardRow } from '../../ui/HoverCard';
import { at, listHref, type SessionDetail, type UserDetail } from './list';
import { ErrorsMark } from './scopeStatus';

type LinkProps = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href'> & { variant?: 'text' | 'tag' };

// What a card says in place of its facts until they are read, and when they cannot be.
const noteOf = (data: unknown, error: unknown): ReactNode => (error !== undefined ? 'Could not be read.' : data === undefined ? 'Loading' : undefined);
// The record's traces in the trace list, from its first one on: the list's own range is the last 24 hours.
const tracesOf = (key: 'session' | 'user', id: string, since?: string) => listHref({ q: termOf({ key, op: 'eq', values: [id] }), since });

function SessionCard({ id }: { id: string }): ReactElement {
  const { data, error } = useApi<SessionDetail>(`/admin/v1/sessions/${encodeURIComponent(id)}`);
  const s = data?.session;
  const rows: HoverCardRow[] = s ? [
    ['Traces', count(s.traces)], ['Calls', count(s.calls)], ['Cost', oneCost(s.cost_usd)], ['Errors', count(s.errors)],
    ...(s.user_id ? [['User', <span className="mono">{s.user_id}</span>] as HoverCardRow] : []), ['Last', at(s.last_at)],
  ] : [];
  return (
    <HoverCard title={id} mono icon="hist" label={`Session ${id}`} note={noteOf(data, error)} rows={rows}
      aside={data && <ErrorsMark errors={data.session.errors} traces={data.traces} word />}
      links={[{ label: 'Open session', href: entityHref('session', id) }, { label: 'Its traces', href: tracesOf('session', id, s?.first_at) }]} />
  );
}

function UserCard({ id }: { id: string }): ReactElement {
  const { data, error } = useApi<UserDetail>(`/admin/v1/users/${encodeURIComponent(id)}`);
  const u = data?.user;
  const rows: HoverCardRow[] = u ? [
    ['Traces', count(u.traces)], ['Sessions', count(u.sessions)], ['Cost', money(u.cost_usd)], ['Errors', count(u.errors)], ['Last seen', at(u.last_at)],
  ] : [];
  return (
    <HoverCard title={id} mono icon="user" label={`User ${id}`} note={noteOf(data, error)} rows={rows}
      links={[{ label: 'Open user', href: entityHref('user', id) }, { label: 'Their traces', href: tracesOf('user', id, u?.first_at) }]} />
  );
}

// SessionLink names a session by its id and links to its page; a hover or a keyboard focus opens its card.
export function SessionLink({ id, ...rest }: { id: string } & LinkProps): ReactElement {
  return <EntityLink aria-label={rest.variant === 'tag' ? `Session ${id}` : undefined} {...rest} kind="session" name={id} mono card={<SessionCard id={id} />} />;
}

// UserLink names a user by its id and links to its page; a hover or a keyboard focus opens its card.
export function UserLink({ id, ...rest }: { id: string } & LinkProps): ReactElement {
  return <EntityLink aria-label={rest.variant === 'tag' ? `User ${id}` : undefined} {...rest} kind="user" name={id} mono card={<UserCard id={id} />} />;
}
