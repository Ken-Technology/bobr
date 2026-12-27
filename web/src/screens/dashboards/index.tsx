// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboards screen: #/dashboards and #/dashboards/<name>, a grid of charts over one range, one
// grouping and one filter.
import type { ScreenDef } from '../../shell/screens';
import { Dashboards } from './Dashboards';
import './dashboards.css';

export const screens: ScreenDef[] = [{ path: 'dashboards', render: (rest, query) => <Dashboards rest={rest} query={query} /> }];
