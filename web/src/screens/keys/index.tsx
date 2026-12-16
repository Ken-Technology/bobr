// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Spend > Keys and agents: #/keys lists everything that can spend, #/keys/connect opens Connect an agent over it.
import type { ScreenDef } from '../../shell/screens';
import '../agents/agents.css';
import { Keys } from './Keys';
import './keys.css';

export const screens: ScreenDef[] = [{ path: 'keys', render: (rest) => <Keys connect={rest[0] === 'connect'} /> }];
