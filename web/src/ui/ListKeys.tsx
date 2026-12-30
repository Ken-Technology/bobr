// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { Kbd } from './kit';
import '../styles/listkeys.css';

// ListKeys are the two keys that walk a list while one of its rows is open in the peek beside it: K opens the
// row before and J the next (the kit's Peek hears them). A peek's bar shows the keys only where it has the
// room, so the list says them, in its footer (ListBody's footer), on every list with a peek and only while a
// row is open: Calls, the response cache, the prompt cache and the batch targets do. It is a
// hint for the eye: the peek's Previous and Next buttons are what a screen reader is told. after says words
// stand before the keys in the footer, so the keys keep clear of them.
export function ListKeys({ after }: { after?: boolean }): ReactElement {
  return (
    <span className={after ? 'lkeys after' : 'lkeys'} aria-hidden="true">
      <Kbd>K</Kbd>
      <Kbd>J</Kbd>
      previous and next
    </span>
  );
}

// footOf is a list's footer: its words (the range, a total), then the keys while a row is open. Nothing for a
// footer with neither.
export function footOf(words: string | undefined, open: boolean): ReactElement | string | undefined {
  if (!open) return words || undefined;
  return <>{words}<ListKeys after={!!words} /></>;
}
