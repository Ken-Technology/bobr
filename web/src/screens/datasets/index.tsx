// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets screen at #/datasets: the project's datasets with their counts of cases by side, and
// at #/datasets/<name> one dataset's page.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { DatasetPage } from './Dataset';
import { Datasets } from './Datasets';
import './datasets.css';

export const nav: NavEntry[] = [{ path: 'datasets', label: 'Datasets', icon: 'table', order: 29 }];

export const screens: ScreenDef[] = [{
  path: 'datasets',
  render: (rest) => <div className="ds">{rest[0] ? <DatasetPage key={rest[0]} name={rest[0]} /> : <Datasets />}</div>,
}];
