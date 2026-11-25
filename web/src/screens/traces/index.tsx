// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The traces screen: #/traces opens a trace by its id (the list comes with task 56), and
// #/traces/t/<trace_id> draws one trace's spans as a tree.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { TraceOpen, TraceView } from './TraceView';

export const screens: ScreenDef[] = [
  { path: 'traces', render: (rest) => (rest[0] === 't' && rest[1] ? <TraceView traceId={rest[1]} /> : <TraceOpen />) },
];

export const nav: NavEntry[] = [{ path: 'traces', label: 'Traces', icon: 'hist', order: 51 }];
