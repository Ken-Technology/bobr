// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Home's four summary tables: at most five rows each and a link to the whole list. Every table starts with the
// row's status, and a row that is not green says why in a pill after its name. The keys and the budgets are the
// get-started row's reads; the other reads are made here, after the row's.
import { type ReactElement, type ReactNode, useCallback } from 'react';
import type { APIKey, SpendReport } from '../../api/types';
import { ago, count, dateShort, money, percent, utcStamp } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { Chip, CostChip, DurationChip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { entityHref } from '../../ui/EntityLink';
import { Button, Card, EmptyState, ErrorState, Icon, type IconName } from '../../ui/kit';
import { Meter } from '../../ui/Meter';
import { StatusMark } from '../../ui/StatusIcon';
import { clientIcon, clientLabel } from '../agents/clients';
import { type QueryResult, useQuery } from '../analytics/analytics';
import { blocks, type BudgetList, type BudgetStatus, fillTone, shownState, STATE_WORDS, ticks, usedText } from '../budgets/budgets';
import { weekStart } from '../keys/spenders';
import { summaryStatus, type TraceSummary } from '../traces/list';
import { Block } from './Block';
import { CONNECT, QUICKSTART, QUICKSTART_DOCS, tracePeek } from './links';
import type { Read } from './Start';
import { type AgentRow, agentRows, budgetRows, type OperationRow, operationRows, opsSpec, ROWS, tileSpec, type Why } from './summary';

interface TraceList { traces: TraceSummary[] }

// useSummaryReads makes Home's four later requests, in this order: the tiles' query, the callers' week, the
// operations' query, the newest traces. Only an admin reads the callers: the Agents table needs the keys beside them.
// reload asks the four again; each keeps its answer until the new one comes.
export function useSummaryReads(admin: boolean, now: Date): {
  tiles: Read<QueryResult>; callers: Read<SpendReport>; operations: Read<QueryResult>; traces: Read<TraceList>; reload(): void;
} {
  const tiles = useQuery(tileSpec(now));
  const callers = useApi<SpendReport>(admin ? '/admin/v1/spend' : null, { by: 'caller', since: weekStart(now), limit: 1000 });
  const operations = useQuery(opsSpec(now));
  const traces = useApi<TraceList>('/admin/v1/traces', { limit: ROWS });
  const again = [tiles.reload, callers.reload, operations.reload, traces.reload];
  const reload = useCallback(() => again.forEach((ask) => ask()), again);
  return { tiles, callers, operations, traces, reload };
}

// The status column is as narrow as its icon, so its header is for a screen reader.
const status = <span className="sr">Status</span>;

// pill is why a row is not green, after its name. It keeps its words: where the two do not fit, the name is the
// one cut (it is whole on the page the row opens).
const pill = (why: Why | undefined, title?: string): ReactNode => why && <Chip size="sm" tone={why.tone} className="hm-why" title={title}>{why.text}</Chip>;

// failed is a trace's pill as the trace list draws it: the failed step, or the first one and how many more.
function failed(steps: string[]): ReactNode {
  if (!steps.length) return undefined;
  const text = steps.length === 1 ? steps[0] : `${steps[0]} +${count(steps.length - 1)}`;
  return pill({ text, tone: 'fail' }, `Failed ${steps.length === 1 ? 'step' : 'steps'}: ${steps.join(', ')}`);
}

// A name is text: the table cuts it, makes it the row's link (rowHref) and draws the pill after it.
const AGENTS: Column<AgentRow>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (a) => <StatusMark value={a.status} label={a.label} /> },
  { key: 'name', header: 'Agent', cell: (a) => a.name, after: (a) => pill(a.why) },
  // The client as the Agents list draws it: its icon and its words (agents/clients), never the slug a key holds.
  { key: 'client', header: 'Client', phone: 'hide',
    cell: (a) => a.client && <span className="hm-client"><Icon name={clientIcon(a.client)} size={14} />{clientLabel(a.client)}</span> },
  { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', cell: (a) => count(a.calls) },
  { key: 'spend', header: 'Spend', align: 'right', phone: 'end', cell: (a) => money(a.cost) },
];

// No Model column: the model an operation runs is worked out from the operation, its group and the project's
// settings (registry opView), three lists Home reads none of, and the week's query names no model. The column
// would cost new requests on every load of the page, and so would the count of the operations for "See all".
const OPERATIONS: Column<OperationRow>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (o) => <StatusMark tone={o.tone} label={o.label} /> },
  { key: 'name', header: 'Operation', cell: (o) => o.name, after: (o) => pill(o.why) },
  { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', cell: (o) => count(o.calls) },
  { key: 'spend', header: 'Spend', align: 'right', phone: 'end', cell: (o) => money(o.cost) },
];

// A trace's mark is the one its row in the trace list has (summaryStatus), where the row's link opens it: a trace
// that went on after a failed step is amber "Recovered" in both, and red in neither.
const TRACES: Column<TraceSummary>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (t) => <StatusMark value={summaryStatus(t)} /> },
  { key: 'name', header: 'Trace', cell: (t) => t.name || t.trace_id, after: (t) => failed(t.failed_steps) },
  // A chip says what it is, so its header is left to a screen reader on a phone.
  { key: 'duration', header: 'Duration', phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} slowMs={5000} /> },
  { key: 'cost', header: 'Cost', phone: 'hide', cell: (t) => <CostChip usd={t.cost_usd} /> },
  { key: 'started', header: 'Started', align: 'right', phone: 'end',
    cell: (t) => <time dateTime={t.started_at} title={`${utcStamp(t.started_at, true)} UTC`}>{ago(t.started_at)}</time> },
];

const stateOf = (b: BudgetStatus) => shownState(b.spec, b.state);

const BUDGETS: Column<BudgetStatus>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (b) => <StatusMark value={stateOf(b)} of="budget" /> },
  { key: 'name', header: 'Budget', cell: (b) => b.name },
  // One line: the bar (the kit's meter, in the color the Budgets page gives the row: its state's, the one the mark
  // beside it shows), the percent, then the amounts and the state, cut where the cell ends. The cut words are whole
  // in their title, and on the budget's page.
  { key: 'used', header: 'Used', phone: 'end', cell: (b) => {
    const words = stateOf(b) === 'ok' ? usedText(b) : `${usedText(b)}, ${STATE_WORDS[stateOf(b)]}`;
    return (
      <span className="hm-used">
        <Meter size="sm" className="hm-mtr" value={b.used} label={`${b.name} used`} tone={fillTone(b.used, ticks(b.spec), blocks(b.spec), b.state) || undefined} />
        <b>{percent(b.used)}</b>
        <small title={words}>{words}</small>
      </span>
    );
  } },
  { key: 'resets', header: 'Resets', align: 'right', phone: 'hide', cell: (b) => b.resets_at && dateShort(b.resets_at) },
];

// part is a block's body: what went wrong with its read, its empty state, or its table in a card.
function part(reads: Read<unknown>[], rows: number, empty: { icon: IconName; title: string; text: string; action: string; to: string }, table: ReactNode): ReactNode {
  const bad = reads.find((r) => r.error !== undefined && r.data === undefined);
  if (bad) return <Card><ErrorState className="sm" error={bad.error} onRetry={bad.reload} /></Card>;
  if (rows > 0) return <Card>{table}</Card>;
  return (
    <Card>
      <EmptyState className="sm" icon={empty.icon} title={empty.title} action={<Button size="sm" href={empty.to}>{empty.action}</Button>}>{empty.text}</EmptyState>
    </Card>
  );
}

// Summary draws nothing until every read has answered once, so the one block of a new project does not flash
// before the tables. A row opens what its name links to, from anywhere in it and by Enter. started says the
// get-started row stands above: it marks the next step as the page's one filled thing, so the block of a new
// project only links the written quickstart. Without the row the block offers the first call itself.
export function Summary({ admin, now, keys, budgets, callers, operations, traces, started }: {
  admin: boolean; now: Date; keys: Read<APIKey[]>; budgets: Read<BudgetList>;
  callers: Read<SpendReport>; operations: Read<QueryResult>; traces: Read<TraceList>; started?: boolean;
}): ReactElement | null {
  const reads: Read<unknown>[] = [operations, traces, budgets, ...(admin ? [keys, callers] : [])];
  if (reads.some((r) => r.loading && r.data === undefined)) return null;

  const agents = admin ? agentRows(keys.data, callers.data, budgets.data, now) : [];
  const ops = operationRows(operations.data);
  const recent = (traces.data?.traces ?? []).slice(0, ROWS);
  const caps = budgetRows(budgets.data);

  if (!reads.some((r) => r.error !== undefined) && agents.length + ops.length + recent.length + caps.length === 0) {
    return (
      <Card>
        <EmptyState className="sm" icon="table" title="Nothing to list yet"
          action={started ? undefined : <Button size="sm" variant="primary" href={QUICKSTART}>Send your first call</Button>}
          link={started ? QUICKSTART_DOCS : undefined}>
          Agents, operations, traces and budgets show here after the first call.
        </EmptyState>
      </Card>
    );
  }
  const agentHref = (a: AgentRow) => entityHref('agent', a.name);
  const opHref = (o: OperationRow) => entityHref('operation', o.name);
  const traceHref = (t: TraceSummary) => tracePeek(t.trace_id);
  const budgetHref = (b: BudgetStatus) => entityHref('budget', b.name);
  return (
    <div className="hm-grid">
      {admin && (
        <Block id="hm-agents" icon="bot" title="Agents" sub="by spend this week" all={{ href: href('agents') }}>
          {part([keys, callers], agents.length,
            { icon: 'bot', title: 'No agents yet', text: 'An agent is a key a coding tool or a script calls with.', action: 'Connect an agent', to: CONNECT },
            <DataTable brief label="Agents by spend this week" rows={agents.slice(0, ROWS)} columns={AGENTS} rowKey={(a) => a.name}
              rowHref={agentHref} onRowClick={(a) => navigate(agentHref(a))} />)}
        </Block>
      )}
      <Block id="hm-ops" icon="ops" title="Operations" sub="by spend this week" all={{ href: href('operations') }}>
        {part([operations], ops.length,
          { icon: 'ops', title: 'No spend this week', text: 'An operation shows here once it is called.', action: 'Open Operations', to: href('operations') },
          <DataTable brief label="Operations by spend this week" rows={ops} columns={OPERATIONS} rowKey={(o) => o.name}
            rowHref={opHref} onRowClick={(o) => navigate(opHref(o))} />)}
      </Block>
      <Block id="hm-traces" icon="trace" title="Recent traces" all={{ href: href('traces') }}>
        {part([traces], recent.length,
          { icon: 'trace', title: 'No traces yet', text: 'A trace lists once your app sends spans. A call on its own shows under Calls.', action: 'Open Traces', to: href('traces') },
          <DataTable brief label="Recent traces" rows={recent} columns={TRACES} rowKey={(t) => t.trace_id}
            rowHref={traceHref} onRowClick={(t) => navigate(traceHref(t))} />)}
      </Block>
      <Block id="hm-budgets" icon="budget" title="Budgets" sub="nearest their limit" all={{ href: href('budgets') }}>
        {part([budgets], caps.length,
          { icon: 'budget', title: 'No budgets yet', text: 'A budget caps what an agent or an operation spends.', action: 'Set a budget', to: href('budgets') },
          <DataTable brief label="Budgets nearest their limit" rows={caps} columns={BUDGETS} rowKey={(b) => b.name}
            rowHref={budgetHref} onRowClick={(b) => navigate(budgetHref(b))} />)}
      </Block>
    </div>
  );
}
