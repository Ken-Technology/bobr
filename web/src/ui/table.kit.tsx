// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "table": DataTable in each state the refreshed lists use, and ListBody, the body every
// list is drawn in. The specimens follow the rules the product's lists follow: the status leads, a measure of
// one call (duration, tokens, cost) is a chip, a total over a period is a plain number at the right, and a record
// beside the name (the model) is an outlined tag that is its link. On a phone a second-line value comes after its
// column's name ("Steps 6"); a chip, a status mark and a tag say what they are, so their columns set phoneLabel false.
import { type ReactNode, useState } from 'react';
import { costDecimals, count, dateShort, duration, money, percent, utcTime } from '../lib/format';
import { BulkBar } from './BulkBar';
import { Chip, CostChip, DurationChip, TokensChip } from './Chip';
import { type Column, DataTable, type RowGroup, type Sort } from './DataTable';
import { Button, Icon, IconButton, Segmented } from './kit';
import { ListBody } from './ListBody';
import { footOf } from './ListKeys';
import { Meter } from './Meter';
import { StatusIcon } from './StatusIcon';
import { Toolbar } from './Toolbar';

interface Run { id: string; name: string; state: 'ok' | 'fail' | 'warn'; model: string; ms: number; tokens: number; usd: number; steps: number; at: string }

const RUNS: Run[] = [
  { id: 'tr_8f3a61c2', name: 'invoke_agent support-bot', state: 'warn', model: 'large-1', ms: 3700, tokens: 5700, usd: 0.03, steps: 6, at: '2026-12-27T00:40:42Z' },
  { id: 'tr_41c09d77', name: 'invoke_agent shop-search', state: 'ok', model: 'small-2', ms: 1100, tokens: 568, usd: 0.0096, steps: 5, at: '2026-12-26T23:55:10Z' },
  { id: 'tr_2b7e0a15', name: 'invoke_agent docs-bot', state: 'fail', model: 'large-1', ms: 5500, tokens: 1200, usd: 0.01, steps: 5, at: '2026-12-26T18:40:03Z' },
  { id: 'tr_9d10c3f8', name: 'support.reply', state: 'ok', model: 'large-1', ms: 1400, tokens: 920, usd: 0.012, steps: 1, at: '2026-12-26T17:10:27Z' },
];

const id = (r: Run) => r.id;
const WORD = { ok: 'Success', fail: 'Error', warn: 'Recovered' } as const;

// ModelTag is a model beside a name: an outlined tag, and the whole tag is the link to the model.
function ModelTag({ model }: { model: string }) {
  return <a className="chip dtbl-tag" href={`#/models/${model}`}><Icon name="model" size={12} />{model}</a>;
}

const STATE: Column<Run> = {
  key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true,
  cell: (r) => <StatusIcon tone={r.state} label={WORD[r.state]} />,
};
const NAME: Column<Run> = { key: 'name', header: 'Name', cell: (r) => r.name, sort: (a, b) => a.name.localeCompare(b.name) };
// Started is the one cell beside the name on a phone, and the one column kept beside a peek.
const STARTED: Column<Run> = { key: 'at', header: 'Started (UTC)', cell: (r) => <span className="muted">{utcTime(r.at, false)}</span>, sort: (a, b) => a.at.localeCompare(b.at), keep: true, phone: 'end' };
const TOOK: Column<Run> = { key: 'ms', header: 'Duration', cell: (r) => <DurationChip ms={r.ms} slowMs={5000} />, sort: (a, b) => a.ms - b.ms, phoneLabel: false };
const TOKENS: Column<Run> = { key: 'tokens', header: 'Tokens', cell: (r) => <TokensChip n={r.tokens} />, phoneLabel: false };
// A column of costs is at the right, as a number is, and its amounts share one precision (costDecimals).
const RUN_DIGITS = costDecimals(RUNS.map((r) => r.usd));
const COST: Column<Run> = { key: 'usd', header: 'Cost', align: 'right', cell: (r) => <CostChip usd={r.usd} digits={RUN_DIGITS} />, sort: (a, b) => a.usd - b.usd, phoneLabel: false };
const STEPS: Column<Run> = { key: 'steps', header: 'Steps', cell: (r) => count(r.steps), align: 'right' };
const MODEL: Column<Run> = { key: 'model', header: 'Model', cell: (r) => <ModelTag model={r.model} />, phone: 'hide', phoneLabel: false };
const ALL = [STATE, NAME, STARTED, TOOK, TOKENS, COST, STEPS, MODEL];
// BRIEF is the columns of a list in half a page.
const BRIEF = [STATE, NAME, STARTED, TOOK];
const NEWEST: Sort = { key: 'at', dir: 'desc' };
// LEAD is the columns of the specimens that show what leads a row: with the status, and without it (its slice).
const LEAD = [STATE, NAME, TOOK, STEPS];

// An operation over a period: its totals are plain numbers at the right, red only when one is the row's problem.
interface Op { name: string; state: 'ok' | 'fail'; model: string; p50: number; calls: number; errors: number; usd: number }

const OPS: Op[] = [
  { name: 'support.reply', state: 'ok', model: 'large-1', p50: 4100, calls: 1204, errors: 0.048, usd: 1142.33 },
  { name: 'support.classify', state: 'ok', model: 'small-1', p50: 420, calls: 648, errors: 0.003, usd: 236.53 },
  { name: 'agents.review', state: 'fail', model: 'large-1', p50: 3900, calls: 24, errors: 0.083, usd: 172.75 },
];

const OP_COLUMNS: Column<Op>[] = [
  { key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true, cell: (o) => <StatusIcon tone={o.state} label={o.state === 'ok' ? 'Healthy' : 'Failing'} /> },
  { key: 'name', header: 'Name', cell: (o) => o.name, sort: (a, b) => a.name.localeCompare(b.name) },
  { key: 'model', header: 'Model', cell: (o) => <ModelTag model={o.model} />, phoneLabel: false },
  { key: 'p50', header: 'Median', cell: (o) => <DurationChip ms={o.p50} />, phoneLabel: false },
  { key: 'calls', header: 'Calls, 24 h', cell: (o) => count(o.calls), align: 'right', sort: (a, b) => a.calls - b.calls },
  { key: 'errors', header: 'Errors', cell: (o) => <span className={o.errors > 0.05 ? 'dtbl-bad' : undefined}>{percent(o.errors)}</span>, align: 'right' },
  { key: 'usd', header: 'Spend, 7 d', cell: (o) => money(o.usd), align: 'right', sort: (a, b) => a.usd - b.usd, phone: 'end' },
];

// A call in a list whose phone card is two lines: the vendor and the caller ride in the line of chips, each after
// its column's name (Column.phoneInline), where each would else take a labelled line of its own.
interface Call { id: string; op: string; state: 'ok' | 'fail'; ms: number; usd: number; vendor: string; caller: string; at: string }

const CALLS: Call[] = [
  { id: 'c1', op: 'support.reply', state: 'ok', ms: 1500, usd: 0.012, vendor: 'fake-b', caller: 'support-bot', at: '2026-12-27T01:49:50Z' },
  { id: 'c2', op: 'shop.search', state: 'ok', ms: 133, usd: 0.00005, vendor: 'fake-a', caller: 'shop-search', at: '2026-12-27T01:46:13Z' },
  { id: 'c3', op: 'support.draft', state: 'fail', ms: 412, usd: 0.0004, vendor: 'fake-a', caller: 'support-bot', at: '2026-12-27T01:44:02Z' },
];

const CALL_COLUMNS: Column<Call>[] = [
  { key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true, cell: (c) => <StatusIcon tone={c.state} label={c.state === 'ok' ? 'Success' : 'Error'} /> },
  { key: 'op', header: 'Operation', cell: (c) => c.op, sort: (a, b) => a.op.localeCompare(b.op) },
  { key: 'at', header: 'Started (UTC)', cell: (c) => <span className="muted">{utcTime(c.at)}</span>, sort: (a, b) => a.at.localeCompare(b.at), phone: 'end' },
  { key: 'ms', header: 'Duration', cell: (c) => <DurationChip ms={c.ms} />, phoneLabel: false },
  { key: 'usd', header: 'Cost', align: 'right', cell: (c) => <CostChip usd={c.usd} digits={costDecimals(CALLS.map((x) => x.usd))} />, phoneLabel: false },
  { key: 'vendor', header: 'Vendor', cell: (c) => c.vendor, phoneInline: true },
  { key: 'caller', header: 'Caller', cell: (c) => c.caller, phoneInline: true },
];

// A call's card as the call list draws it: the caller rides on the first line after the name (phone 'first'),
// and the second line, what answered and what it took, is held to one row (the table's phoneOneLine). The
// duration and the cost are right-aligned columns, the cells that line never cuts.
const ONE_LINE: Call[] = [
  ...CALLS.slice(0, 2),
  { id: 'c4', op: 'support.escalations.reply-with-order-history', state: 'ok', ms: 96_000, usd: 0.0412, vendor: 'fake-b-eu-central-dedicated', caller: 'ana@example.com', at: '2026-12-27T01:41:30Z' },
];
const ONE_LINE_COLUMNS: Column<Call>[] = [
  CALL_COLUMNS[0], CALL_COLUMNS[1],
  { key: 'caller', header: 'Caller', cell: (c) => c.caller, phone: 'first' },
  CALL_COLUMNS[2],
  { key: 'vendor', header: 'Vendor', cell: (c) => <a className="chip dtbl-tag" href={`#/vendors/${c.vendor}`}>{c.vendor}</a> },
  { key: 'ms', header: 'Duration', align: 'right', cell: (c) => <DurationChip ms={c.ms} /> },
  { key: 'usd', header: 'Cost', align: 'right', cell: (c) => <CostChip usd={c.usd} /> },
];

// A series of a chart's peek: a header longer than a phone card's 124px label column, and a row's menu in the
// end cell of the first line.
interface Series { name: string; now: string; before: string }
const SERIES: Series[] = [
  { name: 'support.reply', now: '$32.59', before: '$28.10' },
  { name: 'docs.summarize', now: '$3.12', before: '$4.40' },
];
const SERIES_COLUMNS: Column<Series>[] = [
  { key: 'name', header: 'Operation', cell: (r) => r.name },
  { key: 'more', header: '', label: 'Actions', align: 'right', phone: 'end', cell: (r) => <IconButton icon="more" label={`Actions for ${r.name}`} /> },
  { key: 'now', header: 'In the last 7 days', align: 'right', cell: (r) => r.now },
  { key: 'before', header: 'Against the 7 days before', align: 'right', cell: (r) => r.before },
];

// An override in a card: a name and its scope, with no number at the row's end.
interface Override { name: string; scope: string }
const OVERRIDES: Override[] = [
  { name: 'tenant-a.support.classify', scope: 'tenant-a, support.classify' },
  { name: 'eu-only', scope: 'group support' },
];
const OVERRIDE_COLUMNS: Column<Override>[] = [
  { key: 'name', header: 'Name', phone: 'title', cell: (o) => o.name },
  { key: 'scope', header: 'Scope', phone: 'line', cell: (o) => <span className="muted">{o.scope}</span> },
];

// A key in a list with a bar: the short facts ride in the second line, and the bar keeps the line of its own it
// always had, after that line, whatever the order of the columns on a wide screen.
interface Key { name: string; state: 'ok' | 'warn'; client: string; role: string; used: string; share: number; limit: number; calls: number; usd: number }

const KEYS: Key[] = [
  { name: 'pr-reviewer', state: 'ok', client: 'fake-a', role: 'Change', used: 'just now', share: 0.86, limit: 2300, calls: 1002, usd: 1976.99 },
  { name: 'ide-assist', state: 'warn', client: 'fake-b', role: 'Call', used: '2 min ago', share: 1.12, limit: 750, calls: 1220, usd: 839.26 },
];

const KEY_COLUMNS: Column<Key>[] = [
  { key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true, cell: (k) => <StatusIcon tone={k.state} label={k.state === 'ok' ? 'Active' : 'Over its quota'} /> },
  { key: 'name', header: 'Name', cell: (k) => k.name, sort: (a, b) => a.name.localeCompare(b.name) },
  { key: 'used', header: 'Last used', cell: (k) => k.used, phoneInline: true },
  { key: 'client', header: 'Client', cell: (k) => k.client, phoneInline: true },
  { key: 'role', header: 'Role', cell: (k) => <Chip size="sm">{k.role}</Chip>, phoneLabel: false },
  { key: 'quota', header: 'Quota', label: 'Quota', width: '180px',
    cell: (k) => <span style={{ display: 'grid', gap: 4 }}><Meter size="sm" value={k.share} tone={k.share >= 0.8 ? 'warn' : undefined} label={`${k.name} quota used`} /><span className="muted" style={{ fontSize: 12 }}>{percent(k.share)} of {money(k.limit)}</span></span> },
  { key: 'calls', header: 'Calls, 7 days', cell: (k) => count(k.calls), align: 'right', sort: (a, b) => a.calls - b.calls, sortFirst: 'desc', phoneInline: true },
  { key: 'usd', header: 'Spend this month', cell: (k) => money(k.usd), align: 'right', sort: (a, b) => a.usd - b.usd, sortFirst: 'desc', phone: 'end' },
];

// LONG is a run whose name is wider than its column, and wider than the list beside a peek.
// The models of OPS as the groups of a list that folds, with one no operation runs on.
const FOLD_GROUPS: RowGroup[] = ['large-1', 'mid-1', 'small-1'].map((m) => ({ key: m, label: m, count: OPS.filter((o) => o.model === m).length }));
const DOES: Record<string, string> = {
  'support.reply': 'Answers a customer in a few sentences, with the order history',
  'support.classify': 'Picks one label for a ticket',
  'agents.review': 'Reads a plan and says what is missing before it runs',
};
const FOLD_COLUMNS: Column<Op>[] = [...OP_COLUMNS.slice(0, 3), { key: 'does', header: 'What it does', cell: (o) => DOES[o.name], nowrap: true, phone: 'line', phoneLabel: false }, OP_COLUMNS[4]];

const LONG: Run = { id: 'tr_5e2f7b90', name: 'invoke_agent support-bot.escalations.reply-with-order-history-and-refund-policy-for-returning-customers', state: 'ok', model: 'large-1', ms: 2600, tokens: 2400, usd: 0.018, steps: 4, at: '2026-12-26T16:25:00Z' };

// An agent in a summary on Home: a brief table's row. One that needs a look says why in a pill after its name.
interface Agent { name: string; state: 'ok' | 'fail' | 'warn' | 'off'; client: string; calls: number; usd: number; why?: string }

const AGENTS: Agent[] = [
  { name: 'support-bot', state: 'ok', client: 'fake-a', calls: 2927, usd: 1012.4 },
  { name: 'shop-search', state: 'ok', client: 'fake-b', calls: 6412, usd: 412.1 },
  { name: 'ci-deploy-for-the-monorepo-of-every-service', state: 'fail', client: 'fake-a', calls: 212, usd: 96.44, why: 'quota blocked' },
  { name: 'dashboard-reader', state: 'warn', client: 'fake-c', calls: 18, usd: 2.1, why: 'stale' },
  { name: 'old-importer', state: 'off', client: 'fake-b', calls: 0, usd: 0, why: 'revoked' },
];
const AGENT_WORD = { ok: 'Active', fail: 'Blocked', warn: 'Stale', off: 'Revoked' } as const;
const WHY_TONE = { ok: 'neutral', fail: 'fail', warn: 'warn', off: 'neutral' } as const;

// AGENT_COLUMNS: the status, the name with its reason pill after it (outside the row's link), the client, and
// the two totals. Spend is the first press's highest first, and the one number a phone row keeps.
const AGENT_COLUMNS: Column<Agent>[] = [
  { key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true, cell: (a) => <StatusIcon tone={a.state} label={AGENT_WORD[a.state]} /> },
  { key: 'name', header: 'Agent', cell: (a) => a.name, sort: (a, b) => a.name.localeCompare(b.name), after: (a) => a.why && <Chip size="sm" tone={WHY_TONE[a.state]}>{a.why}</Chip> },
  { key: 'client', header: 'Client', cell: (a) => <span className="muted">{a.client}</span>, phone: 'line', phoneLabel: false },
  { key: 'calls', header: 'Calls', cell: (a) => count(a.calls), align: 'right', sort: (a, b) => a.calls - b.calls, sortFirst: 'desc', phone: 'hide' },
  { key: 'usd', header: 'Spend', cell: (a) => money(a.usd), align: 'right', sort: (a, b) => a.usd - b.usd, sortFirst: 'desc', phone: 'end', help: 'Every call this month, test spend included.' },
];

// TWO_LINE_COLUMNS are the same cells for a brief table that keeps its second line on a phone (twoLine): the
// client and the calls say their label there, and no row links to a page.
const TWO_LINE_COLUMNS: Column<Agent>[] = AGENT_COLUMNS.map((c) => (
  c.key === 'client' ? { ...c, phoneLabel: true } : c.key === 'calls' ? { ...c, phone: 'line' as const, phoneLabel: true } : c));

// Docked is a list with rows ticked and its bulk bar under it: the bar sticks to the foot of the box that scrolls.
function Docked() {
  const [selected, setSelected] = useState(new Set([MANY[1].id, MANY[2].id]));
  return (
    <>
      <ListBody label="Traces" count={MANY.length} total={MANY.length}>
        <DataTable rows={MANY} columns={ALL} rowKey={id} label="Traces" stickyHeader selected={selected} onSelect={setSelected} />
      </ListBody>
      <BulkBar dock="foot" count={selected.size} noun="traces" onClear={() => setSelected(new Set())} actions={[
        { key: 'dataset', label: 'Add to a dataset', icon: 'plus', run: () => undefined },
        { key: 'tag', label: 'Add tag', run: () => undefined },
        { key: 'export', label: 'Export', run: () => undefined },
        { key: 'delete', label: 'Delete', icon: 'trash', danger: true, disabled: 'Pick only traces older than a day to delete them.', run: () => undefined },
      ]} />
    </>
  );
}

// MANY is enough rows to scroll a short list.
const MANY: Run[] = Array.from({ length: 12 }, (_, i) => ({ ...RUNS[i % RUNS.length], id: `tr_${i}`, at: new Date(Date.parse('2026-12-27T01:00:00Z') - i * 2_700_000).toISOString() }));

// day is the group a run falls in: its UTC day, as the list's Started column is in UTC.
const day = (r: Run) => dateShort(`${r.at.slice(0, 10)}T12:00:00`);

// GROUPED puts Duration and Cost under one shared header and Tokens and Steps under another; only Started is kept beside a peek.
const GROUPED: Column<Run>[] = [STATE, NAME, STARTED, { ...TOOK, group: 'This run' }, { ...COST, group: 'This run' }, { ...TOKENS, group: 'Its steps' }, { ...STEPS, group: 'Its steps' }];

function It({ note, children }: { note: string; children: ReactNode }) {
  return (
    <div className="kit-it grow">
      <div className="kit-frame">{children}</div>
      <small>{note}</small>
    </div>
  );
}

// Tall is a frame with a height, as a page gives its list: what is inside scrolls.
function Tall({ note, height = 264, children }: { note: string; height?: number; children: ReactNode }) {
  return (
    <div className="kit-it grow">
      <div className="kit-frame" style={{ display: 'flex', flexDirection: 'column', height }}>{children}</div>
      <small>{note}</small>
    </div>
  );
}

// Picking keeps a selection and an open row, as a list with a peek does.
function Picking() {
  const [selected, setSelected] = useState(new Set([RUNS[1].id]));
  const [open, setOpen] = useState(RUNS[2].id);
  return (
    <DataTable rows={RUNS} columns={ALL} rowKey={id} label="Traces" selected={selected} onSelect={setSelected}
      onRowClick={(r) => setOpen(r.id)} activeKey={open} rowHref={(r) => `#/kit/table?trace=${r.id}`} />
  );
}

// ServerOrder shows the sort it was given and never reorders: the rows stay as the "server" sent them.
function ServerOrder() {
  const [sort, setSort] = useState<Sort>({ key: 'usd', dir: 'desc' });
  const cols = ALL.map((c) => (c.sort ? { ...c, sort: () => 0 } : c));
  return <DataTable rows={RUNS} columns={cols} rowKey={id} label="Traces" serverSort sort={sort} onSort={setSort} />;
}

// Density switches the row height, as a list's layout control does.
function Density() {
  const [density, setDensity] = useState<'comfortable' | 'compact'>('compact');
  return (
    <>
      <div style={{ padding: '8px 12px' }}>
        <Segmented<'comfortable' | 'compact'> label="Row height" value={density} onChange={setDensity} options={[{ value: 'comfortable', label: 'Comfortable' }, { value: 'compact', label: 'Compact' }]} />
      </div>
      <DataTable rows={RUNS} columns={ALL} rowKey={id} label="Traces" density={density} sort={NEWEST} groupBy={day} />
    </>
  );
}

// OpenRow walks the open row down a list that scrolls, as J and K do beside a peek: the row stays in view, under
// the sticky header.
function OpenRow() {
  const [at, setAt] = useState(0);
  return (
    <>
      <div style={{ display: 'flex', gap: 8, padding: '8px 12px', flex: 'none' }}>
        <Button size="sm" disabled={at === 0} onClick={() => setAt(at - 1)}>Previous</Button>
        <Button size="sm" disabled={at === MANY.length - 1} onClick={() => setAt(at + 1)}>Next</Button>
      </div>
      <div className="peek-layout">
        <div className="peek-list">
          <DataTable rows={MANY} columns={ALL} rowKey={id} label="Traces" stickyHeader onRowClick={(r) => setAt(MANY.indexOf(r))} activeKey={MANY[at].id} />
        </div>
      </div>
    </>
  );
}

// More loads a page at a time into a list with a known total.
function More() {
  const [shown, setShown] = useState(4);
  const [busy, setBusy] = useState(false);
  const left = MANY.length - shown;
  const more = () => {
    setBusy(true);
    window.setTimeout(() => {
      setShown((n) => Math.min(MANY.length, n + 4));
      setBusy(false);
    }, 600);
  };
  return (
    <ListBody label="Traces" count={shown} total={MANY.length} noun={['trace', 'traces in the last 24 hours']} busy={busy}
      onMore={left > 0 ? more : undefined} moreLabel={`Load ${count(Math.min(4, left))} more`}>
      <DataTable rows={MANY.slice(0, shown)} columns={ALL} rowKey={id} label="Traces" stickyHeader />
    </ListBody>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'DataTable',
    render: () => (
      <>
        <div className="kit-row">
          <It note="a list of calls: the status leads, the name is a real link, duration, tokens and cost are chips (red over the slow threshold), the model is an outlined tag that links to it, the sorted column has its arrow. On a phone: status, name and Started on the first line, then the chips, which say what they are (phoneLabel false), and Steps after its name">
            <DataTable rows={RUNS} columns={ALL} rowKey={id} label="Traces" sort={NEWEST} rowHref={(r) => `#/kit/table?trace=${r.id}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="a list of records over a period: the totals (calls, error rate, spend) are plain numbers at the right, red only when one is the row's problem; the median of one call is still a chip. On a phone the model's tag and the median's chip say what they are, and each plain number comes after its column's name: Calls, 24 h 1,204">
            <DataTable rows={OPS} columns={OP_COLUMNS} rowKey={(o) => o.name} label="Operations" sort={{ key: 'usd', dir: 'desc' }} rowHref={(o) => `#/operations/${o.name}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="rowHref gives an address for the agent runs only: the other row has no link, no pointer and no hover">
            <DataTable rows={RUNS} columns={[STATE, NAME, STARTED, TOOK]} rowKey={id} label="Traces" rowHref={(r) => (r.name.startsWith('invoke_agent') ? `#/kit/table?trace=${r.id}` : '')} />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: selection, an open row',
    render: () => (
      <div className="kit-row">
        <It note="one row ticked, one open (violet edge); a click opens in place, Ctrl+click on the name opens its address. On a phone select all shares its line with the sort buttons">
          <Picking />
        </It>
      </div>
    ),
  },
  {
    title: 'DataTable: group rows, row height, a long value',
    render: () => (
      <>
        <div className="kit-row">
          <It note="groupBy gives each row its day: a muted row above each run of rows with the same value">
            <DataTable rows={RUNS} columns={ALL} rowKey={id} label="Traces" sort={NEWEST} groupBy={day} />
          </It>
        </div>
        <div className="kit-row">
          <It note='density="compact": 36px rows in place of 44px, for the list a person set to compact'>
            <Density />
          </It>
        </div>
        <div className="kit-row">
          <It note="a name that is text is one line, cut with an ellipsis at 320px; text in another column wraps unless the column sets cut or a maxWidth (140px here on Trace). The tooltip holds all of a cut value, and the other columns stay on screen. On a phone every column but Model, which says phone hide, is in the row">
            <DataTable rows={[LONG, RUNS[1]]} rowKey={id} label="Traces"
              columns={[STATE, NAME, { key: 'id', header: 'Trace', cell: (r) => `${r.id}-${r.id}-${r.id}`, mono: true, maxWidth: '140px' }, STARTED, TOOK, TOKENS, COST, MODEL]} />
          </It>
        </div>
        <div className="kit-row">
          <It note="maxWidth also holds a cell that draws its own link: the name and the chip after it share 460px here in place of 320px. rowTitle gives the row's link the page's own tooltip. A cell with no value is the faint dash under its header, and on a phone it is left out with its label: the second row has no Chunk and no Model.">
            <DataTable rows={[LONG, RUNS[1]]} rowKey={id} label="Chunks" rowHref={(r) => `#/kit/table?run=${r.id}`} rowTitle={(r) => `${r.name} (${r.id})`}
              columns={[STATE, { ...NAME, maxWidth: '460px', cell: (r) => <span>{r.name}</span>, after: (r) => (r === LONG ? <Chip size="sm" tone="run">Catching up</Chip> : undefined) },
                { key: 'chunk', header: 'Chunk', cell: (r) => (r === LONG ? 'chunk-2' : undefined) },
                { key: 'model', header: 'Model', cell: (r) => (r === LONG ? <ModelTag model={r.model} /> : null), maxWidth: '120px', phoneLabel: false }, STARTED, TOOK]} />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: a name with a pill after it, a dimmed row, highest first on the first press',
    render: () => (
      <div className="kit-row">
        <It note="Column.after draws the reason pill after the name, outside the row's link: a long name is cut, the pill never is. rowClass gives the revoked row dtbl-dim: its text, link and chips are muted, the status mark keeps its color. Calls and Spend set sortFirst desc: the first press on either header sorts highest first. Spend has help: a small mark after its name, beside the sort button, that says the sentence on hover, on focus and on a press, while a press on the name sorts.">
          <DataTable rows={AGENTS} columns={AGENT_COLUMNS} rowKey={(a) => a.name} label="Agents" rowHref={(a) => `#/kit/table?agent=${a.name}`}
            rowClass={(a) => (a.state === 'off' ? 'dtbl-dim' : undefined)} />
        </It>
      </div>
    ),
  },
  {
    title: 'DataTable: a phone card of two or three lines, and the sort arrow of a column of numbers',
    render: () => (
      <>
        <div className="kit-row">
          <It note="Column.phoneInline: on a phone the vendor and the caller ride in the line of chips under the name, each after its column's name (Vendor fake-b), so the card is two lines. Unset, each would be a labelled line of its own and the card four lines. A wide screen draws the columns as always.">
            <DataTable rows={CALLS} columns={CALL_COLUMNS} rowKey={(c) => c.id} label="Calls" sort={{ key: 'at', dir: 'desc' }} rowHref={(c) => `#/kit/table?call=${c.id}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="With a bar in the list: on a phone the short facts (last used, client, calls) ride in the second line with the role's chip, and the bar keeps its own line after them, under its label. On a wide screen the list is sorted by its last column, a column of numbers: the arrow is before the header's name, inside the column, and the name ends where the numbers under it end.">
            <DataTable rows={KEYS} columns={KEY_COLUMNS} rowKey={(k) => k.name} label="API keys" sort={{ key: 'usd', dir: 'desc' }} rowHref={(k) => `#/kit/table?key=${k.name}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="Column.phone 'first' and the table's phoneOneLine, as the call list has them: on a phone the caller rides on the first line after the name and is the part that is cut, and the second line never wraps: no cell shows a label, the duration and the cost (right-aligned columns) are whole, and the vendor's tag is cut inside its cell where the line is short. A wide screen draws the columns as always.">
            <DataTable phoneOneLine rows={ONE_LINE} columns={ONE_LINE_COLUMNS} rowKey={(c) => c.id} label="Calls, a card of two lines" rowHref={(c) => `#/kit/table?call=${c.id}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="On a phone a header longer than the 124px label column wraps inside it (Against the 7 days before), and a button in the end cell does not make the first line taller than the name.">
            <DataTable rows={SERIES} columns={SERIES_COLUMNS} rowKey={(r) => r.name} label="Series" />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: brief, a short table in a card',
    // Each card has a row to itself: side by side at 1280 a card is narrower than the table's columns.
    render: () => (
      <>
        <div className="kit-row">
          <div className="kit-it grow">
            <div className="card">
              <DataTable brief rows={AGENTS.slice(0, 4)} columns={AGENT_COLUMNS} rowKey={(a) => a.name} label="Agents by spend" sort={{ key: 'usd', dir: 'desc' }}
                rowHref={(a) => `#/kit/table?agent=${a.name}`} briefFooter={<a className="link" href="#/kit/table">All {AGENTS.length} agents</a>} />
            </div>
            <small>brief: Home&apos;s summary tables. 44px rows with tighter gutters; never a sticky header or a list&apos;s footer. Its own last line (briefFooter) says how many the whole list holds, as a link to it. On a phone it has no header line and each row is one line: the status, the name, the cells of the second line without their labels, and the end cell (Spend) in the text&apos;s color. A row with a pill after its name drops the middle cells, so the name keeps its room.</small>
          </div>
        </div>
        <div className="kit-row">
          <div className="kit-it grow">
            <div className="card">
              <DataTable brief twoLine rows={AGENTS.slice(0, 4)} columns={TWO_LINE_COLUMNS} rowKey={(a) => a.name} label="Agents, two lines on a phone" />
            </div>
            <small>brief with twoLine: rows that have no page of their own. The same table on a wide screen; on a phone each row keeps its second line, as a full list&apos;s row does: the name and the end cell, then the other cells with their labels (Client, Calls), also in a row with a pill after its name.</small>
          </div>
        </div>
        <div className="kit-row">
          <div className="kit-it grow">
            <div className="card">
              <DataTable brief rows={OVERRIDES} columns={OVERRIDE_COLUMNS} rowKey={(o) => o.name} label="Overrides that apply" />
            </div>
            <small>brief with no end cell: on a phone the scope starts the next line, under the name, where it has no room beside it (the first row); a row that fits stays one line of 44px (the second).</small>
          </div>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: group rows with a count and an action',
    render: () => (
      <div className="kit-row">
        <It note="groupBy answers { key, label, count, noun, end } in place of a word: the label, how many rows the group holds as a faint number with the rows' word (noun; without it the number alone), and at the right what the page puts there (here a small menu button). A group with no end shows none.">
          <DataTable rows={[...OPS].sort((a, b) => a.model.localeCompare(b.model))} columns={OP_COLUMNS} rowKey={(o) => o.name} label="Operations"
            groupBy={(o) => ({
              key: o.model, label: o.model, count: OPS.filter((x) => x.model === o.model).length, noun: ['operation', 'operations'],
              end: o.model === 'large-1' ? <IconButton icon="more" label={`Actions for ${o.model}`} /> : undefined,
            })} />
        </It>
      </div>
    ),
  },
  {
    title: 'DataTable: groups that fold, a group with no rows, a column on one line',
    render: () => (
      <div className="kit-row">
        <It note="groupFold names the list: each group row starts with a chevron, a button named by the group, that folds its rows away, and the fold is kept for the list across a reload. groups is every group the list has, so one with no rows (mid-1) still draws its row, without a chevron. What it does is a nowrap column: its text stays on one line on a wide screen and wraps in a phone row. A row is one tab stop: the arrows reach the model's link from it.">
          <DataTable rows={[...OPS].sort((a, b) => a.model.localeCompare(b.model))} columns={FOLD_COLUMNS} rowKey={(o) => o.name} label="Operations by model"
            rowHref={() => '#/kit/table'} groupFold="kit-ops-by-model" groups={FOLD_GROUPS} groupBy={(o) => FOLD_GROUPS.find((g) => g.key === o.model) ?? ''} />
        </It>
      </div>
    ),
  },
  {
    title: 'BulkBar with a delete: last, past a divider, and drawn as the actions beside it',
    render: () => (
      <div className="kit-row">
        <It note="nothing failed, so nothing in the bar is red: the drawer the button opens has the red button">
          <BulkBar count={3} noun="budgets" onClear={() => undefined} actions={[
            { key: 'limit', label: 'Change limit', icon: 'pencil', run: () => undefined },
            { key: 'pause', label: 'Turn off', icon: 'pause', run: () => undefined },
            { key: 'delete', label: 'Delete', icon: 'trash', danger: true, run: () => undefined },
          ]} />
        </It>
      </div>
    ),
  },
  {
    title: 'BulkBar docked at the foot of its list',
    render: () => (
      <div className="kit-row">
        <Tall height={320} note={'dock="foot": the bar is drawn after the list and sticks to the bottom, its border on top. Actions that do not fit go to a second line, so Clear and every action stay on the screen of a phone. An action that is off says why in words under the buttons, not only in its tooltip. A toast that waits is lifted over the bar however tall it is, so the two never overlap. Without dock the bar is above the table, as before.'}>
          <Docked />
        </Tall>
      </div>
    ),
  },
  {
    title: 'DataTable: a header that stays, an open row that stays in view',
    render: () => (
      <div className="kit-row">
        <Tall note="stickyHeader, inside the box that scrolls the list (here a PeekLayout's list; a ListBody is one too): the header stays while the rows scroll. A screen turns it on with the stickyHeader prop and nothing else. Previous and Next move the open row, which is scrolled into view under the header, and never the page">
          <OpenRow />
        </Tall>
      </div>
    ),
  },
  {
    title: 'DataTable: server order and sub-rows',
    render: () => (
      <>
        <div className="kit-row">
          <It note="serverSort: the arrow shows the order, a click reports it, the rows do not move">
            <ServerOrder />
          </It>
        </div>
        <div className="kit-row">
          <It note="subRows: a row of its own under the failed row, across the table">
            <DataTable rows={RUNS.slice(0, 3)} columns={[STATE, NAME, STARTED, TOOK]} rowKey={id} label="Traces"
              subRows={(r) => r.state === 'fail' && <div style={{ padding: '10px 20px 12px 46px' }}>The model call timed out after {duration(r.ms)}.</div>} />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: beside a peek, in a card, empty',
    render: () => (
      <>
        <div className="kit-row">
          <div className="kit-it" style={{ flex: '0 1 340px' }}>
            <div className="kit-frame">
              <div className="peek-layout" data-peek="">
                <div className="peek-list">
                  <DataTable rows={[RUNS[0], LONG, ...RUNS.slice(1)]} columns={ALL} rowKey={id} label="Traces" onRowClick={() => undefined} activeKey={RUNS[0].id} groupBy={day} />
                </div>
              </div>
            </div>
            <small>beside a peek: only the status, the name and the kept column (Started); a long name is cut, its tooltip holds all of it; the group rows stay</small>
          </div>
          <div className="kit-it" style={{ flex: '0 1 340px' }}>
            <div className="kit-frame">
              <div className="peek-layout" data-peek="">
                <div className="peek-list">
                  <DataTable rows={RUNS} columns={GROUPED} rowKey={id} label="Traces" selected={new Set([RUNS[1].id])} onSelect={() => undefined} />
                </div>
              </div>
            </div>
            <small>beside a peek with grouped headers: a group with no kept column goes, with its columns</small>
          </div>
          <div className="kit-it" style={{ flex: '0 1 340px' }}>
            <div className="kit-frame">
              <div className="peek-layout" data-peek="">
                <div className="peek-list">
                  <DataTable twoLine rows={RUNS} columns={[STATE, { ...NAME, under: (r) => `${r.steps === 1 ? '1 step' : `${count(r.steps)} steps`} · ${r.model}` }, STARTED, TOOK, STEPS, MODEL]} rowKey={id} label="Traces" onRowClick={() => undefined} activeKey={RUNS[1].id} />
                </div>
              </div>
            </div>
            <small>twoLine beside a peek: a second line under the name says what the dropped columns said, in grey, on one line</small>
          </div>
          <div className="kit-it grow">
            <div className="card">
              <DataTable rows={RUNS.slice(0, 2)} columns={[STATE, NAME, TOOK, COST]} rowKey={id} label="Traces" />
            </div>
            <small>the first thing in a card: no line above, the card's corners, 16px at the left</small>
          </div>
        </div>
        <div className="kit-row">
          <It note="no rows and no empty of its own: a small whole empty state from the label, and a warning in the developer's console that names the component">
            <DataTable rows={[]} columns={BRIEF} rowKey={id} label="Traces" />
          </It>
          <It note="no rows: the caller's own line">
            <DataTable rows={[]} columns={BRIEF} rowKey={id} label="Traces" empty="No traces match the filter." />
          </It>
          <It note="no rows, in a card: the empty state is in the card's middle, not 8px to its right">
            <div className="card" style={{ width: 360, maxWidth: '100%' }}>
              <DataTable rows={[]} columns={BRIEF} rowKey={id} label="Models" />
            </div>
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'ListBody: loading, empty, filtered to nothing, an error',
    render: () => (
      <>
        <div className="kit-row">
          <It note="loading: skeleton rows shaped like the table's rows, under a band where its header will be (rows: 8 unless said, 4 here)">
            <ListBody label="Traces" loading rows={4} />
          </It>
        </div>
        <div className="kit-row">
          <It note="loading a list with a status and no checkbox: the mark is at the list's edge and the name 46px in, where the rows will be (read from the list's own table)">
            <ListBody label="Runs" loading rows={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD} rowKey={id} label="Runs" />
            </ListBody>
          </It>
          <It note="loading a list with a checkbox and no status: no mark, the name 46px in">
            <ListBody label="Suites" loading rows={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD.slice(1)} rowKey={id} label="Suites" selected={new Set<string>()} onSelect={() => undefined} />
            </ListBody>
          </It>
          <It note="loading a list with neither: the name starts at the list's edge (lead says it for a list whose table a part of the page draws)">
            <ListBody label="Variables" loading rows={3} lead={{}} />
          </It>
        </div>
        <div className="kit-row">
          <It note="empty: the kit's EmptyState, with an icon, a title, one sentence and one action">
            <ListBody label="Traces" count={0} empty={{ icon: 'pulse', title: 'No traces yet', body: 'Send a call through the gateway and its trace shows here.', action: <Button variant="primary" icon="plus">Send a call</Button> }} />
          </It>
          <It note="filtered to nothing: the way forward is to clear the filters (onClear)">
            <ListBody label="Traces" count={0} filtered onClear={() => undefined} />
          </It>
          <It note="filtered to nothing, in the list's own words (filteredTitle, filteredHint)">
            <ListBody label="Runs" count={0} filtered filteredTitle="No runs in this suite" filteredHint="Pick another suite, or clear the filters." onClear={() => undefined} />
          </It>
          <It note="an error: what the server said, and Try again (onRetry)">
            <ListBody label="Traces" error="The server answered 503. Nothing was changed." onRetry={() => undefined} />
          </It>
          <It note="a request that got no answer: what did not load and what to do, never the browser's own words (Failed to fetch)">
            <ListBody label="Traces" error={new TypeError('Failed to fetch')} onRetry={() => undefined} />
          </It>
          <It note="the page's own bug: only what did not load, never the program's words (Cannot read properties of undefined)">
            <ListBody label="Traces" error={new TypeError("Cannot read properties of undefined (reading 'map')")} onRetry={() => undefined} />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: what leads a row',
    render: () => (
      <>
        <p className="muted" style={{ margin: '0 0 12px', fontSize: 12.5, maxWidth: 760 }}>
          A list keeps no room for a column it does not have. With a checkbox and a status, the status sits right after the
          box, at one x on every list. With one of the two, the name follows it. With neither, the name starts at the
          list&apos;s edge.
        </p>
        <div className="kit-row">
          <It note="a checkbox and a status: the box 20px in, the status 44px, the name 76px">
            <ListBody label="Traces" count={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD} rowKey={id} label="Traces" selected={new Set([RUNS[1].id])} onSelect={() => undefined} />
            </ListBody>
          </It>
          <It note="a status and no checkbox: the status at the list's edge, the name after it, no gutter before it">
            <ListBody label="Traces" count={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD} rowKey={id} label="Traces" />
            </ListBody>
          </It>
        </div>
        <div className="kit-row">
          <It note="a checkbox and no status: the name follows the box">
            <ListBody label="Traces" count={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD.slice(1)} rowKey={id} label="Traces" selected={new Set([RUNS[1].id])} onSelect={() => undefined} />
            </ListBody>
          </It>
          <It note="neither: the name starts where the list does, under its header">
            <ListBody label="Traces" count={3}>
              <DataTable rows={RUNS.slice(0, 3)} columns={LEAD.slice(1)} rowKey={id} label="Traces" />
            </ListBody>
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'ListBody: the footer',
    render: () => (
      <>
        <div className="kit-row">
          <Tall height={300} note="the total is known: the count and the range at the left, Load more with its number at the right. The footer stays at the foot while the rows scroll under it, and the header at the top; the button is held, with the focus still on it, while a page loads">
            <More />
          </Tall>
        </div>
        <div className="kit-row">
          <It note="no total from the server, more to load: what is loaded so far. After Load more the focus goes to the first new row">
            <ListBody label="Traces" count={30} onMore={() => undefined}>
              <DataTable rows={RUNS.slice(0, 2)} columns={BRIEF} rowKey={id} label="Traces" />
            </ListBody>
          </It>
          <It note="no total and nothing more to load: the rows with their word. footer is the page's part after the count: a count per state, a total">
            <ListBody label="Traces" count={4} footer="1 failed, 1 recovered">
              <DataTable rows={RUNS} columns={BRIEF} rowKey={id} label="Traces" />
            </ListBody>
          </It>
          <It note="in a card: the toolbar, the cells and the footer start at one x, 16px in; the dot after the count is spaced as the dots in the footer's own words">
            <div className="card">
              <Toolbar label="Traces in a card"><Segmented label="Show" value="all" options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Failed' }]} onChange={() => undefined} /></Toolbar>
              <ListBody label="Traces" count={4} footer="2 agents · In the last 7 days">
                <DataTable rows={RUNS} columns={BRIEF} rowKey={id} label="Traces in a card" />
              </ListBody>
            </div>
          </It>
          <It note="ListKeys (footOf): a list with a row open in the peek beside it says the keys that walk it after the footer's words; not on a phone, where the peek lies over the list">
            <ListBody label="Traces" count={4} footer={footOf('In the last 24 hours', true)}>
              <DataTable rows={RUNS.slice(0, 2)} columns={BRIEF} rowKey={id} label="Traces with a row open" activeKey={RUNS[0].id} />
            </ListBody>
          </It>
          <It note="a later page failed: the rows stay, the footer says why and offers Try again">
            <ListBody label="Traces" count={30} error="The server answered 503." onRetry={() => undefined}>
              <DataTable rows={RUNS.slice(0, 2)} columns={BRIEF} rowKey={id} label="Traces" />
            </ListBody>
          </It>
        </div>
      </>
    ),
  },
];
