// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CalibrateButton calibrates the judge against people's labels from the app. It draws nothing yet: the
// button comes in its own change, and until then the CLI calibrates (bobr judge calibrate <name>).
import type { ReactElement } from 'react';
import type { JudgeOverview } from './judges';

export function CalibrateButton(_props: { overview: JudgeOverview; primary?: boolean; onDone(): void }): ReactElement | null {
  return null;
}
