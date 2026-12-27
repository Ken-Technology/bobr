// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SetApplied is what a list says after a bulk apply: a toast with what was done, that it is one entry in
// history when the write made a change set, and Undo all for that set unless it holds a kind the server never
// reverts (a key's). Undo opens the confirm dialog here; after the undo a toast says what the undo did.
// message is a sentence; a name in it in backticks is drawn in mono, as ChangeLine draws one. It draws no
// line of its own: onClose is kept for its callers and is no longer called.
import { type ReactElement, useEffect, useState } from 'react';
import { type BulkResult, historyHref, howMany, undoable } from '../lib/changeSets';
import { count } from '../lib/format';
import { navigate } from '../shell/route';
import { ChangeLine } from './ChangeLine';
import { toast } from './Toast';
import { UndoSetDialog } from './UndoSet';

// A list that reads itself again may unmount this component and mount it again around the same result. So a
// result's sentence is said once, and the toast's Undo asks whichever SetApplied is mounted for that result to
// open the dialog. With none mounted (the person went on), Undo opens the set in History, which undoes it too.
const said = new WeakMap<BulkResult, string>();
const openers = new WeakMap<BulkResult, () => void>();
const pageNow = () => location.hash.split('?')[0];

export function SetApplied({ message, result, onUndone }: {
  message: string; result: BulkResult; onClose(): void; onUndone?(res: BulkResult): void;
}): ReactElement | null {
  const [undoing, setUndoing] = useState(false);
  // A dry run's set has id 0: only a stored set can be undone.
  const set = result.change_set && result.change_set.id > 0 && undoable(result.changes) ? result.change_set : undefined;

  useEffect(() => {
    openers.set(result, () => setUndoing(true));
    return () => {
      openers.delete(result);
    };
  }, [result]);

  // say shows the toast. Pressing its Undo takes the toast away, so a cancelled undo says it again.
  const say = () => toast({
    message: <span className="set-done-t"><ChangeLine text={message} />{result.change_set ? ' One entry in history.' : ''}</span>,
    action: set && {
      label: `Undo all ${count(set.size)}`,
      run: () => (openers.get(result) ?? (() => navigate(historyHref({ set: set.id }))))(),
    },
  });

  useEffect(() => {
    const page = pageNow();
    if (said.get(result) !== message) {
      said.set(result, message);
      say();
    }
    // An answer that holds nothing is no apply: it is one object behind every line a page leaves for the next
    // (lib/renames.ts). It is forgotten when its page is left, so the next visit says its line again.
    return () => {
      if (!result.changes.length && pageNow() !== page) said.delete(result);
    };
  }, [result, message]);

  if (!undoing || !set) return null;
  return (
    <UndoSetDialog id={set.id} title={set.title}
      onClose={() => {
        setUndoing(false);
        say();
      }}
      onUndone={(res) => {
        setUndoing(false);
        toast(`Undid ${howMany(res.changes.length, 'change')}.${res.change_set ? ' One entry in history.' : ''}`);
        onUndone?.(res);
      }} />
  );
}
