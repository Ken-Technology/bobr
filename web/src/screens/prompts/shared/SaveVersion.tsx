// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A dialog that saves spec as the next version of a prompt, with an optional note: the change's reason.
// Once the server stored the version it tells its caller and says so in a toast.
import { type FormEvent, useState } from 'react';
import { api, ApiError } from '../../../api/client';
import { headerProblem } from '../../../lib/objects';
import { can, useSession } from '../../../session/session';
import { Button, Field, Panel } from '../../../ui/kit';
import { toast } from '../../../ui/Toast';
import { reasonProblem } from './reason';
import type { ObjectWrite, PromptSpec } from './types';

const CONFLICT = 'This prompt changed since you opened it. Reload to see the newest version.';
const NO_ROLE = 'Saving needs a key with role change or admin';

export function SaveVersion({ name, spec, expectedVersion, onSaved, onClose }: {
  name: string;
  spec: PromptSpec;
  expectedVersion: number; // the version it was opened at; 0 for a new prompt
  onSaved: (version: number) => void;
  onClose: () => void;
}) {
  const allowed = can(useSession(), 'change');
  const [message, setMessage] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [problem, setProblem] = useState<{ message?: string; onBehalfOf?: string }>({});
  const [answer, setAnswer] = useState<string>();
  const [busy, setBusy] = useState(false);

  async function save(e: FormEvent) {
    e.preventDefault();
    const p = { message: reasonProblem(message), onBehalfOf: headerProblem(onBehalfOf) };
    setProblem(p);
    setAnswer(undefined);
    if (p.message || p.onBehalfOf) return;
    setBusy(true);
    try {
      const res = await api.send<ObjectWrite>(
        'PUT',
        '/admin/v1/objects/prompt/' + encodeURIComponent(name),
        { spec, expected_version: expectedVersion },
        { reason: message.trim() || undefined, onBehalfOf: onBehalfOf.trim() || undefined },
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

  const title = expectedVersion ? `Save ${name} as v${expectedVersion + 1}` : `Save ${name} as a new prompt`;
  return (
    <Panel title={title} onClose={onClose} className="pr-dialog">
      <form className="pr-form" onSubmit={(e) => void save(e)}>
        <Field label="Note (optional)" hint="What changed and why. Kept with this version." error={problem.message}>
          <input className="input" value={message} autoComplete="off" placeholder="Why, for whoever reads the history" onChange={(e) => setMessage(e.target.value)} />
        </Field>
        <Field label="On behalf of" hint="Optional: the person or ticket you act for" error={problem.onBehalfOf}>
          <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)} />
        </Field>
        <div className="pr-acts">
          <Button variant="primary" type="submit" disabled={!allowed || busy} title={allowed ? undefined : NO_ROLE}>Save</Button>
          <Button onClick={onClose}>Cancel</Button>
        </div>
        {answer && <p className="pr-answer" role="alert">{answer}</p>}
      </form>
    </Panel>
  );
}
