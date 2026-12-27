// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit's confirm dialog that saves spec as the next version of a prompt, with an optional note: the change's
// reason. Once the server stored the version it tells its caller and says so in a toast. A person who may not
// save reads why under the fields, and Save is held.
import { useState } from 'react';
import { api, ApiError } from '../../../api/client';
import { headerProblem } from '../../../lib/objects';
import { can, useSession } from '../../../session/session';
import { ConfirmDialog } from '../../../ui/form';
import { BehalfField } from '../../../ui/ObjectEditor';
import { toast } from '../../../ui/Toast';
import { reasonProblem } from './reason';
import type { ObjectWrite, PromptSpec } from './types';

const CONFLICT = 'This prompt changed since you opened it. Reload to see the newest version.';
const NO_ROLE = 'Saving needs a key with role change or admin.';

export function SaveVersion({ name, spec, expectedVersion, onSaved, onClose }: {
  name: string;
  spec: PromptSpec;
  expectedVersion: number; // the version it was opened at; 0 for a new prompt
  onSaved: (version: number) => void;
  onClose: () => void;
}) {
  const allowed = can(useSession(), 'change');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [behalfProblem, setBehalfProblem] = useState<string>();
  const [answer, setAnswer] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(note: string) {
    const noteProblem = reasonProblem(note);
    const behalf = headerProblem(onBehalfOf);
    setBehalfProblem(behalf);
    setAnswer(noteProblem);
    if (noteProblem || behalf) return;
    setBusy(true);
    try {
      const res = await api.send<ObjectWrite>(
        'PUT',
        '/admin/v1/objects/prompt/' + encodeURIComponent(name),
        { spec, expected_version: expectedVersion },
        { reason: note || undefined, onBehalfOf: onBehalfOf.trim() || undefined },
      );
      if ('changed' in res && res.changed === false) {
        setAnswer(`Nothing changed: this is already v${res.object?.version ?? expectedVersion}.`);
      } else if ('change' in res) {
        // The caller first: the editor opens the prompt's page, and a toast belongs to the page the address names when it is said.
        onSaved(res.object.version);
        toast(`Saved version ${res.object.version} of ${name}.`);
      }
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) setAnswer(CONFLICT);
      else setAnswer(err instanceof ApiError ? err.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  }

  const title = expectedVersion ? `Save ${name} as v${expectedVersion + 1}?` : `Save ${name} as a new prompt?`;
  return (
    <ConfirmDialog title={title} confirmLabel="Save" note busy={busy} disabled={!allowed} error={answer}
      below={(
        <BehalfField value={onBehalfOf} error={behalfProblem}
          onChange={(v) => {
            setOnBehalfOf(v);
            setBehalfProblem(undefined);
          }} />
      )}
      onConfirm={(note) => void save(note)} onClose={onClose}>
      <p>{expectedVersion ? 'The draft becomes the newest version. Labels stay where they are until you move them.' : 'The draft becomes version 1 of a new prompt.'}</p>
      {!allowed && <p>{NO_ROLE}</p>}
    </ConfirmDialog>
  );
}
