// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// New key: a name, a role, a tenant for a call key and an optional note. The key is shown once, then gone
// with the dialog.
import { type FormEvent, useEffect, useId, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { Role4Key } from '../../api/types';
import { headerProblem, NAME } from '../../lib/objects';
import { formerNameProblem } from '../../lib/renames';
import { Dialog } from '../../ui/form';
import { Button, Field, Pill } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { ShownOnce } from '../agents/Agents';

type CreateKeyResponse = components['schemas']['CreateKeyResponse'];

// ROLES are the roles a key can have, least to most, each with what it may do.
export const ROLES: { role: Role4Key; text: string; tag?: string }[] = [
  { role: 'call', text: 'Make AI calls only. For an app that calls models through bobr.' },
  { role: 'read', text: 'Also read everything: the registry, spend, calls and the audit trail.' },
  { role: 'change', text: 'Also change the registry: models, operations, prompts, experiments, evals and alerts.', tag: 'Most agents' },
  { role: 'admin', text: 'Everything, including vendors, keys, secrets, project settings and members.' },
];

const BAD_NAME = 'Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.';
const BAD_NOTE = 'Keep the note under 1000 bytes, on one line.';

interface Problems { name?: string; note?: string; form?: string }

// NewKeyDialog makes a key of any role. onCreated runs when the made key's dialog closes, or when the key
// is made after the dialog closed, so the list can read again; the key itself lives only in this
// component's state.
export function NewKeyDialog({ onClose, onCreated }: { onClose(): void; onCreated(): void }) {
  const id = useId();
  const [name, setName] = useState('');
  const [role, setRole] = useState<Role4Key>('call');
  const [tenant, setTenant] = useState('');
  const [note, setNote] = useState('');
  const [problems, setProblems] = useState<Problems>({});
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState<string>();
  const live = useRef(true);
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
    };
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    const n = name.trim();
    const why = note.trim();
    // A note is checked only when one is given: the rule of the X-Bobr-Reason header.
    const found: Problems = { name: NAME.test(n) ? undefined : BAD_NAME, note: why && headerProblem(why) ? BAD_NOTE : undefined };
    setProblems(found);
    if (found.name || found.note) return;
    const t = tenant.trim();
    const body = role === 'call' && t ? { name: n, role, tenant: t } : { name: n, role };
    setBusy(true);
    try {
      const res = await api.send<CreateKeyResponse>('POST', '/admin/v1/keys', body, { reason: why || undefined });
      // A key made after the dialog closed still exists: the list reads it, and only its one showing is lost.
      if (live.current) setMade(res.key);
      else onCreated();
    } catch (err) {
      if (!live.current) return;
      if (err instanceof ApiError && err.code === 'conflict') setProblems({ name: formerNameProblem(err) ?? `A key named ${n} already exists. Choose another name.` });
      else setProblems({ form: err instanceof ApiError ? err.message : 'bobr did not answer. Try again.' });
    } finally {
      if (live.current) setBusy(false);
    }
  };

  if (made !== undefined) {
    const done = () => {
      onCreated();
      onClose();
    };
    // Done takes the focus from Create key, which is gone, so Escape and Tab stay in the dialog. Its key makes
    // it a new button, not Cancel's reused, so autoFocus runs.
    return (
      <Dialog title="New key" onClose={done} actions={<Button key="done" variant="primary" autoFocus onClick={done}>Done</Button>}>
        <ShownOnce value={made} />
      </Dialog>
    );
  }
  return (
    <Dialog
      title="New key"
      onClose={onClose}
      actions={(
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" type="submit" form={`${id}-form`} disabled={busy}>{busy ? 'Creating...' : 'Create key'}</Button>
        </>
      )}
    >
      <form id={`${id}-form`} className="nk-form" onSubmit={(e) => void submit(e)} noValidate>
        <Field label="Name" error={problems.name}>
          <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
        </Field>
        <fieldset className="nk-roles">
          <legend>Role</legend>
          {ROLES.map((r) => (
            <label key={r.role} className="nk-role">
              <input type="radio" name={`${id}-role`} value={r.role} checked={role === r.role} onChange={() => setRole(r.role)}
                aria-labelledby={`${id}-${r.role}`} aria-describedby={`${id}-${r.role}-d`} />
              <span className="nk-role-b">
                <span className="nk-role-t" id={`${id}-${r.role}`}>
                  <span className="mono">{r.role}</span>
                  {r.tag && <Pill tone="neutral">{r.tag}</Pill>}
                </span>
                <span className="nk-role-d" id={`${id}-${r.role}-d`}>{r.text}</span>
              </span>
            </label>
          ))}
        </fieldset>
        {role === 'call' && (
          <Field label="Tenant (optional)" hint="Binds the key to one tenant: it then calls for that tenant only.">
            <input className="input mono" value={tenant} placeholder="tenant-a" autoComplete="off" spellCheck={false}
              onChange={(e) => setTenant(e.target.value)} />
          </Field>
        )}
        <NoteField value={note} onChange={setNote} error={problems.note} />
        {problems.form && <p className="nk-err" role="alert">{problems.form}</p>}
      </form>
    </Dialog>
  );
}
