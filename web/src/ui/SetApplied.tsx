// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SetApplied is what a list says after a bulk apply: a toast with what was done, that it is one entry in
// history when the write made a change set, and Undo all for that set unless it holds a kind the server never
// reverts (a key's). Undo opens the confirm dialog in place, drawn by the toast host, so it opens whether this
// component is still mounted or not; after the undo a toast says what the undo did.
// message is a sentence; a name in it in backticks is drawn as a name, in the text face, as ChangeLine draws one. It draws no
// line of its own: onClose is kept for its callers and is no longer called.
// How long the toast shows: one with Undo waits for the person, and stays while a row of its list opens and
// closes. A line a page left for the next one (lib/renames.ts: a rename, a former name) has to be read, so
// with no Undo it waits too. Such a line is about one object: with Undo or without, it goes when that object's
// page is left, also for the list of the same screen; a tab of the page is still the page. Any other line with
// no Undo is a plain confirmation and leaves after 4 seconds, as "Undid 2 changes." does.
import { type ReactElement, useEffect, useRef } from 'react';
import { type BulkResult, howMany, undoable } from '../lib/changeSets';
import { count } from '../lib/format';
import { isPageNotice } from '../lib/renames';
import { parseHash } from '../shell/route';
import { ChangeLine } from './ChangeLine';
import { dismissToast, toast, toastShown } from './Toast';
import { UndoSetDialog } from './UndoSet';

// A list that reads itself again may unmount this component and mount it again around the same result. So a
// result's sentence is said once: said holds the sentence and its toast. hearers are the onUndone of every
// SetApplied mounted for a result: an undo tells them all, and none when the person went on.
const said = new WeakMap<BulkResult, { message: string; id: string }>();
const hearers = new WeakMap<BulkResult, Set<(res: BulkResult) => void>>();
const pageNow = () => location.hash.split('?')[0];

// setOf is the set Undo all undoes. A dry run's set has id 0: only a stored set can be undone.
const setOf = (result: BulkResult) => (result.change_set && result.change_set.id > 0 && undoable(result.changes) ? result.change_set : undefined);

// say shows the toast for result. Pressing its Undo takes the toast away and opens the dialog, so a cancelled
// undo says it again.
function say(result: BulkResult, message: string): void {
  const set = setOf(result);
  const notice = isPageNotice(result);
  // The object's page: the screen and the object's name, the first two parts of the address.
  const at = parseHash(location.hash);
  const id = toast({
    message: <span className="set-done-t"><ChangeLine text={message} />{result.change_set ? ' One entry in history.' : ''}</span>,
    wait: !set && notice,
    leaves: notice ? (to) => to.path !== at.path || to.rest[0] !== at.rest[0] : undefined,
    action: set && {
      label: `Undo all ${count(set.size)}`,
      run: () => undefined,
      opens: (close) => (
        <UndoSetDialog id={set.id} title={set.title}
          onClose={() => {
            close();
            say(result, message);
          }}
          onUndone={(res) => {
            close();
            const undid = `Undid ${howMany(res.changes.length, 'change')}.`;
            toast(res.change_set ? `${undid} One entry in history.` : undid);
            for (const hear of hearers.get(result) ?? []) hear(res);
          }} />
      ),
    },
  });
  said.set(result, { message, id });
}

// dismissApplied takes away the toast that says result, when it is still on screen. A list calls it as a new
// bulk action starts: the last answer does not lie over the new drawer.
export function dismissApplied(result: BulkResult): void {
  const was = said.get(result);
  if (was) dismissToast(was.id);
}

export function SetApplied({ message, result, onUndone }: {
  message: string; result: BulkResult; onClose(): void; onUndone?(res: BulkResult): void;
}): ReactElement | null {
  const heard = useRef(onUndone);
  heard.current = onUndone;

  useEffect(() => {
    const hear = (res: BulkResult) => heard.current?.(res);
    const all = hearers.get(result) ?? new Set();
    hearers.set(result, all.add(hear));
    return () => {
      all.delete(hear);
    };
  }, [result]);

  useEffect(() => {
    const page = pageNow();
    const was = said.get(result);
    // An answer that holds nothing at all and is no page's line is one object behind many lines (a screen's
    // shared empty answer), so it cannot tell two of them apart: its sentence counts as said only while its
    // toast is on screen. Mounted again after that toast went, it is a new line and is said again.
    const shared = !result.changes.length && !result.change_set && !result.unchanged && !result.warnings && !isPageNotice(result);
    if (!was || was.message !== message || (shared && !toastShown(was.id))) say(result, message);
    // An answer that holds nothing is forgotten when its page is left, so the next visit says its line again.
    return () => {
      if (!result.changes.length && pageNow() !== page) said.delete(result);
    };
  }, [result, message]);

  return null;
}
