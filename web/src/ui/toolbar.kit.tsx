// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "toolbar": a list's toolbar and the search field.
import { type ReactNode, useState } from 'react';
import { Button, IconButton, Segmented } from './kit';
import { SearchField } from './SearchField';
import { Toolbar } from './Toolbar';

const SEARCH_IN = [{ value: 'name', label: 'Name' }, { value: 'input', label: 'Input' }, { value: 'output', label: 'Output' }];
const SCOPES = [{ value: 'all', label: 'All' }, { value: 'sessions', label: 'Sessions' }, { value: 'users', label: 'Users' }];

function Bar({ start = '', error }: { start?: string; error?: string }) {
  const [scope, setScope] = useState('all');
  const [q, setQ] = useState(start);
  const [searchIn, setSearchIn] = useState('name');
  return (
    <div className="kit-frame">
      <Toolbar label="Traces" end={<><IconButton icon="table" label="Columns" /><IconButton icon="layers" label="Row height" /></>}>
        <Segmented label="Scope" value={scope} options={SCOPES} onChange={setScope} />
        <SearchField value={q} onChange={setQ} placeholder="Search traces" error={error} fields={SEARCH_IN} field={searchIn} onField={setSearchIn} />
        {/* A plain button stands in for the filter builder, which another change ships. */}
        <Button variant="ghost" icon="plus">Add filter</Button>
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
