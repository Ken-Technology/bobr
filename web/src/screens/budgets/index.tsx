// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: #/budgets lists every budget; an admin creates and edits them in a drawer.
import type { ScreenDef } from '../../shell/screens';
import { Budgets } from './Budgets';
import './budgets.css';

export const screens: ScreenDef[] = [{ path: 'budgets', render: (_rest, query) => <Budgets query={query} /> }];
