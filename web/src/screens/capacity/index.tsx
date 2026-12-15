// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ScreenDef } from '../../shell/screens';
import { Capacity } from './Capacity';
import './capacity.css';

export const screens: ScreenDef[] = [{ path: 'capacity', render: (_rest, query) => <Capacity query={query} /> }];
