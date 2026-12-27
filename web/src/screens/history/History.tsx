// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > History: every change to the project's objects, newest first, each change set once under
// its title (collapse=sets). Each entry reads who and when, its note, then its change. A set opens to every
// object's change in sentences and undoes in one step; a change made alone reads as its sentences and reverts in
// one step, after the server's dry run says what the revert writes. Changes made alone, side by side, by one actor
// on one behalf with one note in one minute show who and the note once, then each change with its own Revert. The
// rows reuse the registry's change rows (.rg .chg).
import { type ReactElement, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { Change, ChangeList, ChangeSet, ChangeSetDetail } from '../../api/types';
import { type BulkResult, getChangeSet, historyHref, howMany, NO_UNDO_KINDS, setUndoable, undoable } from '../../lib/changeSets';
import { namesIn } from '../../lib/describeChange';
import { ago, count } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ReviewList } from '../../ui/BulkDrawer';
import { ChangeLine, nameBreaks } from '../../ui/ChangeLine';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import { Button, Card, EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { UndoSetDialog } from '../../ui/UndoSet';
import { Actor, Avatar, changeWords, entryWords } from '../registry/Changes';
import { RevertChangeDialog } from './RevertChange';

const PAGE = 50;

// The kinds with a page of their own: a change names its object as a link there.
const LINKED = new Set<string>(['operation', 'group', 'model', 'vendor', 'prompt', 'budget', 'experiment', 'dataset', 'judge', 'alert']);

function ObjectName({ kind, name }: { kind: string; name: string }) {
  return (
    <div className="hs-obj">
      <span className="hs-kind">{kind.replace(/_/g, ' ')}</span>{' '}
      {LINKED.has(kind)
        ? <EntityLink kind={kind as EntityKind} name={name}>{nameBreaks(name)}</EntityLink>
        : <code className="mono">{nameBreaks(name)}</code>}
    </div>
  );
}

// Who is who made a change or a set, on whose behalf, and when.
function Who({ c }: { c: Pick<Change, 'actor' | 'actor_kind' | 'on_behalf_of' | 'created_at'> }) {
  return (
    <>
      <span><Actor c={c} />{c.on_behalf_of && ` on behalf of ${c.on_behalf_of}`}</span>
      <span>{ago(c.created_at)}</span>
    </>
  );
}

// OneChange is a change made alone: who and when, its note, its object and its sentences. Revert opens the
// revert's review. A reader gets none, and neither does a change of a kind bobr never reverts (a key's, a secret's).
// bare is a change in a Block, whose who, when and note the block says once: it draws its object, its sentences and
// its Revert.
function OneChange({ c, bare, onReverted }: { c: Change; bare?: boolean; onReverted(): void }) {
  const session = useSession();
  const [reverting, setReverting] = useState(false);
  const lines = entryWords(c);
  const names = namesIn(c.before, c.after);
  const canRevert = can(session, editRole(c.kind)) && !NO_UNDO_KINDS.has(c.kind);
  return (
    <>
      <div className={bare ? 'hs-sub' : 'chg'}>
        {!bare && <Avatar c={c} />}
        <div>
          {!bare && <div className="meta"><Who c={c} /><span>version {c.version}</span></div>}
          {!bare && c.reason && <div className="why"><span>Note: </span>{c.reason}</div>}
          <ObjectName kind={c.kind} name={c.name} />
          {(lines.length ? lines : ['Saved again with no change to its settings.']).map((l, i) => <div key={i} className="what"><ChangeLine text={l} names={names} breaks /></div>)}
        </div>
        {canRevert && (
          <span className="rg-chg-acts">
            <Button size="xs" variant="ghost" icon="undo" onClick={() => setReverting(true)}>Revert</Button>
          </span>
        )}
      </div>
      {reverting && (
        <RevertChangeDialog c={c} onClose={() => setReverting(false)}
          onReverted={() => {
            setReverting(false);
            toast(`Reverted the change to the ${c.kind.replace(/_/g, ' ')} ${c.name}.`);
            onReverted();
          }} />
      )}
    </>
  );
}

// sameBlock: two changes made alone, side by side in the list, by the same actor on the same behalf with the same
// note in the same minute. The page draws them as one block; nothing in the data joins them.
const minute = (iso: string) => Math.floor(Date.parse(iso) / 60_000);
const sameBlock = (a: Change, b: Change): boolean =>
  a.actor === b.actor && (a.on_behalf_of ?? '') === (b.on_behalf_of ?? '') && (a.reason ?? '') === (b.reason ?? '')
  && minute(a.created_at) === minute(b.created_at);

type Row = { set: ChangeSet; c: Change } | { alone: Change[] };

// rowsOf groups the list: each set once, and each run of changes made alone that sameBlock joins. A set between two
// changes ends their run.
function rowsOf(shown: Change[], setOf: (c: Change) => ChangeSet | undefined): Row[] {
  const rows: Row[] = [];
  for (const c of shown) {
    const set = setOf(c);
    const last = rows.at(-1);
    if (set) rows.push({ set, c });
    else if (last && 'alone' in last && sameBlock(last.alone[0], c)) last.alone.push(c);
    else rows.push({ alone: [c] });
  }
  return rows;
}

// Block is a run of changes made alone that sameBlock joins: who, when and the note once, then each change with its
// object, its sentences and its own Revert. It has no Revert of its own.
function Block({ changes, onReverted }: { changes: Change[]; onReverted(): void }) {
  const c = changes[0];
  return (
    <div className="chg hs-block">
      <Avatar c={c} />
      <div>
        <div className="meta"><Who c={c} /><span>{howMany(changes.length, 'change')}</span></div>
        {c.reason && <div className="why"><span>Note: </span>{c.reason}</div>}
        {changes.map((x) => <OneChange key={x.id} c={x} bare onReverted={onReverted} />)}
      </div>
    </div>
  );
}

// SetEntry is one change set: who and when, how many changes, its note, then its title. Show changes reads
// the set and lists each object's change; Undo opens the undo's review. detail is the set when the
// caller has read it already; kind is the kind of the set's change the list shows.
function SetEntry({ set, kind, detail: read, open: opened = false, onUndone }: {
  set: ChangeSet; kind?: string; detail?: ChangeSetDetail; open?: boolean; onUndone(res: BulkResult): void;
}) {
  const session = useSession();
  const [open, setOpen] = useState(opened);
  const [detail, setDetail] = useState(read);
  const [error, setError] = useState<unknown>();
  const [undoing, setUndoing] = useState(false);
  useEffect(() => {
    if (!open || detail || error !== undefined) return;
    let live = true;
    getChangeSet(set.id).then((d) => live && setDetail(d), (e: unknown) => live && setError(e));
    return () => {
      live = false;
    };
  }, [open, detail, error, set.id]);
  // A set the server marks as never undone (no_undo: it holds a key's change, say) or already undone (undone_by)
  // shows no Undo. Until the set is read, the kind of the one change the list shows of it covers a server that
  // marks nothing; a set read in full is checked change by change.
  const canUndo = can(session, 'change') && setUndoable(set) && (detail ? undoable(detail.changes) : !NO_UNDO_KINDS.has(kind ?? ''));
  return (
    <>
      <div className="chg hs-set">
        <Avatar c={set} />
        <div>
          <div className="meta">
            <Who c={set} />
            <span>{howMany(set.size, 'change')}</span>
            {set.revert_of ? <a className="link hs-of" href={historyHref({ set: set.revert_of })}>Undoes change set {set.revert_of}</a> : null}
            {set.undone_by ? <a className="link hs-of" href={historyHref({ set: set.undone_by })}>Undone by change set {set.undone_by}</a> : null}
          </div>
          {set.note && <div className="why"><span>Note: </span>{set.note}</div>}
          <div className="what">{set.title}</div>
          {open && (error !== undefined
            ? <ErrorState className="hs-err" error={error} onRetry={() => setError(undefined)} />
            : detail && <ReviewList result={detail} describe={changeWords} />)}
        </div>
        <span className="rg-chg-acts">
          <Button size="xs" variant="ghost" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Hide changes' : 'Show changes'}</Button>
          {canUndo && <Button size="xs" icon="undo" onClick={() => setUndoing(true)}>Undo</Button>}
        </span>
      </div>
      {undoing && (
        <UndoSetDialog id={set.id} title={set.title} onClose={() => setUndoing(false)}
          onUndone={(res) => {
            setUndoing(false);
            // The kit's words for an undone set (ui/SetApplied.tsx).
            const undid = `Undid ${howMany(res.changes.length, 'change')}.`;
            toast(res.change_set ? `${undid} One entry in history.` : undid);
            onUndone(res);
          }} />
      )}
    </>
  );
}

interface Pages { changes: Change[]; sets: ChangeSet[]; next: string; error?: unknown; more?: unknown }

// AllChanges reads the project's changes with collapse=sets, fifty at a time. upstream keeps the changes
// bobr made by itself (actor kind system): the change list has no filter by who, so the page filters what
// it read.
function AllChanges({ upstream }: { upstream: boolean }) {
  const [pages, setPages] = useState<Pages>();
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    api.get<ChangeList>('/admin/v1/changes', { collapse: 'sets', limit: PAGE }).then(
      (l) => live && setPages({ changes: l.changes ?? [], sets: l.change_sets ?? [], next: l.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ changes: [], sets: [], next: '', error }),
    );
    return () => {
      live = false;
    };
  }, [tick]);

  // more adds the next page to the pages it was asked from; a reload while it loads (an undo) wins.
  const more = async () => {
    const from = pages;
    if (!from) return;
    setBusy(true);
    try {
      const l = await api.get<ChangeList>('/admin/v1/changes', { collapse: 'sets', limit: PAGE, cursor: from.next });
      setPages((p) => (p === from ? { changes: [...p.changes, ...(l.changes ?? [])], sets: [...p.sets, ...(l.change_sets ?? [])], next: l.next_cursor ?? '' } : p));
    } catch (e) {
      setPages((p) => (p === from ? { ...p, more: e } : p));
    } finally {
      setBusy(false);
    }
  };

  const filter = (
    <>
      <div className="hs-bar">
        <Segmented label="Whose changes" value={upstream ? 'upstream' : 'all'}
          options={[{ value: 'all', label: 'All changes' }, { value: 'upstream', label: 'Made by bobr' }]}
          onChange={(v) => navigate(historyHref(v === 'upstream' ? { actor: 'upstream' } : {}))} />
      </div>
      <p className="hs-lede">Every change to this project, newest first. Revert writes the old value back as a new change.</p>
    </>
  );
  if (!pages) return filter;
  if (pages.error !== undefined) return <>{filter}<ErrorState error={pages.error} onRetry={() => setTick((t) => t + 1)} /></>;
  const sets = new Map(pages.sets.map((s): [number, ChangeSet] => [s.id, s]));
  const setOf = (c: Change) => (c.change_set ? sets.get(c.change_set) : undefined);
  const shown = upstream ? pages.changes.filter((c) => (setOf(c) ?? c).actor_kind === 'system') : pages.changes;
  const failed = pages.more !== undefined && 'Could not load more changes.';
  // What an empty list says, and the one way on: to where a change is made, to the page that says what bobr
  // changes on its own, or to the older changes when bobr made none of those read so far.
  let empty: ReactElement;
  if (!upstream) {
    empty = (
      <EmptyState icon="hist" title="No changes yet" action={<Button href={href('operations')}>Open Operations</Button>}>
        A change to an operation, a model or any other object of this project lists here, with its revert.
      </EmptyState>
    );
  } else if (pages.next) {
    empty = (
      <EmptyState icon="hist" title={`bobr made none of the newest ${count(pages.changes.length)} changes`}
        action={<Button disabled={busy} onClick={() => void more()}>Load more</Button>}>
        {failed ? <span className="rg-err" role="alert">{failed}</span> : 'Older changes are not loaded yet.'}
      </EmptyState>
    );
  } else {
    empty = (
      <EmptyState icon="sync" title="bobr has changed nothing on its own yet" action={<Button href={href('upstream')}>Open Upstream changes</Button>}>
        What your rules let bobr apply by itself lists here, with its revert.
      </EmptyState>
    );
  }
  return (
    <>
      {filter}
      <Card className="hs-list">
        {shown.length === 0 && empty}
        {rowsOf(shown, setOf).map((r) => ('set' in r
          ? <SetEntry key={`set-${r.set.id}`} set={r.set} kind={r.c.kind} onUndone={() => setTick((t) => t + 1)} />
          : r.alone.length === 1
            ? <OneChange key={r.alone[0].id} c={r.alone[0]} onReverted={() => setTick((t) => t + 1)} />
            : <Block key={`block-${r.alone[0].id}`} changes={r.alone} onReverted={() => setTick((t) => t + 1)} />))}
        {/* An empty list offers Load more in its empty state. */}
        {pages.next && shown.length > 0 && (
          <div className="rg-more">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void more()}>Load more</Button>
            {failed && <span className="rg-err">{failed}</span>}
          </div>
        )}
      </Card>
    </>
  );
}

// OneSet is #/history?set=<id>: that set, opened. After an undo it opens the undo's own set.
function OneSet({ id }: { id: number }) {
  const d = useApi<ChangeSetDetail>(`/admin/v1/change-sets/${id}`);
  const all = <a className="link" href={historyHref()}>All changes</a>;
  if (d.error instanceof ApiError && d.error.status === 404) {
    return (
      <EmptyState icon="hist" title={`No change set ${id}`} action={<Button variant="primary" href={historyHref()}>All changes</Button>}>
        The link may be old, or the set may belong to another project.
      </EmptyState>
    );
  }
  const bar = <div className="hs-bar">{all}</div>;
  if (d.error !== undefined) return <>{bar}<ErrorState error={d.error} onRetry={d.reload} /></>;
  if (!d.data) return bar;
  return (
    <>
      {bar}
      <Card className="hs-list">
        <SetEntry set={d.data.change_set} detail={d.data} open
          onUndone={(res) => navigate(historyHref(res.change_set?.id ? { set: res.change_set.id } : {}))} />
      </Card>
    </>
  );
}

export function History({ query }: { query: URLSearchParams }): ReactElement {
  const set = Number(query.get('set') ?? '');
  return (
    <div className="rg hs">
      <SectionHeader tab="history" />
      <div className="scroll">
        <div className="content">
          {Number.isInteger(set) && set > 0
            ? <OneSet key={set} id={set} />
            : <AllChanges upstream={query.get('actor') === 'upstream'} />}
        </div>
      </div>
    </div>
  );
}
