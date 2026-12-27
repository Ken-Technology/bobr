// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen: #/alerts lists the alerts, #/alerts/<name> opens one, ?new opens the templates and ?new=<key> the sheet of a new alert.
import type { ScreenDef } from '../../shell/screens';
import { Alerts } from './Alerts';

export const screens: ScreenDef[] = [{ path: 'alerts', render: (rest) => <Alerts openName={rest[0]} /> }];
