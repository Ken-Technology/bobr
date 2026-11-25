// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt screens: #/prompts lists every prompt in folders by name, and #/prompts/<name> shows
// one prompt's versions, diffs, labels and bindings. The editor and the playground are folders of
// their own whose screens highlight this entry.
import './prompts.css';
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Detail } from './Detail';
import { List } from './List';

export const screens: ScreenDef[] = [
  {
    path: 'prompts',
    render: (rest, query) => (
      <div className="pr">{rest.length ? <Detail key={rest[0]} name={rest[0]} query={query} /> : <List query={query} />}</div>
    ),
  },
];

export const nav: NavEntry[] = [{ path: 'prompts', label: 'Prompts', icon: 'prompt', order: 22 }];
