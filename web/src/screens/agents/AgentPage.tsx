// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An agent's own page, #/agents/<name>: what the key did in the last 7 days and what it is. Every key has
// one, whether the list calls it an agent or an API key, and the page calls it what its list does (KINDS). Its
// actions are the list's own drawers (keys/KeysBulk.tsx), opened for this one key. It is an admin's page: only an
// admin reads the keys, so anyone else gets one state that says so (AdminOnly).
//
// Its header is a record's: the tabs, then an outline way to its calls, the More menu with every action the key
// takes, and last the page's one filled button, Set quota, or Connect for a key that is not in use (never used,
// or revoked). The tabs are the page's sections (agent.ts, AGENT_TABS): the overview holds all of them, as the
// first screen of a record does, Traces lists more of its traces or calls, and Access holds what the key may do,
// its quota and the key alone. A card also has the buttons of what it shows, but the filled one: Set quota is on
// the page once. Each tile has the week before under its number (agent.ts, tilesOf) and opens the calls behind
// it. The chart cards of a row are one height, and the cards of facts each as tall as what it holds.
import { type ReactElement, type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { APIKey, CallRow, Change, SpendReport } from '../../api/types';
import type { BulkResult } from '../../lib/changeSets';
import { code } from '../../lib/describeChange';
import { ago, costDecimals, count, dateTime, money, NONE, percent, stampFull } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, replaceHash } from '../../shell/route';
import { BlockHead } from '../../ui/BlockHead';
import type { ListAction } from '../../ui/BulkBar';
import { ChangeLine } from '../../ui/ChangeLine';
import { ChartCard } from '../../ui/ChartCard';
import { axisText } from '../../ui/charts/axis';
import { BarList } from '../../ui/charts/BarList';
import { LineChart } from '../../ui/charts/LineChart';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import type { IconName } from '../../ui/Icon';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader, Tabs } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { Meter } from '../../ui/Meter';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { renameAction } from '../../ui/RenameDrawer';
import { dismissApplied, SetApplied } from '../../ui/SetApplied';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { KeyValues } from '../../ui/ValueRows';
import { type QueryResult, useQuery } from '../analytics/analytics';
import { resetsText } from '../budget/budget';
import type { BudgetList } from '../budgets/budgets';
import { grantWords } from '../keys/grants';
import { keyActions } from '../keys/KeysBulk';
import { connectHref } from '../keys/Keys';
import { authors } from '../keys/KeysTable';
import { roleLabel, ROLES } from '../keys/NewKey';
import { atLimitWords, limitText, perWindow, type Quota, quotaTone, useQuotas } from '../keys/quota';
import { kindOf, type Spender, weekStart } from '../keys/spenders';
import { callerLink } from '../spend/data';
import { useAll } from '../tenants/tenants';
import { type TraceSummary, traceTokens } from '../traces/list';
import {
  AGENT_TABS, type AgentTab, agentHref, attemptsSpec, callerTerm, callsByOperation, callsHref, chartHref, dailySpend, dayLabel, errorsSpec, FAILING_SHARE,
  failingVendors, formerNames, OPS_LIMIT, recentTraceIds, renamedTo, tabOf, tileSpec, tilesOf, twoWeeksStart,
} from './agent';
import { clientLabel } from './clients';
import { keyState } from './columns';
import { recentCalls, RecentCalls } from './RecentCalls';
import './agent.css';

const AGENTS = { label: 'Agents', href: href('agents') };
// What the page calls its key, as the tab that lists it does: an agent under Agents, a key under API keys. The
// key's kind is known once the keys are read; until then, and for a name no key has, the page is an agent's, as its
// address is.
const KINDS: Record<'agent' | 'key', { noun: string; icon: IconName; crumbs: { label: string; href: string }[] }> = {
  agent: { noun: 'agent', icon: 'bot', crumbs: [AGENTS] },
  key: { noun: 'key', icon: 'key', crumbs: [AGENTS, { label: 'API keys', href: href('keys') }] },
};
// A key that was never renamed: one list for every draw, so the reads that hold it are asked once.
const NO_NAMES: string[] = [];
// How many traces or calls the block lists: a few on the overview, more on the tab that holds them alone.
const RECENT = 5;
const RECENT_TAB = 25;

// former are the names a renamed key had (formerNames): the tiles, the failed attempts and the traces count the
// calls made under them too, and the links to its calls list them (callsHref). A tile counts the last 7 days, so
// its link lists those days' calls, and every tile has one (agent.ts, TILES): the chevron by its label says so on
// all four or on none.
function Tiles({ name, former, since, now }: { name: string; former: string[]; since: string; now: Date }) {
  const spec = useMemo(() => tileSpec(name, since, former), [name, since, former]);
  const q = useQuery(spec);
  if (q.error !== undefined && !q.data) return <Card><ErrorState className="sm" error={q.error} onRetry={q.reload} /></Card>;
  return (
    <div className="tiles">
      {tilesOf(q.data).map((t) => (
        <StatTile key={t.label} label={t.label} value={t.value} delta={t.delta} hint={t.hint} loading={q.loading && !q.data}
          href={t.list && callsHref(name, former, now, { week: true, ...t.list })} />
      ))}
    </div>
  );
}

// byKey reads a query answer's first measure by its first key, most first.
function byKey(r: QueryResult | undefined): { key: string; value: number }[] {
  return (r?.rows ?? []).map((row) => ({ key: row.keys[0], value: row.values[0] ?? 0 })).filter((x) => x.value > 0).sort((a, b) => b.value - a.value);
}

const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);

function Charts({ name, former, since, now }: { name: string; former: string[]; since: string; now: Date }) {
  const daily = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', caller: name, interval: 'day', since: twoWeeksStart(now) });
  const ops = useApi<SpendReport>('/admin/v1/spend', { by: 'operation', caller: name, since, limit: OPS_LIMIT });
  const spec = useMemo(() => errorsSpec(name, since, former), [name, since, former]);
  const errors = useQuery(spec);
  // Every attempt by vendor, for the share of a vendor's attempts that failed: without an answer no vendor is
  // known to be failing, and every bar keeps the neutral fill.
  const sentSpec = useMemo(() => attemptsSpec(name, since, former), [name, since, former]);
  const sent = useQuery(sentSpec);
  const d = dailySpend(daily.data?.rows ?? [], now);
  const week = sum(d.week);
  const calls = useMemo(() => callsByOperation(ops.data?.rows ?? []), [ops.data]);
  const failed = byKey(errors.data);
  const failing = useMemo(() => failingVendors(byKey(errors.data), byKey(sent.data)), [errors.data, sent.data]);
  // Each total opens the calls it counts, the week's, and each card's expand control the chart large on a dashboard.
  const calledHref = callsHref(name, former, now, { week: true });
  return (
    <div className="agp-three">
      <ChartCard title="Spend by day" subtitle="Last 7 days against the 7 before" total={daily.data ? money(week) : undefined} totalHref={calledHref}
        expandHref={chartHref(name, former, now, 'spend')}
        loading={daily.loading && !daily.data} error={daily.error} onRetry={daily.reload} empty={week + sum(d.before) === 0 && 'No spend in the last 14 days'}>
        {/* The last day is today, which still runs: the chart gets each day as the time it began and the time the
            page read at, so it draws the step into today dashed and names it "Today so far", as Spend and the
            dashboards do. A plain date tells it no day. */}
        <LineChart label="Spend by day" format={money} axis={(v) => axisText(v, 'usd')} buckets={d.buckets.map((day) => `${day}T00:00:00Z`)}
          tick={(b) => dayLabel(b.slice(0, 10))} now={now} height={140} legend
          series={[{ key: 'week', label: 'This week', points: d.week, fill: true }, { key: 'before', label: 'Week before', points: d.before, tone: 'compare' }]} />
      </ChartCard>
      <ChartCard title="Calls by operation" subtitle="Last 7 days" total={ops.data ? count(calls.total) : undefined} totalHref={calledHref}
        expandHref={chartHref(name, former, now, 'calls')}
        loading={ops.loading && !ops.data} error={ops.error} onRetry={ops.reload} empty={!calls.bars.length && 'No calls in the last 7 days'}>
        {/* The last line sums what the ten busiest leave out. It is no one operation, so it is no link. */}
        <BarList tall label="Calls by operation" format={count} rows={calls.bars.map((b) => (b.key === undefined
          ? { key: '\u0000others', label: 'Others', value: b.calls }
          : { key: b.key, label: b.key, value: b.calls, href: entityHref('operation', b.key) }))} />
      </ChartCard>
      {/* Named for what it counts: the attempts that failed, more than the calls the Error rate tile counts, since a
          call the next vendor answered still had one. Its total opens those attempts in the call list. A bar is the
          neutral fill, as the operations' beside it: red is for a vendor that is failing for this caller, more
          than a twentieth of its attempts (agent.ts, failingVendors), not for every vendor the card lists. The
          card says so under its bars whenever one of them is red: the red swatch, then the rule in a line. An
          attempt that failed before it reached a vendor has none: its bar says "No vendor", leads nowhere and is
          never the red of a vendor that is failing. */}
      <ChartCard title="Failed attempts by vendor" subtitle="Last 7 days" total={errors.data ? count(sum(failed.map((r) => r.value))) : undefined}
        totalHref={callsHref(name, former, now, { week: true, failed: true })} expandHref={chartHref(name, former, now, 'errors')}
        loading={errors.loading && !errors.data} error={errors.error} onRetry={errors.reload} empty={!failed.length && 'No failed attempts in the last 7 days'}
        caption={failed.some((r) => r.key !== '' && failing.has(r.key)) && (
          <span className="agp-key"><i className="ch-sw ch-fail" aria-hidden="true" />Over {percent(FAILING_SHARE)} of the vendor's attempts failed</span>
        )}>
        <BarList tall label="Failed attempts by vendor" format={count} rows={failed.map((r) => (r.key === ''
          ? { key: '\u0000none', label: 'No vendor', value: r.value }
          : { key: r.key, label: r.key, value: r.value, tone: failing.has(r.key) ? 'fail' as const : undefined, href: entityHref('vendor', r.key) }))} />
      </ChartCard>
    </div>
  );
}

// The traces table: the status first, the name, three chips, and when it started. A name is text: the table
// makes it the row's link to the trace's page. On a phone the name and the start are the first line and the
// chips the second; a chip says what it is, so it takes no label. costDigits is the decimals every cost of the
// column has (the kit's costDecimals over the traces listed), so the column has one precision.
function traceColumns(now: Date, costDigits: number): Column<TraceSummary>[] {
  return [
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false, cell: (t) => <StatusMark value={t.status} /> },
    { key: 'name', header: 'Trace', phone: 'title', cell: (t) => t.name || t.trace_id },
    { key: 'duration', header: 'Duration', phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} /> },
    { key: 'tokens', header: 'Tokens', phone: 'line', phoneLabel: false, cell: (t) => <TokensChip n={traceTokens(t)} /> },
    { key: 'cost', header: 'Cost', phone: 'line', phoneLabel: false, cell: (t) => <CostChip usd={t.cost_usd} digits={costDigits} /> },
    { key: 'started', header: 'Started', align: 'right', phone: 'end', cell: (t) => <time dateTime={t.started_at} title={dateTime(t.started_at)}>{ago(t.started_at, now)}</time> },
  ];
}

const traceHref = (t: TraceSummary) => href('traces', 't', t.trace_id);

type CallsRead = ReturnType<typeof useApi<{ calls: CallRow[] }>>;

// useRecent reads the last traces the caller's calls carry: the newest calls name them, then the traces are read
// by id, most of them at most. No trace is asked for when no call names one. A call sent outside a trace has a
// trace id of its own and is in no trace list, since a trace lists once a span was sent for it. calls is the page's
// read of the caller's newest calls. listed says both reads have answered, and traces the traces they found,
// newest first. The page reads it once, for the block and for the tab that is named for what the block lists.
//
// A read for more of them (the tab that lists 25 where the overview lists five) or for other names (the key
// renamed) is a new request, and its answer is not there yet. While it is out the hook answers what the last
// answer said, cut to most: the block keeps its title and its rows and the tab its name, with no skeleton over
// rows the page has. traced is whether the last answer listed a trace, undefined before the first one: a read
// that failed keeps the name too, over its error.
function useRecent(calls: CallsRead, most: number) {
  const made = calls.data?.calls;
  const ids = useMemo(() => recentTraceIds(made ?? [], most), [made, most]);
  const traces = useApi<{ traces: TraceSummary[] }>(ids.length ? '/admin/v1/traces' : null, { q: `trace_id:${ids.join(',')}` });
  const error = calls.data ? traces.data ? undefined : traces.error : calls.error;
  const loading = error === undefined && (!calls.data || (ids.length > 0 && !traces.data));
  const rows = useMemo(() => [...(traces.data?.traces ?? [])].sort((a, b) => Date.parse(b.started_at) - Date.parse(a.started_at)), [traces.data]);
  const listed = !loading && error === undefined;
  // Set while drawing, as an answer arrives: made and rows are the same lists from draw to draw.
  const [last, setLast] = useState<{ made?: CallRow[]; rows: TraceSummary[] }>();
  if (listed && (last?.made !== made || last?.rows !== rows)) setLast({ made, rows });
  const again = () => {
    calls.reload();
    traces.reload();
  };
  if (loading && last) return { made: last.made, rows: last.rows.slice(0, most), error, loading: false, again, listed: true, traced: last.rows.length > 0 };
  return { made, rows, error, loading, again, listed, traced: listed ? rows.length > 0 : last && last.rows.length > 0 };
}

type Recent = ReturnType<typeof useRecent>;

// listsTraces says what the block lists, and so what it and its tab are named for: traces when a call of the key
// has a listed trace, else its calls, as the last answer said (useRecent, traced). Before the first answer it is
// what its key most likely lists: an agent's traces, a key's calls.
const listsTraces = (recent: Recent, kind: 'agent' | 'key'): boolean => recent.traced ?? (kind === 'agent');

// RecentTraces is the block of those traces (useRecent). When the key has calls and none of them a listed trace,
// the block is Recent calls and lists its latest calls instead. It never says there are no traces of a key that
// has calls. With no call to list the block is Recent calls too, so its title and its sentence name one thing.
// former are the names a renamed key had: the way to all its calls lists them under those too. kind is what the
// page calls the key. unused says the key is live and was never used: only then are its calls still to come. rows
// is how many it lists at most.
function RecentTraces({ name, former, now, recent, kind, unused, rows: most = RECENT }: {
  name: string; former: string[]; now: Date; recent: Recent; kind: 'agent' | 'key'; unused: boolean; rows?: number;
}) {
  const { made, rows, error, loading, again, listed } = recent;
  const columns = useMemo(() => traceColumns(now, costDecimals(rows.map((t) => t.cost_usd))), [now, rows]);
  const all = callsHref(name, former, now);
  const asTraces = listsTraces(recent, kind);
  const title = asTraces ? 'Recent traces' : 'Recent calls';
  const { noun } = KINDS[kind];
  return (
    <section className="agp-block" aria-labelledby="agp-traces">
      {/* The link opens the caller's calls whatever the block lists, so it names them, where "See all" alone would
          promise every trace. The header's own way to them is "See its calls". */}
      <BlockHead id="agp-traces" icon={asTraces ? 'trace' : 'calls'} title={title} all={{ href: all, label: 'See all calls' }} />
      <Card>
        {!listed ? <ListBody label={title} loading={loading} rows={RECENT} error={error} onRetry={again} />
          : rows.length > 0 ? <DataTable label="Recent traces" rows={rows} columns={columns} rowKey={(t) => t.trace_id} rowHref={traceHref} />
            : made?.length ? <RecentCalls calls={made} now={now} rows={most} />
              : (
                // "Yet" is true only of a live key that was never used. The ledger may hold none of the calls of a
                // key that made some (its rows aged out), and a revoked key makes no more.
                <EmptyState className="sm" icon="calls" title={unused ? 'No calls yet' : 'No calls to list'} action={<Button size="sm" href={all}>Open its calls</Button>}>
                  {unused ? `Its calls and traces show here once this ${noun} makes a call.` : `None of this ${noun}'s calls is kept now.`}
                </EmptyState>
              )}
      </Card>
    </section>
  );
}

// FactCard is one of the page's three cards: an icon and a title, its facts, and its buttons under them. The
// buttons are the actions on what the card shows, and the page has them nowhere else. end is what the head says
// after the title: the role's tag, when the quota starts again. The three are one row, each card as tall as what
// it holds, its buttons under its last fact (agent.css).
function FactCard({ title, icon, end, children, actions }: { title: string; icon: IconName; end?: ReactNode; children: ReactNode; actions?: ReactNode }) {
  return (
    <Card className="agp-card" role="group" aria-label={title}>
      <CardHeader title={title} icon={icon}>{end}</CardHeader>
      <div className="agp-body">{children}</div>
      {actions && <div className="agp-foot">{actions}</div>}
    </Card>
  );
}

// A card's facts are the kit's table of keys and values (KeyValues), its keys in the text font.
type Facts = [key: string, value: ReactNode][];

type Quotas = ReturnType<typeof useQuotas>;

// QuotaCard is the caller's quota: what it spent as the card's large amount, over the kit's meter (amber from
// the quota's alert on, red once it is used up and blocks, as in the list: keys/quota.tsx, quotaTone) and what the
// limit is and does. Its head says when the quota's window starts again. A quota is a budget, and the budget list
// is the read that holds that time (budgets, which the page reads for a caller with a quota and again with each
// of its writes), written as the budget's own page writes it ("Resets Jan 1, 00:00 UTC"). Without an answer the
// head says nothing of it: the card is whole without the line.
function QuotaCard({ q, quotas, budgets, revoked, actions }: { q?: Quota; quotas: Quotas; budgets?: BudgetList; revoked: boolean; actions?: ReactNode }) {
  const budget = q && budgets?.budgets?.find((b) => b.name === q.budget);
  const resets = budget ? resetsText(budget) : null;
  if (!quotas.data) {
    return (
      <FactCard title="Quota" icon="gauge">
        {quotas.error !== undefined ? <ErrorState className="sm" error={quotas.error} onRetry={quotas.reload} /> : <span className="agp-wait" role="status" aria-label="Loading the quota" />}
      </FactCard>
    );
  }
  // A revoked key makes no call, so nothing is said of what it may spend.
  if (!q) return <FactCard title="Quota" icon="gauge" actions={actions}><p>{revoked ? 'No quota.' : 'No quota. It may spend without a limit of its own.'}</p></FactCard>;
  const left = q.limit_usd - q.spent_usd;
  return (
    <FactCard title="Quota" icon="gauge" actions={actions} end={resets && <span className="agp-sub">{resets}</span>}>
      <div className="agp-quota">
        <span className="agp-big">{money(q.spent_usd)}</span>
        <Meter value={q.share} label="Quota used" text={`${percent(q.share)} used`} tone={quotaTone(q)} />
        <p>of {limitText(q.limit_usd)} {perWindow(q.window)}. {percent(q.share)} used{left > 0 ? `, ${money(left)} left` : ''}.</p>
      </div>
      <p>At the limit: {atLimitWords(q)}. Alerts at {percent(q.alert_at)}.</p>
      {/* The budget is the kit's tag for one, as a tenant's page draws its quota's: a name, not an id in mono. */}
      <KeyValues plain rows={[['Budget', <EntityLink kind="budget" name={q.budget} variant="tag" />]]} />
    </FactCard>
  );
}

// KeyCard is the key's own facts, first the client it was made for, when it was made for one: that is a fact of
// the key, and nothing the key may do. Who made and who revoked it come from the key change rows (changes), as the
// list reads them; without them the lines only lose their "by". called says the key has calls: with no last use
// beside them, the server has not written it yet, which is not never.
function KeyCard({ k, changes, called, actions }: { k: APIKey; changes: Change[]; called?: boolean; actions?: ReactNode }) {
  const who = useMemo(() => authors(changes).get(k.name), [changes, k.name]);
  const by = (name?: string) => (name ? ` by ${name}` : '');
  const facts: Facts = [
    ...(k.client ? [['Client', clientLabel(k.client)] as Facts[number]] : []),
    ['Prefix', <span className="mono">{k.prefix}…</span>],
    ['Last used', k.last_used_at ? stampFull(k.last_used_at) : called ? 'Not recorded yet' : 'Never'],
    ['Created', `${stampFull(k.created_at)}${by(who?.created)}`],
    ...(k.revoked_at ? [['Revoked', `${stampFull(k.revoked_at)}${by(who?.revoked)}`] as Facts[number]] : []),
  ];
  return <FactCard title="Key" icon="key" actions={actions}><KeyValues plain rows={facts} /></FactCard>;
}

// AdminOnly is the page for someone who is not an admin: the page is drawn from the key list, which only an admin
// reads, so nothing here can tell a key from a mistyped name. It says so once, with the way back to Agents (which
// lists every caller for this role too) and the caller's calls, and asks the server for nothing.
function AdminOnly({ name }: { name: string }) {
  const [now] = useState(() => new Date());
  return (
    <>
      <PageHeader icon="bot" title={name} crumbs={KINDS.agent.crumbs} />
      <div className="scroll">
        <div className="content agp">
          <EmptyState icon="lock" title="Only an admin can open an agent's page" action={<Button size="sm" href={href('agents')}>Open Agents</Button>}
            link={{ label: 'Open its calls', href: callerLink(name, now) }}>
            Agents lists every caller and what it spent.
          </EmptyState>
        </div>
      </div>
    </>
  );
}

// AgentPage is #/agents/<name>: the key's page for an admin, and for anyone else the one state that says so.
// The screen is one component for every name, so an address that moves to another agent would keep what the last
// one left: its open drawer, its toast with Undo, its clock. page counts the agents the screen went through, and
// each is drawn as a page of its own. The page's own moves are not another agent: the key renamed here, and an id
// or a former name sent on to the key's name, say where they go first (follow), and the page goes on under it.
// tab is the word after the name in the address (#/agents/<name>/access): a tab of the page is no other agent.
export function AgentPage({ name, tab }: { name: string; tab?: string }): ReactElement {
  const admin = can(useSession(), 'admin');
  const [page, setPage] = useState({ name, n: 0 });
  const next = useRef<{ from: string; to: string } | undefined>(undefined);
  // Set while drawing: the page of the new name is drawn at once, never the last agent's under the new address.
  if (page.name !== name) setPage({ name, n: next.current?.from === page.name && next.current.to === name ? page.n : page.n + 1 });
  // A move that was followed is used up once its address is drawn.
  useEffect(() => {
    next.current = undefined;
  }, [name]);
  const follow = useCallback((from: string, to: string) => {
    next.current = { from, to };
  }, []);
  return admin ? <KeyPage key={page.n} name={name} tab={tabOf(tab)} onMove={follow} /> : <AdminOnly key={page.n} name={name} />;
}

// onMove hears where the page is about to send its own address, before it does: from the name it has to the next.
// A move keeps the tab the page is on.
function KeyPage({ name, tab, onMove }: { name: string; tab: AgentTab; onMove(from: string, to: string): void }): ReactElement {
  // The page opened now: the week, the state and the links read one clock.
  const [now] = useState(() => new Date());
  const since = useMemo(() => weekStart(now), [now]);
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  const quotas = useQuotas();
  const [open, setOpen] = useState<{ action: ListAction<Spender>; picked: Spender[] }>();
  const [done, setDone] = useState<{ message: string; result: BulkResult }>();
  // The key renamed from this page, until the key list answers with its new name: the page does not say
  // that no key has the name in between.
  const [renamed, setRenamed] = useState<{ id: string; to: string }>();
  // The key change rows say who made and who revoked a key, and which names a renamed key had. Each write of the
  // page reads them again.
  const changes = useAll<Change>('/admin/v1/changes', 'changes', { kind: 'key' });

  const list = Array.isArray(keys.data) ? keys.data : undefined;
  const named = list?.find((k) => k.name === name);
  // The kit's link to an agent (EntityLink kind="agent") is addressed by the key's id: it is sent on to the
  // page of the key's name, the one address a page has.
  const byId = named ? undefined : list?.find((k) => k.id === name);
  useEffect(() => {
    if (!byId) return;
    onMove(name, byId.name);
    replaceHash(agentHref(byId.name, tab), { renamed: true });
    // name is the address this effect leaves.
  }, [byId, onMove]);
  const key = named ?? (renamed?.to === name ? list?.find((k) => k.id === renamed.id) : undefined);
  // An address that holds the name a key had before a rename (a bookmark, Recently viewed) is sent on to the key's
  // page, which says so: movedTo is the name it has now. The rows are asked whatever the address names, so nothing
  // is known of a name until they answered: the page waits, and says no key has the name only then, or when they failed.
  const movedTo = useMemo(() => {
    if (!list || key || byId) return undefined;
    const to = renamedTo(changes.items, name);
    return to !== undefined && list.some((k) => k.name === to) ? to : undefined;
  }, [list, key, byId, changes.items, name]);
  useEffect(() => {
    if (movedTo === undefined) return;
    onMove(name, movedTo);
    replaceHash(agentHref(movedTo, tab), { renamed: true });
    toast({ message: <ChangeLine text={`Opened ${code(movedTo)}, the new name of the key ${code(name)}.`} /> });
    // name is the address this effect leaves: it runs once per move.
  }, [movedTo, onMove]);
  // The same names are the same list from draw to draw: the reads that hold it are not asked again when the keys
  // or the rows are read again and say what they said.
  const formerKey = key ? formerNames(changes.items, key.name).join('\n') : '';
  const former = useMemo(() => (formerKey ? formerKey.split('\n') : NO_NAMES), [formerKey]);
  const quota = quotas.of('caller', name);
  // The budget list says when the quota's window starts again: asked only for a key with a quota, and again
  // with the quota, whose change (a day for a month) moves that time.
  const budgets = useApi<BudgetList>(key && quota ? '/admin/v1/budgets' : null);
  const live = !!key && !key.revoked_at;
  const row = useMemo<Spender | undefined>(() => key && { id: key.id, name: key.name, kind: kindOf(key), role: key.role, key }, [key]);
  const { reload: reloadKeys } = keys;
  const { reload: reloadQuotas } = quotas;
  const { reload: reloadChanges } = changes;
  const { reload: reloadBudgets } = budgets;
  const reload = () => {
    reloadKeys();
    reloadQuotas();
    reloadChanges();
    reloadBudgets();
  };
  // The list's actions, with a rename that takes the page to the new name before the toast says it. One the
  // key cannot take (Remove quota with no quota) is left out.
  const actions = useMemo(() => {
    if (!live || !row) return [];
    const rename = renameAction<Spender>({
      target: (s) => ({ kind: 'key', id: s.key!.id, name: s.name }), oneAtATime: true,
      onRenamed: (to) => {
        setRenamed({ id: row.id, to });
        onMove(row.name, to);
        replaceHash(agentHref(to, tab), { renamed: true });
      },
    });
    return keyActions({ admin: true, quotas: quotas.data }).map((a) => (a.key === 'rename' ? rename : a)).filter((a) => !a.why?.([row]));
  }, [live, row, quotas.data, onMove, tab]);
  const act = (k: string) => actions.find((a) => a.key === k);
  // A new action takes the last toast away as its drawer opens, as the list does.
  const start = (action: ListAction<Spender>) => {
    if (!row) return;
    if (done) dismissApplied(done.result);
    setDone(undefined);
    setOpen({ action, picked: [row] });
  };
  // A card's button for an action: named as the action is, or by label where the card says it in its own words.
  const button = (k: string, danger = false, label?: string) => {
    const a = act(k);
    return a && <Button size="sm" variant={danger ? 'danger' : 'outline'} onClick={() => start(a)}>{label ?? a.label}</Button>;
  };

  // The caller's newest calls, under its former names too, read once the page has a key to show: the calls block
  // lists them, and whether there is one, or more, tells a key that just made its first call from one never used
  // (keyState).
  const calls = useApi<{ calls: CallRow[] }>(key ? '/admin/v1/calls' : null, { q: callerTerm(name, former), limit: 100 });
  const callCount = useMemo(() => (calls.data ? recentCalls(calls.data.calls, 2).length : undefined), [calls.data]);
  const most = tab === 'traces' ? RECENT_TAB : RECENT;
  const recent = useRecent(calls, most);
  const state = key && keyState(key, quota, now, callCount);
  const waiting = !list && keys.error === undefined;
  const kind = key && kindOf(key) === 'key' ? 'key' : 'agent';
  const { noun } = KINDS[kind];
  // A key in use has made a request: one never used, or revoked, is not, and the page's one filled button is then
  // the way to connect an agent (its client's sheet, else the grid of clients). For a key in use it is Set quota,
  // or Change quota where the key has one, in the words of its Quota card: both open the same drawer.
  const inUse = live && (!!key.last_used_at || !!callCount);
  const quotaSet = inUse ? act('quota') : undefined;
  // The menu holds every action the key takes but the filled one, in the order of the cards they also stand on:
  // the role, the quota, then the key's own, Revoke last.
  const more: MoreItem[] = ['role', 'quota', 'unquota', 'rename', 'revoke'].flatMap((k) => {
    const a = act(k);
    return a && a !== quotaSet ? [{ key: a.key, label: a.label, danger: a.danger, run: () => start(a) }] : [];
  });
  // The second tab is named for what its block lists, as the block is: its traces, or its calls when none of them
  // has a listed trace.
  const tabs: { value: AgentTab; label: string; href: string }[] = AGENT_TABS.map((t) => ({
    value: t, label: t === 'overview' ? 'Overview' : t === 'access' ? 'Access' : listsTraces(recent, kind) ? 'Traces' : 'Calls', href: agentHref(name, t),
  }));
  const header = (
    <PageHeader icon={KINDS[kind].icon} title={name} crumbs={KINDS[kind].crumbs} idChip={key?.id}
      // The mark's words are on the page, so its icon is decoration and a screen reader hears the state once.
      status={state && <StatusMark tone={state.tone} word={state.label} />}
      tabs={key && <Tabs value={tab} tabs={tabs} aria-label={`Parts of ${noun} ${name}`} />}
      // A record's header: the outline way to its calls, More, and the one filled button last.
      actions={key && (
        <>
          <Button size="sm" icon="calls" href={callsHref(name, former, now)}>See its calls</Button>
          <MoreMenu label={`More for ${noun} ${name}`} items={more} />
          {quotaSet
            ? <Button size="sm" variant="primary" onClick={() => start(quotaSet)}>{quota ? 'Change quota' : quotaSet.label}</Button>
            : !inUse && <Button size="sm" variant="primary" href={connectHref(key.client ?? '')}>Connect</Button>}
        </>
      )} />
  );

  let body: ReactNode;
  if (!list && keys.error !== undefined) body = <Card><ErrorState error={keys.error} onRetry={keys.reload} /></Card>;
  else if (waiting || byId || movedTo !== undefined || (!key && changes.loading)) body = <ListBody label="The agent" loading rows={4} />;
  else if (!key) {
    body = (
      <EmptyState gone icon="bot" title={`No agent or API key named ${name}`} action={<Button size="sm" href={href('agents')}>Open Agents</Button>}>
        It may have been renamed. A revoked key stays listed under Revoked.
      </EmptyState>
    );
  } else {
    // What else binds what the key may do: the tenant it is bound to. The client it was made for is the key's own
    // fact (KeyCard).
    const bound: Facts = key.tenant ? [['Tenant', <EntityLink kind="tenant" name={key.tenant} variant="tag" />]] : [];
    const rank = ROLES.findIndex((r) => r.role === key.role);
    // The checklist: one line a permission, in the roles' order. The roles build on each other, so a key may do
    // its own role's line and those above it (a check); the lines below are a dash, in the secondary tone, and a
    // screen reader hears "not allowed" after them. A grant is one more thing the key may do, a checked line of
    // its own.
    const may = (
      <ul className="agp-may" aria-label="What it may do">
        {ROLES.map((r, i) => (i <= rank
          ? <li key={r.role}><Icon name="check" size={14} /><span className="agp-may-t">{r.may}</span></li>
          : <li key={r.role} className="off"><span className="agp-dash" aria-hidden="true">{NONE}</span><span className="agp-may-t">{r.may}</span><span className="sr agp-no">, not allowed</span></li>))}
        {/* A grant is worded as the roles' lines above it are, as what the key may do: "Set tenant keys". */}
        {(key.grants ?? []).map((g) => <li key={g}><Icon name="check" size={14} /><span className="agp-may-t">{grantWords(g, true)}</span></li>)}
      </ul>
    );
    const traces = (
      <RecentTraces name={name} former={former} now={now} recent={recent} kind={kind} unused={live && !key.last_used_at} rows={most} />
    );
    // Set quota is on the page once: where the header's filled button is it, the card of a key with no quota has
    // no button. The card of a key with one opens the same drawer as Change quota, beside Remove quota, and the
    // header's filled button then says Change quota too. A key whose filled button is Connect has Set quota in
    // its card.
    const quotaActions = !act('quota') ? undefined
      : quota ? <>{button('quota', false, 'Change quota')}{button('unquota')}</>
        : !quotaSet && button('quota');
    const access = (
      <div className="agp-three agp-cards">
        {/* The role is the kit's soft tag, as in the lists: a ring would read as a button over "Change role". */}
        <FactCard title="What it may do" icon="shield" end={<Chip size="sm">Role: {roleLabel(key.role)}</Chip>} actions={button('role')}>
          {may}
          {bound.length > 0 && <KeyValues plain rows={bound} />}
        </FactCard>
        <QuotaCard q={quota} quotas={quotas} budgets={budgets.data} revoked={!!key.revoked_at} actions={quotaActions} />
        <KeyCard k={key} changes={changes.items} called={!!callCount} actions={act('rename') && <>{button('rename')}{button('revoke', true)}</>} />
      </div>
    );
    // The overview holds every part, and a tab the one it names.
    body = tab === 'traces' ? traces : tab === 'access' ? access : (
      <>
        <Tiles name={name} former={former} since={since} now={now} />
        <Charts name={name} former={former} since={since} now={now} />
        {traces}
        {access}
      </>
    );
  }
  const Drawer = open?.action.Drawer;
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content agp">{body}</div>
      </div>
      {open && Drawer && (
        <Drawer picked={open.picked}
          onClose={() => {
            setOpen(undefined);
            reload();
          }}
          onApplied={(result, message) => {
            setOpen(undefined);
            setDone({ result, message });
            reload();
          }} />
      )}
      {done && <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)} onUndone={reload} />}
    </>
  );
}
