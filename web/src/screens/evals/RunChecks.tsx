// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's results by check: for each check and each candidate, the cases that passed. A later change
// fills it; until then it draws nothing.
import type { ReactElement } from 'react';
import type { EvalRunDetail } from './evals';

export function RunChecks(_props: { run: EvalRunDetail }): ReactElement | null {
  return null;
}
