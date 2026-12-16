// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// NoteField is the optional note a change is saved with: one line, for whoever reads the history. An empty
// note is fine: the history then says what changed, written by bobr. The caller sends the trimmed text as
// the write's note (the X-Bobr-Reason header, left out when empty), checks a note that is given with
// headerProblem (at most 1,000 bytes, no line breaks or other control characters) and passes its message
// as error. onEnter runs on Enter, for a dialog that confirms from the note. autoFocus focuses the field
// when it shows, for a dialog whose only field is the note.
import type { ReactElement, Ref } from 'react';
import { Field } from './kit';

export function NoteField({ value, onChange, error, id, inputRef, onEnter, autoFocus }: {
  value: string;
  onChange(v: string): void;
  error?: string;
  id?: string;
  inputRef?: Ref<HTMLInputElement>;
  onEnter?(): void;
  autoFocus?: boolean;
}): ReactElement {
  return (
    <Field label="Note (optional)" error={error}>
      <input ref={inputRef} id={id} className="input" value={value} autoComplete="off" autoFocus={autoFocus} placeholder="Why, for whoever reads the history"
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' || !onEnter) return;
          e.preventDefault();
          onEnter();
        }} />
    </Field>
  );
}
