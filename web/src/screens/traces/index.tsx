// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The traces screen: #/traces lists traces, #/traces/sessions and #/traces/users list sessions and
// users, #/traces/sessions/<id> and #/traces/users/<id> open one, and #/traces/t/<trace_id> draws one
// trace's spans as a tree.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Session } from './Session';
import { Sessions } from './Sessions';
import { TraceList } from './TraceList';
import { TraceView } from './TraceView';
import { User } from './User';
import { Users } from './Users';

function page(rest: string[], query: URLSearchParams) {
  const [kind, id] = rest;
  if (kind === 't' && id) return <TraceView traceId={id} />;
  if (kind === 'sessions' && rest.length <= 2) return id ? <Session id={id} /> : <Sessions query={query} />;
  if (kind === 'users' && rest.length <= 2) return id ? <User id={id} /> : <Users query={query} />;
  return <TraceList query={query} />;
}

export const screens: ScreenDef[] = [{ path: 'traces', render: page }];

export const nav: NavEntry[] = [{ path: 'traces', label: 'Traces', icon: 'hist', order: 51 }];
