// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An agent's own page, #/agents/<name>: what the key did in the last 7 days and what it is. Every key has
// one, whether the list calls it an agent or an API key. Its actions are the list's own drawers
// (keys/KeysBulk.tsx), opened for this one key.
import { type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import type { APIKey, Change, SpendReport } from '../../api/types';
import type { BulkResult } from '../../lib/changeSets';
import { ago, count, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import type { ListAction } from '../../ui/BulkBar';
import { ChartCard } from '../../ui/ChartCard';
import { axisText } from '../../ui/charts/axis';
import { BarList } from '../../ui/charts/BarList';
import { LineChart } from '../../ui/charts/LineChart';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { Icon, type IconName } from '../../ui/Icon';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { MoreMenu } from '../../ui/MoreMenu';
import { renameAction } from '../../ui/RenameDrawer';
import { dismissApplied, SetApplied } from '../../ui/SetApplied';
import { StatTile } from '../../ui/StatTile';
import { StatusMark } from '../../ui/StatusIcon';
import { type QueryResult, useQuery } from '../analytics/analytics';
import { grantWords } from '../keys/grants';
import { keyActions } from '../keys/KeysBulk';
import { authors, stampFull } from '../keys/KeysTable';
import { ROLES } from '../keys/NewKey';
import { atLimitWords, limitText, perWindow, type Quota, useQuotas } from '../keys/quota';
import { kindOf, type Spender, weekStart } from '../keys/spenders';
import { callerLink } from '../spend/data';
import { useAll } from '../tenants/tenants';
import { type TraceSummary, traceTokens } from '../traces/list';
import { callerTerm, callsByOperation, dailySpend, dayLabel, errorsSpec, OPS_LIMIT, recentTraceIds, tileSpec, tilesOf, twoWeeksStart } from './agent';
import { clientLabel } from './clients';
import { keyState } from './columns';
import './agent.css';

const CRUMBS = [{ label: 'Agents', href: href('agents') }];
// The tiles that lead to the calls behind them.
const LINKED = new Set(['Spend, 7 days', 'Calls, 7 days']);

function Tiles({ name, since, now }: { name: string; since: string; now: Date }) {
  const spec = useMemo(() => tileSpec(name, since), [name, since]);
  const q = useQuery(spec);
  if (q.error !== undefined && !q.data) return <Card><ErrorState className="sm" error={q.error} onRetry={q.reload} /></Card>;
  return (
    <div className="tiles">
      {tilesOf(q.data).map((t) => (
        <StatTile key={t.label} label={t.label} value={t.value} delta={t.delta} hint={t.hint} loading={q.loading && !q.data}
          href={LINKED.has(t.label) ? callerLink(name, now) : undefined} />
      ))}
    </div>
  );
}

// byKey reads a query answer's first measure by its first key, most first.
function byKey(r: QueryResult | undefined): { key: string; value: number }[] {
  return (r?.rows ?? []).map((row) => ({ key: row.keys[0], value: row.values[0] ?? 0 })).filter((x) => x.value > 0).sort((a, b) => b.value - a.value);
}

const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);

function Charts({ name, since, now }: { name: string; since: string; now: Date }) {
  const daily = useApi<SpendReport>('/admin/v1/spend', { by: 'caller', caller: name, interval: 'day', since: twoWeeksStart(now) });
  const ops = useApi<SpendReport>('/admin/v1/spend', { by: 'operation', caller: name, since, limit: OPS_LIMIT });
  const spec = useMemo(() => errorsSpec(name, since), [name, since]);
  const errors = useQuery(spec);
  const d = dailySpend(daily.data?.rows ?? [], now);
  const week = sum(d.week);
  const calls = useMemo(() => callsByOperation(ops.data?.rows ?? []), [ops.data]);
  const failed = byKey(errors.data);
  return (
    <div className="agp-three">
      <ChartCard title="Spend by day" subtitle="Last 7 days against the 7 before" total={daily.data ? money(week) : undefined} totalHref={callerLink(name, now)}
        loading={daily.loading && !daily.data} error={daily.error} onRetry={daily.reload} empty={week + sum(d.before) === 0 && 'No spend in the last 14 days'}>
        <LineChart label="Spend by day" format={money} axis={(v) => axisText(v, 'usd')} buckets={d.buckets} tick={dayLabel} height={140} legend
          series={[{ key: 'week', label: 'This week', points: d.week, fill: true }, { key: 'before', label: 'Week before', points: d.before, tone: 'compare' }]} />
      </ChartCard>
      <ChartCard title="Calls by operation" subtitle="Last 7 days" total={ops.data ? count(calls.total) : undefined}
        loading={ops.loading && !ops.data} error={ops.error} onRetry={ops.reload} empty={!calls.bars.length && 'No calls in the last 7 days'}>
        {/* The last line sums what the ten busiest leave out. It is no one operation, so it is no link. */}
        <BarList label="Calls by operation" format={count} rows={calls.bars.map((b) => (b.key === undefined
          ? { key: '\u0000others', label: 'Others', value: b.calls }
          : { key: b.key, label: b.key, value: b.calls, href: entityHref('operation', b.key) }))} />
      </ChartCard>
      <ChartCard title="Errors by vendor" subtitle="Last 7 days" total={errors.data ? count(sum(failed.map((r) => r.value))) : undefined}
        loading={errors.loading && !errors.data} error={errors.error} onRetry={errors.reload} empty={!failed.length && 'No failed calls in the last 7 days'}>
        <BarList label="Errors by vendor" format={count} rows={failed.map((r) => ({ key: r.key, label: r.key, value: r.value, tone: 'fail' as const, href: entityHref('vendor', r.key) }))} />
      </ChartCard>
    </div>
  );
}

// The traces table: the status first, the name, three chips, and when it started. A name is text: the table
// makes it the row's link to the trace's page. On a phone the name and the start are the first line and the
// chips the second; a chip says what it is, so it takes no label.
function traceColumns(now: Date): Column<TraceSummary>[] {
  return [
    { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false, cell: (t) => <StatusMark value={t.status} /> },
    { key: 'name', header: 'Trace', phone: 'title', cell: (t) => t.name || t.trace_id },
    { key: 'duration', header: 'Duration', phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} /> },
    { key: 'tokens', header: 'Tokens', phone: 'line', phoneLabel: false, cell: (t) => <TokensChip n={traceTokens(t)} /> },
    { key: 'cost', header: 'Cost', phone: 'line', phoneLabel: false, cell: (t) => <CostChip usd={t.cost_usd} /> },
    { key: 'started', header: 'Started', align: 'right', phone: 'end', cell: (t) => <time dateTime={t.started_at} title={stampFull(t.started_at)}>{ago(t.started_at, now)}</time> },
  ];
}

const traceHref = (t: TraceSummary) => href('traces', 't', t.trace_id);

// RecentTraces is the last five traces the caller's calls carry: the newest calls name them, then the traces
// are read by id. No trace is asked for when no call names one.
function RecentTraces({ name, now }: { name: string; now: Date }) {
  const calls = useApi<{ calls: { trace_id?: string }[] }>('/admin/v1/calls', { q: callerTerm(name), limit: 100 });
  const ids = useMemo(() => recentTraceIds(calls.data?.calls ?? []), [calls.data]);
  const traces = useApi<{ traces: TraceSummary[] }>(ids.length ? '/admin/v1/traces' : null, { q: `trace_id:${ids.join(',')}` });
  const columns = useMemo(() => traceColumns(now), [now]);
  const error = calls.data ? traces.data ? undefined : traces.error : calls.error;
  const loading = error === undefined && (!calls.data || (ids.length > 0 && !traces.data));
  const rows = useMemo(() => [...(traces.data?.traces ?? [])].sort((a, b) => Date.parse(b.started_at) - Date.parse(a.started_at)), [traces.data]);
  const again = () => {
    calls.reload();
    traces.reload();
  };
  const all = callerLink(name, now);
  return (
    <section className="agp-block" aria-labelledby="agp-traces">
      <div className="agp-h">
        <Icon name="trace" size={16} />
        <h2 id="agp-traces">Recent traces</h2>
        <a className="qlink" href={all}>See its calls<Icon name="chevr" size={14} /></a>
      </div>
      <Card>
        {loading || error !== undefined ? <ListBody label="Recent traces" loading={loading} rows={5} error={error} onRetry={again} />
          : rows.length > 0 ? <DataTable label="Recent traces" rows={rows} columns={columns} rowKey={(t) => t.trace_id} rowHref={traceHref} />
            : (
              <EmptyState className="sm" icon="trace" title="No traces yet" action={<Button size="sm" href={all}>Open its calls</Button>}>
                A trace shows here once this agent's calls carry a trace id.
              </EmptyState>
            )}
      </Card>
    </section>
  );
}

// FactCard is one of the page's three cards: an icon and a title, its facts, and its buttons along the bottom edge.
function FactCard({ title, icon, children, actions }: { title: string; icon: IconName; children: ReactNode; actions?: ReactNode }) {
  return (
    <Card className="agp-card" role="group" aria-label={title}>
      <CardHeader title={<><Icon name={icon} size={16} />{title}</>} />
      <div className="agp-body">{children}</div>
      {actions && <div className="agp-foot">{actions}</div>}
    </Card>
  );
}

// Fact is one line of a card: what, and its value.
const Fact = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="agp-fact"><span className="agp-k">{label}</span><span className="agp-v">{children}</span></div>
);

type Quotas = ReturnType<typeof useQuotas>;

// QuotaCard is the caller's quota: what it spent as the card's large amount, over the quota's bar (the qt
// classes of keys/quota.css) and what the limit is and does. Everyone who can read quotas sees it.
function QuotaCard({ q, quotas, revoked, actions }: { q?: Quota; quotas: Quotas; revoked: boolean; actions?: ReactNode }) {
  if (!quotas.data) {
    return (
      <FactCard title="Quota" icon="gauge">
        {quotas.error !== undefined ? <ErrorState className="sm" error={quotas.error} onRetry={quotas.reload} /> : <span className="agp-wait" role="status" aria-label="Loading the quota" />}
      </FactCard>
    );
  }
  // A revoked key makes no call, so nothing is said of what it may spend.
  if (!q) return <FactCard title="Quota" icon="gauge" actions={actions}><p>{revoked ? 'No quota.' : 'No quota. It may spend without a limit of its own.'}</p></FactCard>;
  const over = q.share >= 1;
  const warn = !over && q.share >= q.alert_at;
  const left = q.limit_usd - q.spent_usd;
  return (
    <FactCard title="Quota" icon="gauge" actions={actions}>
      <div className="agp-quota">
        <span className="agp-big">{money(q.spent_usd)}</span>
        <span className={over ? 'qt over' : warn ? 'qt warn' : 'qt'}>
          <span className="qt-bar agp-bar" aria-hidden="true">
            <span className="qt-fill" style={{ width: `${Math.min(100, Math.max(0, q.share * 100))}%` }} />
          </span>
        </span>
        <p>of {limitText(q.limit_usd)} {perWindow(q.window)}. {percent(q.share)} used{left > 0 ? `, ${money(left)} left` : ''}.</p>
      </div>
      <p>At the limit: {atLimitWords(q)}. Alerts at {percent(q.alert_at)}.</p>
      <Fact label="Budget"><EntityLink kind="budget" name={q.budget} mono /></Fact>
    </FactCard>
  );
}

// KeyCard is the key's own facts. Who made and who revoked it come from the key's change rows, as the list
// reads them; without them the lines only lose their "by". round counts the page's writes: each reads them again.
function KeyCard({ k, round, actions }: { k: APIKey; round: number; actions?: ReactNode }) {
  const changes = useAll<Change>('/admin/v1/changes', 'changes', { kind: 'key' });
  const { reload } = changes;
  useEffect(() => {
    if (round) reload();
  }, [round, reload]);
  const who = useMemo(() => authors(changes.items).get(k.name), [changes.items, k.name]);
  const by = (name?: string) => (name ? ` by ${name}` : '');
  return (
    <FactCard title="Key" icon="key" actions={actions}>
      <Fact label="Prefix"><span className="mono">{k.prefix}…</span></Fact>
      <Fact label="Last used">{k.last_used_at ? stampFull(k.last_used_at) : 'Never'}</Fact>
      <Fact label="Created">{stampFull(k.created_at)}{by(who?.created)}</Fact>
      {k.revoked_at && <Fact label="Revoked">{stampFull(k.revoked_at)}{by(who?.revoked)}</Fact>}
    </FactCard>
  );
}

export function AgentPage({ name }: { name: string }): ReactElement {
  const admin = can(useSession(), 'admin');
  // The page opened now: the week, the state and the links read one clock.
  const [now] = useState(() => new Date());
  const since = useMemo(() => weekStart(now), [now]);
  const keys = useApi<APIKey[]>(admin ? '/admin/v1/keys' : null);
  const quotas = useQuotas();
  const [open, setOpen] = useState<{ action: ListAction<Spender>; picked: Spender[] }>();
  const [done, setDone] = useState<{ message: string; result: BulkResult }>();
  // The key renamed from this page, until the key list answers with its new name: the page does not say
  // "No agent named" in between.
  const [renamed, setRenamed] = useState<{ id: string; to: string }>();
  const [round, setRound] = useState(0);

  const list = Array.isArray(keys.data) ? keys.data : undefined;
  const named = list?.find((k) => k.name === name);
  // The kit's link to an agent (EntityLink kind="agent") is addressed by the key's id: it is sent on to the
  // page of the key's name, the one address a page has.
  const byId = named ? undefined : list?.find((k) => k.id === name);
  useEffect(() => {
    if (byId) replaceHash(href('agents', byId.name));
  }, [byId]);
  const key = named ?? (renamed?.to === name ? list?.find((k) => k.id === renamed.id) : undefined);
  const quota = quotas.of('caller', name);
  const live = admin && !!key && !key.revoked_at;
  const row = useMemo<Spender | undefined>(() => key && { id: key.id, name: key.name, kind: kindOf(key), role: key.role, key }, [key]);
  const { reload: reloadKeys } = keys;
  const { reload: reloadQuotas } = quotas;
  const reload = () => {
    reloadKeys();
    reloadQuotas();
    setRound((n) => n + 1);
  };
  // The list's actions, with a rename that takes the page to the new name before the toast says it. One the
  // key cannot take (Remove quota with no quota) is left out.
  const actions = useMemo(() => {
    if (!live || !row) return [];
    const rename = renameAction<Spender>({
      target: (s) => ({ kind: 'key', id: s.key!.id, name: s.name }), oneAtATime: true,
      onRenamed: (to) => {
        setRenamed({ id: row.id, to });
        replaceHash(href('agents', to));
      },
    });
    return keyActions({ admin: true, quotas: quotas.data }).map((a) => (a.key === 'rename' ? rename : a)).filter((a) => !a.why?.([row]));
  }, [live, row, quotas.data]);
  const act = (k: string) => actions.find((a) => a.key === k);
  // A new action takes the last toast away as its drawer opens, as the list does.
  const start = (action: ListAction<Spender>) => {
    if (!row) return;
    if (done) dismissApplied(done.result);
    setDone(undefined);
    setOpen({ action, picked: [row] });
  };
  const button = (k: string, danger = false) => {
    const a = act(k);
    return a && <Button size="sm" variant={danger ? 'ghost' : 'outline'} className={danger ? 'agp-danger' : undefined} onClick={() => start(a)}>{a.label}</Button>;
  };

  const state = key && keyState(key, quota, now);
  const waiting = admin && !list && keys.error === undefined;
  const header = (
    <PageHeader icon="bot" title={name} crumbs={CRUMBS} idChip={key?.id}
      // The mark's words are on the page, so its icon is decoration and a screen reader hears the state once.
      status={state && <StatusMark tone={state.tone} word={state.label} />}
      actions={(!admin || key) && (
        <MoreMenu items={[
          { key: 'calls', label: 'Open its calls', icon: 'calls', run: () => navigate(callerLink(name, now)) },
          ...actions.map((a) => ({ key: a.key, label: a.label, icon: a.icon, danger: a.danger, run: () => start(a) })),
        ]} />
      )} />
  );

  let body: ReactNode;
  if (admin && !list && keys.error !== undefined) body = <Card><ErrorState error={keys.error} onRetry={keys.reload} /></Card>;
  else if (waiting || byId) body = <ListBody label="The agent" loading rows={4} />;
  else if (admin && !key) {
    body = (
      <EmptyState icon="bot" title={`No agent named ${name}`} action={<Button size="sm" href={href('agents')}>Open Agents</Button>}>
        It may have been renamed. A revoked key stays listed under Revoked.
      </EmptyState>
    );
  } else {
    const role = key && ROLES.find((r) => r.role === key.role);
    body = (
      <>
        <Tiles name={name} since={since} now={now} />
        <Charts name={name} since={since} now={now} />
        <RecentTraces name={name} now={now} />
        <div className="agp-three">
          {key && (
            <FactCard title="What it may do" icon="shield" actions={button('role')}>
              <Fact label="Role"><Chip outline size="sm">{key.role}</Chip> {role?.text}</Fact>
              {key.client && <Fact label="Client">{clientLabel(key.client)}</Fact>}
              {key.tenant && <Fact label="Tenant"><EntityLink kind="tenant" name={key.tenant} variant="tag" /></Fact>}
              <Fact label="Grants">
                {key.grants?.length ? <ul className="agp-grants">{key.grants.map((g) => <li key={g}>{grantWords(g)}</li>)}</ul> : 'No extra grants.'}
              </Fact>
            </FactCard>
          )}
          <QuotaCard q={quota} quotas={quotas} revoked={!!key?.revoked_at} actions={(act('quota') || act('unquota')) && <>{button('quota')}{button('unquota')}</>} />
          {key
            ? <KeyCard k={key} round={round} actions={act('rename') && <>{button('rename')}{button('revoke', true)}</>} />
            : <p className="agp-note">Only an admin sees an agent's key and role.</p>}
        </div>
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
