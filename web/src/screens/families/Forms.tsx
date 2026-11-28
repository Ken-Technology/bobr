// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The follow switch, and the three panels that write a family: follow, move and revert. Each
// asks for a reason, and shows the server's answer when it refuses.
import { type ReactNode, useState } from 'react';
import { api, ApiError, type WriteOptions } from '../../api/client';
import { can, useSession } from '../../session/session';
import { Button, Field, Panel, Segmented } from '../../ui/kit';
import { headerProblem } from '../registry/registry';
import { editRole, familyPath, familySpec, followOf, objectPath } from './families';
import type { ApiObject, FamilySpec, Follow, Move, MoveList, NoChange, WriteResult } from './types';

const CONFLICT = 'This family changed since you opened it. Close this and open it again to see the new version.';
const SAME = 'Nothing to change: the family already does this.';
const NO_REASON = 'Say why you make this change.';
const MOVED_SINCE = 'This family moved since you opened this. Close this and open Revert again to see its last move.';

// FollowSwitch is the follow state: a switch for a user who may change the family, else text.
// Picking the other value calls onPick; nothing is written until its panel saves.
export function FollowSwitch({ name, spec, onPick }: { name: string; spec: FamilySpec; onPick(to: Follow): void }) {
  const session = useSession();
  const value = followOf(spec);
  if (!can(session, editRole(spec))) return <span className="fm-follow">{value}</span>;
  return (
    <Segmented
      label={`Follow ${name}`}
      value={value}
      options={[{ value: 'latest', label: 'Latest' }, { value: 'off', label: 'Off' }]}
      onChange={(v) => v !== value && onPick(v)}
    />
  );
}

// WritePanel is a panel with a form: the fields in children, then Reason and On behalf of, and
// the button. run sends the write; a text it returns stays in the panel, else the panel closes
// and onDone runs. check returns false when one of the children's fields is wrong.
function WritePanel({ title, label, children, check, run, conflict, onClose, onDone }: {
  title: string;
  label: string;
  children?: ReactNode;
  check?(): boolean;
  run(opts: WriteOptions): Promise<string | undefined>;
  conflict?: string; // the text of a 409, else the server's message
  onClose(): void;
  onDone(): void;
}) {
  const [reason, setReason] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [errors, setErrors] = useState<{ reason?: string; onBehalfOf?: string }>({});
  const [answer, setAnswer] = useState<{ text: string; error: boolean }>();
  const [busy, setBusy] = useState(false);

  async function submit() {
    const e = { reason: reason.trim() ? headerProblem(reason) : NO_REASON, onBehalfOf: headerProblem(onBehalfOf) };
    const fields = check ? check() : true;
    setErrors(e);
    setAnswer(undefined);
    if (e.reason || e.onBehalfOf || !fields) return;
    setBusy(true);
    try {
      const said = await run({ reason: reason.trim(), onBehalfOf: onBehalfOf.trim() || undefined });
      if (said === undefined) {
        onDone();
        onClose();
        return;
      }
      setAnswer({ text: said, error: false });
    } catch (err) {
      const text = !(err instanceof ApiError) ? 'Something went wrong.' : err.status === 409 && conflict ? conflict : err.message;
      setAnswer({ text, error: true });
    }
    setBusy(false);
  }

  return (
    <Panel title={title} onClose={onClose} className="fm-panel">
      <form
        className="fm-form"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        {children}
        <Field label="Reason" error={errors.reason}>
          <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label="On behalf of" error={errors.onBehalfOf} hint="Optional: the person or ticket you act for">
          <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)} />
        </Field>
        <div className="fm-acts">
          <Button type="submit" variant="primary" disabled={busy}>{label}</Button>
        </div>
        {answer && <p className={answer.error ? 'fm-answer fm-bad' : 'fm-answer'} role={answer.error ? 'alert' : 'status'}>{answer.text}</p>}
      </form>
    </Panel>
  );
}

// FollowPanel turns following on or off: a PUT of the stored spec with follow changed, at the
// version the page read, so a family changed meanwhile answers 409 instead of being overwritten.
export function FollowPanel({ object, follow, onClose, onDone }: { object: ApiObject; follow: Follow; onClose(): void; onDone(): void }) {
  const title = follow === 'latest' ? `Follow the latest release of ${object.name}` : `Stop following for ${object.name}`;
  return (
    <WritePanel
      title={title}
      label="Save"
      conflict={CONFLICT}
      onClose={onClose}
      onDone={onDone}
      run={async (opts) => {
        const body = { spec: { ...familySpec(object), follow }, expected_version: object.version };
        const res = await api.send<WriteResult | NoChange>('PUT', objectPath(object.name), body, opts);
        return 'changed' in res && res.changed === false ? SAME : undefined;
      }}
    >
      <p className="fm-lead">
        {follow === 'latest'
          ? `${object.name} moves to each new release of ${familySpec(object).catalog_family} that passes the checks.`
          : `${object.name} stays on ${familySpec(object).current} until someone moves it.`}
      </p>
    </WritePanel>
  );
}

// MovePanel moves a family by hand to a model or a catalog identity.
export function MovePanel({ name, onClose, onDone }: { name: string; onClose(): void; onDone(): void }) {
  const [to, setTo] = useState('');
  const [toError, setToError] = useState<string>();
  return (
    <WritePanel
      title={`Move ${name}`}
      label="Move"
      onClose={onClose}
      onDone={onDone}
      check={() => {
        const e = to.trim() ? undefined : 'Name the model to move to.';
        setToError(e);
        return !e;
      }}
      run={async (opts) => {
        await api.send('POST', familyPath(name, 'move'), { to: to.trim() }, opts);
        return undefined;
      }}
    >
      <Field label="To" error={toError} hint="A model of this project, such as swift-3, or a catalog identity, such as acme/swift-3">
        <input className="input mono" value={to} autoComplete="off" spellCheck={false} onChange={(e) => setTo(e.target.value)} />
      </Field>
      <p className="fm-lead muted">
        {`A manual move skips the release, served, capability and skip checks, builds the model when needed, and still sends the probe call. Every operation that names ${name} switches at once.`}
      </p>
    </WritePanel>
  );
}

// RevertPanel moves a family back to the model it ran before its last move. The panel sends the move
// it describes as expected_move, so the server refuses the revert when another move is the last one.
// It reads the moves again first: when the last one is no longer the move it describes, it reverts
// nothing and the page reads it all again.
export function RevertPanel({ name, last, onClose, onDone }: { name: string; last: Move; onClose(): void; onDone(): void }) {
  return (
    <WritePanel
      title={`Revert the last move of ${name}`}
      label="Revert"
      onClose={onClose}
      onDone={onDone}
      run={async (opts) => {
        const now = await api.get<MoveList>(familyPath(name, 'moves'));
        if ((now.moves ?? []).find((m) => m.status === 'moved')?.id !== last.id) {
          onDone();
          throw new ApiError(409, 'conflict', MOVED_SINCE);
        }
        await api.send('POST', familyPath(name, 'revert'), { expected_move: last.id }, opts);
        return undefined;
      }}
    >
      <p className="fm-lead">{`${name} goes back from ${last.to_model} to ${last.from_model}.`}</p>
    </WritePanel>
  );
}
