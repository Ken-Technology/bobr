// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The promote dialog: it runs a label move's checks before the move and shows each result. On a
// protected label, a failed check stops the move for anyone below admin; an admin can move anyway.
// A failed advisory check is a warning and never stops it.
import { useEffect, useId, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { can, useSession } from '../../session/session';
import { Button, Field, Panel, Status } from '../../ui/kit';
import { reasonProblem } from './shared/reason';
import { validLabel } from './shared/template';
import type { CheckRequest, CheckResult, LabelMove, LabelRequest, PromptCheck } from './shared/types';

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');
const BAD_LABEL = 'A label is 1 to 64 characters of a-z, 0-9, _ and -, and is not "latest" or "v" and a number.';

function CheckLine({ c }: { c: CheckResult }) {
  const [tone, text] = c.ok ? (['ok', 'Passed'] as const) : c.advisory ? (['warn', 'Warning'] as const) : (['fail', 'Failed'] as const);
  return (
    <li className="pr-check">
      <span className="mono">{c.name}</span>
      <Status tone={tone}>{text}</Status>
      <span className="muted">{c.message}</span>
    </li>
  );
}

export function Promote({ name, version: initialVersion, label: initialLabel, labels, newest, onClose, onMoved }: {
  name: string;
  version: number;
  label?: string; // absent: production when the prompt has it, else its first label
  labels: string[]; // the prompt's labels, to pick from
  newest: number;
  onClose(): void;
  onMoved(): void;
}) {
  const admin = can(useSession(), 'admin');
  const listId = useId();
  const path = `/admin/v1/prompts/${encodeURIComponent(name)}`;
  const [label, setLabel] = useState(initialLabel ?? (labels.includes('production') || !labels.length ? 'production' : labels[0]));
  const [version, setVersion] = useState(initialVersion);
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [answer, setAnswer] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [check, setCheck] = useState<{ key: string; result?: PromptCheck; error?: string }>();
  const [round, setRound] = useState(0); // a new round runs the checks again
  const key = `${label}@${version}`;
  const goodLabel = validLabel(label);

  // The checks run on open and again whenever the label or the version changes; a label being
  // typed is checked once the typing pauses. A move the server refused for a failed check runs them
  // again, so the list and Move match what the server says.
  useEffect(() => {
    if (!goodLabel) return;
    let live = true;
    const timer = setTimeout(() => {
      api.send<PromptCheck>('POST', `${path}/check`, { version, label } satisfies CheckRequest).then(
        (result) => live && setCheck({ key, result }),
        (e: unknown) => live && setCheck({ key, error: messageOf(e) }),
      );
    }, check ? 250 : 0);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [key, round]);

  const current = goodLabel && check?.key === key ? check : undefined;
  const result = current?.result;
  // Only a protected label's move runs the checks on the server: a failed check stops no other move.
  const blocked = result !== undefined && result.protected && !result.ok;

  async function move(force: boolean) {
    const p = reasonProblem(reason);
    setProblem(p);
    setAnswer(undefined);
    if (p) return;
    setBusy(true);
    try {
      const res = await api.send<LabelMove>('PUT', `${path}/labels/${encodeURIComponent(label)}`, { version, force } satisfies LabelRequest, { reason: reason.trim() });
      if ('changed' in res && res.changed === false) setAnswer(`${label} already names v${version}.`);
      else onMoved();
    } catch (e) {
      setAnswer(messageOf(e));
      if (e instanceof ApiError && e.code === 'check_failed') {
        setCheck(undefined);
        setRound((r) => r + 1);
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Panel title={`Move a label of ${name}`} onClose={onClose} className="pr-dialog">
      <form className="pr-form" onSubmit={(e) => { e.preventDefault(); void move(false); }}>
        <Field label="Label" hint="One of the prompt's labels, or a new one" error={goodLabel ? undefined : BAD_LABEL}>
          <input className="input mono" list={listId} value={label} autoComplete="off" spellCheck={false} onChange={(e) => setLabel(e.target.value.trim())} />
        </Field>
        <datalist id={listId}>{labels.map((l) => <option key={l} value={l} />)}</datalist>
        <Field label="Version">
          <select className="input mono" value={version} onChange={(e) => setVersion(Number(e.target.value))}>
            {Array.from({ length: newest }, (_, i) => newest - i).map((v) => <option key={v} value={v}>v{v}</option>)}
          </select>
        </Field>
        <section className="pr-checks" aria-label="Checks" aria-busy={goodLabel && !current?.result && !current?.error}>
          {current?.error && <p className="pr-err" role="alert">{current.error}</p>}
          {result && (
            <>
              <p className="pr-plain">
                {result.from_version ? `Moves ${result.label} from v${result.from_version} to v${result.version}.` : `Puts ${result.label} on v${result.version}.`}{' '}
                {result.protected ? `${result.label} is protected: a failed check stops the move, unless an admin moves it anyway.` : `${result.label} is not protected.`}
              </p>
              {result.checks.length ? <ul className="pr-checklist">{result.checks.map((c) => <CheckLine key={c.name} c={c} />)}</ul> : <p className="muted pr-plain">No checks run for this move.</p>}
            </>
          )}
          {goodLabel && !current?.result && !current?.error && <p className="muted pr-plain">Running the checks...</p>}
        </section>
        <Field label="Reason" error={problem}>
          <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
        </Field>
        {blocked && !admin && <p className="pr-warn">A check failed. Only an admin can move this label anyway.</p>}
        <div className="pr-acts">
          {blocked && admin ? (
            <Button variant="primary" disabled={busy} onClick={() => void move(true)}>Move anyway</Button>
          ) : (
            <Button variant="primary" type="submit" disabled={!result || blocked || busy}>Move</Button>
          )}
          <Button onClick={onClose}>Cancel</Button>
        </div>
        {answer && <p className="pr-err" role="alert">{answer}</p>}
      </form>
    </Panel>
  );
}
