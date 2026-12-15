// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The run page's header actions beside its status (stop a run, run it again). A later change fills
// it; until then it draws nothing.
import type { ReactElement } from 'react';
import type { EvalRunDetail } from './evals';

export function RunActions(_props: { run: EvalRunDetail; onChanged(): void }): ReactElement | null {
  return null;
}
