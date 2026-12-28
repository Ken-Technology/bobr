// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Home's four summary tables: at most five rows each, under a heading with a link to the whole list. Every table
// starts with the row's status, then its name, a linked name with a card, and a row that is not green says why in a
// pill after it.
// The keys and the budgets are the get-started row's reads; the other reads are made here, after the row's.
import { type ReactElement, type ReactNode, useCallback } from 'react';
import type { APIKey, SpendReport } from '../../api/types';
import { ago, costDecimals, count, money, NONE, percent, utcStamp } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { Chip, CostChip, DurationChip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { entityHref, EntityLink } from '../../ui/EntityLink';
import { HoverCard, type HoverCardRow } from '../../ui/HoverCard';
import { Button, Card, EmptyState, ErrorState, Icon, type IconName } from '../../ui/kit';
import { Meter } from '../../ui/Meter';
import { StatusMark } from '../../ui/StatusIcon';
import { clientIcon, clientLabel } from '../agents/clients';
import { type QueryResult, useQuery } from '../analytics/analytics';
import { blocks, type BudgetList, type BudgetStatus, dayIn, fillTone, shownState, STATE_SENTENCE, STATE_WORDS, ticks, usedText } from '../budgets/budgets';
import { weekStart } from '../keys/spenders';
import { summaryStatus, type TraceSummary } from '../traces/list';
import { Block } from './Block';
import { CONNECT, QUICKSTART, QUICKSTART_DOCS, tracePeek } from './links';
import type { Read } from './Start';
import { type AgentRow, agentRows, budgetRows, modelOf, type OperationRow, operationRows, opsSpec, ROWS, tileSpec, usedLine, type Why } from './summary';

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

// pill is why a row is not green, after its name. It keeps its words, and so does the name: in a row too narrow for
// both the pill is the one left out (home.css), and the row's mark still says why.
const pill = (why: Why | undefined, title?: string): ReactNode => why && <Chip size="sm" tone={why.tone} className="hm-why" title={title}>{why.text}</Chip>;

// failed is a trace's pill as the trace list draws it: the failed step, or the first one and how many more.
function failed(steps: string[]): ReactNode {
  if (!steps.length) return undefined;
  const text = steps.length === 1 ? steps[0] : `${steps[0]} +${count(steps.length - 1)}`;
  return pill({ text, tone: 'fail' }, `Failed ${steps.length === 1 ? 'step' : 'steps'}: ${steps.join(', ')}`);
}

// A name is the kit's linked name (EntityLink): the link to the record's page, with a card on hover and on keyboard
// focus. An operation's, a model's and an agent's card are the kit's own: an agent's is the one every list that
// names an agent opens (ui/EntityLink.tsx's AgentCard), which reads what it shows when it opens. A trace's and a
// budget's are drawn here from what the row already holds, so those cards ask the server nothing. The table draws
// the pill after the name.
// A list of agents heads its name column "Agent", here as on the Agents list; "Caller" is a column of a list of calls.
const AGENTS: Column<AgentRow>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (a) => <StatusMark value={a.status} label={a.label} /> },
  { key: 'name', header: 'Agent', after: (a) => pill(a.why), cell: (a) => <EntityLink kind="agent" name={a.name} /> },
  // The client as the Agents list draws it: its icon and its words (agents/clients), never the slug a key holds.
  { key: 'client', header: 'Client', phone: 'hide',
    cell: (a) => a.client && <span className="hm-client"><Icon name={clientIcon(a.client)} size={14} />{clientLabel(a.client)}</span> },
  { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', cell: (a) => count(a.calls) },
  { key: 'spend', header: 'Spend', align: 'right', phone: 'end', cell: (a) => money(a.cost) },
];

// OpModel is the model an operation's calls run on, as its tag: the link to the model's page, with the kit's card.
// A family is tagged as a family, as the Operations list tags it. The week's query names no model, so the cell
// reads the registry's operations, groups, project settings and families: four lists every cell of the table
// shares (lib/objects), read once the table has a row to show. An operation the registry does not hold, or one
// no level gives a model, has the table's dash; while the lists load the cell is empty.
function OpModel({ name }: { name: string }): ReactElement | null {
  const operations = useObjects('operation');
  const groups = useObjects('group');
  const settings = useObjects('settings');
  const families = useObjects('family');
  // A group's or the project's model is not known before those lists answer: no dash that a tag then replaces.
  if ([operations, groups, settings].some((r) => r.data === undefined && r.error === undefined)) return null;
  const model = modelOf(name, operations.data, groups.data, settings.data);
  if (!model) return <span className="none hide-phone">{NONE}</span>;
  return families.data?.some((f) => f.name === model)
    ? <EntityLink kind="family" name={model} variant="tag" title={`Family ${model}`} />
    : <EntityLink kind="model" name={model} variant="tag" />;
}

const OPERATIONS: Column<OperationRow>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (o) => <StatusMark tone={o.tone} label={o.label} /> },
  { key: 'name', header: 'Operation', cell: (o) => <EntityLink kind="operation" name={o.name} />, after: (o) => pill(o.why) },
  // A tag says what it is, so its header is left to a screen reader on a phone.
  { key: 'model', header: 'Model', phone: 'line', phoneLabel: false, cell: (o) => <OpModel name={o.name} /> },
  { key: 'calls', header: 'Calls', align: 'right', phone: 'hide', cell: (o) => count(o.calls) },
  { key: 'spend', header: 'Spend', align: 'right', phone: 'end', cell: (o) => money(o.cost) },
];

// A trace's mark is the one its row in the trace list has (summaryStatus), where the row opens it: a trace
// that went on after a failed step is amber "Recovered" in both, and red in neither. Its name's address is the
// trace beside the trace list (EntityLink's href), where a click anywhere in its row goes and where the trace
// list's own rows open: the link goes there by itself, so a new tab opens the same place. The trace's own page is
// a link of its card.
// The costs of the table's traces share one precision (digits: costDecimals over them), so their digits line up
// at the column's right edge; a trace's card writes its cost alone.
const traceColumns = (digits: number): Column<TraceSummary>[] => [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (t) => <StatusMark value={summaryStatus(t)} /> },
  { key: 'name', header: 'Trace', after: (t) => failed(t.failed_steps),
    cell: (t) => (
      <EntityLink kind="trace" name={t.trace_id} mono={!t.name} href={tracePeek(t.trace_id)}
        card={(
          <HoverCard title={t.name || t.trace_id} mono={!t.name} icon="trace" aside={<StatusMark value={summaryStatus(t)} word />}
            chips={<><DurationChip ms={t.duration_ms} slowMs={5000} /><CostChip usd={t.cost_usd} /><Chip size="sm">{count(t.spans)} {t.spans === 1 ? 'step' : 'steps'}</Chip></>}
            rows={[
              ...(t.failed_steps.length ? [[t.failed_steps.length === 1 ? 'Failed step' : 'Failed steps', t.failed_steps.join(', ')] as HoverCardRow] : []),
              ['Started', `${utcStamp(t.started_at, true)} UTC`],
            ]}
            links={[{ label: 'Open beside the list', href: tracePeek(t.trace_id) }, { label: 'Open trace', href: entityHref('trace', t.trace_id) }]} />
        )}>
        {t.name || t.trace_id}
      </EntityLink>
    ) },
  // A trace's time and its cost are the kit's measure chips, at the right of their columns as every measure is.
  // A chip says what it is, so its header is left to a screen reader on a phone.
  { key: 'duration', header: 'Duration', align: 'right', phone: 'line', phoneLabel: false, cell: (t) => <DurationChip ms={t.duration_ms} slowMs={5000} /> },
  { key: 'cost', header: 'Cost', align: 'right', phone: 'hide', cell: (t) => <CostChip usd={t.cost_usd} digits={digits} /> },
  { key: 'started', header: 'Started', align: 'right', phone: 'end',
    cell: (t) => <time dateTime={t.started_at} title={`${utcStamp(t.started_at, true)} UTC`}>{ago(t.started_at)}</time> },
];

const stateOf = (b: BudgetStatus) => shownState(b.spec, b.state);
// usedWhole is a budget's use in one sentence, for the cell's tooltip: the share, the amounts, and its state when
// it is not ok: "103% used: $5.17 of $5.00, blocking". The cell itself says the state once, in the row's mark.
const usedWhole = (b: BudgetStatus) => `${percent(b.used)} used: ${usedText(b)}${stateOf(b) === 'ok' ? '' : `, ${STATE_WORDS[stateOf(b)]}`}`;

// CUT is how many letters of a long name its cell never cuts.
const CUT = 8;

// BudgetName is a budget's name on one line. A quota's name holds its caller's and is often longer than its cell, and
// what tells one from another is its end: so a name longer than two such ends is two pieces, the first cut with an
// ellipsis where the cell ends and the last eight letters always whole (home.css), as the kit cuts an id. The link's
// tooltip and its name for a screen reader are the whole name.
function BudgetName({ name }: { name: string }): ReactElement {
  const at = name.length > 2 * CUT ? name.length - CUT : name.length;
  return <><span className="hm-cut-a">{name.slice(0, at)}</span>{at < name.length && <span className="hm-cut-z">{name.slice(at)}</span>}</>;
}

// A budget's reset day is the day in the budget's own time zone (dayIn), in its card and in its column, as the
// Budgets list and Spend say it: the browser's clock would name the day before, west of the budget's zone.
const BUDGETS: Column<BudgetStatus>[] = [
  { key: 'status', header: status, label: 'Status', icon: true, cell: (b) => <StatusMark value={stateOf(b)} of="budget" /> },
  { key: 'name', header: 'Budget',
    cell: (b) => (
      <EntityLink kind="budget" name={b.name} className="hm-long" title={b.name} aria-label={b.name} card={(
        <HoverCard title={b.name} icon="budget" aside={<StatusMark value={stateOf(b)} of="budget" word />}
          chips={<Chip size="sm">{usedText(b)}</Chip>} note={STATE_SENTENCE[stateOf(b)]}
          rows={b.resets_at ? [['Resets', dayIn(b.resets_at, b.spec.timezone)]] : []}
          links={[{ label: 'Open budget', href: entityHref('budget', b.name) }]} />
      )}>
        <BudgetName name={b.name} />
      </EntityLink>
    ) },
  // The bar across the cell (the kit's meter, in the color the Budgets page gives the row: its state's, the one the
  // mark beside it shows), and under it, on one line, the percent and the limit it is of (usedLine). A budget past its
  // limit says what that does to its calls, in the bar's color, so the color is not the only thing that tells one
  // overrun from another. The cell's tooltip holds the share, the amounts and the state in one sentence. A phone row
  // keeps the short bar and the percent (home.css).
  { key: 'used', header: 'Used', phone: 'end', cell: (b) => {
    const line = usedLine(b);
    return (
      <span className="hm-used" title={usedWhole(b)}>
        <Meter size="sm" className="hm-mtr" value={b.used} label={`${b.name} used`} tone={fillTone(b.used, ticks(b.spec), blocks(b.spec), b.state) || undefined} />
        <span className="hm-used-t">
          <b>{percent(b.used)}</b> <small><span className="hm-used-a">{line.text}</span>{line.over && <>, <span className={line.over.tone === 'fail' ? 'hm-over' : 'hm-over hm-through'}>{line.over.word}</span></>}</small>
        </span>
      </span>
    );
  } },
  { key: 'resets', header: 'Resets', align: 'right', phone: 'hide', cell: (b) => b.resets_at && dayIn(b.resets_at, b.spec.timezone) },
];

// total is a brief table's last line (the kit's briefFooter): how many there are in all, in plain words. The table
// shows the five that spent most, and the way to the others is the heading's "See all". The agents are the connected
// ones, as Home's step Connect an agent counts them.
const total = (n: number, one: string): string => `${count(n)} ${n === 1 ? one : `${one}s`}`;

// OperationsTotal is that line for the operations: the week's query answers five rows and no total, so the number
// is the registry's, the list the Model column already reads (lib/objects shares the request). It keeps its line
// while the list loads.
function OperationsTotal(): ReactElement {
  const n = useObjects('operation').data?.length;
  return <>{n === undefined ? '\u00a0' : total(n, 'operation')}</>;
}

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

// SummaryReads is what the four tables are drawn from. A person who is no admin has no Agents table.
export interface SummaryReads {
  admin: boolean; now: Date; keys: Read<APIKey[]>; budgets: Read<BudgetList>;
  callers: Read<SpendReport>; operations: Read<QueryResult>; traces: Read<TraceList>;
}

// nothingToList says no table has a row, so one block stands in the place of all four; undefined until every read
// has answered once. A read that failed is no empty table: its own card says what failed.
export function nothingToList({ admin, now, keys, budgets, callers, operations, traces }: SummaryReads): boolean | undefined {
  const reads: Read<unknown>[] = [operations, traces, budgets, ...(admin ? [keys, callers] : [])];
  if (reads.some((r) => r.loading && r.data === undefined)) return undefined;
  if (reads.some((r) => r.error !== undefined)) return false;
  return !(admin && agentRows(keys.data, callers.data, budgets.data, now).length) && !operationRows(operations.data).length
    && !traces.data?.traces?.length && !budgetRows(budgets.data).length;
}

// Summary draws nothing until every read has answered once, so the one block of a new project does not flash
// before the tables. A row opens what its name links to, from anywhere in it and by Enter: the row is the tab stop,
// and the right arrow goes on to the name's link, where the card opens. started says the
// get-started row stands above: it fills its next step, the page's one next step, so the block of a new project has
// no button, only the link to the written quickstart. Without the row the block's button is the page's filled one, to
// the sheet that sends a call: next names it, "Send your first call" when the caller gives none.
export function Summary({ admin, now, keys, budgets, callers, operations, traces, started, next }: SummaryReads & {
  started?: boolean; next?: { label: string; href: string };
}): ReactElement | null {
  const empty = nothingToList({ admin, now, keys, budgets, callers, operations, traces });
  if (empty === undefined) return null;

  const rows = admin ? agentRows(keys.data, callers.data, budgets.data, now) : [];
  const ops = operationRows(operations.data);
  const recent = (traces.data?.traces ?? []).slice(0, ROWS);
  const caps = budgetRows(budgets.data);

  if (empty) {
    return (
      <Card>
        <EmptyState className="sm" icon="table" title="Nothing to list yet"
          action={started ? undefined
            : <Button size="sm" variant="primary" href={next?.href ?? QUICKSTART}>{next?.label ?? 'Send your first call'}</Button>}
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
          {part([keys, callers], rows.length,
            { icon: 'bot', title: 'No agents yet', text: 'An agent is a key a coding tool or a script calls with.', action: 'Connect an agent', to: CONNECT },
            <DataTable brief label="Agents by spend this week" rows={rows.slice(0, ROWS)} columns={AGENTS} rowKey={(a) => a.name}
              onRowClick={(a) => navigate(agentHref(a))} briefFooter={total(rows.length, 'agent')} />)}
        </Block>
      )}
      <Block id="hm-ops" icon="ops" title="Operations" sub="by spend this week" all={{ href: href('operations') }}>
        {part([operations], ops.length,
          { icon: 'ops', title: 'No spend this week', text: 'An operation shows here once it is called.', action: 'Open Operations', to: href('operations') },
          <DataTable brief label="Operations by spend this week" rows={ops} columns={OPERATIONS} rowKey={(o) => o.name}
            onRowClick={(o) => navigate(opHref(o))} briefFooter={<OperationsTotal />} />)}
      </Block>
      <Block id="hm-traces" icon="trace" title="Recent traces" all={{ href: href('traces') }}>
        {part([traces], recent.length,
          { icon: 'trace', title: 'No traces yet', text: 'A trace lists once your app sends spans. A call on its own shows under Calls.', action: 'Open Traces', to: href('traces') },
          <DataTable brief label="Recent traces" rows={recent} columns={traceColumns(costDecimals(recent.map((t) => t.cost_usd)))} rowKey={(t) => t.trace_id}
            onRowClick={(t) => navigate(traceHref(t))} />)}
      </Block>
      <Block id="hm-budgets" icon="budget" title="Budgets" sub="nearest their limit" all={{ href: href('budgets') }}>
        {part([budgets], caps.length,
          { icon: 'budget', title: 'No budgets yet', text: 'A budget caps what an agent or an operation spends.', action: 'Set a budget', to: href('budgets') },
          <DataTable brief label="Budgets nearest their limit" rows={caps} columns={BUDGETS} rowKey={(b) => b.name}
            onRowClick={(b) => navigate(budgetHref(b))} />)}
      </Block>
    </div>
  );
}
