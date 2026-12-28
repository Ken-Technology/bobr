// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The list behind the three tabs of Agents: Agents (the keys made for a client, or with a role beyond call), API
// keys (the other live keys) and People (the callers that match no key, bobr's own included), each row with its
// spend this month and its calls in the last 7 days, from spend by caller (`GET /admin/v1/spend?by=caller`), its
// quota (`GET /admin/v1/quotas`) and its error rate over the week (`POST /admin/v1/query`). Listing keys and every
// key write need the admin role on the server, so only an admin reads them and ticks rows to act on them
// (KeysBulk.tsx): anyone else sees the callers and their spend on Agents, of no known kind. The API answers a
// key's first 12 characters, never the key: a key is shown once, where it is made. A row opens what its name
// links to, from anywhere in it and by Enter: a key's page (#/agents/<name>), and for a row with no key, a person
// or a caller of no known kind, its calls this month. J and K walk the rows. The name stays a link of its own, the
// one a browser opens in a new tab, with the card that says what the key did and leads to its calls. The sort is
// in the address (?sort=), and the footer says the tab in a sentence, then what all three tabs' rows spent: every
// caller of the project, in the tabs' own nouns and never as "callers".
import { Fragment, type ReactElement, type ReactNode, type RefObject, useEffect, useMemo, useRef, useState } from 'react';
import type { APIKey, Change, SpendReport } from '../../api/types';
import { count, money, stamp, stampFull, totalDecimals, utcStamp } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { useBulk } from '../../ui/BulkBar';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import type { Column, Sort } from '../../ui/DataTable';
import { DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { parseTerm, splitTerms } from '../../ui/filter';
import { Icon } from '../../ui/Icon';
import { Button, Pill, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusIcon } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { CLIENT_LABEL, clientIcon, clientLabel } from '../agents/clients';
import { formerByKey } from '../agents/agent';
import { AgentLink, type ErrorRate, ErrorCell, errorRates, errorRateSpec, keyState, type KeyStateName, QuotaLine, ratesByKey, RoleCell } from '../agents/columns';
import { useQuery } from '../analytics/analytics';
import { callerLink } from '../spend/data';
import { useAll } from '../tenants/tenants';
import { connectHref, type KeysTab, keysHref } from './Keys';
import { keyActions } from './KeysBulk';
import { type Quota, useQuotas } from './quota';
import { roleWords } from './roles';
import { monthStart, revokedOf, type Spender, type SpenderKind, spendersOf, tabRows, weekStart } from './spenders';

// stamp and stampFull write a key's dates; they are lib/format.ts's, and still read from here.
export { stamp, stampFull } from '../../lib/format';

// Authors is who created a key and who revoked it, from the key's change rows.
export interface Authors { created?: string; revoked?: string }

// authors reads key changes and answers who created and who revoked each key, by name. A key name is
// never reused in a project, so a name stands for one key. A create has no before; a revoke has no after.
export function authors(changes: Change[]): Map<string, Authors> {
  const out = new Map<string, Authors>();
  for (const c of changes) {
    if (c.kind !== 'key') continue;
    const a = out.get(c.name) ?? {};
    if (c.before == null) a.created = c.actor;
    else if (c.after == null) a.revoked = c.actor;
    out.set(c.name, a);
  }
  return out;
}

// when is the date and time in full and who, for the hover of a created or revoked cell.
function when(iso: string, by?: string): string {
  return stampFull(iso) + (by ? ` by ${by}` : '');
}

const KIND_WORD: Record<SpenderKind, string> = { key: 'API key', agent: 'Agent', person: 'Person', bobr: 'bobr itself' };

// BOBR_HINT is the hover of the kind of bobr's own callers.
const BOBR_HINT = 'Calls bobr makes on its own: evals for its eval runs, catalog for its catalog probes.';

// QUOTA_LINE is the Quota header's help (the table's Column.help: a small mark after the header's name, which says
// it on hover, on focus and on a press, while a press on the name sorts): why a quota's bar and Spend differ. It
// was the footer's, where it made the line three lines long.
export const QUOTA_LINE = "A quota counts only the calls this project pays for with its own vendor keys, in its own day or month. Spend counts every call this month, a tenant's own key included.";

// USED_HINT is the Last used header's hover.
const USED_HINT = 'The last request the key authenticated, to about a minute. People signed in to the app are not keys.';

// A value not known (undefined) sorts under every known one.
const num = (v: number | undefined) => v ?? -1;

// local is the part of an email before its @, for "by"; the hover has it whole. A key's name has no @.
const local = (s: string) => (s.includes('@') ? s.slice(0, s.indexOf('@')) : s);

// SPENDER_COLUMNS are a tab's columns, in order, every cell one line. A key's columns (its status, last use,
// client, role and dates) are there only when the key list was read (admin): someone who is not an admin has
// the name and the usage. quotas are the callers' quotas by name and rates their error rates; neither has a
// value while it loads or when it could not be read. who names who created and revoked each key; mine marks the
// key you are signed in with. Each column's phone places its cell in a phone's card below 768px, which is at most
// four lines for a live key (keys.css): the name with its status, the client and the role with the last use at
// their right, the calls and the spend on one line, each number followed by what it counts, and the quota's bar
// beside its words. A revoked key has one more, when it was revoked. The error rate and who made the key are left
// to a wider screen and to the key's page. phone is no longer read: the card is the
// same whatever drew it. spendDigits is the decimals every spend of the column has (the kit's rule for a column
// of totals, over the rows listed), so the column has one precision: without it each amount is money's own.
export const SPENDER_COLUMNS = (opts: {
  tab: KeysTab; admin: boolean; who: Map<string, Authors>; mine?(k: APIKey): boolean; revoked?: boolean;
  quotas?: Map<string, Quota>; rates?: Map<string, ErrorRate>; former?: Map<string, string[]>; now: Date; phone?: boolean; spendDigits?: number;
}): Column<Spender>[] => {
  // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
  const status: Column<Spender> = {
    key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (r) => {
      if (!r.key) return null;
      const s = keyState(r.key, opts.quotas?.get(r.name), opts.now, r.calls_7d);
      return <StatusIcon tone={s.tone} label={s.label} />;
    },
  };
  const name: Column<Spender> = {
    // The Agents list names its rows in its first head, as every list of agents does; API keys and People keep "Name".
    key: 'name', header: opts.tab === 'agents' ? 'Agent' : 'Name', phone: 'title', hideable: false, sort: (a, b) => a.name.localeCompare(b.name),
    cell: (r) => (
      <span className="ky-name">
        {r.key
          ? <AgentLink row={r} state={keyState(r.key, opts.quotas?.get(r.name), opts.now, r.calls_7d)} quota={opts.quotas?.get(r.name)} former={opts.former?.get(r.name)} now={opts.now} />
          : <a className="ent ky-ell" href={callerLink(r.name, opts.now)} title={r.name}>{r.name}</a>}
        {r.key && opts.mine?.(r.key) && <Pill tone="outline" title="You are signed in with this key">you</Pill>}
      </span>
    ),
  };
  const kind: Column<Spender> = {
    key: 'kind', header: 'Kind', phone: 'line', phoneLabel: false,
    cell: (r) => (r.kind ? <span className="ky-nw" title={r.kind === 'bobr' ? BOBR_HINT : undefined}>{KIND_WORD[r.kind]}</span> : '-'),
    sort: (a, b) => (a.kind ? KIND_WORD[a.kind] : '').localeCompare(b.kind ? KIND_WORD[b.kind] : ''),
  };
  const used: Column<Spender> = {
    // A key not used since the server started recording has no last use: newest first lists it last. stamp, as
    // Created: a last use in another year gives its year. On a phone it is the time alone, quiet at the right end of
    // the client's line, as a list's time is: a label would give it a line of its own.
    key: 'used', header: <span title={USED_HINT}>Last used</span>, label: 'Last used', phone: 'line', phoneLabel: false, sortFirst: 'desc',
    cell: (r) => (r.key?.last_used_at ? <span className="ky-nw ky-used muted" title={`${utcStamp(r.key.last_used_at)} UTC`}>{stamp(r.key.last_used_at)}</span> : '-'),
    sort: (a, b) => (a.key?.last_used_at ?? '').localeCompare(b.key?.last_used_at ?? ''),
  };
  const client: Column<Spender> = {
    // The client's icon and its words say what they are, and the role's chip does: neither takes a label on a phone.
    key: 'client', header: 'Client', phone: 'line', phoneLabel: false,
    cell: (r) => (r.key?.client ? <span className="ky-client"><Icon name={clientIcon(r.key.client)} size={14} />{clientLabel(r.key.client)}</span> : '-'),
    sort: (a, b) => (clientLabel(a.key?.client) ?? '').localeCompare(clientLabel(b.key?.client) ?? ''),
  };
  const role: Column<Spender> = {
    key: 'role', header: 'Role', phone: 'line', phoneLabel: false,
    cell: (r) => (r.key ? <RoleCell k={r.key} /> : '-'),
    sort: (a, b) => (a.role ?? '').localeCompare(b.role ?? ''),
  };
  const month: Column<Spender> = {
    // A phone's card has no header over a number, so each is followed by what it counts there (keys.css, ky-n).
    key: 'month', header: 'Spend this month', align: 'right', phone: 'line', phoneLabel: false, sortFirst: 'desc',
    cell: (r) => (r.month_usd === undefined ? '-' : <span className="ky-n" data-unit="this month">{money(r.month_usd, opts.spendDigits)}</span>), sort: (a, b) => num(a.month_usd) - num(b.month_usd),
  };
  const quota: Column<Spender> = {
    // Sorted by the share used, a row with no quota under every row with one.
    key: 'quota', header: 'Quota', help: QUOTA_LINE, phone: 'line', phoneLabel: false, sortFirst: 'desc',
    cell: (r) => {
      const q = opts.quotas?.get(r.name);
      return q ? <QuotaLine q={q} /> : '-';
    },
    sort: (a, b) => num(opts.quotas?.get(a.name)?.share) - num(opts.quotas?.get(b.name)?.share),
  };
  // The two counts of the last 7 days are the first a narrow window leaves out (the kit's Column.from), where the
  // list would else scroll sideways beside the sidebar: on Agents the error rate under 1280px and the calls under
  // 1152px, and on API keys, which has no Client column, the error rate alone under 1152px. The row's page says
  // both, in its tiles. People fits, and keeps both. A sort by either still orders the rows.
  const narrow: Partial<Record<KeysTab, { calls?: number; errors: number }>> = { agents: { calls: 1152, errors: 1280 }, keys: { errors: 1152 } };
  const from = (key: 'calls' | 'errors'): Pick<Column<Spender>, 'from'> => {
    const width = narrow[opts.tab]?.[key];
    return width === undefined ? {} : { from: width };
  };
  const calls: Column<Spender> = {
    key: 'calls', header: 'Calls, 7 days', align: 'right', ...from('calls'), phone: 'line', phoneLabel: false, sortFirst: 'desc',
    cell: (r) => (r.calls_7d === undefined ? '-' : <span className="ky-n" data-unit={r.calls_7d === 1 ? 'call, 7 days' : 'calls, 7 days'}>{count(r.calls_7d)}</span>),
    sort: (a, b) => num(a.calls_7d) - num(b.calls_7d),
  };
  const errors: Column<Spender> = {
    key: 'errors', header: 'Error rate, 7 days', align: 'right', ...from('errors'), phone: 'hide', sortFirst: 'desc',
    cell: (r) => {
      const rate = opts.rates?.get(r.name);
      return rate ? <ErrorCell rate={rate} /> : '-';
    },
    sort: (a, b) => num(opts.rates?.get(a.name)?.rate) - num(opts.rates?.get(b.name)?.rate),
  };
  const madeBy = (r: Spender) => opts.who.get(r.name)?.created;
  const created: Column<Spender> = {
    // The date and who made the key on one line, "Nov 26 by ana", as Revoked writes who revoked it; the hover has
    // the time and the whole address. Off until ticked in the columns menu, so the table keeps to its box at
    // 1280px, and left off a phone's card: the key's page says who made it.
    key: 'created', header: 'Created', sortFirst: 'desc', phone: 'hide', hidden: true,
    cell: (r) => {
      if (!r.key) return '-';
      const by = madeBy(r);
      return <span className="ky-nw" title={when(r.key.created_at, by)}>{stamp(r.key.created_at)}{by ? ` by ${local(by)}` : ''}</span>;
    },
    sort: (a, b) => (a.key?.created_at ?? '').localeCompare(b.key?.created_at ?? ''),
  };
  const revoked: Column<Spender> = {
    key: 'revoked', header: 'Revoked', hideable: false, phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => {
      if (!r.key?.revoked_at) return '-';
      const by = opts.who.get(r.key.name)?.revoked;
      return <span className="ky-nw ky-gone" title={`Revoked ${when(r.key.revoked_at, by)}`}>{stamp(r.key.revoked_at)}{by ? ` by ${local(by)}` : ''}</span>;
    },
    sort: (a, b) => (a.key?.revoked_at ?? '').localeCompare(b.key?.revoked_at ?? ''),
  };
  const usage = [month, quota, calls, errors];
  if (opts.tab === 'people') return [name, kind, ...usage];
  if (!opts.admin) return [name, ...usage];
  return [status, name, ...(opts.revoked ? [revoked] : []), used, ...(opts.tab === 'agents' ? [client] : []), role, ...usage, created];
};

// A tab's label and its one noun: the footer, the search, the empty states, the bar and the drawers all say it.
const TAB: Record<KeysTab, { label: string; nouns: [one: string, many: string]; search: string }> = {
  agents: { label: 'Agents', nouns: ['agent', 'agents'], search: 'Search agents' },
  keys: { label: 'API keys', nouns: ['key', 'keys'], search: 'Search keys' },
  people: { label: 'People', nouns: ['person', 'people'], search: 'Search people' },
};
const SHOW: { value: 'live' | 'revoked'; label: string }[] = [{ value: 'live', label: 'Live' }, { value: 'revoked', label: 'Revoked' }];
// The address parameters that are no part of the filter: the scope, the sort and the open New key sheet.
const KEEP = ['show', 'sort', 'new'];
// What the search field's plain words look in: a row's name and its client's words.
const TEXT = (r: Spender) => [r.name, clientLabel(r.key?.client)];
// The states a live key can be in, each with the kit's word for it, for the Status filter.
const LIVE_STATES: KeyStateName[] = ['active', 'idle', 'stale', 'blocked', 'unused'];
const STATE_WORDS = Object.fromEntries(LIVE_STATES.map((s) => [s, statusOf(s).word]));
const NO_ROWS: Spender[] = [];

// fieldsOf is what a tab can be filtered by, each field with the way to read it off a row. keyed says the key
// list was read: without it the rows are callers with no role, client or state.
function fieldsOf(o: { tab: KeysTab; keyed: boolean; revoked: boolean; rows: Spender[]; quotas?: Map<string, Quota>; now: Date }): ListField<Spender>[] {
  const out: ListField<Spender>[] = [];
  if (o.keyed && o.tab !== 'people') {
    out.push({ key: 'role', label: 'Role', values: ['call', 'read', 'change', 'admin'], words: roleWords(), negatable: true, many: true, get: (r) => r.role });
    if (o.tab === 'agents') {
      const clients = [...new Set(o.rows.flatMap((r) => (r.key?.client ? [r.key.client] : [])))].sort();
      out.push({ key: 'client', label: 'Client', values: clients, words: CLIENT_LABEL, negatable: true, many: true, get: (r) => r.key?.client });
    }
    if (!o.revoked) {
      out.push({
        key: 'status', label: 'Status', values: LIVE_STATES, words: STATE_WORDS, negatable: true, many: true,
        get: (r) => (r.key ? keyState(r.key, o.quotas?.get(r.name), o.now, r.calls_7d).state : undefined),
      });
    }
  }
  out.push({ key: 'spend', label: 'Spend this month', number: true, format: (v) => money(Number(v)), get: (r) => r.month_usd });
  out.push({ key: 'calls', label: 'Calls, 7 days', number: true, format: (v) => count(Number(v)), get: (r) => r.calls_7d });
  return out;
}

// emptyOf is what a tab with no row says: an icon, a title, one sentence and one action. A tab with no rows at
// all holds the page's one filled button there, its first action with the plus, and the header then draws that
// action as an outline one (onEmpty). Revoked only leads back to the live rows, and nobody is made on People:
// those two actions are outline.
function emptyOf(tab: KeysTab, o: { admin: boolean; revoked: boolean; onNewKey?(): void }): ListEmpty {
  if (o.revoked) {
    return {
      icon: 'key', title: `No revoked ${TAB[tab].nouns[1]}`, body: 'A revoked key stops working at once and stays listed here.',
      action: <Button href={keysHref(tab)}>{tab === 'agents' ? 'Show live agents' : 'Show live keys'}</Button>,
    };
  }
  if (tab === 'people') {
    return {
      icon: 'user', title: 'Nobody without a key made calls this month', body: 'People who call from the playground or with their own sign-in show here once they do.',
      action: <Button href={href('access')}>Manage members</Button>,
    };
  }
  if (tab === 'keys') {
    return {
      icon: 'key', title: 'No keys yet', body: 'This tab lists the keys that let an app make AI calls through bobr and nothing else.',
      action: o.onNewKey && <Button variant="primary" icon="plus" onClick={o.onNewKey}>New key</Button>,
    };
  }
  const connect = <Button variant="primary" icon="plus" href={connectHref()}>Connect an agent</Button>;
  return o.admin
    ? { icon: 'bot', title: 'No agents yet', body: 'An agent is a key made for a client such as Claude Code, or any key that may read or change the project.', action: connect }
    : { icon: 'bot', title: 'Nobody made calls this month', body: 'Callers show here with their spend once they call.', action: connect };
}

// SORT is where every tab starts: the highest spend this month first. It is the one sort the address leaves out.
const SORT: Sort = { key: 'month', dir: 'desc' };
// A column's name in the address where its key is not the word a person reads: ?sort=spend.
const SORT_WORD: Record<string, string> = { month: 'spend', used: 'last-used' };
const SORT_KEY: Record<string, string> = Object.fromEntries(Object.entries(SORT_WORD).map(([key, word]) => [word, key]));

// sortOf reads ?sort=: a column's name, with a minus before it for highest first ("-calls", "name"). A name
// the tab's columns do not sort by is the default.
function sortOf(text: string | null, columns: Column<Spender>[]): Sort {
  if (!text) return SORT;
  const desc = text.startsWith('-');
  const word = desc ? text.slice(1) : text;
  const key = Object.hasOwn(SORT_KEY, word) ? SORT_KEY[word] : word;
  return columns.some((c) => c.key === key && c.sort) ? { key, dir: desc ? 'desc' : 'asc' } : SORT;
}

// sortText is a sort as the address holds it; the default is nothing.
function sortText(s: Sort): string {
  if (s.key === SORT.key && s.dir === SORT.dir) return '';
  return (s.dir === 'desc' ? '-' : '') + (Object.hasOwn(SORT_WORD, s.key) ? SORT_WORD[s.key] : s.key);
}

// TYPING is where a pressed letter is text or a choice, and OVER what opens over the page with keys of its own:
// J and K are theirs there, as in a peek (ui/Peek.tsx).
const TYPING = 'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"], [role="listbox"], [role="menu"]';
const OVER = '[role="dialog"], [role="menu"], [role="listbox"]';

// useRowKeys lets J and K walk the rows of the list drawn in box, as the arrows do once a row has the focus: J
// to the next row, K to the one before, and the first press, with the focus on no row, to the first one. Enter
// then opens the row (the table's own). The kit's table has the arrows only, so the list adds the two letters.
function useRowKeys(box: RefObject<HTMLDivElement | null>): void {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      const step = e.key === 'j' || e.key === 'J' ? 1 : e.key === 'k' || e.key === 'K' ? -1 : 0;
      if (!step || document.querySelector('[aria-modal="true"]')) return;
      const at = e.target instanceof Element ? e.target : null;
      // A tick box is no place to type: J and K move on from it. Any other field keeps its letters.
      if (at && at.closest(TYPING) && !(at instanceof HTMLInputElement && at.type === 'checkbox')) return;
      if (at?.closest(OVER)) return;
      const rows = [...(box.current?.querySelectorAll<HTMLElement>('tr.dtbl-row[tabindex]') ?? [])];
      if (!rows.length) return;
      const from = rows.findIndex((r) => r.contains(document.activeElement));
      const to = from < 0 ? 0 : Math.min(rows.length - 1, Math.max(0, from + step));
      e.preventDefault();
      rows[to].focus();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [box]);
}

// TabCounts is how many rows each tab lists, for the count the header draws on it; none until the keys are read.
export type TabCounts = Partial<Record<KeysTab, number>>;
type OnCounts = (counts: TabCounts | undefined) => void;

type Spend = { data?: SpendReport; error?: unknown; loading: boolean; reload(): void };
type Quotas = ReturnType<typeof useQuotas>;

const TOP = 1000; // the callers one spend answer names; the rest sum into its others row

// spentLine is what the rows spent this month, as their Spend cells show it: "$6,180.82 spent this month." A row
// whose spend is not known (a caller past the top 1,000) makes it a least, "At least $40.00 spent this month.",
// and with no row known to have spent the line says nothing.
function spentLine(rows: Spender[]): string {
  const known = rows.flatMap((r) => (r.month_usd === undefined ? [] : [r.month_usd]));
  const total = money(known.reduce((sum, usd) => sum + usd, 0));
  if (known.length === rows.length) return `${total} spent this month.`;
  return known.some((usd) => usd > 0) ? `At least ${total} spent this month.` : '';
}

// everyone is the project's month by caller, whatever the tab: what the callers the answer names spent, the ones
// it folded into one row included. The calls with no caller are nobody's. Nothing when the answer names no caller.
function everyone(month: SpendReport | undefined): { usd: number } | undefined {
  const rows = (month?.rows ?? []).filter((r) => r.key || r.others);
  if (!rows.some((r) => !r.others)) return undefined;
  return { usd: rows.reduce((sum, r) => sum + (r.cost_usd ?? 0), 0) };
}

// SPEND_BY_CALLER is where the footer's last sentence leads: this month's spend, a row a caller.
// EVERYONE is who that sentence is about, in the three tabs' own nouns: every caller is on one of them.
const EVERYONE = 'All agents, keys and people';
const SPEND_BY_CALLER = `${href('spend')}?by=caller`;

// Table draws a tab: the toolbar, the list with its footer, then the bar of the ticked rows. keys is undefined
// for someone who is not an admin. An admin ticks rows outside Revoked. loading and error are the key list's.
function Table({ tab, query, admin, keys, who, month, week, quotas, rates, former, mine, reload, loading = false, error, onRetry, onNewKey, onCounts, onEmpty }: {
  tab: KeysTab; query: URLSearchParams; admin: boolean; keys?: APIKey[]; who: Map<string, Authors>; month: Spend; week: Spend; quotas: Quotas;
  rates?: Map<string, ErrorRate>; former?: Map<string, string[]>; mine?(k: APIKey): boolean; reload?(): void; loading?: boolean; error?: unknown; onRetry?(): void; onNewKey?(): void; onCounts?: OnCounts;
  onEmpty?(empty: boolean): void;
}) {
  const t = TAB[tab];
  // The list's noun is the tab's for everyone: someone who is not an admin sees every caller on Agents, counted as
  // its agents, so no footer of the tab says "callers".
  const nouns = t.nouns;
  // Revoked is the scope of the two tabs that list keys, for the one who can read them.
  const scoped = admin && tab !== 'people';
  const revokedShown = scoped && query.get('show') === 'revoked';
  // The page opened now: the status and the links read one clock.
  const [now] = useState(() => new Date());
  // A caller's quota by name; none while the quotas load or when they could not be read. Each caller with
  // a quota has a row, with calls or not.
  const byCaller = useMemo(
    () => (quotas.data ? new Map(quotas.data.flatMap((q) => (q.caller !== undefined ? [[q.caller, q] as const] : []))) : undefined),
    [quotas.data],
  );
  const live = useMemo(() => spendersOf(keys, month.data, week.data, [...(byCaller?.keys() ?? [])]), [keys, month.data, week.data, byCaller]);
  const revoked = useMemo(() => revokedOf(keys, month.data, week.data), [keys, month.data, week.data]);
  // The tab's rows: its kinds for an admin. Someone who is not one has callers of no kind, and Agents lists them
  // all. Without the key list nothing says which caller is a key, so a tab that failed to read it lists nothing.
  const { listed, gone } = useMemo(() => {
    if (error !== undefined) return { listed: NO_ROWS, gone: 0 };
    const ofTab = (rows: Spender[]) => (admin ? tabRows(tab, rows) : rows);
    return { listed: ofTab(revokedShown ? revoked : live), gone: admin ? ofTab(revoked).length : 0 };
  }, [error, admin, tab, revokedShown, revoked, live]);
  // The header's count on each tab: the live rows of its kinds. An admin's only, once the key list is read, and
  // People's once spend has named the callers.
  const keyed = admin && !loading && error === undefined;
  const named = month.data !== undefined && week.data !== undefined;
  const sizes = (Object.keys(TAB) as KeysTab[]).map((k) => tabRows(k, live).length).join(' ');
  useEffect(() => {
    const [agents, own, people] = sizes.split(' ').map(Number);
    onCounts?.(keyed ? { agents, keys: own, people: named ? people : undefined } : undefined);
  }, [onCounts, keyed, named, sizes]);
  const fields = useMemo(
    () => fieldsOf({ tab, keyed: admin, revoked: revokedShown, rows: listed, quotas: byCaller, now }),
    [tab, admin, revokedShown, listed, byCaller, now],
  );
  const tools = useListTools({ path: tab, rows: listed, fields, text: TEXT, noun: nouns, keep: KEEP });
  const phone = usePhone();
  // Every spend of the column has the decimals the smallest one under a cent needs, so the digits end on one edge.
  const spendDigits = useMemo(() => totalDecimals(tools.rows.map((r) => r.month_usd ?? 0)), [tools.rows]);
  const columns = useMemo(
    () => SPENDER_COLUMNS({ tab, admin, who, mine, revoked: revokedShown, quotas: byCaller, rates, former, now, phone, spendDigits }),
    [tab, admin, who, mine, revokedShown, byCaller, rates, former, now, phone, spendDigits],
  );
  const cols = useColumns(tab, columns);
  const [density, setDensity] = useDensity(tab);
  // The sort is the address's: a header press writes it there, as one step of the history, so a link, a reload
  // and Back keep it. The scope and the filter stay as they are.
  const sort = useMemo(() => sortOf(query.get('sort'), columns), [query, columns]);
  const setSort = (to: Sort) => {
    const next = new URLSearchParams(query);
    const text = sortText(to);
    if (text) next.set('sort', text);
    else next.delete('sort');
    const s = next.toString();
    navigate(href(tab) + (s ? `?${s}` : ''));
  };
  // A row opens what its name links to: a key's page, and for a caller with no key its calls this month. The
  // name is the row's own link, with its card, so the table gets the click and the keys (onRowClick) and no
  // second link around the name (rowHref).
  const open = (r: Spender) => navigate(r.key ? href('agents', r.name) : callerLink(r.name, now));
  const box = useRef<HTMLDivElement>(null);
  useRowKeys(box);
  // A revoked key takes no action, so Revoked has no boxes. A new filter starts the ticks over.
  const selectable = admin && !revokedShown;
  const sel = useSelection(`${tab} ${revokedShown} ${tools.scope}`, tools.rows.map((r) => r.id));
  const actions = useMemo(() => keyActions({ admin, quotas: quotas.data, noun: t.nouns }), [admin, quotas.data, t]);
  const bulk = useBulk({ noun: t.nouns[1], actions, picked: tools.rows.filter((r) => sel.selected.has(r.id)), onClear: sel.clear, reload, dock: 'foot' });
  const spendFailed = month.error !== undefined || week.error !== undefined;
  const folded = (month.data?.rows ?? []).some((r) => r.others) || (week.data?.rows ?? []).some((r) => r.others);
  // People, and Agents without the key list, are the callers spend names: they wait for spend and fail with it.
  const callers = tab === 'people' || !admin;
  const waiting = loading || (callers && ((month.loading && !month.data) || (week.loading && !week.data)));
  const failure = error ?? (callers ? month.error ?? week.error : undefined);
  const again = () => {
    if (month.error !== undefined) month.reload();
    if (week.error !== undefined) week.reload();
  };
  // Revoked keeps the filter, as it is the same list's other half: all but the state, which a revoked key has none of.
  const show = (v: 'live' | 'revoked') => {
    const next = new URLSearchParams(query);
    next.delete('show');
    if (v === 'revoked') {
      next.delete('status');
      // A state filtered by more than one value, or negated, is a term of q: left there, Revoked, which has
      // no Status field, would read it as a word no row holds.
      const rest = splitTerms(next.get('q') ?? '').filter((t) => parseTerm(t)?.key !== 'status').join(' ');
      if (rest) next.set('q', rest);
      else next.delete('q');
      next.set('show', 'revoked');
    }
    const s = next.toString();
    navigate(href(tab) + (s ? `?${s}` : ''));
  };

  // A tab with no rows at all, live: its empty state holds the filled first action, and the header is told.
  const bare = !waiting && failure === undefined && !revokedShown && listed.length === 0;
  useEffect(() => {
    onEmpty?.(bare);
  }, [onEmpty, bare]);

  // The footer, after the count the list writes ("4 agents"): the tab's revoked keys, a link to them; what the
  // rows shown spent; the notes that explain a figure; what could not be read; and last the project's whole
  // month by caller, whatever the tab, a link to Spend. Someone who is not an admin lists every caller already.
  const all = admin ? everyone(month.data) : undefined;
  const parts: ReactNode[] = [];
  if (gone > 0 && !revokedShown) parts.push(<><a className="link" href={keysHref(tab, { revoked: true })}>{count(gone)} revoked</a>.</>);
  const spent = month.data && !revokedShown ? spentLine(tools.rows) : '';
  if (spent) parts.push(spent);
  if (folded) parts.push(`Spend of ${t.nouns[1]} past the top ${count(TOP)} is summed into one row.`);
  if (!admin) parts.push('Only an admin sees which of them are keys.');
  if (!callers && spendFailed) parts.push(<span className="ky-failed"><span>Could not read spend.</span><Button size="xs" onClick={again}>Try again</Button></span>);
  if (quotas.error !== undefined) parts.push(<span className="ky-failed"><span>Could not read the quotas.</span><Button size="xs" onClick={quotas.reload}>Try again</Button></span>);
  if (all) parts.push(<><a className="link" href={SPEND_BY_CALLER}>{EVERYONE}</a> spent {money(all.usd)} this month.</>);
  // Each sentence is a span of its own, a space between two.
  const footer = parts.length > 0 && parts.map((part, i) => <Fragment key={i}>{i > 0 && ' '}<span>{part}</span></Fragment>);

  return (
    <>
      <Toolbar label={t.label} filters={revokedShown ? 1 : 0} onClear={() => navigate(keysHref(tab))} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {scoped && <Segmented<'live' | 'revoked'> label="Show" value={revokedShown ? 'revoked' : 'live'} options={SHOW} onChange={show} />}
        <SearchField {...tools.search} keyMenu={fields} placeholder={t.search} help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label={t.label} density={density} loading={waiting} error={failure} onRetry={error !== undefined ? onRetry : again}
        {...tools.body} empty={emptyOf(tab, { admin, revoked: revokedShown, onNewKey })} footer={footer} scrollRef={box}>
        <DataTable label={t.label} rows={tools.rows} columns={cols.columns} rowKey={(r) => r.id} sort={sort} onSort={setSort} stickyHeader density={density}
          onRowClick={open}
          rowClass={(r) => (r.key?.revoked_at ? 'dtbl-dim' : undefined)} selected={selectable ? sel.selected : undefined} onSelect={selectable ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (the kit's dock "foot"), as on the other lists. */}
      {selectable && bulk.bar}
      {bulk.drawer}
      {bulk.banner}
    </>
  );
}

// AdminTable reads the keys and who made them. A new round reads both again, keeping the rows it has until
// they answer. After a bulk write it reads the keys, their changes, both spend answers and the quotas again:
// a rename moves a key's spend and its quota to its new name. The error rates are not read again: a rename moves
// no call of the past week, and the changes read again say which name's calls are the key's (ratesByKey).
function AdminTable({ tab, query, month, week, quotas, rates, round, onNewKey, onCounts, onEmpty }: {
  tab: KeysTab; query: URLSearchParams; month: Spend; week: Spend; quotas: Quotas; rates: Map<string, ErrorRate>; round: number; onNewKey?(): void; onCounts?: OnCounts;
  onEmpty?(empty: boolean): void;
}) {
  const me = useSession().principal;
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  // Who created and revoked each key comes from the change log; without it the rows only lose their "by".
  const changes = useAll<Change>('/admin/v1/changes', 'changes', { kind: 'key' });
  const { reload: reloadKeys } = keys;
  const { reload: reloadChanges } = changes;
  useEffect(() => {
    if (!round) return;
    reloadKeys();
    reloadChanges();
  }, [round, reloadKeys, reloadChanges]);
  const who = useMemo(() => authors(changes.items), [changes.items]);
  // The same rows say which names a renamed key had. A call keeps the name its key had when it was made, so the
  // rate of a key renamed this week counts the calls under those names too, and its card opens them.
  const former = useMemo(() => formerByKey(changes.items), [changes.items]);
  const own = useMemo(() => ratesByKey(rates, changes.items), [rates, changes.items]);
  const mine = useMemo(() => (k: APIKey) => me?.kind === 'key' && me.name === k.name, [me]);
  const list = useMemo(() => (Array.isArray(keys.data) ? keys.data : []), [keys.data]);
  const reload = () => {
    keys.reload();
    changes.reload();
    month.reload();
    week.reload();
    quotas.reload();
  };
  // The list draws its own loading and failure, under the toolbar.
  return (
    <Table tab={tab} query={query} admin keys={list} who={who} month={month} week={week} quotas={quotas} rates={own} former={former} mine={mine} reload={reload}
      loading={!keys.data && keys.error === undefined} error={keys.data ? undefined : keys.error} onRetry={keys.reload} onNewKey={onNewKey} onCounts={onCounts} onEmpty={onEmpty} />
  );
}

const NO_AUTHORS = new Map<string, Authors>();

// KeysTable is one tab's list: for an admin the tab's keys or people, else every caller and its spend on Agents.
// round counts the keys made since the page opened: each new one reads the keys again. onCounts hears how many
// rows each tab lists, for the header's tabs, and onEmpty whether the tab has no rows at all: its empty state
// then holds the filled first action, and the header's is an outline one.
export function KeysTable({ tab, query, round = 0, onNewKey, onCounts, onEmpty }: {
  tab: KeysTab; query: URLSearchParams; round?: number; onNewKey?(): void; onCounts?: OnCounts; onEmpty?(empty: boolean): void;
}): ReactElement {
  const admin = can(useSession(), 'admin');
  // The month and the week start where the page opened, so the reads stay the same.
  const [since] = useState(() => {
    const now = new Date();
    return { month: monthStart(now), week: weekStart(now) };
  });
  const month = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', since: since.month, limit: TOP });
  const week = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', since: since.week, limit: TOP });
  const quotas = useQuotas();
  const spec = useMemo(() => errorRateSpec(since.week), [since.week]);
  const errors = useQuery(spec);
  const rates = useMemo(() => errorRates(errors.data), [errors.data]);
  // API keys and People are the key list's: someone who typed the address without the role is sent to Agents.
  if (!admin && tab !== 'agents') {
    return (
      <ListBody count={0} empty={{
        icon: 'lock', title: tab === 'keys' ? 'Only an admin lists API keys' : 'Only an admin lists people',
        body: 'Agents shows every caller and its spend.', action: <Button href={href('agents')}>Open Agents</Button>,
      }} />
    );
  }
  return admin
    ? <AdminTable tab={tab} query={query} month={month} week={week} quotas={quotas} rates={rates} round={round} onNewKey={onNewKey} onCounts={onCounts} onEmpty={onEmpty} />
    : <Table tab={tab} query={query} admin={false} who={NO_AUTHORS} month={month} week={week} quotas={quotas} rates={rates} onEmpty={onEmpty} />;
}
