// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An object's change history, newest first, twenty at a time. Each change reads as sentences
// (describeChange), and Revert first says what reverting would change. A change made in a change set
// names its set, links it in Settings > History, and offers Undo all, which undoes the whole set.
import { useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import './changes.css';
import { api, ApiError } from '../../api/client';
import type { Change, ChangeList, ChangeSet, ModelSpec, ObjectKind } from '../../api/types';
import { changeSetSummary, historyHref, howMany, setUndoable } from '../../lib/changeSets';
import { asReview, code, describeChange, namesIn } from '../../lib/describeChange';
import { ago, count } from '../../lib/format';
import { specKey } from '../../lib/objects';
import { renamedBack, renameLine, renames } from '../../lib/renames';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { ChangeLine } from '../../ui/ChangeLine';
import { ENTITY_KINDS, type EntityKind } from '../../ui/EntityLink';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, Icon, Mark, Pill } from '../../ui/kit';
import { useBehalf } from '../../ui/ObjectEditor';
import { RouteLanes } from '../../ui/RouteView';
import { toast } from '../../ui/Toast';
import { UndoSetDialog } from '../../ui/UndoSet';
import { editRole, headerProblem } from './registry';

const PAGE = 20;

// initials are a person's two letters, as the account badge draws them (shell/Shell.tsx, which a screen cannot import:
// the shell imports every screen): "Ana Moss" is AM, "bo@example.com" is BO.
function initials(name: string): string {
  const words = name.split('@')[0].split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const two = words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? '?').slice(0, 2);
  return two.toUpperCase();
}

// Avatar is who made a change or a change set: a person's initials, or a glyph in a ring, named by its title. A
// person, an API key (an agent or a script), the first admin key, or bobr itself.
export function Avatar({ c }: { c: Pick<Change, 'actor' | 'actor_kind'> }) {
  switch (c.actor_kind) {
    case 'user':
      return <span className="avatar who ini" title="A person">{initials(c.actor)}</span>;
    case 'key':
      return <span className="avatar who" title="An agent or a script, with an API key"><Icon name="bot" size={14} /></span>;
    case 'bootstrap':
      return <span className="avatar who" title="The project's first admin key"><Mark size={16} /></span>;
    default:
      return <span className="avatar who" title="Written by bobr itself"><Icon name="sync" size={14} /></span>;
  }
}

// Actor is who made a change, in words. bobr's catalog applies changes under the upstream rules, so its name links to
// Settings > Upstream changes, where they are set: a name that opens a page, so the kit's entity link, with no
// underline at rest.
export function Actor({ c }: { c: Pick<Change, 'actor' | 'actor_kind'> }) {
  return c.actor_kind === 'system' && c.actor === 'catalog' ? <a className="ent" href={href('upstream')}>catalog</a> : <>{c.actor}</>;
}

function refusal(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

// RevertPreview says what reverting c does to the object as it is now (now: the newest change's after).
// The server writes c's before, so every change after c is undone with it: later says how many there are.
// A rename made alone is reverted by renaming the object back, with its spec from before.
function RevertPreview({ c, now, later }: { c: Change; now: unknown; later: number }) {
  // The rename's line holds two names and nothing else. The rest mix the objects the revert names with ids and
  // values: only those names are in the text face.
  const back = renames(c) ? [`Renames ${c.kind} ${code(c.name)} back to ${code(c.renamed_from ?? '')}.`] : [];
  const lines = [...back, ...asReview(describeChange(c.kind, now, c.before))];
  const names = namesIn(now, c.before, c.kind);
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
          <ul className="rg-rv">{lines.map((l, i) => <li key={i}><ChangeLine text={l} names={i < back.length ? undefined : names} links={false} /></li>)}</ul>
        </>
      ) : (
        <p className="rg-plain"><ChangeLine text={`Nothing to change: ${c.kind} ${code(c.name)} already holds the state before this change.`} /></p>
      )}
    </>
  );
}

// Revert takes an optional note, then posts the revert; the server writes the change's before. The change that
// created the object is not offered here: Settings > History reverts it, which deletes the object. Its button is an
// outline one, since the page's header holds the one filled button, and Escape closes it as Cancel does.
function Revert({ c, now, later, onDone, onCancel }: { c: Change; now: unknown; later: number; onDone(): void; onCancel(): void }) {
  const [reason, setReason] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const behalf = useBehalf();
  const go = async () => {
    const why = reason.trim() ? headerProblem(reason) : undefined;
    if (why) {
      setError(why);
      return;
    }
    if (!behalf.check()) return;
    setBusy(true);
    setError(undefined);
    try {
      await api.send('POST', `/admin/v1/changes/${c.id}/revert`, undefined, { reason: reason.trim() || undefined, onBehalfOf: behalf.value });
      onDone();
    } catch (e) {
      if (!behalf.failed(e)) setError(refusal(e));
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
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || busy) return;
        e.stopPropagation();
        onCancel();
      }}
    >
      <RevertPreview c={c} now={now} later={later} />
      <Field label="Note (optional)">
        <input className="input" value={reason} autoComplete="off" autoFocus placeholder="Why, for whoever reads the history"
          onChange={(e) => setReason(e.target.value)} />
      </Field>
      {behalf.field}
      <div className="rg-acts">
        <Button type="submit" size="sm" disabled={busy}>Revert</Button>
      </div>
      {error && <p className="field-err" role="alert">{error}</p>}
    </form>
  );
}

// routeMoved: a model change that changed the route, whose route after it a person can open.
function routeMoved(c: Change): boolean {
  const before = c.before as ModelSpec | null;
  const after = c.after as ModelSpec | null;
  return c.kind === 'model' && !!after && specKey(before?.route ?? []) !== specKey(after.route ?? []);
}

// changeWords are the sentences of one change in the history: a revert first names the change it reverts.
export function changeWords(c: Change): string[] {
  const lines = describeChange(c.kind, c.before, c.after);
  return c.revert_of ? [`Reverted change ${c.revert_of}.`, ...lines] : lines;
}

// entryWords are changeWords for a change listed on its own, led by what a rename did (renameLine; a change set's
// review, ReviewList, says that itself).
export function entryWords(c: Change): string[] {
  const lines = changeWords(c);
  const renamed = renameLine(c);
  return renamed ? [renamed, ...lines] : lines;
}

// entryNames are the names entryWords' sentences hold, each with its kind: the objects of the project the change's
// specs name (namesIn, told the change's kind, so the object's own name in its spec, a key's, is one), and the name
// a rename left behind, which is a name of the object's kind. ChangeLine sets these in the text face and every
// other part in backticks in the code font. formerName says which of them is the name left behind: no record has
// it now, so a line that links its names draws that one as the name alone.
export function entryNames(c: Change): Map<string, EntityKind> {
  const names = namesIn(c.before, c.after, c.kind);
  const own = ENTITY_KINDS.find((k) => k === c.kind);
  if (own && c.renamed_from && renames(c) && !names.has(c.renamed_from)) names.set(c.renamed_from, own);
  return names;
}
export const formerName = (c: Change, name: string): boolean => renames(c) && name === c.renamed_from;

// FOLD is the length from which an entry shows only its first sentence, with a toggle for the rest.
const FOLD = 4;

// Entry is one change. An entry of FOLD sentences or more shows its first, then "and N more changes", which opens
// the rest. set is the change set it was made in, once read: the change names it, and Undo all
// undoes the whole set beside Revert, which reverts this change alone. A rename made in a set has no Revert:
// the server undoes it only with its set, which also puts back every object it rewrote. The change that created the
// object has none either: Settings > History reverts it, which deletes the object. A set the server never undoes, or
// one already undone, has no Undo all. onReverted gets the name a reverted rename gave the object back. A model change
// that moved the route offers the route after it from its meta line; the drawing is made only when it is opened.
function Entry({ c, now, later, canRevert, set, onUndoSet, onReverted }: {
  c: Change; now: unknown; later: number; canRevert: boolean; set?: ChangeSet; onUndoSet(s: ChangeSet): void; onReverted(renamedTo?: string): void;
}) {
  const lines = entryWords(c);
  const [open, setOpen] = useState(false);
  const acts = useRef<HTMLSpanElement>(null);
  // close shuts the revert form and gives the keyboard back to the Revert button that opened it.
  const close = () => {
    flushSync(() => setOpen(false));
    acts.current?.querySelector<HTMLButtonElement>('button:last-of-type')?.focus();
  };
  const said = lines.length ? lines : ['Saved again with no change to its settings.'];
  const [all, setAll] = useState(false);
  const [route, setRoute] = useState(false);
  const folds = said.length >= FOLD;
  const created = c.before === null || c.before === undefined;
  const moved = routeMoved(c);
  const after = c.after as ModelSpec | null;
  const names = entryNames(c);
  const revertable = !created && !(renames(c) && c.change_set);
  const undoAll = set && setUndoable(set) ? set : undefined;
  return (
    <div className="chg">
      <Avatar c={c} />
      <div>
        {(folds && !all ? said.slice(0, 1) : said).map((l, i) => <div key={i} className="what"><ChangeLine text={l} names={names} links={(n) => !formerName(c, n)} breaks /></div>)}
        {folds && (
          <button type="button" className="rg-fold" aria-expanded={all} onClick={() => setAll(!all)}>
            {all ? 'Show fewer' : `and ${count(said.length - 1)} more changes`}
          </button>
        )}
        <div className="meta">
          <span><Actor c={c} /></span>
          {c.on_behalf_of && <Pill title={`On behalf of ${c.on_behalf_of}`}>{c.on_behalf_of}</Pill>}
          <span>{ago(c.created_at)}</span>
          <span>v{c.version}</span>
          {moved && (
            <button type="button" className="link rg-route-link" aria-expanded={route} onClick={() => setRoute(!route)}>Route after this change</button>
          )}
        </div>
        {set && (
          <div className="rg-set">
            Part of <a className="link" href={historyHref({ set: set.id })}>{set.title}</a>, {howMany(set.size, 'change')}
            {set.undone_by ? <>, undone by <a className="link" href={historyHref({ set: set.undone_by })}>change set {set.undone_by}</a></> : null}
          </div>
        )}
      </div>
      {canRevert && (open || undoAll || revertable) && (
        <span className="rg-chg-acts" ref={acts}>
          {open
            ? <Button size="xs" variant="ghost" onClick={close}>Cancel</Button>
            : (
              <>
                {undoAll && <Button size="xs" icon="undo" onClick={() => onUndoSet(undoAll)}>Undo all {count(undoAll.size)}</Button>}
                {revertable && <Button size="xs" variant="ghost" icon="undo" onClick={() => setOpen(true)}>Revert</Button>}
              </>
            )}
        </span>
      )}
      {c.reason && <div className="why"><span>Note: </span>{c.reason}</div>}
      {moved && route && after && (
        <div className="rg-route-after">
          <RouteLanes route={after.route ?? []} model={c.name} modelPrice={after.price} />
        </div>
      )}
      {open && (
        <Revert
          c={c}
          now={now}
          later={later}
          onCancel={close}
          onDone={() => {
            setOpen(false);
            // A reverted rename is said by the object's page, which follows the name and offers the way back.
            if (!renames(c)) toast('Reverted the change.');
            onReverted(renames(c) ? c.renamed_from : undefined);
          }}
        />
      )}
    </div>
  );
}

interface Pages { key: string; changes: Change[]; next: string; error?: unknown; more?: unknown }

// Changes lists GET /admin/v1/changes for one object, with Load more while there is a next page.
// An editor can revert each change, and undo the change set a change was made in. version is the
// object's: a new one loads the list again. A titled card links to all of the project's changes.
// onReverted gets the object's name after a revert or an undo that renamed it back, so its page can follow it.
export function Changes({ kind, name, title, version, onReverted }: {
  kind: ObjectKind;
  name: string;
  title?: string;
  version?: number;
  onReverted?: (renamedTo?: string) => void;
}) {
  const session = useSession();
  const canRevert = can(session, editRole(kind));
  const key = `${kind}/${name}`;
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const [sets, setSets] = useState<Map<number, ChangeSet>>(() => new Map());
  const [undoing, setUndoing] = useState<ChangeSet>();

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
  // The change sets the loaded changes were made in, read for their titles and sizes: one small read
  // each, never collapse=sets, which collapses the whole set and would hide this object's other changes,
  // and again after every reload, so an undo marks its set at once.
  const setIds = [...new Set((current?.changes ?? []).flatMap((c) => (c.change_set ? [c.change_set] : [])))].join(',');
  useEffect(() => {
    if (!setIds) return;
    let live = true;
    void Promise.all(setIds.split(',').map((id) => changeSetSummary(Number(id)).catch(() => undefined))).then((found) => {
      if (live) setSets(new Map(found.flatMap((s): [number, ChangeSet][] => (s ? [[s.id, s]] : []))));
    });
    return () => {
      live = false;
    };
  }, [setIds, tick, version]);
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
  else if (!current.changes.length) {
    // Nothing a person presses here makes a change: an edit of the object does, so the empty state names no step.
    body = (
      <EmptyState className="sm" icon="hist" title="No changes yet">
        Each change shows here with who made it, what it changed and a way to revert it.
      </EmptyState>
    );
  }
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
            set={c.change_set ? sets.get(c.change_set) : undefined}
            onUndoSet={setUndoing}
            onReverted={(renamedTo) => {
              setTick((t) => t + 1);
              onReverted?.(renamedTo);
            }}
          />
        ))}
        {current.next && (
          <div className="rg-more">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void more()}>Load more</Button>
            {current.more !== undefined && <span className="field-err">Could not load more changes.</span>}
          </div>
        )}
      </>
    );
  }
  return (
    <>
      <Card className="rg-changes">
        {title && <CardHeader title={title}><a className="rg-all" href={historyHref()}>All changes</a></CardHeader>}
        {body}
      </Card>
      {undoing && (
        <UndoSetDialog id={undoing.id} title={undoing.title} onClose={() => setUndoing(undefined)}
          onUndone={(res) => {
            setUndoing(undefined);
            setTick((t) => t + 1);
            onReverted?.(renamedBack(res, kind, name));
          }} />
      )}
    </>
  );
}
