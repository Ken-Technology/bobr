// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Keys } from './Keys';
import './keys.css';

export const screens: ScreenDef[] = [{ path: 'keys', render: () => <Keys /> }];

// Next to Agents, which makes keys. Only an admin lists or revokes keys, so only an admin sees the entry;
// no bar: on a phone, Keys sits in the More sheet.
export const nav: NavEntry[] = [{ path: 'keys', label: 'Keys', icon: 'key', order: 72, role: 'admin' }];
