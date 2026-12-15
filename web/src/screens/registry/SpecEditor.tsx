// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The one editor every registry write goes through: the spec as JSON, checked with a dry run
// that shows what it changes, then saved with an optional note and the version it was opened at.
import { useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { ApiObject, NoChange, ObjectKind, WriteResult } from '../../api/types';
import { Button, Field, Panel } from '../../ui/kit';
import { changeLines, headerProblem, NAME, TEMPLATES } from './registry';

const CONFLICT = 'This object changed since you opened it. Close the editor and open it again to see the new version.';
const BAD_NAME = 'A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.';

// EditTarget is what a page opens the editor on: an object, or a new one of kind (named, or not yet).
export interface EditTarget { kind: ObjectKind; object?: ApiObject; name?: string }

type Answer = { lines: string[] } | { same: true } | { error: string };
interface Errors { name?: string; spec?: string; reason?: string; onBehalfOf?: string }
interface Checked { text: string; name: string; reason: string }

// SpecEditor edits object, or creates an object of kind when there is none. name fixes a new
// object's name (the settings object "project", a group an operation names).
export function SpecEditor({ kind, object, name: fixed, onClose, onSaved }: {
  kind: ObjectKind;
  object?: ApiObject;
  name?: string;
  onClose(): void;
  onSaved(): void;
}) {
  const [name, setName] = useState(object?.name ?? fixed ?? '');
  const [text, setText] = useState(() => JSON.stringify(object ? object.spec : TEMPLATES[kind], null, 2));
  const [reason, setReason] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [errors, setErrors] = useState<Errors>({});
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [checked, setChecked] = useState<Checked | null>(null);
  const [busy, setBusy] = useState<'check' | 'save' | null>(null);

  const askName = !object && fixed === undefined;
  const fresh = checked !== null && checked.text === text && checked.name === name && checked.reason === reason;
  // The one settings object is the project's: "Edit project settings", not "Edit settings project".
  const title = kind === 'settings'
    ? (object ? 'Edit project settings' : 'New project settings')
    : object ? `Edit ${kind} ${object.name}` : fixed !== undefined ? `New ${kind} ${fixed}` : `New ${kind}`;

  async function send(dryRun: boolean) {
    const e: Errors = {};
    if (askName && !NAME.test(name)) e.name = BAD_NAME;
    let spec: unknown;
    try {
      spec = JSON.parse(text);
    } catch (err) {
      e.spec = `The spec is not valid JSON: ${(err as Error).message}`;
    }
    e.reason = reason.trim() ? headerProblem(reason) : undefined;
    e.onBehalfOf = headerProblem(onBehalfOf);
    if (!e.reason) delete e.reason;
    if (!e.onBehalfOf) delete e.onBehalfOf;
    setErrors(e);
    if (Object.keys(e).length) {
      setAnswer(null);
      setChecked(null);
      return;
    }
    const at: Checked = { text, name, reason };
    setBusy(dryRun ? 'check' : 'save');
    try {
      const res = await api.send<WriteResult | NoChange>(
        'PUT',
        `/admin/v1/objects/${kind}/${encodeURIComponent(name)}`,
        { spec, expected_version: object?.version ?? 0 },
        { reason: reason.trim() || undefined, onBehalfOf: onBehalfOf.trim() || undefined, dryRun },
      );
      if (!dryRun) {
        onSaved();
        onClose();
        return;
      }
      if ('changed' in res && res.changed === false) {
        setAnswer({ same: true });
        setChecked(null);
      } else {
        const w = res as WriteResult;
        const before = w.change ? w.change.before : (object?.spec ?? null);
        const after = w.change ? w.change.after : w.object.spec;
        setAnswer({ lines: changeLines(before, after, w.change?.revert_of) });
        setChecked(at);
      }
    } catch (err) {
      setChecked(null);
      if (err instanceof ApiError && err.status === 409) {
        setAnswer({ error: CONFLICT });
      } else if (err instanceof ApiError && (err.status === 400 || err.status === 403)) {
        setAnswer(null);
        setErrors({ spec: err.message });
      } else {
        setAnswer({ error: err instanceof ApiError ? err.message : 'Something went wrong.' });
      }
    } finally {
      setBusy(null);
    }
  }

  // A save on its way lands whether the panel is open or not, so Esc and Close wait for its answer.
  const close = () => {
    if (busy !== 'save') onClose();
  };

  return (
    <Panel title={title} onClose={close} className="rg-editor">
      <form
        className="rg-form"
        onSubmit={(e) => {
          e.preventDefault();
          void send(true);
        }}
      >
        {askName && (
          <Field label="Name" error={errors.name}>
            <input className="input mono" value={name} autoComplete="off" spellCheck={false} onChange={(e) => setName(e.target.value)} />
          </Field>
        )}
        <Field label="Spec" error={errors.spec} hint={object ? `Version ${object.version}` : 'The smallest spec the server accepts, to fill in'}>
          <textarea className="input mono rg-spec" rows={16} spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
        <Field label="Note (optional)" error={errors.reason}>
          <input className="input" value={reason} autoComplete="off" placeholder="Why, for whoever reads the history"
            onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label="On behalf of" error={errors.onBehalfOf} hint="Optional: the person or ticket you act for">
          <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)} />
        </Field>
        <div className="rg-acts">
          <Button type="submit" disabled={busy !== null}>Check</Button>
          <Button variant="primary" disabled={!fresh || busy !== null} onClick={() => void send(false)}>
            {busy === 'save' ? 'Saving' : 'Save'}
          </Button>
        </div>
        {answer && 'lines' in answer && (
          <div className={fresh ? 'rg-answer' : 'rg-answer stale'}>
            <div className="rg-answer-h">{fresh ? 'Save makes this change' : 'The text changed since this check. Check again.'}</div>
            <ul className="rg-lines">
              {(answer.lines.length ? answer.lines : ['No change to the spec']).map((l, i) => <li key={i} className="mono">{l}</li>)}
            </ul>
          </div>
        )}
        {answer && 'same' in answer && <p className="rg-answer muted">Nothing to change: the spec is the same.</p>}
        {answer && 'error' in answer && <p className="rg-answer rg-err" role="alert">{answer.error}</p>}
      </form>
    </Panel>
  );
}
