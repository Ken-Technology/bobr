// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budget detail: #/budget/<name> shows one budget, under Spend > Budgets.
// #/budget/<name>?bucket=<bucket> shows one of its buckets, and ?edit opens its editor. The router has decoded
// <name> already. #/budget with no name, only ever typed, names no budget: it goes to the list, #/budgets.
import { useEffect } from 'react';
import { replaceHash } from '../../shell/route';
import type { ScreenDef } from '../../shell/screens';
import { Budget } from './Budget';
import './budget.css';

// ToList sends the address to the list in place, so Back does not come back to an address that names nothing.
function ToList() {
  useEffect(() => replaceHash('#/budgets'), []);
  return null;
}

export const screens: ScreenDef[] = [
  { path: 'budget', nav: 'budgets', render: (rest, query) => (rest[0] ? <Budget key={rest[0]} name={rest[0]} query={query} /> : <ToList />) },
];
