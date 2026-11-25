// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The cache screen: #/cache shows what the response cache saved, #/cache/<operation> opens one
// operation's drawer. ?window=24h|7d|30d keeps the window.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Responses } from './Responses';
import './cache.css';

export const screens: ScreenDef[] = [{ path: 'cache', render: (rest, query) => <Responses open={rest[0]} query={query} /> }];

export const nav: NavEntry[] = [{ path: 'cache', label: 'Cache', icon: 'layers', order: 60 }];
