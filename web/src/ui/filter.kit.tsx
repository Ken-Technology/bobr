// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "filter": the filter builder, closed and open, and its chips. A screenshot cannot
// click, so the address names the builder to open: #/kit/filter?open=filter.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { FilterBuilder, type FilterField } from './FilterBuilder';

const FIELDS: FilterField[] = [
  { key: 'status', label: 'status', values: ['ok', 'error', 'running'], words: { ok: 'OK', error: 'Failed', running: 'Running' }, negatable: true },
  { key: 'cost', label: 'cost', number: true },
  { key: 'operation', label: 'operation', ops: ['eq', 'prefix'], negatable: true },
  { key: 'vendor', label: 'vendor', values: ['fake-a', 'fake-b'], many: true },
  { key: 'tenant', label: 'tenant' },
];

// Auto opens the builder inside it when the address ends in ?open=<id>, for a screenshot of the open state.
function Auto({ id, note, children }: { id: string; note: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const open = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open');
    if (open === id) box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.click();
  }, [id]);
  return (
    <div className="kit-it grow" ref={box} style={{ minHeight: 150 }}>
      {children}
      <small>{note} (open: ?open={id})</small>
    </div>
  );
}

function Builder({ fields = FIELDS, start }: { fields?: FilterField[]; start: string }) {
  const [filter, setFilter] = useState(start);
  return <FilterBuilder fields={fields} value={filter} onChange={setFilter} />;
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'FilterBuilder',
    render: () => (
      <div className="kit-row">
        <Auto id="filter" note="A field with a list of values">
          <Builder start="" />
        </Auto>
        <Auto id="filter-number" note="A number field: Add waits for a value">
          <Builder fields={[FIELDS[1], FIELDS[4]]} start="" />
        </Auto>
      </div>
    ),
  },
  {
    title: 'Filter chips',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <Builder start={'-status:ok vendor:fake-a,fake-b operation:support.* cost:>=0.5 tenant:"north team" refund'} />
          <small>Chips: is not, several values, starts with, a comparison, a quoted value, a word shown as typed</small>
        </div>
      </div>
    ),
  },
  {
    title: 'FilterBuilder in a toolbar',
    render: () => (
      <div className="kit-row">
        <Auto id="in-toolbar" note="In a toolbar row the button sits with the controls and the chips take the next line">
          {/* The frame clips by default; the panel has to hang out of it. The div stands in for Toolbar, which
              another change ships: the class is its class, the inline styles are what its sheet gives it. */}
          <div className="kit-frame" style={{ overflow: 'visible' }}>
            <div className="tb" style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8, padding: '10px 14px 10px 20px' }}>
              <input className="input" style={{ flex: '1 1 140px', maxWidth: 440, height: 30 }} placeholder="Search traces" aria-label="Search traces" />
              <Builder start="status:error cost:>0.01 op:support.reply" />
            </div>
          </div>
        </Auto>
      </div>
    ),
  },
];
