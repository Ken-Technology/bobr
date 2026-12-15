// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The save of the vendor panels: an optional note and on-behalf-of, a dry-run check that shows the change,
// then the write. It is SpecEditor's flow, so one save is one write and one audit row.
import { type ReactElement, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { NoChange, WriteResult } from '../../api/types';
import { Button, Field } from '../../ui/kit';
import { changeLines, headerProblem } from './registry';

const CONFLICT = 'This object changed since you opened it. Close the editor and open it again to see the new version.';

type Answer = { lines: string[] } | { same: true } | { error: string };
interface Checked { text: string; name: string; reason: string }
// Problem is a problem a check found, with the form it found it on: the name, and the spec's text, or null
// when the problem is the form's own (a field that does not parse).
interface Problem { message: string; name: string; text: string | null }

// SaveBar is the note, on-behalf-of, Check and Save of a vendor write, as SpecEditor does it.
// built is the spec to write, or a problem to show instead (a field that does not parse). The caller keeps
// the same object while the form does not change (useMemo), so a keystroke here does not rebuild it.
export function SaveBar({ name, version, before, built, onSaved }: {
  name: string; // the vendor's name; checked with NAME by the caller
  version: number; // expected_version: 0 for a new vendor
  before: unknown; // the stored spec, or null for a new vendor (for the change lines)
  built: { spec: unknown } | { problem: string };
  onSaved(): void; // reload and close
}): ReactElement {
  const [reason, setReason] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [errors, setErrors] = useState<{ reason?: string; onBehalfOf?: string }>({});
  const [problem, setProblem] = useState<Problem | null>(null);
  const [answer, setAnswer] = useState<Answer | null>(null);
  const [checked, setChecked] = useState<Checked | null>(null);
  const [busy, setBusy] = useState(false);

  const text = useMemo(() => ('spec' in built ? JSON.stringify(built.spec) : null), [built]);
  const fresh = checked !== null && checked.text === text && checked.name === name && checked.reason === reason;
  // A problem shows only while the form is as it was checked: once the person changes the field, it goes.
  const shown = problem !== null && problem.name === name &&
    (problem.text === null ? 'problem' in built && built.problem === problem.message : problem.text === text)
    ? problem.message : undefined;

  async function send(dryRun: boolean) {
    const e = {
      reason: reason.trim() ? headerProblem(reason) : undefined,
      onBehalfOf: headerProblem(onBehalfOf),
    };
    setErrors(e);
    setProblem('problem' in built ? { message: built.problem, name, text: null } : null);
    if (e.reason || e.onBehalfOf || !('spec' in built)) {
      setAnswer(null);
      setChecked(null);
      return;
    }
    const at: Checked = { text: text!, name, reason };
    setBusy(true);
    try {
      const res = await api.send<WriteResult | NoChange>(
        'PUT',
        `/admin/v1/objects/vendor/${encodeURIComponent(name)}`,
        { spec: built.spec, expected_version: version },
        { reason: reason.trim() || undefined, onBehalfOf: onBehalfOf.trim() || undefined, dryRun },
      );
      if (!dryRun) {
        onSaved();
        return;
      }
      if ('changed' in res && res.changed === false) {
        setAnswer({ same: true });
        setChecked(null);
      } else {
        const w = res as WriteResult;
        setAnswer({ lines: changeLines(w.change ? w.change.before : before, w.change ? w.change.after : w.object.spec, w.change?.revert_of) });
        setChecked(at);
      }
    } catch (err) {
      setChecked(null);
      // A new vendor's conflict is a name already in use, which the server's message says.
      if (err instanceof ApiError && err.status === 409) setAnswer({ error: version === 0 ? err.message : CONFLICT });
      else if (err instanceof ApiError && (err.status === 400 || err.status === 403)) {
        setAnswer(null);
        setProblem({ message: err.message, name, text: at.text });
      } else setAnswer({ error: err instanceof ApiError ? err.message : 'Something went wrong.' });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="rg-form vf-save">
      <Field label="Note (optional)" error={errors.reason}>
        <input className="input" value={reason} autoComplete="off" placeholder="Why, for whoever reads the history"
          onChange={(e) => setReason(e.target.value)} />
      </Field>
      <Field label="On behalf of" error={errors.onBehalfOf} hint="Optional: the person or ticket you act for">
        <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)} />
      </Field>
      <div className="rg-acts">
        <Button disabled={busy} onClick={() => void send(true)}>Check</Button>
        <Button variant="primary" disabled={!fresh || busy} onClick={() => void send(false)}>Save</Button>
      </div>
      {shown && <p className="rg-answer rg-err" role="alert">{shown}</p>}
      {answer && 'lines' in answer && (
        <div className={fresh ? 'rg-answer' : 'rg-answer stale'}>
          <div className="rg-answer-h">{fresh ? 'Save makes this change' : 'The form changed since this check. Check again.'}</div>
          <ul className="rg-lines">
            {(answer.lines.length ? answer.lines : ['No change to the spec']).map((l, i) => <li key={i} className="mono">{l}</li>)}
          </ul>
        </div>
      )}
      {answer && 'same' in answer && <p className="rg-answer muted">Nothing to change: the spec is the same.</p>}
      {answer && 'error' in answer && <p className="rg-answer rg-err" role="alert">{answer.error}</p>}
    </div>
  );
}
