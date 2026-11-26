// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The verdict drift screen, opened from the Vendors header. It is not a sidebar entry: while it is
// open, Vendors shows as the current one.
import type { ScreenDef } from '../../shell/screens';
import { DriftPage } from './Drift';
import './drift.css';

export const screens: ScreenDef[] = [{ path: 'drift', nav: 'vendors', render: (_rest, query) => <DriftPage query={query} /> }];
