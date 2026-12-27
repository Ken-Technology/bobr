// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The list behind the three tabs of Agents: Agents (the keys made for a client, or with a role beyond call), API
// keys (the other live keys) and People (the callers that match no key, bobr's own included), each row with its
// spend this month and its calls in the last 7 days, from spend by caller (`GET /admin/v1/spend?by=caller`), its
// quota (`GET /admin/v1/quotas`) and its error rate over the week (`POST /admin/v1/query`). Listing keys and every
// key write need the admin role on the server, so only an admin reads them and ticks rows to act on them
// (KeysBulk.tsx): anyone else sees the callers and their spend on Agents, of no known kind. The API answers a
// key's first 12 characters, never the key: a key is shown once, where it is made. A key's name opens its page
// (#/agents/<name>); a row with no key, a person or a caller of no known kind, opens its calls.
import { type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import type { APIKey, Change, SpendReport } from '../../api/types';
import { ago, count, dateShort, money, timeOfDay, utcStamp } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { useBulk } from '../../ui/BulkBar';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { useColumns, useDensity } from '../../ui/columns';
import type { Column } from '../../ui/DataTable';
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
import { monthStart, revokedOf, type Spender, type SpenderKind, spendersOf, weekStart } from './spenders';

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

// stamp is when a key was made or revoked: "3 h ago" within a day, then the date, with the year when it
// isn't now's: "Nov 26", "Nov 26, 2025".
export function stamp(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (now.getTime() - d.getTime() < 86_400_000 || d.getFullYear() === now.getFullYear()) return ago(iso, now);
  return `${dateShort(iso)}, ${d.getFullYear()}`;
}

// stampFull is the date and time in full, for the hover: "Nov 26, 2025, 14:03".
export function stampFull(iso: string): string {
  return `${dateShort(iso)}, ${new Date(iso).getFullYear()}, ${timeOfDay(iso).slice(0, 5)}`;
}

// when is the date and time in full and who, for the hover of a created or revoked cell.
function when(iso: string, by?: string): string {
  return stampFull(iso) + (by ? ` by ${by}` : '');
}

const KIND_WORD: Record<SpenderKind, string> = { key: 'API key', agent: 'Agent', person: 'Person', bobr: 'bobr itself' };

// BOBR_HINT is the hover of the kind of bobr's own callers.
const BOBR_HINT = 'Calls bobr makes on its own: evals for its eval runs, catalog for its catalog probes.';

// QUOTA_LINE is the line under the table when a row has a quota: why its bar and Spend differ.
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
// key you are signed in with. phone places each cell in the two-line row below 768px.
export const SPENDER_COLUMNS = (opts: {
  tab: KeysTab; admin: boolean; who: Map<string, Authors>; mine?(k: APIKey): boolean; revoked?: boolean;
  quotas?: Map<string, Quota>; rates?: Map<string, ErrorRate>; former?: Map<string, string[]>; now: Date;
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
    key: 'name', header: 'Name', phone: 'title', hideable: false, sort: (a, b) => a.name.localeCompare(b.name),
    cell: (r) => (
      <span className="ky-name">
        {r.key
          ? <AgentLink row={r} state={keyState(r.key, opts.quotas?.get(r.name), opts.now, r.calls_7d)} rate={opts.rates?.get(r.name)} former={opts.former?.get(r.name)} now={opts.now} />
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
    // Created: a last use in another year gives its year.
    key: 'used', header: <span title={USED_HINT}>Last used</span>, label: 'Last used', phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => (r.key?.last_used_at ? <span className="ky-nw muted" title={`${utcStamp(r.key.last_used_at)} UTC`}>{stamp(r.key.last_used_at)}</span> : '-'),
    sort: (a, b) => (a.key?.last_used_at ?? '').localeCompare(b.key?.last_used_at ?? ''),
  };
  const client: Column<Spender> = {
    key: 'client', header: 'Client', phone: 'line', phoneLabel: true,
    cell: (r) => (r.key?.client ? <span className="ky-client"><Icon name={clientIcon(r.key.client)} size={14} />{clientLabel(r.key.client)}</span> : '-'),
    sort: (a, b) => (clientLabel(a.key?.client) ?? '').localeCompare(clientLabel(b.key?.client) ?? ''),
  };
  const role: Column<Spender> = {
    key: 'role', header: 'Role', phone: 'line', phoneLabel: true,
    cell: (r) => (r.key ? <RoleCell k={r.key} /> : '-'),
    sort: (a, b) => (a.role ?? '').localeCompare(b.role ?? ''),
  };
  const month: Column<Spender> = {
    key: 'month', header: 'Spend', align: 'right', phone: 'end', sortFirst: 'desc',
    cell: (r) => (r.month_usd === undefined ? '-' : money(r.month_usd)), sort: (a, b) => num(a.month_usd) - num(b.month_usd),
  };
  const quota: Column<Spender> = {
    // Sorted by the share used, a row with no quota under every row with one.
    key: 'quota', header: 'Quota', phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => {
      const q = opts.quotas?.get(r.name);
      return q ? <QuotaLine q={q} /> : '-';
    },
    sort: (a, b) => num(opts.quotas?.get(a.name)?.share) - num(opts.quotas?.get(b.name)?.share),
  };
  const calls: Column<Spender> = {
    key: 'calls', header: 'Calls, 7 days', align: 'right', phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => (r.calls_7d === undefined ? '-' : count(r.calls_7d)), sort: (a, b) => num(a.calls_7d) - num(b.calls_7d),
  };
  const errors: Column<Spender> = {
    key: 'errors', header: 'Error rate, 7 days', align: 'right', phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => {
      const rate = opts.rates?.get(r.name);
      return rate ? <ErrorCell rate={rate} /> : '-';
    },
    sort: (a, b) => num(opts.rates?.get(a.name)?.rate) - num(opts.rates?.get(b.name)?.rate),
  };
  const created: Column<Spender> = {
    // The date on one line; who made the key is in its tooltip. Off until ticked in the columns menu, so the
    // table keeps to its box at 1280px.
    key: 'created', header: 'Created', phone: 'hide', hidden: true, sortFirst: 'desc',
    cell: (r) => (r.key ? <span className="ky-nw" title={when(r.key.created_at, opts.who.get(r.name)?.created)}>{stamp(r.key.created_at)}</span> : '-'),
    sort: (a, b) => (a.key?.created_at ?? '').localeCompare(b.key?.created_at ?? ''),
  };
  const revoked: Column<Spender> = {
    key: 'revoked', header: 'Revoked', hideable: false, phone: 'line', phoneLabel: true, sortFirst: 'desc',
    cell: (r) => {
      if (!r.key?.revoked_at) return '-';
      const by = opts.who.get(r.key.name)?.revoked;
      return <span className="ky-nw" title={`Revoked ${when(r.key.revoked_at, by)}`}>{stamp(r.key.revoked_at)}{by ? ` by ${local(by)}` : ''}</span>;
    },
    sort: (a, b) => (a.key?.revoked_at ?? '').localeCompare(b.key?.revoked_at ?? ''),
  };
  const usage = [month, quota, calls, errors];
  if (opts.tab === 'people') return [name, kind, ...usage];
  if (!opts.admin) return [name, ...usage];
  return [status, name, ...(opts.revoked ? [revoked] : []), used, ...(opts.tab === 'agents' ? [client] : []), role, ...usage, created];
};

const TAB: Record<KeysTab, { label: string; nouns: [one: string, many: string]; search: string; kinds: SpenderKind[] }> = {
  agents: { label: 'Agents', nouns: ['agent', 'agents'], search: 'Search agents', kinds: ['agent'] },
  keys: { label: 'API keys', nouns: ['API key', 'API keys'], search: 'Search API keys', kinds: ['key'] },
  people: { label: 'People', nouns: ['person', 'people'], search: 'Search people', kinds: ['person', 'bobr'] },
};
const CALLERS: [one: string, many: string] = ['caller', 'callers'];
const SHOW: { value: 'live' | 'revoked'; label: string }[] = [{ value: 'live', label: 'Live' }, { value: 'revoked', label: 'Revoked' }];
// The address parameters that are no part of the filter: the scope.
const KEEP = ['show'];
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
    out.push({ key: 'role', label: 'Role', values: ['call', 'read', 'change', 'admin'], negatable: true, many: true, get: (r) => r.role });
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
  out.push({ key: 'spend', label: 'Spend', number: true, format: (v) => money(Number(v)), get: (r) => r.month_usd });
  out.push({ key: 'calls', label: 'Calls, 7 days', number: true, format: (v) => count(Number(v)), get: (r) => r.calls_7d });
  return out;
}

// emptyOf is what a tab with no row says: an icon, a title, one sentence and one action. The action is outline:
// the header holds the page's one filled button.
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
      icon: 'key', title: 'No API keys yet', body: 'An API key lets an app make AI calls through bobr and nothing else.',
      action: o.onNewKey && <Button onClick={o.onNewKey}>New key</Button>,
    };
  }
  const connect = <Button href={connectHref()}>Connect an agent</Button>;
  return o.admin
    ? { icon: 'bot', title: 'No agents yet', body: 'An agent is a key made for a client such as Claude Code, or any key that may read or change the project.', action: connect }
    : { icon: 'bot', title: 'Nobody made calls this month', body: 'Callers show here with their spend once they call.', action: connect };
}

const SORT = { key: 'month', dir: 'desc' } as const;

// TabCounts is how many rows each tab lists, for the count the header draws on it; none until the keys are read.
export type TabCounts = Partial<Record<KeysTab, number>>;
type OnCounts = (counts: TabCounts | undefined) => void;

type Spend = { data?: SpendReport; error?: unknown; loading: boolean; reload(): void };
type Quotas = ReturnType<typeof useQuotas>;

const TOP = 1000; // the callers one spend answer names; the rest sum into its others row

const plural = (n: number, one: string, many: string) => `${count(n)} ${n === 1 ? one : many}`;

// spendLine says how many of the rows listed spent how much this month: "3 of 4 agents spent $9.00 this month."
// Its amount is what those rows spent, as their Spend cells show it, not the project's whole month. A row whose
// spend is not known (a caller past the top 1,000) makes both a least, "At least 1 of 4 agents spent $40.00 or
// more this month.", and with no row known to have spent the line says nothing.
function spendLine(rows: Spender[], one: string, many: string): string {
  const known = rows.flatMap((r) => (r.month_usd === undefined ? [] : [r.month_usd]));
  const named = known.filter((usd) => usd > 0).length;
  const total = money(known.reduce((sum, usd) => sum + usd, 0));
  const all = plural(rows.length, one, many);
  if (known.length === rows.length) return `${count(named)} of ${all} spent ${total} this month.`;
  return named > 0 ? `At least ${count(named)} of ${all} spent ${total} or more this month.` : '';
}

// Table draws a tab: the toolbar, the bulk bar, then the list with the lines under its table. keys is undefined
// for someone who is not an admin. An admin ticks rows outside Revoked. loading and error are the key list's.
function Table({ tab, query, admin, keys, who, month, week, quotas, rates, former, mine, reload, loading = false, error, onRetry, onNewKey, onCounts }: {
  tab: KeysTab; query: URLSearchParams; admin: boolean; keys?: APIKey[]; who: Map<string, Authors>; month: Spend; week: Spend; quotas: Quotas;
  rates?: Map<string, ErrorRate>; former?: Map<string, string[]>; mine?(k: APIKey): boolean; reload?(): void; loading?: boolean; error?: unknown; onRetry?(): void; onNewKey?(): void; onCounts?: OnCounts;
}) {
  const t = TAB[tab];
  const nouns = admin ? t.nouns : CALLERS;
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
    const ofTab = (rows: Spender[]) => (admin ? rows.filter((r) => r.kind !== undefined && t.kinds.includes(r.kind)) : rows);
    return { listed: ofTab(revokedShown ? revoked : live), gone: admin ? ofTab(revoked).length : 0 };
  }, [error, admin, t, revokedShown, revoked, live]);
  // The header's count on each tab: the live rows of its kinds. An admin's only, once the key list is read, and
  // People's once spend has named the callers.
  const keyed = admin && !loading && error === undefined;
  const named = month.data !== undefined && week.data !== undefined;
  const sizes = (Object.keys(TAB) as KeysTab[]).map((k) => live.filter((r) => r.kind !== undefined && TAB[k].kinds.includes(r.kind)).length).join(' ');
  useEffect(() => {
    const [agents, own, people] = sizes.split(' ').map(Number);
    onCounts?.(keyed ? { agents, keys: own, people: named ? people : undefined } : undefined);
  }, [onCounts, keyed, named, sizes]);
  const fields = useMemo(
    () => fieldsOf({ tab, keyed: admin, revoked: revokedShown, rows: listed, quotas: byCaller, now }),
    [tab, admin, revokedShown, listed, byCaller, now],
  );
  const tools = useListTools({ path: tab, rows: listed, fields, text: TEXT, noun: nouns, keep: KEEP });
  const columns = useMemo(
    () => SPENDER_COLUMNS({ tab, admin, who, mine, revoked: revokedShown, quotas: byCaller, rates, former, now }),
    [tab, admin, who, mine, revokedShown, byCaller, rates, former, now],
  );
  const cols = useColumns(tab, columns);
  const [density, setDensity] = useDensity(tab);
  // A revoked key takes no action, so Revoked has no boxes. A new filter starts the ticks over.
  const selectable = admin && !revokedShown;
  const sel = useSelection(`${tab} ${revokedShown} ${tools.scope}`, tools.rows.map((r) => r.id));
  const actions = useMemo(() => keyActions({ admin, quotas: quotas.data }), [admin, quotas.data]);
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

  // One line of figures (who spent how much, the revoked keys), then what a quota counts.
  const lines: ReactNode[] = [];
  const figures = [
    month.data && listed.length > 0 && !revokedShown ? spendLine(listed, nouns[0], nouns[1]) : '',
    gone > 0 && !revokedShown ? `${plural(gone, 'revoked key is', 'revoked keys are')} under Revoked.` : '',
  ].filter(Boolean).join(' ');
  if (figures) lines.push(figures);
  if (folded) lines.push(`Spend of callers past the top ${count(TOP)} is summed into one row.`);
  if (byCaller && listed.some((r) => byCaller.has(r.name))) lines.push(QUOTA_LINE);
  if (!admin) lines.push('Only an admin sees which callers are keys.');

  return (
    <>
      <Toolbar label={t.label} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {scoped && <Segmented<'live' | 'revoked'> label="Show" value={revokedShown ? 'revoked' : 'live'} options={SHOW} onChange={show} />}
        <SearchField {...tools.search} keyMenu={fields} placeholder={t.search} help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label={t.label} density={density} loading={waiting} error={failure} onRetry={error !== undefined ? onRetry : again}
        {...tools.body} empty={emptyOf(tab, { admin, revoked: revokedShown, onNewKey })}>
        <DataTable label={t.label} rows={tools.rows} columns={cols.columns} rowKey={(r) => r.id} sort={SORT} stickyHeader density={density}
          rowClass={(r) => (r.key?.revoked_at ? 'dtbl-dim' : undefined)} selected={selectable ? sel.selected : undefined} onSelect={selectable ? sel.onSelect : undefined} />
        <div className="ky-notes">
          {!callers && spendFailed && (
            <p className="ky-foot ky-failed">
              Could not read spend. <Button size="xs" onClick={again}>Try again</Button>
            </p>
          )}
          {quotas.error !== undefined && (
            <p className="ky-foot ky-failed">
              Could not read the quotas. <Button size="xs" onClick={quotas.reload}>Try again</Button>
            </p>
          )}
          {lines.map((l, i) => <p key={i} className="ky-foot">{l}</p>)}
        </div>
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
function AdminTable({ tab, query, month, week, quotas, rates, round, onNewKey, onCounts }: {
  tab: KeysTab; query: URLSearchParams; month: Spend; week: Spend; quotas: Quotas; rates: Map<string, ErrorRate>; round: number; onNewKey?(): void; onCounts?: OnCounts;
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
      loading={!keys.data && keys.error === undefined} error={keys.data ? undefined : keys.error} onRetry={keys.reload} onNewKey={onNewKey} onCounts={onCounts} />
  );
}

const NO_AUTHORS = new Map<string, Authors>();

// KeysTable is one tab's list: for an admin the tab's keys or people, else every caller and its spend on Agents.
// round counts the keys made since the page opened: each new one reads the keys again. onCounts hears how many
// rows each tab lists, for the header's tabs.
export function KeysTable({ tab, query, round = 0, onNewKey, onCounts }: { tab: KeysTab; query: URLSearchParams; round?: number; onNewKey?(): void; onCounts?: OnCounts }): ReactElement {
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
    ? <AdminTable tab={tab} query={query} month={month} week={week} quotas={quotas} rates={rates} round={round} onNewKey={onNewKey} onCounts={onCounts} />
    : <Table tab={tab} query={query} admin={false} who={NO_AUTHORS} month={month} week={week} quotas={quotas} rates={rates} />;
}
