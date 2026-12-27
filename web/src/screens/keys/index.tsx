// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Agents > API keys and Agents > People: #/keys lists the API keys, #/people the callers with no key, and
// #/keys/connect opens Connect an agent over the keys. #/agents, the first tab, is in screens/agents.
import type { ScreenDef } from '../../shell/screens';
import '../agents/agents.css';
import { Keys } from './Keys';
import './keys.css';

export const screens: ScreenDef[] = [
  { path: 'keys', render: (rest, query) => <Keys tab="keys" query={query} connect={rest[0] === 'connect'} /> },
  { path: 'people', render: (_rest, query) => <Keys tab="people" query={query} /> },
];
