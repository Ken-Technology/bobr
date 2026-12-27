// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents: #/agents lists every key that is an agent's. API keys and People, the other two tabs of the section,
// are the same list (screens/keys). Its styles load with the keys screen. #/agents/<name> is the page of one key.
import type { ScreenDef } from '../../shell/screens';
import { Keys } from '../keys/Keys';
import { AgentPage } from './AgentPage';

export const screens: ScreenDef[] = [{ path: 'agents', render: (rest, query) => (rest[0] ? <AgentPage name={rest[0]} /> : <Keys tab="agents" query={query} />) }];
