// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Delete, from the More menu of an object's page: the model's, the operation's, the vendor's and the family's.
// It asks first on the kit's confirm dialog, in red, with the optional note every write takes; the server keeps
// the deleted version in the change history, and refuses an object something still uses. The refusal names the
// users and stays in the dialog. After the delete a toast says it, in the words the editor's own Delete uses, and
// the page hears onDeleted, which leaves for the list.
import { type ReactElement, useState } from 'react';
import { ApiError } from '../../api/client';
import type { ApiObject, ObjectKind } from '../../api/types';
import { deleteObject, headerProblem } from '../../lib/objects';
import { ChangeLine } from '../../ui/ChangeLine';
import { ConfirmDialog, Term } from '../../ui/form';
import { useBehalf } from '../../ui/ObjectEditor';
import { toast } from '../../ui/Toast';

// deletedText is the toast after a delete: "Deleted the model `large-1`.".
export const deletedText = (noun: string, name: string): string => `Deleted the ${noun} \`${name.replace(/`/g, "'")}\`.`;

// DeleteObjectDialog deletes object, of kind, called noun in words ("model"). The write names the version the
// page shows, so a change made meanwhile is refused and not deleted with it. A change key names who it writes for,
// as in the editor.
export function DeleteObjectDialog({ kind, noun, object, onClose, onDeleted }: {
  kind: ObjectKind; noun: string; object: ApiObject; onClose(): void; onDeleted(): void;
}): ReactElement {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const behalf = useBehalf();
  const remove = async (note: string) => {
    const bad = note ? headerProblem(note) : undefined;
    setError(bad);
    if (bad || !behalf.check()) return;
    setBusy(true);
    try {
      await deleteObject(kind, object.name, { expectedVersion: object.version, reason: note || undefined, onBehalfOf: behalf.value });
    } catch (e) {
      setBusy(false);
      // A refusal (the object is still used) names the users: shown as the server says it.
      if (!behalf.failed(e)) setError(e instanceof ApiError ? e.message : 'bobr did not answer. Try again.');
      return;
    }
    toast({ message: <ChangeLine text={deletedText(noun, object.name)} /> });
    onDeleted();
  };
  const help = `A revert undoes an object's newest change from the change history. After a delete, bobr revert ${kind} ${object.name} on the CLI brings it back.`;
  return (
    <ConfirmDialog title={`Delete ${noun} ${object.name}?`} confirmLabel={`Delete ${noun}`} danger note busy={busy} error={error}
      below={behalf.field ?? undefined} onConfirm={(note) => void remove(note)}
      // Closing while the request runs would leave the page on an object that is being deleted.
      onClose={() => {
        if (!busy) onClose();
      }}>
      <p>
        bobr keeps the deleted version in the change history, so it can be <Term help={help}>reverted</Term>. An object that others still use is
        not deleted.
      </p>
    </ConfirmDialog>
  );
}
