// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents: #/agents lists every key that is an agent's. API keys and People, the other two tabs of the section,
// are the same list (screens/keys). Its styles load with the keys screen.
import type { ScreenDef } from '../../shell/screens';
import { Keys } from '../keys/Keys';

export const screens: ScreenDef[] = [{ path: 'agents', render: (_rest, query) => <Keys tab="agents" query={query} /> }];
