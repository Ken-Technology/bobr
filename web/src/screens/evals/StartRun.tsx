// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Starting an eval run from the app. StartRunButton is the button the Runs and Suites tabs draw; with suite,
// the form opens on that suite. It needs the change role, as POST /admin/v1/eval/runs does, and draws nothing
// without it. Until the form is built here it draws nothing at all: runs start from the CLI and MCP.
import type { ReactElement } from 'react';

export interface StartRunButtonProps {
  suite?: string; // the suite the form opens on; absent lets the person pick one
  variant?: 'primary' | 'outline'; // primary in a page's header, outline in a table row
}

export function StartRunButton(_props: StartRunButtonProps): ReactElement | null {
  return null;
}
