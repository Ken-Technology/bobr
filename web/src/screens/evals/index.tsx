// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evals screens: #/evals lists the runs (Evals.tsx), #/evals/runs/<id> shows one run and ?case=<id>
// opens one of its cases (Run.tsx), and #/suites lists the suites (Suites.tsx).
import type { ScreenDef } from '../../shell/screens';
import { Evals } from './Evals';
import { RunPage } from './Run';
import { SuitesPage } from './Suites';
import './evals.css';

export const screens: ScreenDef[] = [
  {
    path: 'evals',
    render: (rest, query) =>
      rest[0] === 'runs' && rest[1] ? <RunPage key={rest[1]} id={rest[1]} openCase={query.get('case') ?? undefined} /> : <Evals />,
  },
  { path: 'suites', render: () => <SuitesPage /> },
];
