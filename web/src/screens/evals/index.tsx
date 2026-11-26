// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screen: #/evals lists the suites and recent runs, #/evals/runs/<id> shows one run, and
// ?case=<id> opens one of its cases.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { Evals } from './Evals';
import { RunPage } from './Run';
import './evals.css';

export const nav: NavEntry[] = [{ path: 'evals', label: 'Evals', icon: 'eval', order: 26 }];

export const screens: ScreenDef[] = [{
  path: 'evals',
  render: (rest, query) =>
    rest[0] === 'runs' && rest[1] ? <RunPage key={rest[1]} id={rest[1]} openCase={query.get('case') ?? undefined} /> : <Evals />,
}];
