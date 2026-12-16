// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > History, #/history: the project's changes, newest first, each change set once.
// #/history?set=<id> opens one set; #/history?actor=upstream keeps the changes bobr made itself.
import '../registry/registry.css';
import './history.css';
import type { ScreenDef } from '../../shell/screens';
import { History } from './History';

export const screens: ScreenDef[] = [
  { path: 'history', render: (_rest, query) => <History query={query} /> },
];
