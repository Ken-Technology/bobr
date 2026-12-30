// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// InboxBar is the inbox's toolbar: the switch of the groups and Add filter, which picks a kind. Both are the page's:
// it writes the address.
//
// On a phone the row is one button, Filters, as every list's is beside its search: six groups with their counts are
// wider than the screen, which cut the last one's name. The fold and the sheet are the kit's toolbar's (phoneFold
// "all"): the button counts what is set and opens the sheet with both parts, the groups under Show and Add filter
// under Filters, each applied as it changes; there the switch wraps (styles/sheet.css), so each group's name is whole.
import type { ReactElement, ReactNode } from 'react';
import { Toolbar } from '../../ui/Toolbar';

export function InboxBar({ groups, kinds, set, chips = 0, onClear }: {
  groups: ReactNode;
  kinds: ReactNode;
  set: number; // how many of the two are not their default
  chips?: number; // how many of those the filter's own chips show (the kind): the toolbar counts its chips itself
  onClear(): void;
}): ReactElement {
  return <Toolbar label="Inbox" phoneFold="all" filters={Math.max(0, set - chips)} onClear={onClear}>{groups}{kinds}</Toolbar>;
}
