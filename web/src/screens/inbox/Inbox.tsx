// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The inbox, #/inbox: what needs a decision (open), what bobr applied by itself (auto_applied) and what a person
// dismissed, each a tab of the header; the toolbar's switch shows one group and Add filter one kind, all three kept
// in the address (a phone has both in its Filters sheet, InboxBar.tsx); rows select, then apply or dismiss in bulk
// from the bar docked at the list's foot. What an action did is said in a toast.
// It is built the way a list page is built, from the kit's parts: SectionHeader with its tabs, Toolbar, BulkBar,
// ListBody (the skeleton, the error, the empty states, the count and Load more) and DataTable, edge to edge.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { revertChangeSet } from '../../lib/changeSets';
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type BulkAction, BulkBar } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { parseTerm, splitTerms } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button, Segmented, Tabs } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { StatusIcon } from '../../ui/StatusIcon';
import { actOn } from './ActAction';
import { dismissedText, dismissItems, firstWrite, ItemActions, notDone, notifyToast } from './actions';
import { ApplyDrawer } from './BulkApply';
import { INBOX, useReloadInbox } from './count';
import { InboxBar } from './InboxBar';
import { failingWord, ItemDetails, itemStatus } from './ItemDetails';
import { inboxHref, openHref, openLabel, reviewQueueHref } from './links';
import { Sentence } from './Sentence';
import { Source, sourceOf } from './Source';
import {
  andList, GROUP_LABEL, GROUPS, type InboxActManyResult, type InboxGroup, type InboxItem, type InboxList, type InboxState, KIND_GROUP,
  KIND_WORDS, KINDS, STATES,
} from './types';

const LIMIT = 200;
const stateOf = (v: string | null): InboxState => (v === 'auto_applied' || v === 'dismissed' ? v : 'open');
const groupOf = (v: string | null): InboxGroup | undefined => GROUPS.find((g) => g === v);
// kindOf is the address's kind when the app knows it and it belongs to the group shown: any other is ignored, and
// not sent to the server.
const kindOf = (v: string | null, g?: InboxGroup): string | undefined =>
  (v && KINDS.includes(v) && (!g || KIND_GROUP[v] === g) ? v : undefined);
const things = (n: number) => (n === 1 ? '1 thing needs' : `${count(n)} things need`);
const NO_APPLY = 'None of the selected items has an action Apply can take here: open each one, or dismiss them.';
// BUSY is why the bar's buttons wait while a dismiss or a restore is being sent.
const BUSY = 'The last change is still being sent.';
const restoredText = (n: number) => (n === 1 ? 'Restored 1 item.' : `Restored ${count(n)} items.`);
// notChanged is what a refused dismiss or restore of n items did not do, for notDone: "The item was not dismissed",
// "The 3 items were not restored".
const notChanged = (n: number, undo: boolean) =>
  `${n === 1 ? 'The item was' : `The ${count(n)} items were`} not ${undo ? 'restored' : 'dismissed'}`;
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const NO_IDS = new Set<string>();
// NO_PICK leaves every row out of the selection: the rows of the last list, in view while the next one is read.
const NO_PICK = () => false;
// FOCUSABLE is what in a row takes the focus: its box, else its first link or button.
const FOCUSABLE = 'a[href],button:not(:disabled),input:not(:disabled)';

// STORED_CAP is the most stored items one list reads (storedCap in internal/inbox/list.go).
const STORED_CAP = 1000;
// cutText says the list's stored read stopped at its cap.
const cutText = (kind?: string) => (kind
  ? `The list holds the newest ${count(STORED_CAP)} stored items of this kind, so older ones are left out.`
  : `The list holds the newest ${count(STORED_CAP)} stored items, so older ones are left out. Pick a kind to list more of one kind.`);

const LEDE: Record<Exclude<InboxState, 'open'>, string> = {
  auto_applied: 'What bobr applied by itself under your rules, newest first. Each one can be undone. The number on the tab counts the last 7 days.',
  dismissed: 'Restore an item to see it under Needs you again while its cause lasts.',
};

// STORED are the kinds bobr stores when it detects them. One bobr dismissed itself (no resolved_by), such as a price
// change a newer one replaced, no longer applies, and the server refuses to restore it.
const STORED = new Set<string>(['price_change', 'new_version', 'new_model', 'limits_change']);
const byBobr = (it: InboxItem) => it.state === 'dismissed' && !it.resolved_by && STORED.has(it.kind);
const canPick = (it: InboxItem) => !byBobr(it);

// Unrouted is the line under Needs you's list about what the inbox leaves in the review queue: the unmatched ids no
// route sends, and the prices a catalog source held at offers no model of the project uses.
function Unrouted({ ids, prices }: { ids: number; prices: number }) {
  const parts: string[] = [];
  if (ids === 1) parts.push('1 model id at your vendors matches no catalog model');
  else if (ids > 1) parts.push(`${count(ids)} model ids at your vendors match no catalog model`);
  if (prices === 1) parts.push('1 catalog price is held back');
  else if (prices > 1) parts.push(`${count(prices)} catalog prices are held back`);
  const wait = ids + prices === 1 ? 'it, so it waits' : 'them, so they wait';
  return (
    <p className="ib-unrouted">
      {parts.join(', and ')}. Nothing of yours uses {wait} in the <a className="link" href={reviewQueueHref()}>review queue</a>.
    </p>
  );
}

// EMPTY is what each tab says when it holds nothing: an icon, a title, one sentence and one way on, the page's one
// filled button. The first two lead to the rules, so the header's Rules is not drawn beside them (headerRules).
const EMPTY: Record<InboxState, ListEmpty> = {
  open: {
    icon: 'check-circle', title: 'All caught up',
    body: 'Nothing needs a decision now: bobr lists here what changed outside it and what needs one.',
    action: <Button variant="primary" href={href('upstream')}>See the rules</Button>,
  },
  auto_applied: {
    icon: 'sync', title: 'bobr has applied nothing by itself',
    body: 'A change your rules let bobr apply by itself is listed here, with its undo.',
    action: <Button variant="primary" href={href('upstream')}>Set the rules</Button>,
  },
  dismissed: {
    icon: 'inbox', title: 'Nothing dismissed',
    body: 'An item you dismiss moves here, and Restore puts it back under Needs you while its cause lasts.',
    action: <Button variant="primary" href={inboxHref({})}>Back to Needs you</Button>,
  },
};

// furtherText says that no item loaded so far (n of them) is of the group shown, while the tab holds more to load.
const furtherText = (n: number) => `${n === 1 ? 'The 1 item loaded so far is not'
  : n > 1 ? `None of the ${count(n)} items loaded so far is` : 'Nothing loaded so far is'} in this group, and the tab holds more.`;

// More is the pages Load more appended to the first one, of the answer they follow.
interface More { of: InboxList; items: InboxItem[]; cursor: string }

export function Inbox({ query }: { query: URLSearchParams }) {
  const state = stateOf(query.get('state'));
  const group = groupOf(query.get('group'));
  const kind = kindOf(query.get('kind'), group);
  const canChange = can(useSession(), 'change');
  const page = useApi<InboxList>(INBOX, { state, limit: LIMIT, kind });
  const reloadCount = useReloadInbox();
  const [more, setMore] = useState<More>();
  const [selected, setSelected] = useState<Set<string>>(NO_IDS);
  const [busy, setBusy] = useState(false);
  const [reading, setReading] = useState(false); // Load more's request runs
  const [applying, setApplying] = useState<InboxItem[]>(); // the ticked items the Apply drawer is open on
  // gone are the items a change here took out of this tab, hidden until the list is read again.
  const [gone, setGone] = useState<Set<string>>(NO_IDS);

  useEffect(() => setSelected(NO_IDS), [state, group, kind]);
  useEffect(() => setGone(NO_IDS), [page.data]);
  // The tabs keep the counts they have while another tab's list is read.
  const [lastCounts, setLastCounts] = useState<InboxList['counts']>();
  useEffect(() => {
    if (page.data) setLastCounts(page.data.counts);
  }, [page.data]);

  const { reload } = page;
  const done = useCallback(() => {
    reload();
    reloadCount();
  }, [reload, reloadCount]);
  // notify says what an action did, in a toast; its Undo runs, then the list and the count are read again.
  const notify = useMemo(() => notifyToast(done), [done]);
  const hide = (ids: string[]) => setGone((g) => new Set([...g, ...ids]));

  // held is the last list read in this state. While another kind's list is read the page keeps showing it, so
  // the rows do not blink away under the filter's chip; a new state tab reads afresh.
  const [held, setHeld] = useState<{ state: InboxState; data: InboxList }>();
  useEffect(() => {
    if (page.data) setHeld({ state, data: page.data });
  }, [page.data, state]);

  const data = page.data ?? (page.loading && held?.state === state ? held.data : undefined);
  // stale: the rows in view are the last list's, kept while the list of the kind just picked is read. They take no
  // tick, and Load more waits: its cursor is the last list's, and would be sent with the new kind.
  const stale = !page.data && !!data;
  const extra = more && more.of === data ? more : undefined;
  const loaded = data ? [...data.items, ...(extra?.items ?? [])] : [];
  const inGroup = (it: InboxItem) => !group || it.group === group;
  const listed = loaded.filter((it) => !gone.has(it.id));
  const rows = listed.filter(inGroup);
  const cursor = extra ? extra.cursor : data?.next_cursor;
  const selectable = canChange && state !== 'auto_applied';
  const pickedItems = rows.filter((it) => selected.has(it.id));
  const picked = pickedItems.map((it) => it.id);
  // further is the group shown when none of the items loaded is of it and the tab holds more. The group is filtered
  // here, from the pages read, so its items may all be on a later one: the empty list offers Load more itself,
  // since ListBody draws its footer only under rows.
  const further = group && cursor && rows.length === 0 ? group : undefined;
  // sought: the empty list's Load more was pressed. The button goes when the page brings a row of the group, so
  // the focus moves to that row, unless the person put it elsewhere meanwhile.
  const root = useRef<HTMLDivElement>(null);
  const sought = useRef(false);
  useEffect(() => {
    if (reading || !sought.current) return;
    sought.current = false;
    const list = root.current?.querySelector('.ib-list');
    const at = document.activeElement;
    if (at && at !== document.body && !list?.contains(at)) return;
    const row = list?.querySelector<HTMLElement>('tr.dtbl-row');
    if (!row) return;
    const to = row.querySelector<HTMLElement>(FOCUSABLE) ?? row;
    if (to === row) row.tabIndex = -1;
    to.focus();
  }, [reading]);

  // change dismisses ids, or restores them with undo; all or none. A refusal says what did not happen and why, and
  // changes nothing.
  async function change(ids: string[], undo: boolean) {
    setBusy(true);
    try {
      await dismissItems(ids, undo);
    } catch (e) {
      notify(notDone(notChanged(ids.length, undo), e), undefined, undefined, 'fail');
      return;
    } finally {
      setBusy(false);
    }
    hide(ids);
    setSelected(NO_IDS);
    if (undo) notify(restoredText(ids.length));
    else notify(dismissedText(ids.length), () => dismissItems(ids, true).then(() => undefined));
    done();
  }

  // applied takes a bulk Apply's items out of the list and says so. Its Undo reverts the change set, which puts
  // the objects back and leaves the items applied; with one change and no set, it is that item's own undo.
  function applied(res: InboxActManyResult) {
    setApplying(undefined);
    hide(res.items.map((it) => it.id));
    setSelected(NO_IDS);
    const what = res.items.length === 1 ? 'Applied 1 item' : `Applied ${count(res.items.length)} items`;
    const set = res.change_set;
    const holder = res.changes.length === 1 ? res.items.find((it) => it.change_ids?.includes(res.changes[0].id)) : undefined;
    if (set) {
      notify(`${what}, as one change in history.`, () => revertChangeSet(set.id, { dryRun: false })
        .then(() => notify('Undid the changes. bobr put back what they replaced. The items do not come back to Needs you.')));
    } else if (holder) {
      notify(`${what}.`, () => actOn(holder.id, 'undo').then(() => notify('Undid the change. bobr put back what it replaced.')));
    } else {
      notify(`${what}.`);
    }
    done();
  }

  async function showMore() {
    if (!data || !cursor || stale) return;
    setReading(true);
    try {
      const next = await api.get<InboxList>(INBOX, { state, limit: LIMIT, cursor, kind });
      setMore((m) => ({ of: data, items: [...(m && m.of === data ? m.items : []), ...next.items], cursor: next.next_cursor }));
    } catch (e) {
      notify(notDone('The next items were not loaded', e), undefined, undefined, 'fail');
    } finally {
      setReading(false);
    }
  }

  const columns: Column<InboxItem>[] = [
    // The mark's column is as narrow as the mark, so its header is for a screen reader.
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (it) => <StatusIcon {...itemStatus(it)} /> },
    {
      key: 'what', header: 'What happened', hideable: false,
      cell: (it) => (
        <div className="ib-what">
          <div className="ib-title"><Sentence text={it.title} item={it} /></div>
          <ItemDetails item={it} />
          {/* The last line: what fails now, in a plain word (the row's mark is the one place that says it in red),
              then its group, what made it ask (Source.tsx), and when. */}
          <div className="ib-sub">
            {failingWord(it) && <><span className="ib-state">{failingWord(it)}</span>{' · '}</>}
            {GROUP_LABEL[it.group]}{sourceOf(it) && <>{' · '}<Source item={it} /></>}{' · '}
            <time className="ib-when" dateTime={it.created_at}>{ago(it.created_at)}</time>
          </div>
        </div>
      ),
    },
    {
      key: 'act', header: 'Action', align: 'right', hideable: false, phone: 'line', phoneLabel: false,
      cell: (it) => {
        // A row's own done takes it out of the tab at once: every action that calls it moves the item on.
        const own = { item: it, canChange, notify, done: () => { hide([it.id]); done(); } };
        // No row holds a filled button: the page has none.
        if (state !== 'dismissed') return <ItemActions {...own} outline />;
        const to = openHref(it);
        return (
          <div className="ib-acts">
            {byBobr(it) ? (
              <span className="ib-by" title="bobr closed it: it no longer applies, such as a price change a newer one replaced. It cannot be restored.">
                Closed by bobr
              </span>
            ) : canChange && <Button size="sm" disabled={busy} onClick={() => void change([it.id], true)}>Restore</Button>}
            {to && <Button size="sm" href={to}>{openLabel(it)}</Button>}
          </div>
        );
      },
    },
  ];

  const counts = data?.counts ?? lastCounts;
  // open is how many open items the server counts in what is shown: of the kind picked, else of the group, else all.
  const open = (c: InboxList['counts'], g?: InboxGroup) => (kind && (!g || KIND_GROUP[kind] === g) ? c.by_kind[kind] ?? 0 : g ? c.by_group[g] ?? 0 : c.open);
  // On the open tab the switch counts from the server; with a kind chosen, All and the kind's own group count that
  // kind (clicking either keeps it), and another group its own open items (clicking it drops the kind).
  const chipCount = (g?: InboxGroup) => (state === 'open' && data
    ? open(data.counts, g)
    : g ? listed.filter((it) => it.group === g).length : listed.length);
  // An option of the switch with its count, once a list is read: the kit draws the count.
  const chip = (label: string, g?: InboxGroup) => ({ label, count: data ? chipCount(g) : undefined });
  const applyable = pickedItems.some((it) => firstWrite(it));
  const unavailable = data?.unavailable ?? [];
  // The kinds Add filter offers are the kinds of the group shown; the address holds the pick as ?kind=.
  const kinds = KINDS.filter((k) => !group || KIND_GROUP[k] === group);
  const kindField: FilterField = { key: 'kind', label: 'Kind', values: kinds, words: Object.fromEntries(kinds.map((k) => [k, cap(KIND_WORDS[k])])) };
  const pickKind = (text: string) => {
    const term = splitTerms(text).map(parseTerm).find((f) => f?.key === 'kind');
    navigate(inboxHref({ state, group, kind: kindOf(term?.values[0] ?? null, group) }));
  };
  // How many items the tab holds, for the lede and the footer: the server counts the open ones only. The rows a
  // change here just took out are no longer among them, though the count that says so is still being read.
  const total = state === 'open' && data
    ? Math.max(rows.length, open(data.counts, group) - (loaded.filter(inGroup).length - rows.length))
    : undefined;
  // A tab that holds nothing, with nothing picked, is its empty state alone.
  const bare = !!data && listed.length === 0 && !group && !kind;
  const actions: BulkAction[] = [
    ...(state === 'open'
      ? [{ key: 'apply', label: 'Apply', icon: 'check' as const, disabled: busy ? BUSY : applyable ? undefined : NO_APPLY, run: () => setApplying(pickedItems) }]
      : []),
    { key: 'dismiss', label: state === 'dismissed' ? 'Restore' : 'Dismiss', disabled: busy ? BUSY : undefined, run: () => void change(picked, state === 'dismissed') },
  ];
  // The line about the review queue ends the list: after its last row, where the list scrolls, and under the tab's
  // empty state, at the foot of the page. A server from before held prices answers no review_unrouted_prices.
  const unrouted = state === 'open' && data && data.review_unrouted + (data.review_unrouted_prices ?? 0) > 0
    ? <Unrouted ids={data.review_unrouted} prices={data.review_unrouted_prices ?? 0} />
    : undefined;
  const lede = rows.length > 0 && data
    ? state === 'open' ? `${things(total ?? 0)} a decision, newest first. Nothing changes until you pick an action.` : LEDE[state]
    : undefined;

  // The header's Rules, unless the tab's empty state already leads there with the page's filled button.
  const headerRules = bare && state !== 'dismissed' ? undefined : <Button size="sm" href={href('upstream')}>Rules</Button>;

  return (
    <div className="ib" ref={root}>
      <SectionHeader tab="inbox" actions={headerRules}
        tabs={(
          <Tabs className="sec-tabs" role="navigation" aria-label="Inbox states" value={state}
            // A count is drawn as the header draws a tab's (shell/SectionHeader.tsx): after the label, in the class
            // the shell styles.
            tabs={STATES.map((s) => ({ value: s.value, href: inboxHref({ state: s.value, group, kind }),
              label: <>{s.label}{counts && <>{' '}<span className="n">{count(counts[s.value])}</span></>}</> }))} />
        )} />
      {!bare && (
        <InboxBar set={(group ? 1 : 0) + (kind ? 1 : 0)} chips={kind ? 1 : 0} onClear={() => navigate(inboxHref({ state }))}
          groups={(
            <Segmented label="Show" value={group ?? 'all'}
              options={[{ value: 'all', ...chip('All') }, ...GROUPS.map((g) => ({ value: g, ...chip(GROUP_LABEL[g], g) }))]}
              onChange={(v) => {
                const g = v === 'all' ? undefined : v;
                navigate(inboxHref({ state, group: g, kind: kind && (!g || KIND_GROUP[kind] === g) ? kind : undefined }));
              }} />
          )}
          kinds={<FilterBuilder fields={[kindField]} value={kind ? `kind:${kind}` : ''} onChange={pickKind} />} />
      )}
      {(lede || unavailable.length > 0 || data?.truncated) && (
        <div className="ib-notes">
          {lede && <p className="ib-lede">{lede}</p>}
          {unavailable.length > 0 && (
            <p className="ib-warn">
              Some kinds could not be read just now: {andList(unavailable.map((k) => KIND_WORDS[k] ?? k))}. The rest are listed.
            </p>
          )}
          {data?.truncated && <p className="ib-warn">{cutText(kind)}</p>}
        </div>
      )}
      <ListBody className="ib-list" label="Items" noun={['item', 'items']} loading={!data && page.loading}
        error={page.error} onRetry={page.reload}
        count={rows.length} total={total}
        // A kind with nothing, or a group with nothing in a tab that holds other items, is a filter that leaves
        // nothing: unless more can be loaded, which may hold the group's items.
        filtered={!further && (!!kind || (!!group && listed.length > 0))} onClear={() => navigate(inboxHref({ state }))}
        empty={further ? {
          icon: 'filter', title: `No ${GROUP_LABEL[further]} items loaded yet`, body: furtherText(listed.length),
          action: (
            <Button held={reading || stale} aria-busy={reading || undefined} onClick={() => {
              sought.current = true;
              void showMore();
            }}>{reading ? 'Loading' : 'Load more'}</Button>
          ),
          link: { label: 'Clear filters', href: inboxHref({ state }) },
        } : EMPTY[state]}
        onMore={cursor ? () => void showMore() : undefined} busy={reading || stale}>
        <DataTable label="Inbox" rows={rows} columns={columns} rowKey={(it) => it.id} stickyHeader
          selected={selectable ? selected : undefined} onSelect={selectable ? setSelected : undefined} canSelect={stale ? NO_PICK : canPick} />
        {unrouted}
      </ListBody>
      {rows.length === 0 && unrouted}
      {/* The bar of the ticked rows is docked under the list (the kit's dock "foot"), as on the other lists: it stays
          in view while the list scrolls, and ticking a row moves nothing. Why Apply is off is the bar's to say, in
          words under its buttons (the kit's BulkBar). */}
      {selectable && <BulkBar count={picked.length} noun="items" actions={actions} onClear={() => setSelected(NO_IDS)} dock="foot" />}
      {applying && <ApplyDrawer items={applying} onClose={() => setApplying(undefined)} onApplied={applied} />}
    </div>
  );
}
