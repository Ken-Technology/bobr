// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "toolbar": a list's toolbar with every part the real one (scope, saved view, range,
// search, Add filter, columns and row height), the same toolbar beside an open peek, the search field alone, and
// the toolbar over a list the browser filters itself (useListTools). The parts are written here in another order
// than the toolbar's own, which it puts right; on a phone each toolbar with a search is the search and one
// Filters button, and the filtered list's sort is in that button's sheet. A screenshot cannot click, so the address
// names what to open: #/kit/toolbar?open=toolbar. The filtered list keeps its filter in the kit page's own
// address: #/kit/toolbar?status=failing, or ?q=no-such-thing for the list with nothing left.
import { type ReactNode, useState } from 'react';
import { count, money } from '../lib/format';
import { useRoute } from '../shell/route';
import { Chip } from './Chip';
import { useColumns, useDensity } from './columns';
import { ColumnsMenu, LayoutMenu } from './ColumnsMenu';
import { type Column, DataTable } from './DataTable';
import { FilterBuilder } from './FilterBuilder';
import { Auto, FIELDS } from './filter.kit';
import { Select } from './form';
import { Button, Segmented } from './kit';
import { ListBody } from './ListBody';
import { type ListField, useListTools } from './listTools';
import { MenuChip } from './MenuChip';
import { RangeChip } from './RangeChip';
import { SEARCH_FORMS, SearchField } from './SearchField';
import { StatusIcon } from './StatusIcon';
import { Toolbar } from './Toolbar';
import { ViewPicker, viewWords } from './ViewPicker';

const SEARCH_IN = [{ value: 'name', label: 'Name' }, { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' }];
const SCOPES = [{ value: 'all', label: 'All' }, { value: 'sessions', label: 'Sessions' }, { value: 'users', label: 'Users' }];
const RANGES = [['1h', 'Last hour'], ['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days']].map(([value, label]) => ({ value, label }));
const VIEWS = [
  { name: 'failed-last-24-hours', owner: '' },
  { name: 'slow-support-bot', owner: 'ana' },
];
// What a screen lists under the grammar: the keys its Add filter does not offer.
const TYPED = <>Typed only: <code>type:</code> for a step&apos;s type and <code>meta.&lt;key&gt;:</code> for a metadata key.</>;

interface Row { name: string }
const cell = () => null;
const COLS: Column<Row>[] = ['Name', 'Started', 'Duration', 'Tokens', 'Cost'].map((header) => ({ key: header.toLowerCase(), header, cell }));

// Bar is the row as a list page builds it, every part the real one. The frame clips by default; a panel has to
// hang out of it. peek draws it as it is beside an open trace: the list's side of a layout marked data-peek
// whose panel is the wide one (drawn here as nothing), in the narrowed list's width. A phone has no list beside
// a peek, so there the example keeps its side drawn, as a phone's toolbar.
function Bar({ start = '', error, filters = '', view, dirty, peek }: {
  start?: string; error?: string; filters?: string; view?: string; dirty?: boolean; peek?: boolean;
}) {
  const [scope, setScope] = useState('all');
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('name');
  const [filter, setFilter] = useState(filters);
  const [range, setRange] = useState('24h');
  const [current, setCurrent] = useState(view);
  const [beside, setBeside] = useState(!!peek);
  const cols = useColumns('kit-toolbar', COLS);
  const [density, setDensity] = useDensity('kit-toolbar');
  const bar = (
    <Toolbar label="Traces" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
      summary={`${current ? viewWords(current) : 'All traces'} · ${RANGES.find((r) => r.value === range)?.label}`}
      onSummary={() => setBeside(false)}>
      <ViewPicker views={VIEWS} me="ana" canChange current={current} dirty={dirty} defaultLabel="All traces" onDefault={() => setCurrent(undefined)}
        onPick={setCurrent} onSave={async (name) => setCurrent(name)} />
      <RangeChip value={range} options={RANGES} onChange={setRange} />
      <Segmented className="pk-hide" label="Scope" value={scope} options={SCOPES} onChange={setScope} />
      <SearchField value={q} onChange={setQ} placeholder="Search traces" error={error} fields={SEARCH_IN} field={searchIn} onField={setSearchIn} help={TYPED} />
      <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
    </Toolbar>
  );
  if (!peek) return <div className="kit-frame" style={{ overflow: 'visible' }}>{bar}</div>;
  return (
    <div className="kit-frame peek-layout" data-peek={beside ? '' : undefined} style={{ overflow: 'visible', width: 304, maxWidth: '100%' }}>
      <div className="peek-side" style={{ display: 'flex' }}>{bar}</div>
      {beside && <span className="panel peek wide" style={{ display: 'none' }} />}
    </div>
  );
}

// NoSearch is a bar with no search, as a dashboard's: one range, one Group by and one filter. Asked to (phoneFold),
// a phone's row keeps the range and folds the rest into Filters; a wide row is whole.
function NoSearch() {
  const [range, setRange] = useState('24h');
  const [by, setBy] = useState('operation');
  const [filter, setFilter] = useState('status:error');
  return (
    <div className="kit-frame" style={{ overflow: 'visible' }}>
      <Toolbar label="Dashboard" phoneFold>
        <RangeChip value={range} options={RANGES} onChange={setRange} />
        <MenuChip label="Group by" value={by} options={[{ value: 'operation', label: 'Operation' }, { value: 'model', label: 'Model' }, { value: 'vendor', label: 'Vendor' }]} onChange={setBy} />
        <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
      </Toolbar>
    </div>
  );
}

// Whole is a bar with no search whose first part is too wide for a phone, as the inbox's: a switch of six groups
// and one filter. Asked to (phoneFold "all"), a phone's row is Filters alone, and the sheet holds both.
function Whole() {
  const [group, setGroup] = useState('all');
  const [filter, setFilter] = useState('');
  return (
    <div className="kit-frame" style={{ overflow: 'visible' }}>
      <Toolbar label="Inbox" phoneFold="all" filters={group === 'all' ? 0 : 1} onClear={() => {
        setGroup('all');
        setFilter('');
      }}>
        <Segmented label="Show" value={group} onChange={setGroup} options={[
          { value: 'all', label: 'All', count: 13 }, { value: 'models', label: 'Models', count: 5 }, { value: 'vendors', label: 'Vendors', count: 2 },
          { value: 'spend', label: 'Spend', count: 1 }, { value: 'quality', label: 'Quality', count: 4 }, { value: 'config', label: 'Config', count: 1 },
        ]} />
        <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
      </Toolbar>
    </div>
  );
}

// OneHeight is a toolbar with what a page may put beside the kit's own controls: a select, a small button.
function OneHeight() {
  const [q, setQ] = useState('');
  const [range, setRange] = useState('24h');
  const [suite, setSuite] = useState('support-quality');
  return (
    <div className="kit-frame" style={{ overflow: 'visible' }}>
      <Toolbar label="Runs">
        <RangeChip value={range} options={RANGES} onChange={setRange} />
        <Select aria-label="Suite" style={{ width: 180 }} value={suite} onChange={setSuite}
          options={[{ value: 'support-quality', label: 'support-quality' }, { value: 'search-answers', label: 'search-answers' }]} />
        <SearchField value={q} onChange={setQ} placeholder="Search runs" helpTitle="What it searches"
          help={[{ term: 'words', says: 'Runs whose suite or note has every word' }]} />
        <Button size="sm">Compare</Button>
        <Button>Start a run</Button>
      </Toolbar>
    </div>
  );
}

function Search({ start, error, picker, help, exact }: { start: string; error?: string; picker?: boolean; help?: boolean; exact?: boolean }) {
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('input');
  const [sent, setSent] = useState<string>();
  return (
    <>
      <SearchField value={q} onChange={setQ} onCommit={help ? setSent : undefined} placeholder="Search traces" error={error}
        fields={picker ? SEARCH_IN : undefined} field={searchIn} onField={setSearchIn} help={exact ? [SEARCH_FORMS.exact] : help ? TYPED : undefined} />
      {sent !== undefined && <small>Committed: {sent || '(empty)'}</small>}
    </>
  );
}

// An operation of an invented project, with its totals over a week.
interface Op { name: string; state: 'healthy' | 'failing' | 'off'; group: string; model: string; calls: number; usd: number }

const OPS: Op[] = [
  { name: 'support.reply', state: 'healthy', group: 'support', model: 'large-1', calls: 1204, usd: 1142.33 },
  { name: 'support.classify', state: 'healthy', group: 'support', model: 'small-1', calls: 648, usd: 236.53 },
  { name: 'support.summarize', state: 'healthy', group: 'support', model: 'small-2', calls: 91, usd: 12.4 },
  { name: 'support.embed', state: 'healthy', group: 'support', model: 'embed-1', calls: 5020, usd: 3.1 },
  { name: 'search.rerank', state: 'failing', group: 'search', model: 'small-2', calls: 310, usd: 41.2 },
  { name: 'search.embed', state: 'healthy', group: 'search', model: 'embed-1', calls: 8800, usd: 5.5 },
  { name: 'search.answer', state: 'off', group: 'search', model: 'large-1', calls: 0, usd: 0 },
  { name: 'agents.review', state: 'failing', group: 'agents', model: 'large-1', calls: 24, usd: 172.75 },
  { name: 'agents.plan', state: 'healthy', group: 'agents', model: 'large-2', calls: 12, usd: 88.01 },
  { name: 'docs.answer', state: 'healthy', group: 'docs', model: 'small-1', calls: 100, usd: 9.99 },
  { name: 'docs.embed', state: 'off', group: 'docs', model: 'embed-1', calls: 0, usd: 0 },
  { name: 'billing.extract', state: 'failing', group: 'billing', model: 'small-1', calls: 7, usd: 0.42 },
];

const STATE_WORD = { healthy: 'Healthy', failing: 'Failing', off: 'Off' } as const;
const STATE_TONE = { healthy: 'ok', failing: 'fail', off: 'off' } as const;

// The fields a person filters the list by, each with the way to read it off a row. A constant, so the filtered
// rows are the same array until the rows or the filter change.
const OP_FIELDS: ListField<Op>[] = [
  { key: 'status', label: 'Status', values: ['healthy', 'failing', 'off'], words: STATE_WORD, first: 'failing', negatable: true, get: (o) => o.state },
  { key: 'group', label: 'Group', values: [...new Set(OPS.map((o) => o.group))], negatable: true, many: true, get: (o) => o.group },
  { key: 'model', label: 'Model', ops: ['eq', 'prefix'], negatable: true, many: true, get: (o) => o.model },
  { key: 'calls', label: 'Calls', number: true, format: (v) => count(Number(v)), get: (o) => o.calls },
  { key: 'spend', label: 'Spend', number: true, format: (v) => money(Number(v)), get: (o) => o.usd },
];
// What the plain words search: the name, and the model a person would look an operation up by.
const opText = (o: Op) => [o.name, o.model];
const OP_NOUN = ['operation', 'operations'] as const;

const OP_COLS: Column<Op>[] = [
  { key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true, cell: (o) => <StatusIcon tone={STATE_TONE[o.state]} label={STATE_WORD[o.state]} /> },
  { key: 'name', header: 'Name', cell: (o) => o.name, sort: (a, b) => a.name.localeCompare(b.name) },
  { key: 'model', header: 'Model', cell: (o) => <Chip outline icon="model" href={`#/models/${o.model}`}>{o.model}</Chip> },
  { key: 'group', header: 'Group', cell: (o) => o.group, phone: 'hide' },
  { key: 'calls', header: 'Calls, 7 d', cell: (o) => count(o.calls), align: 'right', sort: (a, b) => a.calls - b.calls, phoneLabel: true },
  { key: 'usd', header: 'Spend, 7 d', cell: (o) => money(o.usd), align: 'right', sort: (a, b) => a.usd - b.usd, phone: 'end' },
];

// FilteredList is a list page whose rows the browser filters: the hook reads the filter from the address the
// page is on, and gives the toolbar's two controls and the list's body their props.
function FilteredList() {
  const route = useRoute();
  const tools = useListTools({ path: [route.path, ...route.rest].join('/'), rows: OPS, fields: OP_FIELDS, text: opText, noun: OP_NOUN, keep: ['open'] });
  return (
    // A frame with a height, as a page gives its list: the list scrolls inside its body, and the panels of the
    // toolbar open over it. The 1px keeps the frame's own line clear of the footer's fill.
    <div className="kit-frame" style={{ display: 'flex', flexDirection: 'column', height: 452, padding: 1 }}>
      <Toolbar label="Operations">
        <SearchField {...tools.search} keyMenu={OP_FIELDS} placeholder="Search operations" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label="Operations" {...tools.body}>
        <DataTable label="Operations" rows={tools.rows} columns={OP_COLS} rowKey={(o) => o.name} stickyHeader />
      </ListBody>
    </div>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Toolbar',
    render: () => (
      <>
        <div className="kit-row">
          <div className="kit-it grow">
            <Bar filters="status:error cost:>0.01" />
            <small>One order on every list, whatever order the page wrote: saved view, time range, scope, search, Add filter, then columns and row height at the right; the chips take the next line. On a phone: the search and Filters, which opens the rest in a sheet, the switch too</small>
          </div>
        </div>
        <div className="kit-row">
          <div className="kit-it grow">
            <Bar start="status:eror" error="status takes ok, error or running." />
            <small>A search error takes its own line under the controls</small>
          </div>
        </div>
      </>
    ),
  },
  {
    title: 'Toolbar with no search: on a phone it folds around its first part when asked',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <NoSearch />
          <small>phoneFold: a phone&apos;s row is the range and Filters, with Group by and Add filter in the sheet. A wide row is whole, the group menu at its right edge. Without phoneFold a row with no search wraps</small>
        </div>
      </div>
    ),
  },
  {
    title: 'Toolbar with no search, folded whole on a phone: Filters alone, and every part in the sheet',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <Whole />
          <small>phoneFold &quot;all&quot;: a phone&apos;s row is the Filters button, and its sheet holds the switch, which wraps there, and Add filter. A wide row is whole</small>
        </div>
      </div>
    ),
  },
  {
    title: 'Toolbar with a field and a small button: every control has one height',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <OneHeight />
          <small>A select is 32px in a form and a small button 28px: in a toolbar each is 30px, as the buttons, the search and the switch are (36px on a phone)</small>
        </div>
      </div>
    ),
  },
  {
    title: 'Toolbar with search and filters',
    render: () => (
      <div className="kit-row">
        <Auto id="toolbar" press="Add filter" note="A saved view that was changed, a search and four filters; Add filter opens under its button">
          <Bar start="refund" view="slow-support-bot" dirty filters={'status:error duration:>=3000 operation:support.* tenant:"north team"'} />
        </Auto>
      </div>
    ),
  },
  {
    title: 'Toolbar beside an open peek',
    render: () => (
      <div className="kit-row">
        <div className="kit-it" style={{ maxWidth: '100%' }}>
          <Bar peek start="refund" filters="status:error cost:>0.01" />
          <small>Under an ancestor marked data-peek the row keeps the scope as a select, the search and Add filter with its chips; one muted line says the view and the range, never a count, and a press on it closes the peek</small>
        </div>
      </div>
    ),
  },
  {
    title: 'SearchField',
    render: () => (
      <div className="kit-row">
        <div className="kit-it" style={{ width: 300, maxWidth: '100%' }}><Search start="" /><small>Default</small></div>
        <div className="kit-it" style={{ width: 300, maxWidth: '100%' }}><Search start="refund" picker /><small>With a picker of what it searches</small></div>
        <div className="kit-it" style={{ width: 300, maxWidth: '100%' }}>
          <Search start="status:eror" error="status takes ok, error or running." />
          <small>Error</small>
        </div>
        <Auto id="search-help" note="Help for the typed grammar behind the info button; Enter or leaving the field commits the text">
          <div style={{ width: 300, maxWidth: '100%', display: 'flex', flexDirection: 'column', gap: 7 }}><Search start="" picker help /></div>
        </Auto>
        <Auto id="search-forms" note="help as a list of forms: a list whose server takes one exact value per key offers that form and no other">
          <div style={{ width: 300, maxWidth: '100%', display: 'flex', flexDirection: 'column', gap: 7 }}><Search start="" exact /></div>
        </Auto>
      </div>
    ),
  },
  {
    title: 'Toolbar over a list the browser filters',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <FilteredList />
          <small>
            Twelve rows, all loaded: useListTools filters them in the page. The search narrows as it is typed, a typed key:value becomes a chip on
            Enter, and the footer counts what is left. The field has the key menu (keyMenu, given the list&apos;s fields): a pick writes the key and
            its colon. The filter is in this page&apos;s address: try ?status=failing, ?q=model:small*, or ?q=no-such-thing for the list with
            nothing left
          </small>
        </div>
      </div>
    ),
  },
];
