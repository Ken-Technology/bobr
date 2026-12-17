// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The inbox, #/inbox: what needs a decision (open), what bobr applied by itself (auto_applied) and what a
// person dismissed, each a sub-tab; chips filter by group and a menu by kind, both kept in the address; rows select,
// then apply or dismiss in bulk.
import { useCallback, useEffect, useState } from 'react';
import { api } from '../../api/client';
import { revertChangeSet } from '../../lib/changeSets';
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable } from '../../ui/DataTable';
import { Select } from '../../ui/form';
import { Button, Card, EmptyState, ErrorState, Segmented, Tabs } from '../../ui/kit';
import { actOn } from './ActAction';
import { dismissItems, failed, firstWrite, ItemActions } from './actions';
import { ApplyDrawer } from './BulkApply';
import { INBOX, useReloadInbox } from './count';
import { ItemDetails } from './ItemDetails';
import { inboxHref, openHref, openLabel, reviewQueueHref } from './links';
import { Sentence } from './Sentence';
import {
  andList, GROUP_LABEL, GROUPS, type InboxActManyResult, type InboxGroup, type InboxItem, type InboxList, type InboxState, KIND_GROUP,
  KIND_WORDS, KINDS, STATES,
} from './types';

const LIMIT = 200;
const stateOf = (v: string | null): InboxState => (v === 'auto_applied' || v === 'dismissed' ? v : 'open');
const groupOf = (v: string | null): InboxGroup | undefined => GROUPS.find((g) => g === v);
// kindOf is the address's kind when the app knows it and it belongs to the group shown (Select would otherwise
// add a "(not in this list)" option for it).
const kindOf = (v: string | null, g?: InboxGroup): string | undefined =>
  (v && KINDS.includes(v) && (!g || KIND_GROUP[v] === g) ? v : undefined);
const things = (n: number) => (n === 1 ? '1 thing needs' : `${count(n)} things need`);
const NO_APPLY = 'None of the selected items has an action Apply can take here: open each one, or dismiss them.';
const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
const NO_IDS = new Set<string>();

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

function Empty({ state }: { state: InboxState }) {
  if (state === 'auto_applied') return <EmptyState title="bobr has applied nothing by itself" />;
  if (state === 'dismissed') return <EmptyState title="Nothing dismissed" />;
  return <EmptyState title="Nothing needs you">bobr lists here what changed outside it and what needs a decision.</EmptyState>;
}

interface Notice { text: string; undo?: () => Promise<void>; link?: { href: string; label: string } }
// More is the pages Show more appended to the first one, of the answer they follow.
interface More { of: InboxList; items: InboxItem[]; cursor: string }

export function Inbox({ query }: { query: URLSearchParams }) {
  const state = stateOf(query.get('state'));
  const group = groupOf(query.get('group'));
  const kind = kindOf(query.get('kind'), group);
  const canChange = can(useSession(), 'change');
  const page = useApi<InboxList>(INBOX, { state, limit: LIMIT, kind });
  const reloadCount = useReloadInbox();
  const phone = usePhone();
  const [more, setMore] = useState<More>();
  const [selected, setSelected] = useState<Set<string>>(NO_IDS);
  const [notice, setNotice] = useState<Notice>();
  const [busy, setBusy] = useState(false);
  const [reading, setReading] = useState(false); // Show more's request runs
  const [applying, setApplying] = useState<InboxItem[]>(); // the ticked items the Apply drawer is open on
  // gone are the items a change here took out of this tab, hidden until the list is read again.
  const [gone, setGone] = useState<Set<string>>(NO_IDS);

  useEffect(() => setSelected(NO_IDS), [state, group, kind]);
  useEffect(() => setNotice(undefined), [state]);
  useEffect(() => setGone(NO_IDS), [page.data]);
  // The sub-tabs keep the counts they have while another tab's list is read.
  const [lastCounts, setLastCounts] = useState<InboxList['counts']>();
  useEffect(() => {
    if (page.data) setLastCounts(page.data.counts);
  }, [page.data]);

  const { reload } = page;
  const done = useCallback(() => {
    reload();
    reloadCount();
  }, [reload, reloadCount]);
  const notify = useCallback((text: string, undo?: () => Promise<void>, link?: Notice['link']) => setNotice({ text, undo, link }), []);
  const hide = (ids: string[]) => setGone((g) => new Set([...g, ...ids]));

  // held is the last list read in this state. While another kind's list is read the page keeps showing it, so the
  // Kind menu stays in place with its focus; a new state tab reads afresh.
  const [held, setHeld] = useState<{ state: InboxState; data: InboxList }>();
  useEffect(() => {
    if (page.data) setHeld({ state, data: page.data });
  }, [page.data, state]);

  const data = page.data ?? (page.loading && held?.state === state ? held.data : undefined);
  const extra = more && more.of === data ? more : undefined;
  const listed = data ? [...data.items, ...(extra?.items ?? [])].filter((it) => !gone.has(it.id)) : [];
  const rows = group ? listed.filter((it) => it.group === group) : listed;
  const cursor = extra ? extra.cursor : data?.next_cursor;
  const selectable = canChange && state !== 'auto_applied';
  const pickedItems = rows.filter((it) => selected.has(it.id));
  const picked = pickedItems.map((it) => it.id);

  // change dismisses ids, or restores them with undo; all or none. An error says so and changes nothing.
  async function change(ids: string[], undo: boolean) {
    setBusy(true);
    try {
      await dismissItems(ids, undo);
    } catch (e) {
      notify(failed(e));
      return;
    } finally {
      setBusy(false);
    }
    const n = ids.length;
    hide(ids);
    setSelected(NO_IDS);
    if (undo) notify(`${count(n)} restored.`);
    else notify(n === 1 ? '1 dismissed. It is under Dismissed.' : `${count(n)} dismissed. They are under Dismissed.`,
      () => dismissItems(ids, true).then(() => undefined));
    done();
  }

  // applied takes a bulk Apply's items out of the list and says so. Its Undo reverts the change set, which puts
  // the objects back and leaves the items applied; with one change and no set, it is that item's own undo.
  function applied(res: InboxActManyResult) {
    setApplying(undefined);
    hide(res.items.map((it) => it.id));
    setSelected(NO_IDS);
    const what = res.items.length === 1 ? '1 item applied' : `${count(res.items.length)} items applied`;
    const set = res.change_set;
    const holder = res.changes.length === 1 ? res.items.find((it) => it.change_ids?.includes(res.changes[0].id)) : undefined;
    if (set) {
      notify(`${what}, as one change in history.`, () => revertChangeSet(set.id, { dryRun: false })
        .then(() => notify('Undone. bobr put back what the changes replaced. The items do not come back to Needs you.')));
    } else if (holder) {
      notify(`${what}.`, () => actOn(holder.id, 'undo').then(() => notify('Undone. bobr put back what the change replaced.')));
    } else {
      notify(`${what}.`);
    }
    done();
  }

  async function undoNotice(undo: () => Promise<void>) {
    setNotice(undefined);
    try {
      await undo();
    } catch (e) {
      notify(failed(e));
      return;
    }
    done();
  }

  async function showMore() {
    if (!data || !cursor) return;
    setReading(true);
    try {
      const next = await api.get<InboxList>(INBOX, { state, limit: LIMIT, cursor, kind });
      setMore((m) => ({ of: data, items: [...(m && m.of === data ? m.items : []), ...next.items], cursor: next.next_cursor }));
    } catch (e) {
      notify(failed(e));
    } finally {
      setReading(false);
    }
  }

  const columns: Column<InboxItem>[] = [
    {
      key: 'what', header: 'What happened',
      cell: (it) => (
        <div className="ib-what">
          {phone && <span className="ib-when ib-at">{ago(it.created_at)}</span>}
          <div className="ib-title"><Sentence text={it.title} item={it} /></div>
          <ItemDetails item={it} />
        </div>
      ),
    },
    { key: 'when', header: 'When', width: '96px', hidePhone: true, cell: (it) => <span className="ib-when">{ago(it.created_at)}</span> },
    {
      key: 'act', header: 'Action', align: 'right',
      cell: (it) => {
        // A row's own done takes it out of the tab at once: every action that calls it moves the item on.
        const own = { item: it, canChange, notify, done: () => { hide([it.id]); done(); } };
        if (state !== 'dismissed') return <ItemActions {...own} />;
        const to = openHref(it);
        return (
          <div className="ib-acts">
            {byBobr(it) ? (
              <span className="ib-by" title="bobr closed it: it no longer applies, such as a price change a newer one replaced. It cannot be restored.">
                Closed by bobr
              </span>
            ) : canChange && <Button size="sm" disabled={busy} onClick={() => void change([it.id], true)}>Restore</Button>}
            {to && <a className="btn out sm" href={to}>{openLabel(it)}</a>}
          </div>
        );
      },
    },
  ];

  const counts = data?.counts ?? lastCounts;
  // On the open tab the chips count from the server; with a kind chosen, All and the kind's own group count that kind
  // (clicking either keeps it), and another group its own open items (clicking it drops the kind).
  const chipCount = (g?: InboxGroup) => {
    if (state === 'open' && data) {
      if (kind && (!g || KIND_GROUP[kind] === g)) return data.counts.by_kind[kind] ?? 0;
      return g ? (data.counts.by_group[g] ?? 0) : data.counts.open;
    }
    return g ? listed.filter((it) => it.group === g).length : listed.length;
  };
  const applyable = pickedItems.some((it) => firstWrite(it));
  const chip = (label: string, n: number) => <>{label}<span className="ib-n">{count(n)}</span></>;
  const unavailable = data?.unavailable ?? [];
  const verb = state === 'dismissed' ? 'Restore' : 'Dismiss';
  // kinds are the kinds of the chip shown: a chip of one kind has nothing to pick, so it draws no menu.
  const kinds = KINDS.filter((k) => !group || KIND_GROUP[k] === group);

  return (
    <div className="ib">
      <SectionHeader tab="inbox" actions={<a className="btn out sm" href={href('upstream')}>Rules</a>} />
      <Tabs className="subnav" role="navigation" aria-label="Inbox states" value={state}
        tabs={STATES.map((s) => ({ value: s.value, href: inboxHref({ state: s.value, group, kind }),
          label: <>{s.label}{counts && <span className="ib-n">{count(counts[s.value])}</span>}</> }))} />
      {page.error ? (
        <ErrorState error={page.error} onRetry={page.reload} />
      ) : data && (
        <div className="scroll">
          <div className="content">
            <div className="ib-top">
              <Segmented label="Show" value={group ?? 'all'}
                options={[{ value: 'all', label: chip('All', chipCount()) }, ...GROUPS.map((g) => ({ value: g, label: chip(GROUP_LABEL[g], chipCount(g)) }))]}
                onChange={(v) => {
                  const g = v === 'all' ? undefined : v;
                  navigate(inboxHref({ state, group: g, kind: kind && (!g || KIND_GROUP[kind] === g) ? kind : undefined }));
                }} />
              {kinds.length > 1 && (
                <label className="ib-kf">
                  <span className="ib-kt">Kind</span>
                  <Select aria-label="Kind" className="ib-kind" value={kind ?? ''}
                    options={[{ value: '', label: 'Every kind' }, ...kinds.map((k) => ({ value: k, label: cap(KIND_WORDS[k]) }))]}
                    onChange={(v) => navigate(inboxHref({ state, group, kind: v || undefined }))} />
                </label>
              )}
            </div>
            {rows.length > 0 && (
              <p className="ib-lede">
                {state === 'open'
                  ? `${things(kind ? data.counts.by_kind[kind] ?? 0 : group ? data.counts.by_group[group] ?? 0 : data.counts.open)} a decision, `
                    + 'newest first. Nothing changes until you pick an action.'
                  : LEDE[state]}
              </p>
            )}
            {unavailable.length > 0 && (
              <p className="ib-warn">
                Some kinds could not be read just now: {andList(unavailable.map((k) => KIND_WORDS[k] ?? k))}. The rest are listed.
              </p>
            )}
            {data.truncated && <p className="ib-warn">{cutText(kind)}</p>}
            <div className="ib-notice" role="status">
              {notice && (
                <>
                  <span>{notice.text}</span>
                  {notice.undo && <Button size="sm" variant="ghost" onClick={() => void undoNotice(notice.undo!)}>Undo</Button>}
                  {notice.link && <a className="btn out sm" href={notice.link.href}>{notice.link.label}</a>}
                </>
              )}
            </div>
            {/* The bar stays at the top of the page while it scrolls, so Apply and Dismiss are in view from any ticked row. */}
            {selectable && picked.length > 0 && (
              <div className="ib-bulk">
                <b>{count(picked.length)} selected</b>
                {state === 'open' && (
                  <Button size="sm" icon="check" disabled={busy || !applyable} title={applyable ? undefined : NO_APPLY}
                    aria-label={`Apply ${count(picked.length)}`} onClick={() => setApplying(pickedItems)}>Apply</Button>
                )}
                <Button size="sm" disabled={busy} aria-label={`${verb} ${count(picked.length)}`}
                  onClick={() => void change(picked, state === 'dismissed')}>{verb}</Button>
                {state === 'open' && <span className="ib-bh">{applyable ? "Apply takes each item's first action" : NO_APPLY}</span>}
                <span className="sp" />
                <Button size="sm" variant="ghost" onClick={() => setSelected(NO_IDS)}>Clear</Button>
              </div>
            )}
            <Card className="ib-card">
              <DataTable label="Inbox" rows={rows} columns={columns} rowKey={(it) => it.id}
                selected={selectable ? selected : undefined} onSelect={selectable ? setSelected : undefined} canSelect={canPick}
                empty={kind && listed.length === 0 ? <EmptyState title="Nothing of this kind" />
                  : listed.length ? <EmptyState title="Nothing in this group" /> : <Empty state={state} />} />
            </Card>
            {cursor && (
              <div className="ib-more">
                <Button size="sm" disabled={reading} onClick={() => void showMore()}>Show more</Button>
              </div>
            )}
            {/* A server from before held prices answers no review_unrouted_prices. */}
            {state === 'open' && data.review_unrouted + (data.review_unrouted_prices ?? 0) > 0 &&
              <Unrouted ids={data.review_unrouted} prices={data.review_unrouted_prices ?? 0} />}
            {applying && <ApplyDrawer items={applying} onClose={() => setApplying(undefined)} onApplied={applied} />}
          </div>
        </div>
      )}
    </div>
  );
}
