// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents > API keys and Agents > People: #/keys lists the API keys and #/people the callers with no key.
// #/agents, the first tab, is in screens/agents, and so is Connect an agent.
import type { ScreenDef } from '../../shell/screens';
import '../agents/agents.css';
import { Keys } from './Keys';
import './keys.css';

export const screens: ScreenDef[] = [
  { path: 'keys', render: (_rest, query) => <Keys tab="keys" query={query} /> },
  { path: 'people', render: (_rest, query) => <Keys tab="people" query={query} /> },
];
