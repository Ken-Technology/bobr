// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What each fixture run tested, by run id, which the run route answers as its `tested`. A run with no
// entry answers none. Filled by the change that draws what was tested.
import type { RunTested } from './evals';

export const runTested: Record<string, RunTested> = {};
