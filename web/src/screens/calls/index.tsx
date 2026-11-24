// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The calls screen: #/calls lists calls, #/calls/<call_id> opens one.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Calls } from './Calls';

export const screens: ScreenDef[] = [
  { path: 'calls', render: (rest, query) => <Calls openId={rest[0]} query={query} /> },
];

export const nav: NavEntry[] = [{ path: 'calls', label: 'Calls', icon: 'calls', order: 50, bar: true }];
