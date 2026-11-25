// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Agents } from './Agents';
import './agents.css';

export const screens: ScreenDef[] = [{ path: 'agents', render: () => <Agents /> }];

// No bar: on a phone, Agents sits in the More sheet.
export const nav: NavEntry[] = [{ path: 'agents', label: 'Agents', icon: 'bot', order: 70 }];
