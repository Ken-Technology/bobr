// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "toolbar": a list's toolbar with every part the real one (saved view, range, scope,
// search, Add filter, columns and row height), the same toolbar beside an open peek, and the search field
// alone. A screenshot cannot click, so the address names what to open: #/kit/toolbar?open=toolbar.
import { type ReactNode, useState } from 'react';
import { useColumns, useDensity } from './columns';
import { ColumnsMenu, LayoutMenu } from './ColumnsMenu';
import type { Column } from './DataTable';
import { FilterBuilder } from './FilterBuilder';
import { Auto, FIELDS } from './filter.kit';
import { Segmented } from './kit';
import { RangeChip } from './RangeChip';
import { SearchField } from './SearchField';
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
// hang out of it. peek draws it as it is beside an open trace: under an ancestor marked data-peek, in the
// narrowed list's width.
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
  return (
    <div className="kit-frame" data-peek={beside ? '' : undefined} style={{ overflow: 'visible', width: peek ? 304 : undefined, maxWidth: '100%' }}>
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
    </div>
  );
}

function Search({ start, error, picker, help }: { start: string; error?: string; picker?: boolean; help?: boolean }) {
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('input');
  const [sent, setSent] = useState<string>();
  return (
    <>
      <SearchField value={q} onChange={setQ} onCommit={help ? setSent : undefined} placeholder="Search traces" error={error}
        fields={picker ? SEARCH_IN : undefined} field={searchIn} onField={setSearchIn} help={help ? TYPED : undefined} />
      {sent !== undefined && <small>Committed: {sent || '(empty)'}</small>}
    </>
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
            <small>One order on every list: saved view, time range, scope, search, Add filter, then columns and row height at the right; the chips take the next line</small>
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
          <small>Under an ancestor marked data-peek only the search stays; one muted line says the view and the range, and a press on it closes the peek</small>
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
      </div>
    ),
  },
];
