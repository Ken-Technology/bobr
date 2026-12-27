// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RevertChangeDialog reverts one change made alone, from Settings > History. It first asks the server what the
// revert writes (a dry run of POST /admin/v1/changes/{id}/revert) and lists it as a change set's undo does; one
// button then writes it as a new change. The server writes the change's before over the object as it is now, so a
// later change of the object goes too: the dialog says so when the dry run's before is not the change's after. A
// change that created its object deletes it. A refusal (a change bobr never reverts, an object already gone) is the
// server's message. A revert that was written says so in a toast.
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { Change, NoChange, WriteResult } from '../../api/types';
import { headerProblem, reloadKinds, specKey } from '../../lib/objects';
import { ReviewList } from '../../ui/BulkDrawer';
import { Button, Icon, Panel } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { useBehalf } from '../../ui/ObjectEditor';
import { toast } from '../../ui/Toast';
import '../../styles/form.css';
import '../../styles/bulk.css';
import '../../styles/undo.css';

type Step =
  | { kind: 'asking' }
  | { kind: 'review'; change: Change }
  | { kind: 'same' } // the object already holds the state from before the change
  | { kind: 'refused'; message: string };

const refusal = (e: unknown) => (e instanceof ApiError ? e.message : 'The server did not answer. Try again.');

export function RevertChangeDialog({ c, onClose, onReverted }: { c: Change; onClose(): void; onReverted(): void }): ReactElement {
  const [step, setStep] = useState<Step>({ kind: 'asking' });
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const noteProblem = note.trim() ? headerProblem(note.trim()) : undefined;
  // A change key names on whose behalf it reverts. The dry run sends the app's word, and is asked again once the
  // server has asked for the field (dry changes then).
  const behalf = useBehalf();
  const dry = behalf.dry;
  const path = `/admin/v1/changes/${c.id}/revert`;
  const kind = c.kind.replace(/_/g, ' ');

  useEffect(() => {
    let live = true;
    setStep({ kind: 'asking' });
    api.send<WriteResult | NoChange>('POST', path, undefined, { dryRun: true, onBehalfOf: dry }).then(
      (res) => live && setStep('change' in res && res.change ? { kind: 'review', change: res.change } : { kind: 'same' }),
      (e: unknown) => live && !behalf.failed(e) && setStep({ kind: 'refused', message: refusal(e) }),
    );
    return () => {
      live = false;
    };
    // behalf is a new object each render: dry is the part of it the dry run reads.
  }, [path, dry]);

  async function apply() {
    if (step.kind !== 'review' || busy || noteProblem !== undefined || !behalf.check()) return;
    setBusy(true);
    try {
      await api.send<WriteResult | NoChange>('POST', path, undefined, { reason: note.trim() || undefined, onBehalfOf: behalf.value });
      reloadKinds([c.kind]);
      toast(`Reverted the change to the ${kind} ${c.name}.`);
      onReverted();
    } catch (e) {
      if (!behalf.failed(e)) setStep({ kind: 'refused', message: refusal(e) });
      setBusy(false);
    }
  }

  const name = <span className="mono">{c.name}</span>;
  const created = c.before === null || c.before === undefined;
  const later = step.kind === 'review' && !created && specKey(step.change.before) !== specKey(c.after);
  return (
    <Panel modal size="wide" title={`Revert · ${kind} ${c.name}`} onClose={onClose} className="undo-dr" aria-busy={busy || step.kind === 'asking' || undefined}>
      <div className="bulk-step">
        {step.kind === 'asking' && <p className="undo-wait">Asking bobr what the revert writes...</p>}
        {step.kind === 'refused' && <p className="bulk-err" role="alert">{step.message}</p>}
        {step.kind === 'refused' && behalf.needed && behalf.field}
        {step.kind === 'same' && <p className="undo-lead">Nothing to revert: the {kind} {name} is already as it was before this change.</p>}
        {step.kind === 'review' && (
          <>
            <p className="undo-lead">
              {created
                ? <>This change created the {kind} {name}, so reverting it deletes the {kind}.</>
                : <>The {kind} {name} goes back to how it was before this change.</>}
            </p>
            {later && <p className="undo-force">The {kind} {name} changed again after this change: reverting also undoes those later changes.</p>}
            <ReviewList result={{ changes: [step.change] }} />
            <NoteField value={note} onChange={setNote} error={noteProblem} onEnter={() => void apply()} />
            {behalf.field}
          </>
        )}
        {step.kind !== 'refused' && (
          <div className="bulk-ft">
            {step.kind === 'review' && <span className="bulk-foot"><Icon name="hist" size={14} />One entry in history</span>}
            <Button onClick={onClose}>Cancel</Button>
            {step.kind === 'review' && (
              <Button variant="primary" disabled={noteProblem !== undefined} held={busy} onClick={() => void apply()}>Revert</Button>
            )}
          </div>
        )}
      </div>
    </Panel>
  );
}
