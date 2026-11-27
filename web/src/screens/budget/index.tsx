// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget detail: #/budget/<name> shows one budget, under the Budgets entry of the sidebar.
// #/budget/<name>?bucket=<bucket> shows one of its buckets. The router has decoded <name> already.
import type { ScreenDef } from '../../shell/screens';
import { Budget } from './Budget';
import './budget.css';

export const screens: ScreenDef[] = [
  { path: 'budget', nav: 'budgets', render: (rest, query) => <Budget key={rest[0]} name={rest[0] ?? ''} query={query} /> },
];
