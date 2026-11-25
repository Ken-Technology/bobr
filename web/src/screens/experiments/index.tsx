// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The experiment screens: the list at #/experiments and one experiment at #/experiments/<name>. Each A/B app task
// fills its own file (List, Page, History, and their fixtures), so no two of them edit one file. No nav entry yet.
// The shell decodes each path segment already, so rest[0] is the name as it is.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { List } from './List';
import { Page } from './Page';

export const screens: ScreenDef[] = [
  {
    path: 'experiments',
    render: (rest, query) => (rest.length > 0 ? <Page name={rest[0]} query={query} /> : <List query={query} />),
  },
];

export const nav: NavEntry[] = [{ path: 'experiments', label: 'Experiments', icon: 'flask', order: 24 }];
