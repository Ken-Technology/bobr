// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Export: #/export downloads the project's registry as the YAML file bobr export writes.
import type { ScreenDef } from '../../shell/screens';
import { ExportPage } from './Export';
import './export.css';

export const screens: ScreenDef[] = [{ path: 'export', render: () => <ExportPage /> }];
