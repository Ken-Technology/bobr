// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SetApplied is the line a list shows after a bulk apply: what was done, that it is one entry in history
// when the write made a change set, and Undo all for that set unless it holds a kind the server never
// reverts (a key's). After the undo it says what the undo did. message is a sentence; a name in it in
// backticks is drawn in mono, as ChangeLine draws one.
import { type ReactElement, useState } from 'react';
import { type BulkResult, howMany, undoable } from '../lib/changeSets';
import { count } from '../lib/format';
import { ChangeLine } from './ChangeLine';
import { Button, Icon, IconButton } from './kit';
import { UndoSetDialog } from './UndoSet';
import '../styles/bulk.css';

export function SetApplied({ message, result, onClose, onUndone }: {
  message: string; result: BulkResult; onClose(): void; onUndone?(res: BulkResult): void;
}): ReactElement {
  const [undoing, setUndoing] = useState(false);
  const [undone, setUndone] = useState<BulkResult>();
  // A dry run's set has id 0: only a stored set can be undone.
  const set = !undone && result.change_set && result.change_set.id > 0 && undoable(result.changes) ? result.change_set : undefined;
  const shown = undone ?? result;
  return (
    <>
      <div className="set-done" role="status">
        <Icon name="check" size={16} />
        <span className="set-done-t">
          {undone ? `Undid ${howMany(undone.changes.length, 'change')}.` : <ChangeLine text={message} />}
          {shown.change_set ? ' One entry in history.' : ''}
        </span>
        {set && <Button size="xs" icon="undo" onClick={() => setUndoing(true)}>Undo all {count(set.size)}</Button>}
        <IconButton icon="x" label="Dismiss" onClick={onClose} />
      </div>
      {undoing && set && (
        <UndoSetDialog id={set.id} title={set.title} onClose={() => setUndoing(false)}
          onUndone={(res) => {
            setUndoing(false);
            setUndone(res);
            onUndone?.(res);
          }} />
      )}
    </>
  );
}
