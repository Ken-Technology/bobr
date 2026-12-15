// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The playground: #/playground runs a prompt for real, in up to four columns side by side.
// #/playground?prompt=<name>&version=<N> (or &label=<L>, and &op=<operation>) opens on one prompt.
// It lights Operations > Prompts and is not a tab of its own. The editor hosts and the save dialog
// take their look from the prompts folder's styles.
import '../prompts/prompts.css';
import './playground.css';
import type { ScreenDef } from '../../shell/screens';
import { Playground } from './Playground';

export const screens: ScreenDef[] = [
  // A new query (another Try link) starts the screen over.
  { path: 'playground', nav: 'prompts', render: (_rest, query) => <div className="pg"><Playground key={query.toString()} query={query} /></div> },
];
