// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Spend > Keys and agents: #/keys lists the API keys, #/keys/connect connects an agent.
import type { ScreenDef } from '../../shell/screens';
import { Agents } from '../agents/Agents';
import '../agents/agents.css';
import { Keys } from './Keys';
import './keys.css';

export const screens: ScreenDef[] = [{ path: 'keys', render: (rest) => (rest[0] === 'connect' ? <Agents /> : <Keys />) }];
