// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen: #/alerts lists the alerts, #/alerts/<name> opens one.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Alerts } from './Alerts';

export const screens: ScreenDef[] = [{ path: 'alerts', render: (rest) => <Alerts openName={rest[0]} /> }];

export const nav: NavEntry[] = [{ path: 'alerts', label: 'Alerts', icon: 'bell', order: 54 }];
