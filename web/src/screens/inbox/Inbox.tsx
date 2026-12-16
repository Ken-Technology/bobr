// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The inbox, #/inbox: what needs a decision (open), what bobr applied by itself (auto_applied) and what a
// person dismissed, each a sub-tab; chips filter by group; rows select and dismiss in bulk.
import { useCallback, useEffect, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable } from '../../ui/DataTable';
import { Button, Card, EmptyState, ErrorState, Segmented, Tabs } from '../../ui/kit';
import { dismissItems, failed, ItemActions } from './actions';
import { INBOX, useReloadInbox } from './count';
import { ItemDetails } from './ItemDetails';
import { openHref, openLabel } from './links';
import { andList, GROUP_LABEL, GROUPS, type InboxGroup, type InboxItem, type InboxList, type InboxState, KIND_WORDS, STATES } from './types';

const LIMIT = 200;
const stateOf = (v: string | null): InboxState => (v === 'auto_applied' || v === 'dismissed' ? v : 'open');
const groupOf = (v: string | null): InboxGroup | undefined => GROUPS.find((g) => g === v);
const things = (n: number) => (n === 1 ? '1 thing needs' : `${count(n)} things need`);
const NO_IDS = new Set<string>();

// address is #/inbox with the state and group that are not the defaults.
function address(state: InboxState, group?: InboxGroup): string {
  const q = new URLSearchParams();
  if (state !== 'open') q.set('state', state);
  if (group) q.set('group', group);
  const s = q.toString();
  return s ? `${href('inbox')}?${s}` : href('inbox');
}

const LEDE: Record<Exclude<InboxState, 'open'>, string> = {
  auto_applied: 'What bobr applied by itself under your rules, newest first. Each one can be undone.',
  dismissed: 'Restore an item to see it under Needs you again while its cause lasts.',
};

// STORED are the kinds bobr stores when it detects them. One bobr dismissed itself (no resolved_by), such as a price
// change a newer one replaced, no longer applies, and the server refuses to restore it.
const STORED = new Set<string>(['price_change', 'new_version', 'new_model', 'limits_change']);
const byBobr = (it: InboxItem) => it.state === 'dismissed' && !it.resolved_by && STORED.has(it.kind);
const canPick = (it: InboxItem) => !byBobr(it);

function Empty({ state }: { state: InboxState }) {
  if (state === 'auto_applied') return <EmptyState title="bobr has applied nothing by itself" />;
  if (state === 'dismissed') return <EmptyState title="Nothing dismissed" />;
  return <EmptyState title="Nothing needs you">bobr lists here what changed outside it and what needs a decision.</EmptyState>;
}

interface Notice { text: string; undo?: () => Promise<void> }
// More is the pages Show more appended to the first one, of the answer they follow.
interface More { of: InboxList; items: InboxItem[]; cursor: string }

export function Inbox({ query }: { query: URLSearchParams }) {
  const state = stateOf(query.get('state'));
  const group = groupOf(query.get('group'));
  const canChange = can(useSession(), 'change');
  const page = useApi<InboxList>(INBOX, { state, limit: LIMIT });
  const reloadCount = useReloadInbox();
  const [more, setMore] = useState<More>();
  const [selected, setSelected] = useState<Set<string>>(NO_IDS);
  const [notice, setNotice] = useState<Notice>();
  const [busy, setBusy] = useState(false);
  const [reading, setReading] = useState(false); // Show more's request runs
  // gone are the items a change here took out of this tab, hidden until the list is read again.
  const [gone, setGone] = useState<Set<string>>(NO_IDS);

  useEffect(() => setSelected(NO_IDS), [state, group]);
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
  const notify = useCallback((text: string, undo?: () => Promise<void>) => setNotice({ text, undo }), []);
  const hide = (ids: string[]) => setGone((g) => new Set([...g, ...ids]));

  const data = page.data;
  const extra = more && more.of === data ? more : undefined;
  const listed = data ? [...data.items, ...(extra?.items ?? [])].filter((it) => !gone.has(it.id)) : [];
  const rows = group ? listed.filter((it) => it.group === group) : listed;
  const cursor = extra ? extra.cursor : data?.next_cursor;
  const selectable = canChange && state !== 'auto_applied';
  const picked = rows.filter((it) => selected.has(it.id)).map((it) => it.id);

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
      const next = await api.get<InboxList>(INBOX, { state, limit: LIMIT, cursor });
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
      cell: (it) => <div className="ib-what"><div className="ib-title">{it.title}</div><ItemDetails item={it} /></div>,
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
              <span className="ib-by" title="bobr dismissed it: it no longer applies, such as a price change a newer one replaced. It cannot be restored.">
                Dismissed by bobr
              </span>
            ) : canChange && <Button size="sm" disabled={busy} onClick={() => void change([it.id], true)}>Restore</Button>}
            {to && <a className="btn out sm" href={to}>{openLabel(it)}</a>}
          </div>
        );
      },
    },
  ];

  const counts = data?.counts ?? lastCounts;
  const chipCount = (g?: InboxGroup) => {
    if (state === 'open' && data) return g ? (data.counts.by_group[g] ?? 0) : data.counts.open;
    return g ? listed.filter((it) => it.group === g).length : listed.length;
  };
  const chip = (label: string, n: number) => <>{label}<span className="ib-n">{count(n)}</span></>;
  const unavailable = data?.unavailable ?? [];
  const verb = state === 'dismissed' ? 'Restore' : 'Dismiss';

  return (
    <div className="ib">
      <SectionHeader tab="inbox" actions={<a className="btn out sm" href={href('upstream')}>Rules</a>} />
      <Tabs className="subnav" role="navigation" aria-label="Inbox states" value={state}
        tabs={STATES.map((s) => ({ value: s.value, href: address(s.value, group),
          label: <>{s.label}{counts && <span className="ib-n">{count(counts[s.value])}</span>}</> }))} />
      {page.error ? (
        <ErrorState error={page.error} onRetry={page.reload} />
      ) : data && (
        <div className="scroll">
          <div className="content">
            <div className="ib-top">
              <Segmented label="Show" value={group ?? 'all'}
                options={[{ value: 'all', label: chip('All', chipCount()) }, ...GROUPS.map((g) => ({ value: g, label: chip(GROUP_LABEL[g], chipCount(g)) }))]}
                onChange={(v) => navigate(address(state, v === 'all' ? undefined : v))} />
            </div>
            {listed.length > 0 && (
              <p className="ib-lede">
                {state === 'open' ? `${things(data.counts.open)} a decision, newest first. Nothing changes until you pick an action.` : LEDE[state]}
              </p>
            )}
            {unavailable.length > 0 && (
              <p className="ib-warn">
                Some kinds could not be read just now: {andList(unavailable.map((k) => KIND_WORDS[k] ?? k))}. The rest are listed.
              </p>
            )}
            <div className="ib-notice" role="status">
              {notice && (
                <>
                  <span>{notice.text}</span>
                  {notice.undo && <Button size="sm" variant="ghost" onClick={() => void undoNotice(notice.undo!)}>Undo</Button>}
                </>
              )}
            </div>
            {/* The bar stays at the top of the page while it scrolls, so Dismiss is in view from any ticked row. */}
            {selectable && picked.length > 0 && (
              <div className="ib-bulk">
                <b>{count(picked.length)} selected</b>
                <Button size="sm" disabled={busy} aria-label={`${verb} ${count(picked.length)}`}
                  onClick={() => void change(picked, state === 'dismissed')}>{verb}</Button>
                <span className="sp" />
                <Button size="sm" variant="ghost" onClick={() => setSelected(NO_IDS)}>Clear</Button>
              </div>
            )}
            <Card className="ib-card">
              <DataTable label="Inbox" rows={rows} columns={columns} rowKey={(it) => it.id}
                selected={selectable ? selected : undefined} onSelect={selectable ? setSelected : undefined} canSelect={canPick}
                empty={listed.length ? <EmptyState title="Nothing in this group" /> : <Empty state={state} />} />
            </Card>
            {cursor && (
              <div className="ib-more">
                <Button size="sm" disabled={reading} onClick={() => void showMore()}>Show more</Button>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
