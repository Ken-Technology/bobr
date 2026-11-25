// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets screen at #/datasets: the project's datasets with their counts of cases by side.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Datasets } from './Datasets';
import './datasets.css';

export const nav: NavEntry[] = [{ path: 'datasets', label: 'Datasets', icon: 'table', order: 29 }];

export const screens: ScreenDef[] = [{ path: 'datasets', render: () => <div className="ds"><Datasets /></div> }];
