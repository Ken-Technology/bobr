// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { fireEvent } from '@testing-library/react';

// unfold opens every closed folding section inside root (a Section with fold), so a test reaches the fields of
// all of them by role. It fires each click itself, without a pointer, so the focus stays where the form put it.
// A fold's title is a button, or inside a form nobody can change a span with that role: both carry fsec-tg.
// A test about the folds themselves does not call it.
export function unfold(root: HTMLElement): void {
  for (const toggle of root.querySelectorAll<HTMLElement>('.fsec-tg[aria-expanded="false"]')) fireEvent.click(toggle);
}
