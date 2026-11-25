// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The observability screen: #/observability. It is not a sidebar line: Settings stays highlighted
// while it is open.
import './observability.css';
import type { ScreenDef } from '../../shell/screens';
import { Observability } from './Observability';

export const screens: ScreenDef[] = [{ path: 'observability', nav: 'settings', render: (rest) => <Observability tab={rest[0]} /> }];
