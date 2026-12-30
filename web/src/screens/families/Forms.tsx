// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The follow switch, and the three dialogs that write a family: follow, move and revert. Each is the kit's
// Dialog, so the keyboard lands in its first field, Tab stays inside it, Escape closes it and the focus goes
// back to what opened it. Each takes an optional note, and shows the server's answer when it refuses. Move
// reviews with a dry run first, and Move and Revert list what they leave asking for a thinking level the new
// model lacks. The three keep the names they had as panels.
import { type ReactNode, useEffect, useState } from 'react';
import { api, ApiError, type WriteOptions } from '../../api/client';
import { can, useSession } from '../../session/session';
import { Dialog } from '../../ui/form';
import { Button, Field, Icon, Segmented } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { toast } from '../../ui/Toast';
import { headerProblem } from '../registry/registry';
import { editRole, familyPath, familySpec, followOf, objectPath } from './families';
import type { ApiObject, CheckResult, FamilyMoveResult, FamilySpec, Follow, Move, MoveList, NoChange, WriteResult } from './types';

const CONFLICT = 'This family changed since you opened it. Close this and open it again to see the new version.';
const SAME = 'Nothing to change: the family already does this.';
const MOVED_SINCE = 'This family moved since you opened this. Close this and open Revert again to see its last move.';

// FOLLOW_WORD is a follow state as a person reads it, in the list's row and where the switch is not offered.
export const FOLLOW_WORD: Record<Follow, string> = { latest: 'Latest', off: 'Off' };

// FollowSwitch is the follow state on the family's page: a switch for a user who may change the family, else
// text. Picking the other value calls onPick; nothing is written until its dialog saves.
export function FollowSwitch({ name, spec, onPick }: { name: string; spec: FamilySpec; onPick(to: Follow): void }) {
  const session = useSession();
  const value = followOf(spec);
  if (!can(session, editRole(spec))) return <span className="fm-follow">{FOLLOW_WORD[value]}</span>;
  return (
    <Segmented
      label={`Follow ${name}`}
      value={value}
      options={[{ value: 'latest', label: 'Latest' }, { value: 'off', label: 'Off' }]}
      onChange={(v) => v !== value && onPick(v)}
    />
  );
}

// WritePanel is a dialog with a form: the fields in children, then the note and On behalf of, and Cancel and
// the one filled button at its foot. run sends the write; a text it returns stays in the dialog, else the dialog
// closes, onDone runs and a toast says done. check returns false when one of the children's fields is wrong.
// An answer shows only while subject is what it was when the button was pressed. While the request runs the
// button is held, not disabled, so it keeps the focus. Enter in the note or in On behalf of presses the button,
// as Enter in a form's field sends the form.
function WritePanel({ title, label, done, children, check, run, conflict, subject = '', onClose, onDone }: {
  title: string;
  label: string;
  done: string; // the toast after the write: one sentence, verb first, with a period
  children?: ReactNode | ((submit: () => void) => ReactNode); // as a function it is given the button's press, for Enter in a field
  check?(): boolean;
  run(opts: WriteOptions): Promise<string | undefined>;
  conflict?: string; // the text of a 409, else the server's message
  subject?: string; // what the answer is about, such as the model a move goes to
  onClose(): void;
  onDone(): void;
}) {
  const [reason, setReason] = useState('');
  const [onBehalfOf, setOnBehalfOf] = useState('');
  const [errors, setErrors] = useState<{ reason?: string; onBehalfOf?: string }>({});
  const [answer, setAnswer] = useState<{ text: string; error: boolean; subject: string }>();
  const [busy, setBusy] = useState(false);

  async function submit() {
    if (busy) return;
    const e = { reason: reason.trim() ? headerProblem(reason) : undefined, onBehalfOf: headerProblem(onBehalfOf) };
    const fields = check ? check() : true;
    setErrors(e);
    setAnswer(undefined);
    if (e.reason || e.onBehalfOf || !fields) return;
    setBusy(true);
    try {
      const said = await run({ reason: reason.trim() || undefined, onBehalfOf: onBehalfOf.trim() || undefined });
      if (said === undefined) {
        onDone();
        onClose();
        toast(done);
        return;
      }
      setAnswer({ text: said, error: false, subject });
    } catch (err) {
      const text = !(err instanceof ApiError) ? 'Something went wrong.' : err.status === 409 && conflict ? conflict : err.message;
      setAnswer({ text, error: true, subject });
    }
    setBusy(false);
  }

  const said = answer && answer.subject === subject ? answer : undefined;
  return (
    <Dialog
      title={title}
      className="fm-dlg"
      onClose={onClose}
      aria-busy={busy || undefined}
      actions={
        <>
          <Button held={busy} onClick={onClose}>Cancel</Button>
          <Button variant="primary" held={busy} onClick={() => void submit()}>{label}</Button>
        </>
      }
    >
      {typeof children === 'function' ? children(() => void submit()) : children}
      <NoteField value={reason} onChange={setReason} error={errors.reason} onEnter={() => void submit()} />
      <Field label="On behalf of" error={errors.onBehalfOf} hint="Optional: the person or ticket you act for">
        <input className="input" value={onBehalfOf} autoComplete="off" onChange={(e) => setOnBehalfOf(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return;
            e.preventDefault();
            void submit();
          }} />
      </Field>
      {said && (said.error
        ? <div className="dlg-err" role="alert">{said.text}</div>
        : <p className="note" role="status"><Icon name="info" size={14} /><span>{said.text}</span></p>)}
    </Dialog>
  );
}

// FollowPanel is the dialog that turns following on or off: a PUT of the stored spec with follow changed, at the
// version the page read, so a family changed meanwhile answers 409 instead of being overwritten.
export function FollowPanel({ object, follow, onClose, onDone }: { object: ApiObject; follow: Follow; onClose(): void; onDone(): void }) {
  const title = follow === 'latest' ? `Follow the latest release of ${object.name}` : `Stop following for ${object.name}`;
  return (
    <WritePanel
      title={title}
      label="Save"
      done={follow === 'latest' ? `Turned following on for the family ${object.name}.` : `Turned following off for the family ${object.name}.`}
      conflict={CONFLICT}
      onClose={onClose}
      onDone={onDone}
      run={async (opts) => {
        const body = { spec: { ...familySpec(object), follow }, expected_version: object.version };
        const res = await api.send<WriteResult | NoChange>('PUT', objectPath(object.name), body, opts);
        return 'changed' in res && res.changed === false ? SAME : undefined;
      }}
    >
      <div className="dlg-text">
        {follow === 'latest'
          ? `${object.name} moves to each new release of ${familySpec(object).catalog_family} that passes the checks.`
          : `${object.name} stays on ${familySpec(object).current} until someone moves it.`}
      </div>
    </WritePanel>
  );
}

// LevelWarnings lists what a move leaves asking for a thinking level the family's new model lacks,
// each as the server's dry run says it. Calls still run: each line says what they are sent instead.
function LevelWarnings({ warnings }: { warnings: CheckResult[] }) {
  if (!warnings.length) return null;
  return (
    <div className="note warn" role="status">
      <Icon name="warn" size={14} />
      <div>
        After this, these settings ask for a thinking level the model lacks:
        <ul className="fm-levels">{warnings.map((w, i) => <li key={i}>{w.message || w.name}</li>)}</ul>
      </div>
    </div>
  );
}

// MovePanel is the dialog that moves a family by hand to a model or a catalog identity. Review move sends the move as
// a dry run and lists what it would leave asking for a thinking level the new model lacks; Move
// then moves. A catalog identity whose model is not built yet cannot be dry-run: the dialog says so
// and Move builds it and moves. Changing To asks for a new review.
export function MovePanel({ name, onClose, onDone }: { name: string; onClose(): void; onDone(): void }) {
  const [to, setTo] = useState('');
  const [toError, setToError] = useState<string>();
  // checked is the To the review ran for, with its warnings (none when it could not be checked first).
  const [checked, setChecked] = useState<{ to: string; warnings: CheckResult[] }>();
  const target = to.trim();
  const ready = checked !== undefined && checked.to === target;
  return (
    <WritePanel
      title={`Move ${name}`}
      label={ready ? 'Move' : 'Review move'}
      done={`Moved the family ${name} to ${target}.`}
      subject={target}
      onClose={onClose}
      onDone={onDone}
      check={() => {
        const e = target ? undefined : 'Name the model to move to.';
        setToError(e);
        return !e;
      }}
      run={async (opts) => {
        if (!ready) {
          try {
            const res = await api.send<FamilyMoveResult>('POST', familyPath(name, 'move'), { to: target }, { ...opts, dryRun: true });
            const warnings = res.warnings ?? [];
            setChecked({ to: target, warnings });
            return warnings.length
              ? `Checked: the settings above ask for a thinking level ${target} lacks. Press Move to move ${name} anyway.`
              : `Checked: no setting asks ${target} for a thinking level it lacks. Press Move to move ${name}.`;
          } catch (err) {
            if (err instanceof ApiError && err.status === 409 && err.message.includes('before its model is built')) {
              setChecked({ to: target, warnings: [] });
              return `${target} is built by the move itself, so it cannot be checked first. Press Move to build it and move ${name}.`;
            }
            throw err;
          }
        }
        await api.send('POST', familyPath(name, 'move'), { to: target }, opts);
        return undefined;
      }}
    >
      {(submit) => (
        <>
          <Field label="To" error={toError} hint="A model of this project, such as swift-3, or a catalog identity, such as acme/swift-3">
            <input className="input mono" value={to} autoComplete="off" autoCapitalize="off" spellCheck={false}
              onChange={(e) => setTo(e.target.value)}
              onKeyDown={(e) => {
                if (e.key !== 'Enter') return;
                e.preventDefault();
                submit();
              }} />
          </Field>
          <div className="dlg-text">
            {`A manual move skips the release, served, capability and skip checks, builds the model when needed, and still sends the probe call. Every operation that names ${name} switches at once.`}
          </div>
          {ready && <LevelWarnings warnings={checked.warnings} />}
        </>
      )}
    </WritePanel>
  );
}

// RevertPanel is the dialog that moves a family back to the model it ran before its last move. It sends the move
// it describes as expected_move, so the server refuses the revert when another move is the last one.
// It reads the moves again first: when the last one is no longer the move it describes, it reverts
// nothing and the page reads it all again.
export function RevertPanel({ name, last, onClose, onDone }: { name: string; last: Move; onClose(): void; onDone(): void }) {
  // What the revert would leave asking for a thinking level, from a dry run when the dialog opens. A
  // refused dry run says nothing here: Revert shows the server's answer.
  const [warnings, setWarnings] = useState<CheckResult[]>([]);
  useEffect(() => {
    let live = true;
    api.send<FamilyMoveResult>('POST', familyPath(name, 'revert'), { expected_move: last.id }, { dryRun: true })
      .then((res) => live && setWarnings(res.warnings ?? []), () => undefined);
    return () => {
      live = false;
    };
  }, [name, last.id]);
  return (
    <WritePanel
      title={`Revert the last move of ${name}`}
      label="Revert"
      done={`Reverted the family ${name} to ${last.from_model}.`}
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
      <div className="dlg-text">{`${name} goes back from ${last.to_model} to ${last.from_model}.`}</div>
      <LevelWarnings warnings={warnings} />
    </WritePanel>
  );
}
