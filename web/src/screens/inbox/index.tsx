// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Inbox: #/inbox lists what needs a decision, what bobr applied by itself and what was dismissed. It is
// the first section, and the page an empty address opens.
import type { ScreenDef } from '../../shell/screens';
import { Inbox } from './Inbox';
import './inbox.css';

export const screens: ScreenDef[] = [{ path: 'inbox', render: (_rest, query) => <Inbox query={query} /> }];
