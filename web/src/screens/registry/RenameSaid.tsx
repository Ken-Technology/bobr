// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What an object's page says after a rename made alone (lib/renames.ts aloneRename): one toast with the sentence
// and Undo. The operation's, the model's and the vendor's pages say it the same way. A rename made in a set is
// said by SetApplied, with Undo all for the set.
import { useEffect } from 'react';
import { api, ApiError } from '../../api/client';
import type { Change } from '../../api/types';
import { parseHash } from '../../shell/route';
import { ChangeLine } from '../../ui/ChangeLine';
import { dismissToast, toast } from '../../ui/Toast';

// The toast of each rename made alone, by its change, so a page drawn again does not say it twice.
const said = new WeakMap<Change, string>();

// RenameSaid is the toast after a rename made alone: what was renamed, with Undo, which reverts the rename's one
// change and tells the page the name the object has again. A refused revert says so and where the Revert is:
// where is "on the Changes tab" or "under History". The toast goes when the object's page is left, as SetApplied's
// line about one object does.
export function RenameSaid({ message, change, where, onUndone }: { message: string; change: Change; where: string; onUndone(back: string): void }) {
  useEffect(() => {
    if (said.has(change)) return;
    const at = parseHash(location.hash);
    const undo = async () => {
      try {
        await api.send('POST', `/admin/v1/changes/${change.id}/revert`);
        onUndone(change.renamed_from!);
      } catch (e) {
        // The server's sentence may end with its own period: the toast adds one.
        const why = e instanceof ApiError ? e.message.replace(/\.\s*$/, '') : 'the server did not answer';
        toast({ tone: 'fail', message: `The rename was not undone: ${why}. Revert it ${where}.` });
      }
    };
    said.set(change, toast({
      message: <ChangeLine text={message} />,
      leaves: (to) => to.path !== at.path || to.rest[0] !== at.rest[0],
      action: { label: 'Undo', run: () => void undo() },
    }));
    // Once for a change: onUndone is the page's own and follows the name whichever draw made it.
  }, [change, message]);
  // Unmounted with the page it was said on: the toast host takes it away by leaves.
  return null;
}

// dismissRenameSaid takes away the toast that says change's rename, when it is still on screen. A page calls it
// as a new action starts, so the last answer does not lie over the drawer that opens.
export function dismissRenameSaid(change: Change): void {
  const id = said.get(change);
  if (id) dismissToast(id);
}
