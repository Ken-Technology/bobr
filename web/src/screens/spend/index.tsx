// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Spend } from './Spend';
import './spend.css';

export const screens: ScreenDef[] = [{ path: 'spend', render: (_rest, query) => <Spend query={query} /> }];

export const nav: NavEntry[] = [{ path: 'spend', label: 'Spend', icon: 'spend', order: 10, bar: true }];
