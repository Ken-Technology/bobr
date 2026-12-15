// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A run's result, the page's lead: one sentence for each candidate. A later change fills it; until
// then it draws nothing.
import type { ReactElement } from 'react';
import type { EvalRunDetail } from './evals';

export function RunResult(_props: { run: EvalRunDetail }): ReactElement | null {
  return null;
}
