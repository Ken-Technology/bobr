// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Each fixture run's verdicts, by run id, which the run route answers as its `verdicts`. A run with no
// entry answers none, as a server from before verdicts does. Filled by the change that draws the result.
import type { RunVerdict } from './evals';

export const runVerdicts: Record<string, RunVerdict[]> = {};
