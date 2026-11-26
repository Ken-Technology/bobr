// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Batch targets screen, #/batch-targets: a tab under Batch. It adds no sidebar entry; the
// Batch entry is the jobs screen's, and nav keeps it highlighted here.
import './batch-targets.css';
import type { ScreenDef } from '../../shell/screens';
import { BatchTargets } from './BatchTargets';

export const screens: ScreenDef[] = [{ path: 'batch-targets', nav: 'batch', render: (_rest, query) => <BatchTargets query={query} /> }];
