// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ScreenDef } from '../../shell/screens';
import { BatchJob } from './BatchJob';
import { BatchJobs } from './BatchJobs';
import './batch-jobs.css';

// #/batch is the job list, #/batch/<id> one job. The app only reads: jobs are made by the CLI, the API
// and the SDKs.
export const screens: ScreenDef[] = [
  { path: 'batch', render: (rest, query) => (rest[0] ? <BatchJob id={rest[0]} /> : <BatchJobs query={query} />) },
];
