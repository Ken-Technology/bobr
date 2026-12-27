// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Settings > History opens beside its list. ChangePeek is a change made alone: who made it, when and why,
// what it changed in sentences, then the fields it changed as they were before and after, and its Revert. SetPeek
// is a change set: the same facts, every object's change in sentences, the set it undoes or that undid it, and
// its Undo; a set the project does not have is said there. MissingPeek stands for a change the address names and
// the loaded pages do not hold. The parts a row of the list draws too (the object's name, who made the change)
// are here as well.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import type { Change, ChangeSet, ChangeSetDetail } from '../../api/types';
import { howMany, setUndoable, undoable } from '../../lib/changeSets';
import { namesIn } from '../../lib/describeChange';
import { ago, count, utcStamp } from '../../lib/format';
import { specKey } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { ReviewList } from '../../ui/BulkDrawer';
import { ChangeLine, nameBreaks } from '../../ui/ChangeLine';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import { Section } from '../../ui/form';
import { Button, EmptyState, ErrorState } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { KeyValues, ValueRows } from '../../ui/ValueRows';
import { Actor, Avatar, changeWords, entryWords } from '../registry/Changes';

// kindWords is a kind as a person reads it: "prompt labels".
export const kindWords = (kind: string) => kind.replace(/_/g, ' ');

// linesOf are a change's sentences; a save that changed nothing still says so.
export const linesOf = (c: Change): string[] => {
  const lines = entryWords(c);
  return lines.length ? lines : ['Saved again with no change to its settings.'];
};

// The kinds with a page of their own: a change names its object as a link there.
const LINKED = new Set<string>(['operation', 'group', 'model', 'vendor', 'prompt', 'budget', 'experiment', 'dataset', 'judge', 'alert', 'family']);

// ObjectName is a change's object: its kind in grey, then its name, a link when the kind has a page. A row of the
// list cuts it to one line, its tooltip holding all of it; with breaks (the peek) a long name wraps at its parts.
export function ObjectName({ kind, name, breaks }: { kind: string; name: string; breaks?: boolean }): ReactElement {
  const shown = breaks ? nameBreaks(name) : name;
  return (
    <span className="hs-obj" title={`${kindWords(kind)} ${name}`}>
      <span className="hs-kind">{kindWords(kind)}</span>{' '}
      {LINKED.has(kind)
        ? <EntityLink kind={kind as EntityKind} name={name} preview={false}>{shown}</EntityLink>
        : <span className="mono">{shown}</span>}
    </span>
  );
}

// By is who made a change or a set, and on whose behalf: the actor's badge (a person's initials, a key's or
// bobr's glyph, named by its title), then the name. bobr's catalog links to Settings > Upstream changes.
export function By({ c }: { c: Pick<Change, 'actor' | 'actor_kind' | 'on_behalf_of'> }): ReactElement {
  return (
    <span className="hs-by" title={c.on_behalf_of ? `${c.actor} on behalf of ${c.on_behalf_of}` : undefined}>
      <Avatar c={c} />
      <span><Actor c={c} />{c.on_behalf_of && ` on behalf of ${c.on_behalf_of}`}</span>
    </span>
  );
}

// copyLink puts the page's address, which holds the open row, on the clipboard and says so.
function copyLink() {
  const failed = () => toast({ message: 'Could not copy the link. Copy it from the address bar.', tone: 'fail' });
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  if (!clipboard?.writeText) failed();
  else clipboard.writeText(location.href).then(() => toast('Copied the link to this change.'), failed);
}

interface Moves { position?: string; onPrev?(): void; onNext?(): void; onClose(): void }

// sides are the fields a change changed, as they were before and after: the keys of the object whose values
// differ. An object the change created has no before, and one it deleted no after.
function sides(before: unknown, after: unknown): { before: unknown; after: unknown } {
  const isObject = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
  if (!isObject(before) || !isObject(after)) return { before, after };
  const keys = [...new Set([...Object.keys(before), ...Object.keys(after)])].filter((k) => specKey(before[k]) !== specKey(after[k]));
  const pick = (o: Record<string, unknown>) => Object.fromEntries(keys.filter((k) => k in o).map((k) => [k, o[k]]));
  return { before: pick(before), after: pick(after) };
}
const gone = (v: unknown) => v === null || v === undefined;
const empty = (v: unknown) => gone(v) || (typeof v === 'object' && Object.keys(v as object).length === 0);

export function ChangePeek({ c, onRevert, ...moves }: { c: Change; onRevert?(): void } & Moves): ReactElement {
  const names = namesIn(c.before, c.after);
  const side = sides(c.before, c.after);
  const facts: [string, ReactNode][] = [
    ['Object', <ObjectName kind={c.kind} name={c.name} breaks />],
    ['Made by', <By c={c} />],
    ['When', `${utcStamp(c.created_at, true)} UTC`],
    ['Version', count(c.version)],
    ...(c.reason ? [['Note', c.reason] as [string, ReactNode]] : []),
  ];
  return (
    <Peek {...moves} className="hs-peek" title={<>{kindWords(c.kind)} {c.name}</>} status={<StatusMark tone="ok" label="Applied" />}
      meta={ago(c.created_at)} onCopyLink={copyLink}
      actions={onRevert && <Button size="sm" onClick={onRevert}>Revert</Button>}>
      <KeyValues plain rows={facts} aria-label="About this change" />
      <Section title="What changed">
        <ul className="hs-lines" aria-label="What changed">
          {linesOf(c).map((l, i) => <li key={i}><ChangeLine text={l} names={names} breaks /></li>)}
        </ul>
      </Section>
      <Section title="Before">
        {gone(c.before) ? <p className="hs-muted">It did not exist: this change created it.</p>
          : empty(side.before) ? <p className="hs-muted">The changed fields were not set.</p> : <ValueRows value={side.before} />}
      </Section>
      <Section title="After">
        {gone(c.after) ? <p className="hs-muted">It is gone: this change deleted it.</p>
          : empty(side.after) ? <p className="hs-muted">The changed fields are not set.</p> : <ValueRows value={side.after} />}
      </Section>
    </Peek>
  );
}

// SetPeek reads the set and lists each object's change. set is the list's copy, so the bar has its title while
// the changes load. Undo is offered once the set is read: to who may change, for a set the server undoes (not one
// that holds a key's change, not one already undone).
export function SetPeek({ id, set: listed, listHref, onUndo, ...moves }: {
  id: number; set?: ChangeSet; listHref: string; onUndo(set: ChangeSet): void;
} & Moves): ReactElement {
  const session = useSession();
  const d = useApi<ChangeSetDetail>(`/admin/v1/change-sets/${id}`);
  // A set the project does not have is said in the same panel: one that closed and opened again would move the focus.
  const missing = d.error instanceof ApiError && d.error.status === 404;
  const set = missing ? undefined : d.data?.change_set ?? listed;
  const canUndo = !!d.data && can(session, 'change') && setUndoable(d.data.change_set) && undoable(d.data.changes);
  const facts: [string, ReactNode][] = set ? [
    ['Made by', <By c={set} />],
    ['When', `${utcStamp(set.created_at, true)} UTC`],
    ['Changes', howMany(set.size, 'change')],
    ...(set.note ? [['Note', set.note] as [string, ReactNode]] : []),
    ...(set.revert_of ? [['Undoes', <a className="link" href={`#/history?set=${set.revert_of}`}>Change set {set.revert_of}</a>] as [string, ReactNode]] : []),
    ...(set.undone_by ? [['Undone by', <a className="link" href={`#/history?set=${set.undone_by}`}>Change set {set.undone_by}</a>] as [string, ReactNode]] : []),
  ] : [];
  return (
    <Peek {...(missing ? { onClose: moves.onClose } : moves)} className="hs-peek" title={set?.title ?? `Change set ${id}`}
      status={set && (set.undone_by ? <StatusMark tone="off" label="Undone" /> : <StatusMark tone="ok" label="Applied" />)}
      meta={set && ago(set.created_at)} onCopyLink={missing ? undefined : copyLink} aria-busy={!d.data && d.error === undefined ? true : undefined}
      actions={canUndo && set && <Button size="sm" onClick={() => onUndo(set)}>Undo</Button>}>
      {set && <KeyValues plain rows={facts} aria-label="About this change set" />}
      {missing ? <Missing what={`change set ${id}`} listHref={listHref} />
        : d.error !== undefined ? <ErrorState error={d.error} onRetry={d.reload} /> : d.data && <ReviewList result={d.data} describe={changeWords} />}
    </Peek>
  );
}

// Missing says the project has no such set or change, or that a change is older than the pages loaded so far
// (more loads the next one): the kit's empty state, with its one action.
function Missing({ what, listHref, more, busy }: { what: string; listHref: string; more?(): void; busy?: boolean }): ReactElement {
  const title = what.charAt(0).toUpperCase() + what.slice(1);
  return more ? (
    <EmptyState icon="hist" title={`${title} is not loaded yet`} action={<Button held={busy} onClick={more}>Load more</Button>}>
      It is older than the changes the list has read so far.
    </EmptyState>
  ) : (
    <EmptyState icon="hist" title={`No ${what}`} action={<Button variant="primary" href={listHref}>All changes</Button>}>
      The link may be old, or the {what.startsWith('change set') ? 'set' : 'change'} may belong to another project.
    </EmptyState>
  );
}

// MissingPeek is the peek of a change the pages loaded so far do not hold.
export function MissingPeek({ what, listHref, more, busy, onClose }: { what: string; listHref: string; more?(): void; busy?: boolean; onClose(): void }): ReactElement {
  return (
    <Peek className="hs-peek" title={what.charAt(0).toUpperCase() + what.slice(1)} onClose={onClose}>
      <Missing what={what} listHref={listHref} more={more} busy={busy} />
    </Peek>
  );
}
