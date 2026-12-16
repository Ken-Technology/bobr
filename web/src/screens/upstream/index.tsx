// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Upstream changes at #/upstream: the rules for what bobr does with a change it finds upstream.
import './upstream.css';
import type { ScreenDef } from '../../shell/screens';
import { UpstreamPage } from './Upstream';

export const screens: ScreenDef[] = [{ path: 'upstream', render: () => <div className="up"><UpstreamPage /></div> }];
