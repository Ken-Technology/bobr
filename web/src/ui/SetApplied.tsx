// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SetApplied is the line a list shows after a bulk apply: what was done, and that it is one entry in
// history when the write made a change set. message is a sentence; a name in it in backticks is drawn in
// mono, as ChangeLine draws one.
import type { ReactElement } from 'react';
import type { BulkResult } from '../lib/changeSets';
import { ChangeLine } from './ChangeLine';
import { Icon, IconButton } from './kit';
import '../styles/bulk.css';

export function SetApplied({ message, result, onClose }: { message: string; result: BulkResult; onClose(): void }): ReactElement {
  return (
    <div className="set-done" role="status">
      <Icon name="check" size={16} />
      <span className="set-done-t"><ChangeLine text={message} />{result.change_set ? ' One entry in history.' : ''}</span>
      <IconButton icon="x" label="Dismiss" onClick={onClose} />
    </div>
  );
}
