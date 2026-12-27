// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// UndoSetDialog undoes a change set in one step. It first asks the server what the undo would write (a
// dry run) and lists that the way a bulk edit's review does; one button then writes it all as a new
// change set. When an object changed after the set, the server refuses and names it (its message starts
// "change set N cannot be undone as it is:"); Undo anyway asks again with force=true, which writes the
// state from before the set over those later changes. Any other refusal (a set holding a key change, a
// set that is gone, a model the set made that an operation now uses) is the server's message, and the
// dialog's Close in its bar. It is a Sheet, as the bulk drawer is (ui/BulkDrawer.tsx): Cancel and the step's
// one filled button are in its title bar, and the line about history is at its foot.
import { type ReactElement, useEffect, useState } from 'react';
import { ApiError } from '../api/client';
import { type BulkResult, revertChangeSet } from '../lib/changeSets';
import { count } from '../lib/format';
import { headerProblem } from '../lib/objects';
import { ReviewList } from './BulkDrawer';
import { Button, Icon } from './kit';
import { NoteField } from './NoteField';
import { useBehalf } from './ObjectEditor';
import { Sheet } from './Sheet';
import '../styles/form.css';
import '../styles/bulk.css';
import '../styles/undo.css';

type Step =
  | { kind: 'asking' }
  | { kind: 'review'; result: BulkResult }
  | { kind: 'changed'; message: string } // objects changed after the set: Undo anyway
  | { kind: 'refused'; message: string };

// The server's conflict message ends with a sentence about the force=true query, which is for the API:
// the dialog offers Undo anyway in its place.
const FORCE_TAIL = /\s*Undo with force=true[\s\S]*$/;

// CHANGED_SINCE starts the server's refusal of an undo when objects changed after the set
// (internal/api/change_sets_undo.go): the one refusal force writes over. Any other 409, such as a model the set
// made that an operation now uses, stands as it is.
const CHANGED_SINCE = /^change set \d+ cannot be undone as it is: /;

function refusal(e: unknown, force: boolean): Step {
  if (e instanceof ApiError && e.status === 409 && !force && CHANGED_SINCE.test(e.message)) {
    return { kind: 'changed', message: e.message.replace(FORCE_TAIL, '') };
  }
  return { kind: 'refused', message: e instanceof ApiError ? e.message : 'The server did not answer. Try again.' };
}

const undoText = (n: number) => (n === 0 ? 'Nothing to undo' : n === 1 ? 'Undo 1 change' : `Undo ${count(n)} changes`);

export function UndoSetDialog({ id, title, onClose, onUndone }: {
  id: number; title?: string; onClose(): void; onUndone(res: BulkResult): void;
}): ReactElement {
  const [force, setForce] = useState(false);
  const [step, setStep] = useState<Step>({ kind: 'asking' });
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const noteProblem = note.trim() ? headerProblem(note.trim()) : undefined;
  // A change key names on whose behalf it undoes. The dry run sends the app's word, and is asked again once the
  // server has asked for the field (dry changes then).
  const behalf = useBehalf();
  const dry = behalf.dry;

  useEffect(() => {
    let live = true;
    setStep({ kind: 'asking' });
    revertChangeSet(id, { dryRun: true, force, onBehalfOf: dry }).then(
      (result) => live && setStep({ kind: 'review', result }),
      (e: unknown) => live && !behalf.failed(e) && setStep(refusal(e, force)),
    );
    return () => {
      live = false;
    };
    // behalf is a new object each render: dry is the part of it the dry run reads.
  }, [id, force, dry]);

  const n = step.kind === 'review' ? step.result.changes.length : 0;
  const ready = !busy && n > 0 && noteProblem === undefined;
  async function apply() {
    if (!ready || !behalf.check()) return;
    setBusy(true);
    try {
      onUndone(await revertChangeSet(id, { dryRun: false, force, reason: note.trim() || undefined, onBehalfOf: behalf.value }));
    } catch (e) {
      if (!behalf.failed(e)) setStep(refusal(e, force));
      setBusy(false);
    }
  }

  // The step's one filled button, in the sheet's bar after Cancel. A refusal has none: its bar only closes.
  const primary = step.kind === 'changed' ? (
    <Button variant="primary" className="danger" onClick={() => setForce(true)}>Undo anyway</Button>
  ) : step.kind === 'review' ? (
    <Button variant="primary" className={force ? 'danger' : undefined} disabled={n === 0 || noteProblem !== undefined} held={busy}
      onClick={() => void apply()}>{undoText(n)}</Button>
  ) : undefined;

  return (
    <Sheet title={`Undo · ${title ?? `change set ${id}`}`} onClose={onClose} className="undo-dr bulk-sht" aria-busy={busy || step.kind === 'asking' || undefined}
      cancelLabel={step.kind === 'refused' ? 'Close' : 'Cancel'} primary={primary}
      footer={n > 0 ? <span className="bulk-foot"><Icon name="hist" size={14} />One entry in history</span> : undefined}>
      <div className="bulk-step">
        {step.kind === 'asking' && <p className="undo-wait">Asking bobr what the undo puts back...</p>}
        {step.kind === 'changed' && (
          <div className="bulk-err" role="alert">
            <p>{step.message}</p>
            <p>Undo anyway puts them back to how they were before the set, and loses what changed since.</p>
          </div>
        )}
        {step.kind === 'refused' && <p className="bulk-err" role="alert">{step.message}</p>}
        {step.kind === 'refused' && behalf.needed && behalf.field}
        {step.kind === 'review' && (
          <>
            <p className="undo-lead">Each object goes back to how it was before this change set.</p>
            {force && <p className="undo-force">This writes over what changed after the set.</p>}
            <ReviewList result={step.result} />
            {n > 0 && <NoteField value={note} onChange={setNote} error={noteProblem} onEnter={() => void apply()} />}
            {behalf.field}
          </>
        )}
      </div>
    </Sheet>
  );
}
