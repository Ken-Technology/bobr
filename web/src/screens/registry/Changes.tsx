// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An object's change history, newest first, twenty at a time. Each change reads as sentences
// (describeChange), and Revert first says what reverting would change.
import { useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { Change, ChangeList, ModelSpec, ObjectKind } from '../../api/types';
import { code, describeChange } from '../../lib/describeChange';
import { ago, count } from '../../lib/format';
import { specKey } from '../../lib/objects';
import { can, useSession } from '../../session/session';
import { ChangeLine } from '../../ui/ChangeLine';
import { Button, Card, CardHeader, ErrorState, Field, Icon, Mark, Pill } from '../../ui/kit';
import { RouteLanes } from '../../ui/RouteView';
import { editRole, headerProblem, initials } from './registry';

const PAGE = 20;

function Avatar({ c }: { c: Change }) {
  switch (c.actor_kind) {
    case 'user':
      return <span className="avatar" aria-hidden="true">{initials(c.actor)}</span>;
    case 'key':
      return <span className="avatar ag" title="API key"><Icon name="key" size={14} /></span>;
    case 'bootstrap':
      return <span className="avatar sys" title="The project's first admin key"><Mark size={14} /></span>;
    default:
      return <span className="avatar sys" title="Written by bobr itself"><Icon name="bot" size={14} /></span>;
  }
}

function refusal(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

// RevertPreview says what reverting c does to the object as it is now (now: the newest change's after).
// The server writes c's before, so every change after c is undone with it: later says how many there are.
function RevertPreview({ c, now, later }: { c: Change; now: unknown; later: number }) {
  const lines = describeChange(c.kind, now, c.before);
  return (
    <>
      {later > 0 && (
        <p className="rg-plain rg-warn">
          This is not the newest change: reverting it also undoes {later === 1 ? 'the later change above' : `the ${count(later)} later changes above`}.
        </p>
      )}
      {lines.length ? (
        <>
          <p className="rg-plain">Reverting makes these changes:</p>
          <ul className="rg-rv">{lines.map((l, i) => <li key={i}><ChangeLine text={l} /></li>)}</ul>
        </>
      ) : (
        <p className="rg-plain"><ChangeLine text={`Nothing to change: ${c.kind} ${code(c.name)} already holds the state before this change.`} /></p>
      )}
    </>
  );
}

// Revert takes an optional note, then posts the revert; the server writes the change's before, or
// deletes the object when the change created it.
function Revert({ c, now, later, onDone }: { c: Change; now: unknown; later: number; onDone(): void }) {
  const [reason, setReason] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const go = async () => {
    const why = reason.trim() ? headerProblem(reason) : undefined;
    if (why) {
      setError(why);
      return;
    }
    setBusy(true);
    setError(undefined);
    try {
      await api.send('POST', `/admin/v1/changes/${c.id}/revert`, undefined, { reason: reason.trim() || undefined });
      onDone();
    } catch (e) {
      setError(refusal(e));
      setBusy(false);
    }
  };
  return (
    <form
      className="rg-revert"
      onSubmit={(e) => {
        e.preventDefault();
        void go();
      }}
    >
      {c.before === null || c.before === undefined
        ? <p className="rg-plain rg-warn">This change created {c.kind} {c.name}, so reverting it deletes the {c.kind}.</p>
        : <RevertPreview c={c} now={now} later={later} />}
      <Field label="Note (optional)">
        <input className="input" value={reason} autoComplete="off" autoFocus placeholder="Why, for whoever reads the history"
          onChange={(e) => setReason(e.target.value)} />
      </Field>
      <div className="rg-acts">
        <Button type="submit" variant="primary" size="sm" disabled={busy}>Revert</Button>
      </div>
      {error && <p className="rg-err" role="alert">{error}</p>}
    </form>
  );
}

// RouteAfter offers the route a model change left, for a change that changed the route. The drawing is made
// only when the person opens it.
function RouteAfter({ c }: { c: Change }) {
  const [open, setOpen] = useState(false);
  const before = c.before as ModelSpec | null;
  const after = c.after as ModelSpec | null;
  if (c.kind !== 'model' || !after || specKey(before?.route ?? []) === specKey(after.route ?? [])) return null;
  return (
    <div className="rg-route-after">
      <Button size="xs" variant="ghost" aria-expanded={open} onClick={() => setOpen(!open)}>Route after this change</Button>
      {open && <RouteLanes route={after.route ?? []} model={c.name} modelPrice={after.price} />}
    </div>
  );
}

// changeWords are the sentences of one change in the history: a revert first names the change it reverts.
function changeWords(c: Change): string[] {
  const lines = describeChange(c.kind, c.before, c.after);
  return c.revert_of ? [`Reverted change ${c.revert_of}.`, ...lines] : lines;
}

function Entry({ c, now, later, canRevert, onReverted }: { c: Change; now: unknown; later: number; canRevert: boolean; onReverted(): void }) {
  const lines = changeWords(c);
  const [open, setOpen] = useState(false);
  return (
    <div className="chg">
      <Avatar c={c} />
      <div>
        {(lines.length ? lines : ['No change to the spec.']).map((l, i) => <div key={i} className="what"><ChangeLine text={l} /></div>)}
        <div className="meta">
          <span>{c.actor}</span>
          {c.on_behalf_of && <Pill title={`On behalf of ${c.on_behalf_of}`}>{c.on_behalf_of}</Pill>}
          <span>{ago(c.created_at)}</span>
          <span>v{c.version}</span>
        </div>
        {c.reason && <div className="why"><span>Note: </span>{c.reason}</div>}
        <RouteAfter c={c} />
        {open && (
          <Revert
            c={c}
            now={now}
            later={later}
            onDone={() => {
              setOpen(false);
              onReverted();
            }}
          />
        )}
      </div>
      {canRevert && (open
        ? <Button size="xs" variant="ghost" onClick={() => setOpen(false)}>Cancel</Button>
        : <Button size="xs" icon="undo" onClick={() => setOpen(true)}>Revert</Button>)}
    </div>
  );
}

interface Pages { key: string; changes: Change[]; next: string; error?: unknown; more?: unknown }

// Changes lists GET /admin/v1/changes for one object, with Load more while there is a next page.
// An editor can revert each change. version is the object's: a new one loads the list again.
export function Changes({ kind, name, title, version, onReverted }: {
  kind: ObjectKind;
  name: string;
  title?: string;
  version?: number;
  onReverted?: () => void;
}) {
  const session = useSession();
  const canRevert = can(session, editRole(kind));
  const key = `${kind}/${name}`;
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let live = true;
    api.get<ChangeList>('/admin/v1/changes', { kind, name, limit: PAGE }).then(
      (l) => live && setPages({ key, changes: l.changes ?? [], next: l.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ key, changes: [], next: '', error }),
    );
    return () => {
      live = false;
    };
  }, [key, tick, version]);

  const current = pages?.key === key ? pages : null;
  // more adds the next page to the pages it was asked from. A reload while it loads (a revert, a
  // save) puts a new first page in place, which the answer does not follow, so it is dropped.
  const more = async () => {
    const from = current;
    if (!from) return;
    setBusy(true);
    try {
      const l = await api.get<ChangeList>('/admin/v1/changes', { kind, name, limit: PAGE, cursor: from.next });
      setPages((p) => (p === from ? { ...p, changes: [...p.changes, ...(l.changes ?? [])], next: l.next_cursor ?? '', more: undefined } : p));
    } catch (e) {
      setPages((p) => (p === from ? { ...p, more: e } : p));
    } finally {
      setBusy(false);
    }
  };

  let body;
  if (!current) body = null;
  else if (current.error) body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!current.changes.length) body = <p className="rg-note">No changes yet.</p>;
  else {
    body = (
      <>
        {current.changes.map((c, i) => (
          <Entry
            key={c.id}
            c={c}
            now={current.changes[0].after}
            later={i}
            canRevert={canRevert}
            onReverted={() => {
              setTick((t) => t + 1);
              onReverted?.();
            }}
          />
        ))}
        {current.next && (
          <div className="rg-more">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void more()}>Load more</Button>
            {current.more !== undefined && <span className="rg-err">Could not load more changes.</span>}
          </div>
        )}
      </>
    );
  }
  return (
    <Card className="rg-changes">
      {title && <CardHeader title={title} />}
      {body}
    </Card>
  );
}
