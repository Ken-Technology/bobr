// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "toolbar": a list's toolbar and the search field, alone and with the filter builder in
// one row. A screenshot cannot click, so the address names the builder to open: #/kit/toolbar?open=toolbar.
import { type ReactNode, useState } from 'react';
import { FilterBuilder, type FilterField } from './FilterBuilder';
import { Auto } from './filter.kit';
import { IconButton, Segmented } from './kit';
import { SearchField } from './SearchField';
import { Toolbar } from './Toolbar';

const SEARCH_IN = [{ value: 'name', label: 'Name' }, { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' }];
const SCOPES = [{ value: 'all', label: 'All' }, { value: 'sessions', label: 'Sessions' }, { value: 'users', label: 'Users' }];
const FIELDS: FilterField[] = [
  { key: 'status', label: 'status', values: ['ok', 'error', 'running'], words: { ok: 'OK', error: 'Failed', running: 'Running' }, negatable: true },
  { key: 'cost', label: 'cost', number: true },
  { key: 'operation', label: 'operation', ops: ['eq', 'prefix'], negatable: true },
  { key: 'tenant', label: 'tenant' },
];

// Bar is the row as a list page builds it, every part the real one. The frame clips by default; the builder's
// panel has to hang out of it.
function Bar({ start = '', error, filters = '' }: { start?: string; error?: string; filters?: string }) {
  const [scope, setScope] = useState('all');
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('name');
  const [filter, setFilter] = useState(filters);
  return (
    <div className="kit-frame" style={{ overflow: 'visible' }}>
      <Toolbar label="Traces" end={<><IconButton icon="table" label="Columns" /><IconButton icon="layers" label="Row height" /></>}>
        <Segmented label="Scope" value={scope} options={SCOPES} onChange={setScope} />
        <SearchField value={q} onChange={setQ} placeholder="Search traces" error={error} fields={SEARCH_IN} field={searchIn} onField={setSearchIn} />
        <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
      </Toolbar>
    </div>
  );
}

function Search({ start, error, picker }: { start: string; error?: string; picker?: boolean }) {
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('input');
  return (
    <SearchField value={q} onChange={setQ} placeholder="Search traces" error={error}
      fields={picker ? SEARCH_IN : undefined} field={searchIn} onField={setSearchIn} />
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Toolbar',
    render: () => (
      <>
        <div className="kit-row">
          <div className="kit-it grow"><Bar /><small>Scope, search, Add filter, and the end controls at the right</small></div>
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
        <Auto id="toolbar" note="The toolbar, the search field and the filter builder in one row; the chips take the next line">
          <Bar start="refund" filters={'status:error cost:>0.01 operation:support.* tenant:"north team"'} />
        </Auto>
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
      </div>
    ),
  },
];
