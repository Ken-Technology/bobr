// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The verdict drift screen, opened from the Vendors and Evals headers. It is not a tab: while it is
// open, Evals > Runs shows as the current one.
import type { ScreenDef } from '../../shell/screens';
import { DriftPage } from './Drift';
import './drift.css';

export const screens: ScreenDef[] = [{ path: 'drift', nav: 'evals', render: (_rest, query) => <DriftPage query={query} /> }];
