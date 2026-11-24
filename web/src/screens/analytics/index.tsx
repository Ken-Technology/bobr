// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The analytics screen: #/analytics, one measure by one dimension over a time range.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Analytics } from './Analytics';
import './analytics.css';

export const screens: ScreenDef[] = [{ path: 'analytics', render: (_rest, query) => <Analytics query={query} /> }];

export const nav: NavEntry[] = [{ path: 'analytics', label: 'Analytics', icon: 'chart', order: 52 }];
