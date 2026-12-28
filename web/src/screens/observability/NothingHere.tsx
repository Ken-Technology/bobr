// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NothingHere is what an address under #/observability or #/channels draws when no page has it, such as
// #/observability/exporters/x: the shell's page for an unknown address, in its words (shell/Shell.tsx, Placeholder,
// which the shell keeps to itself). A page drawn there instead would open a sheet its own address asks for (?new)
// and could not close it: closing goes back to the page's address, which that one is not.
import type { ReactElement } from 'react';
import { href } from '../../shell/route';
import { Button, EmptyState, PageHeader } from '../../ui/kit';

export function NothingHere(): ReactElement {
  return (
    <>
      <PageHeader icon="search" title="Not found" />
      <EmptyState gone icon="search" title="Nothing here" action={<Button variant="primary" href={href('home')}>Go to Home</Button>}>
        No page has this address. The link may be old, or mistyped.
      </EmptyState>
    </>
  );
}
