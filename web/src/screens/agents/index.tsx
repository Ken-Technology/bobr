// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents: #/agents lists every key that is an agent's. API keys and People, the other two tabs of the section,
// are the same list (screens/keys). #/agents/<name> is the page of one key (AgentPage.tsx), and #/agents/<name>/traces
// and /access its other tabs. #/agents?connect= is
// Connect an agent, the grid of clients, and #/agents?connect=<client> that client's sheet over it (Connect.tsx).
// Its styles load with the keys screen.
import type { ScreenDef } from '../../shell/screens';
import { Keys } from '../keys/Keys';
import { AgentPage } from './AgentPage';
import { ConnectPage } from './Connect';

export const screens: ScreenDef[] = [{
  path: 'agents',
  render: (rest, query) => {
    if (rest[0]) return <AgentPage name={rest[0]} tab={rest[1]} />;
    return query.has('connect') ? <ConnectPage client={query.get('connect') ?? ''} /> : <Keys tab="agents" query={query} />;
  },
}];
