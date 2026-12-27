// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "filter": the filter builder, closed and open, and its chips. A screenshot cannot
// click, so the address names the builder to open: #/kit/filter?open=filter.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { duration, money } from '../lib/format';
import { FilterBuilder, type FilterField } from './FilterBuilder';
import { SearchField } from './SearchField';
import { Toolbar } from './Toolbar';

// The fields as a screen passes them: labels in sentence case, a number written as its column writes it, and
// the value a person most often filters for first. The toolbar's kit group uses them too.
export const FIELDS: FilterField[] = [
  { key: 'status', label: 'Status', values: ['ok', 'error', 'running'], words: { ok: 'OK', error: 'Failed', running: 'Running' }, first: 'error', negatable: true },
  { key: 'cost', label: 'Cost', number: true, format: (v) => money(Number(v)) },
  { key: 'duration', label: 'Duration', number: true, format: (v) => duration(Number(v)) },
  { key: 'operation', label: 'Operation', ops: ['eq', 'prefix'], negatable: true },
  { key: 'vendor', label: 'Vendor', values: ['fake-a', 'fake-b'], many: true },
  { key: 'tenant', label: 'Tenant' },
  // Written by the search field or typed by hand: it names its chip and is not in the field list.
  { key: 'text', label: 'Text', typed: true },
];

// A field whose values are only suggested: the names a project has now, where a name that is gone is still
// filtered by. Its box offers them and takes any other.
const SUITE: FilterField = { key: 'suite', label: 'Suite', values: ['support-quality', 'support-smoke'], free: true };

// Auto opens the builder inside it when the address ends in ?open=<id>, for a screenshot of the open state.
// The toolbar's kit group uses it too; press names the button to press when the builder's is not the first.
export function Auto({ id, note, press, children }: { id: string; note: string; press?: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const open = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open');
    if (open !== id) return;
    const all = [...(box.current?.querySelectorAll<HTMLElement>('[aria-haspopup]') ?? [])];
    (press ? all.find((b) => b.textContent === press || b.getAttribute('aria-label') === press) : all[0])?.click();
  }, [id, press]);
  return (
    <div className="kit-it grow" ref={box} style={{ minHeight: 190 }}>
      {children}
      <small>{note} (open: ?open={id})</small>
    </div>
  );
}

function Builder({ fields = FIELDS, start }: { fields?: FilterField[]; start: string }) {
  const [filter, setFilter] = useState(start);
  return <FilterBuilder fields={fields} value={filter} onChange={setFilter} />;
}

// InToolbar is the builder in a list's toolbar, after its search field.
function InToolbar({ start }: { start: string }) {
  const [q, setQ] = useState('');
  return (
    // The frame clips by default; the panel has to hang out of it.
    <div className="kit-frame" style={{ overflow: 'visible' }}>
      <Toolbar label="Traces">
        <SearchField value={q} onChange={setQ} placeholder="Search traces" />
        <Builder start={start} />
      </Toolbar>
    </div>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'FilterBuilder',
    render: () => (
      <div className="kit-row">
        <Auto id="filter" note="A field with a list of values opens on its first value: the failed ones">
          <Builder start="" />
        </Auto>
        <Auto id="filter-number" note="A number field: Add waits for a value">
          <Builder fields={[FIELDS[1], FIELDS[5]]} start="" />
        </Auto>
        <Auto id="filter-free" note="A field whose values are suggestions: the box offers them and takes a name the list does not hold">
          <Builder fields={[SUITE, FIELDS[0]]} start="suite:gone-suite" />
        </Auto>
      </div>
    ),
  },
  {
    title: 'Filter chips',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <Builder start={'-status:ok vendor:fake-a,fake-b operation:support.* duration:>=3000 cost:>0.01 tenant:"north team" text:"order 1042" refund'} />
          <small>Chips read label, sign, value: is not, several values, starts with, a duration and a cost as their columns write them, a quoted value, a key that is only typed, a word shown as typed</small>
        </div>
      </div>
    ),
  },
  {
    title: 'FilterBuilder in a toolbar',
    render: () => (
      <div className="kit-row">
        <Auto id="in-toolbar" note="In a toolbar row the button sits with the controls and the chips take the next line">
          <InToolbar start="status:error cost:>0.01 op:support.reply" />
        </Auto>
      </div>
    ),
  },
];
