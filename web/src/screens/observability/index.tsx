// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The observability screen: #/observability, its own sidebar line after Alerts.
import './observability.css';
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Observability } from './Observability';

export const screens: ScreenDef[] = [{ path: 'observability', render: (rest) => <Observability tab={rest[0]} /> }];

export const nav: NavEntry[] = [{ path: 'observability', label: 'Observability', icon: 'pulse', order: 56 }];
