// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > History: every change to the project's objects, newest first, under the day it was made. It is built
// the way a list page is built: a Toolbar (whose changes, the search, Add filter, then columns and row height), a
// ListBody for the loading, failed, empty and filtered states and the count, and the shared table with one row a
// change. A change set is one row under its title (collapse=sets). A row opens beside the list (ChangePeek.tsx):
// a change with the diff of its fields and its Revert, a set with every object's change and its Undo. Revert and
// Undo are also at the row's end, so neither needs the peek.
//
// The address holds all of it: #/history?actor=upstream keeps what bobr changed by itself, ?kind=model one kind,
// ?q= the search, ?set=12 and ?change=150 the row open beside the list. The server pages the list and filters it
// by kind; it has no filter by who or by words, so those two narrow the changes loaded so far, and the page says
// so when they leave none of them.
import { type ReactElement, useEffect, useMemo, useState } from 'react';
import { api } from '../../api/client';
import type { Change, ChangeList, ChangeSet } from '../../api/types';
import { type BulkResult, howMany, NO_UNDO_KINDS, setUndoable } from '../../lib/changeSets';
import { count, utcTime } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate, parseHash, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ChangeLine } from '../../ui/ChangeLine';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { SearchField, SEARCH_FORMS } from '../../ui/SearchField';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { UndoSetDialog } from '../../ui/UndoSet';
import { entryNames } from '../registry/Changes';
import { useMedia } from '../registry/useMedia';
import { dayOf } from '../traces/list';
import { ActionMark, By, ChangePeek, kindWords, linesOf, MissingPeek, ObjectName, SetPeek } from './ChangePeek';
import { RevertChangeDialog } from './RevertChange';

const PAGE = 50;

// Entry is one row: a change made alone, or a change set, which the list answers as its newest change (c).
export interface Entry { key: string; c: Change; set?: ChangeSet }

// KINDS are the kinds a change has (the API's Kind), in the order Add filter lists them.
const KINDS = [
  'operation', 'group', 'model', 'vendor', 'override', 'prompt', 'prompt_labels', 'experiment', 'budget', 'alert', 'rate_limit', 'family',
  'catalog_source', 'settings', 'key', 'secret', 'tenant_key', 'pick', 'rubric', 'judge', 'judge_status', 'suite', 'dataset', 'cache', 'origin',
  'capacity', 'hold', 'bills', 'trace_deletion', 'tenant_deletion',
];

// who is the change or the set that says who made the row, when and why.
const who = (e: Entry) => e.set ?? e.c;
const noteOf = (e: Entry) => (e.set ? e.set.note : e.c.reason) || '';
const plain = (line: string) => line.replace(/`/g, '');

// FIELDS is what Add filter offers. One exact kind is in the address as ?kind=model and goes to the server, which
// looks through every change; any other form (a kind left out, two kinds) narrows the changes loaded.
const FIELDS: ListField<Entry>[] = [
  { key: 'kind', label: 'Kind', values: KINDS, words: Object.fromEntries(KINDS.map((k) => [k, kindWords(k)])), negatable: true, many: true, get: (e) => e.c.kind },
];
// entryText is what the plain words of the search look in: the object, who made the change, its note and what it says.
const entryText = (e: Entry) => (e.set
  ? [e.set.title, e.set.note, e.set.actor, e.set.on_behalf_of]
  : [e.c.name, kindWords(e.c.kind), e.c.actor, e.c.on_behalf_of, e.c.reason, ...linesOf(e.c).map(plain)]);
const NOUN = ['change', 'changes'] as const;
const KEEP = ['actor', 'set', 'change'];

// The widths under which the list leaves a column out, so it never scrolls sideways: the note under 1176px, and who
// made the change under 900px. The opened change says both.
const NO_NOTE = '(max-width: 1175px)';
const NO_BY = '(max-width: 899px)';

interface Pages { changes: Change[]; sets: ChangeSet[]; next: string; error?: unknown; more?: unknown }

// hrefWith is the list's address as it is now, with open the row beside it (none closes the peek). It reads the
// address itself, not the last draw's: the press that opens a row also settles a search still being typed.
function hrefWith(open: { set?: number; change?: number } = {}): string {
  const q = new URLSearchParams(parseHash(window.location.hash).query);
  q.delete('set');
  q.delete('change');
  if (open.set) q.set('set', String(open.set));
  if (open.change) q.set('change', String(open.change));
  const s = q.toString();
  return href('history') + (s ? `?${s}` : '');
}
const entryHref = (e: Entry) => hrefWith(e.set ? { set: e.set.id } : { change: e.c.id });
const idOf = (v: string | null) => {
  const n = Number(v ?? '');
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

export function History({ query }: { query: URLSearchParams }): ReactElement {
  const session = useSession();
  const upstream = query.get('actor') === 'upstream';
  const kind = KINDS.includes(query.get('kind') ?? '') ? query.get('kind')! : undefined;
  const openSet = idOf(query.get('set'));
  const openChange = openSet ? undefined : idOf(query.get('change'));
  const [density, setDensity] = useDensity('history');
  // A phone draws its own row, so nothing is left out by width for it.
  const phone = usePhone();
  const noNote = useMedia(NO_NOTE) && !phone;
  const noBy = useMedia(NO_BY) && !phone;

  // The pages: fifty changes at a time, each set once. A new kind, or a write, reads from the first page again.
  const [pages, setPages] = useState<Pages>();
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const ask = useMemo(() => ({ collapse: 'sets', limit: PAGE, ...(kind ? { kind } : {}) }), [kind]);
  useEffect(() => {
    let live = true;
    api.get<ChangeList>('/admin/v1/changes', ask).then(
      (l) => live && setPages({ changes: l.changes ?? [], sets: l.change_sets ?? [], next: l.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ changes: [], sets: [], next: '', error }),
    );
    return () => {
      live = false;
    };
  }, [tick, ask]);
  const reload = () => setTick((t) => t + 1);
  // more adds the next page to the pages it was asked from; a reload while it loads (an undo) wins.
  const more = async () => {
    const from = pages;
    if (!from || busy) return;
    setBusy(true);
    try {
      const l = await api.get<ChangeList>('/admin/v1/changes', { ...ask, cursor: from.next });
      setPages((p) => (p === from ? { changes: [...p.changes, ...(l.changes ?? [])], sets: [...p.sets, ...(l.change_sets ?? [])], next: l.next_cursor ?? '' } : p));
    } catch (e) {
      setPages((p) => (p === from ? { ...p, more: e } : p));
    } finally {
      setBusy(false);
    }
  };

  // The rows: each change, a set once. "Made by bobr" keeps the ones whose actor is bobr itself (actor kind system).
  const loaded = useMemo(() => {
    if (!pages || pages.error !== undefined) return undefined;
    const sets = new Map(pages.sets.map((s): [number, ChangeSet] => [s.id, s]));
    const all = pages.changes.map((c): Entry => {
      const set = c.change_set ? sets.get(c.change_set) : undefined;
      return set ? { key: `set-${set.id}`, c, set } : { key: `c-${c.id}`, c };
    });
    return upstream ? all.filter((e) => who(e).actor_kind === 'system') : all;
  }, [pages, upstream]);
  const tools = useListTools<Entry>({ path: 'history', rows: loaded, fields: FIELDS, text: entryText, noun: NOUN, keep: KEEP });
  const shown = tools.rows;

  // Revert and Undo, from a row's end or from the peek. After either the list is read again and a toast says so; an
  // undo then opens its own set beside the list.
  const [reverting, setReverting] = useState<Change>();
  const [undoing, setUndoing] = useState<ChangeSet>();
  const canRevert = (c: Change) => can(session, editRole(c.kind)) && !NO_UNDO_KINDS.has(c.kind);
  // Until a set is read, the kind of the one change the list shows of it covers a server that marks nothing.
  const canUndo = (set: ChangeSet, shownKind?: string) => can(session, 'change') && setUndoable(set) && !NO_UNDO_KINDS.has(shownKind ?? '');
  const undone = (res: BulkResult) => {
    setUndoing(undefined);
    // The kit's words for an undone set (ui/SetApplied.tsx).
    const undid = `Undid ${howMany(res.changes.length, 'change')}.`;
    toast(res.change_set ? `${undid} One entry in history.` : undid);
    reload();
    if (res.change_set?.id) navigate(hrefWith({ set: res.change_set.id }));
  };

  // The row open beside the list.
  const openKey = openSet ? `set-${openSet}` : openChange ? `c-${openChange}` : undefined;
  const now = new Date();
  const columns: Column<Entry>[] = [
    // The kind of change, as its icon. The column is as narrow as that, so its header is for a screen reader and the
    // columns menu. The widths are the table's layout (history.css): the change has none, so it takes what is left.
    // The icon's column takes its width there too, the one the kit's list gives a leading icon: a narrower one of
    // its own would push the icon into the sentence. The other columns are as narrow as what they hold reads at, so
    // most sentences keep to one line at 1280px.
    { key: 'state', header: <span className="sr">Action</span>, label: 'Action', icon: true, keep: true, hideable: false,
      cell: (e) => <ActionMark c={e.c} set={e.set} /> },
    // What changed: a set's title, or a change's first sentence on one line, its tooltip holding all of it. The
    // sentence draws the objects it names in the text face, of every kind (entryNames), and links none: the row itself
    // is the link. Any other part in backticks (an id, a value, a field) is in the code font. Beside an open change the
    // object's and the maker's columns are gone, so the table's second line (twoLine, under) names both, the maker
    // after "by": a name alone after an object read as a second object.
    { key: 'change', header: 'Change', keep: true, hideable: false, maxWidth: 'none',
      cell: (e) => {
        const first = e.set ? e.set.title : linesOf(e.c)[0];
        return <span className="hs-line" title={plain(first)}>{e.set ? first : <ChangeLine text={first} names={entryNames(e.c)} links={false} />}</span>;
      },
      under: (e) => `${e.set ? howMany(e.set.size, 'change') : `${kindWords(e.c.kind)} ${e.c.name}`} · by ${who(e).actor}`,
      after: (e) => {
        const rest = e.set ? 0 : linesOf(e.c).length - 1;
        return rest > 0 ? <Chip size="sm" title={`${howMany(rest, 'more change')} in this save`}>+{count(rest)}</Chip> : null;
      } },
    { key: 'object', header: 'Object', width: '17%', phone: 'line', phoneLabel: false,
      cell: (e) => (e.set ? <span className="hs-muted">{howMany(e.set.size, 'change')}</span> : <ObjectName kind={e.c.kind} name={e.c.name} />) },
    { key: 'by', header: 'Made by', width: noNote ? '150px' : '198px', phone: 'line', phoneLabel: false, cell: (e) => <By c={who(e)} short /> },
    { key: 'note', header: 'Note', width: '10%', phone: 'hide', maxWidth: 'none', cell: (e) => noteOf(e) },
    { key: 'when', header: <span>Time<span className="pk-hide"> (UTC)</span></span>, label: 'Time', align: 'right', keep: true, width: '88px', phone: 'end', phoneLabel: false,
      cell: (e) => <span className="hs-when">{utcTime(who(e).created_at, false)}</span> },
    { key: 'act', header: '', label: 'Revert', hideable: false, align: 'right', width: '92px', phone: 'hide',
      cell: (e) => (e.set
        ? canUndo(e.set, e.c.kind) && <Button size="xs" icon="undo" onClick={() => setUndoing(e.set)}>Undo</Button>
        : canRevert(e.c) && <Button size="xs" variant="ghost" icon="undo" onClick={() => setReverting(e.c)}>Revert</Button>) },
  ];
  const cols = useColumns('history', columns.filter((c) => !(c.key === 'note' && noNote) && !(c.key === 'by' && noBy)));

  // No summary line beside an open change: the one part it named, whose changes, stays in the row as a select.
  const toolbar = (
    <Toolbar label="History" filters={upstream ? 1 : 0} onClear={() => navigate(href('history'))} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
      <Segmented className="pk-hide" label="Whose changes" value={upstream ? 'upstream' : 'all'}
        options={[{ value: 'all', label: 'All changes' }, { value: 'upstream', label: 'Made by bobr', title: 'What bobr changed by itself, under the upstream rules' }]}
        onChange={(v) => {
          const q = new URLSearchParams(parseHash(window.location.hash).query);
          if (v === 'upstream') q.set('actor', 'upstream');
          else q.delete('actor');
          const s = q.toString();
          navigate(href('history') + (s ? `?${s}` : ''));
        }} />
      {/* The help names the forms the one field takes: a kind, and a kind left out. */}
      <SearchField {...tools.search} placeholder="Search changes" help={[SEARCH_FORMS.exact, SEARCH_FORMS.not]} />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  );

  // The open row's place among the shown rows gives the peek its position and its neighbours;
  // a set the filter leaves out, or one on a later page, still opens, with neither. Opening is a step of the
  // history; Previous and Next replace the address, so one Back leaves the peek.
  const at = openKey ? shown.findIndex((e) => e.key === openKey) : -1;
  const open = at >= 0 ? shown[at] : loaded?.find((e) => e.key === openKey);
  const close = () => navigate(hrefWith());
  const moves = {
    position: at < 0 ? undefined : `${count(at + 1)} of ${count(shown.length)}`,
    onPrev: at > 0 ? () => replaceHash(entryHref(shown[at - 1])) : undefined,
    onNext: at >= 0 && at < shown.length - 1 ? () => replaceHash(entryHref(shown[at + 1])) : undefined,
    onClose: close,
  };
  let peek: ReactElement | undefined;
  if (openSet) {
    peek = (
      <SetPeek key={openSet} id={openSet} set={open?.set} {...moves} listHref={hrefWith()} onUndo={setUndoing} />
    );
  } else if (openChange && open) {
    peek = <ChangePeek key={openChange} c={open.c} {...moves} onRevert={canRevert(open.c) ? () => setReverting(open.c) : undefined} />;
  } else if (openChange && loaded) {
    // A change is read with the list: one the pages loaded do not hold cannot be shown yet.
    peek = <MissingPeek what={`change ${openChange}`} listHref={hrefWith()} more={pages?.next ? () => void more() : undefined} busy={busy} onClose={close} />;
  }

  // Nothing to show. While older changes are still unread the page says how far it looked and loads the next page
  // from there, and says so there when that page did not come. With every change read: bobr changed nothing by
  // itself (the page of its rules is the way on), or the project has no change yet.
  const older = shown.length === 0 && !!pages?.next;
  const newest = count(pages?.changes.length ?? 0);
  let none: ListEmpty;
  if (older) {
    none = {
      icon: tools.filtered ? 'filter' : 'hist',
      title: tools.filtered ? `None of the newest ${newest} changes match` : `bobr made none of the newest ${newest} changes`,
      body: pages?.more !== undefined ? <div className="dlg-err" role="alert">Could not load more changes.</div> : 'Older changes are not loaded yet.',
      action: <Button held={busy} onClick={() => void more()}>Search older rows</Button>,
      // Clearing the filters keeps whose changes the list shows: the switch is the list's scope, no filter.
      link: tools.filtered ? { label: 'Clear filters', href: tools.clearHref } : undefined,
    };
  } else if (upstream) {
    none = {
      icon: 'sync', title: 'bobr has changed nothing on its own yet',
      body: 'What your rules let bobr apply by itself lists here, with its revert.',
      action: <Button href={href('upstream')}>Open Upstream changes</Button>,
    };
  } else {
    none = {
      icon: 'hist', title: 'No changes yet',
      body: 'A change to an operation, a model or any other object of this project lists here, with its revert.',
      action: <Button href={href('operations')}>Open Operations</Button>,
    };
  }
  // A later page that failed is said in the footer under the rows, or in the empty state when there is none.
  const failed = pages?.error ?? (older ? undefined : pages?.more);

  return (
    <div className="hs">
      <SectionHeader tab="history" />
      <PeekLayout toolbar={toolbar} peek={peek}>
        <ListBody label="Changes" density={density} loading={!pages} error={failed} onRetry={pages?.error !== undefined ? reload : () => void more()}
          count={shown.length} noun={['change', 'changes']} filtered={tools.filtered && !older} onClear={tools.clear}
          empty={none} onMore={pages?.next && pages.more === undefined ? () => void more() : undefined} busy={busy}>
          <DataTable label="Changes" rows={shown} columns={cols.columns} rowKey={(e) => e.key} stickyHeader twoLine density={density}
            groupBy={(e) => dayOf(who(e).created_at, now)} activeKey={at >= 0 ? openKey : undefined}
            rowHref={entryHref} onRowClick={(e) => navigate(entryHref(e))}
            // A set an undo undid is the kit's dimmed row: its mark, the slash, keeps its color.
            rowClass={(e) => (e.set?.undone_by ? 'dtbl-dim' : undefined)} />
        </ListBody>
      </PeekLayout>
      {reverting && (
        <RevertChangeDialog c={reverting} onClose={() => setReverting(undefined)}
          onReverted={() => {
            setReverting(undefined);
            reload();
          }} />
      )}
      {undoing && <UndoSetDialog id={undoing.id} title={undoing.title} onClose={() => setUndoing(undefined)} onUndone={undone} />}
    </div>
  );
}
