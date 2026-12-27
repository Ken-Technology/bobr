// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "table": DataTable in each state the refreshed lists use.
import { type ReactNode, useState } from 'react';
import { count, duration, money } from '../lib/format';
import { type Column, DataTable, type Sort } from './DataTable';
import { StatusIcon } from './StatusIcon';

interface Run { id: string; name: string; state: 'ok' | 'fail'; model: string; ms: number; usd: number; calls: number }

const RUNS: Run[] = [
  { id: 'tr_8f3a61c2', name: 'invoke_agent support-bot', state: 'ok', model: 'large-1', ms: 820, usd: 0.0042, calls: 3 },
  { id: 'tr_41c09d77', name: 'invoke_agent docs-bot', state: 'fail', model: 'small-1', ms: 5500, usd: 0.031, calls: 7 },
  { id: 'tr_2b7e0a15', name: 'support.reply', state: 'ok', model: 'large-1', ms: 1400, usd: 0.012, calls: 1 },
  { id: 'tr_9d10c3f8', name: 'search.rerank', state: 'ok', model: 'small-2', ms: 210, usd: 0.0007, calls: 1 },
];

const id = (r: Run) => r.id;

const STATE: Column<Run> = {
  key: 'state', header: <span role="img" aria-label="Status" />, label: 'Status', icon: true,
  cell: (r) => <StatusIcon tone={r.state} label={r.state === 'ok' ? 'Success' : 'Error'} />,
};
const NAME: Column<Run> = { key: 'name', header: 'Name', cell: (r) => r.name, sort: (a, b) => a.name.localeCompare(b.name) };
const MODEL: Column<Run> = { key: 'model', header: 'Model', cell: (r) => r.model, mono: true };
const TOOK: Column<Run> = { key: 'ms', header: 'Took', cell: (r) => duration(r.ms), sort: (a, b) => a.ms - b.ms, align: 'right', keep: true, phoneAside: true };
const COST: Column<Run> = { key: 'usd', header: 'Cost', cell: (r) => money(r.usd), sort: (a, b) => a.usd - b.usd, align: 'right' };
const CALLS: Column<Run> = { key: 'calls', header: 'Calls', cell: (r) => count(r.calls), align: 'right', hidePhone: true };
const ALL = [STATE, NAME, MODEL, TOOK, COST, CALLS];

// LONG is a run whose name is wider than the list beside a peek.
const LONG: Run = { id: 'tr_5e2f7b90', name: 'invoke_agent support-bot.escalations.reply-with-order-history-and-refund-policy', state: 'ok', model: 'large-1', ms: 2600, usd: 0.018, calls: 4 };

// GROUPED puts Took and Cost under one shared header and Model and Calls under another; only Took is kept beside a peek.
const GROUPED: Column<Run>[] = [STATE, NAME, { ...TOOK, group: 'This run' }, { ...COST, group: 'This run' }, { ...MODEL, group: 'Served by' }, { ...CALLS, group: 'Served by' }];

function It({ note, children }: { note: string; children: ReactNode }) {
  return (
    <div className="kit-it grow">
      <div className="kit-frame">{children}</div>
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
      onRowClick={(r) => setOpen(r.id)} activeKey={open} rowHref={(r) => `#/kit/table?trace=${r.id}`} footer={`${count(RUNS.length)} traces`} />
  );
}

// ServerOrder shows the sort it was given and never reorders: the rows stay as the "server" sent them.
function ServerOrder() {
  const [sort, setSort] = useState<Sort>({ key: 'usd', dir: 'desc' });
  const cols = ALL.map((c) => (c.sort ? { ...c, sort: () => 0 } : c));
  return <DataTable rows={RUNS} columns={cols} rowKey={id} label="Traces" serverSort sort={sort} onSort={setSort} />;
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'DataTable',
    render: () => (
      <>
        <div className="kit-row">
          <It note="tinted header, 44px rows, a status icon first, the name a real link, a sort on Name, Took and Cost">
            <DataTable rows={RUNS} columns={ALL} rowKey={id} label="Traces" sort={{ key: 'ms', dir: 'desc' }} rowHref={(r) => `#/kit/table?trace=${r.id}`} />
          </It>
        </div>
        <div className="kit-row">
          <It note="rowHref gives an address for the two agent runs only: the other rows have no link, no pointer and no hover">
            <DataTable rows={RUNS} columns={[STATE, NAME, MODEL, TOOK]} rowKey={id} label="Traces" rowHref={(r) => (r.name.startsWith('invoke_agent') ? `#/kit/table?trace=${r.id}` : '')} />
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'DataTable: selection, an open row, a footer',
    render: () => (
      <div className="kit-row">
        <It note="one row ticked, one open (violet edge); a click opens in place, Ctrl+click on the name opens its address">
          <Picking />
        </It>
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
          <It note="subRows: a row of its own under the second row, across the table">
            <DataTable rows={RUNS.slice(0, 3)} columns={[STATE, NAME, TOOK]} rowKey={id} label="Traces"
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
                  <DataTable rows={[RUNS[0], LONG, ...RUNS.slice(1)]} columns={ALL} rowKey={id} label="Traces" onRowClick={() => undefined} activeKey={RUNS[0].id} />
                </div>
              </div>
            </div>
            <small>beside a peek: only the status, the name and the kept column (Took); a long name is cut, its tooltip holds all of it</small>
          </div>
          <div className="kit-it" style={{ flex: '0 1 340px' }}>
            <div className="kit-frame">
              <div className="peek-layout" data-peek="">
                <div className="peek-list">
                  <DataTable rows={RUNS} columns={GROUPED} rowKey={id} label="Traces" selected={new Set([RUNS[1].id])} onSelect={() => undefined} />
                </div>
              </div>
            </div>
            <small>beside a peek with grouped headers: the group of the kept column stays, the other goes</small>
          </div>
          <div className="kit-it grow">
            <div className="card">
              <DataTable rows={RUNS.slice(0, 2)} columns={[NAME, MODEL, COST]} rowKey={id} label="Traces" />
            </div>
            <small>the first thing in a card: no line above, the card's corners, 16px at the left</small>
          </div>
        </div>
        <div className="kit-row">
          <It note="no rows: the default says No and the label">
            <DataTable rows={[]} columns={ALL} rowKey={id} label="Traces" />
          </It>
          <It note="no rows: a label that does not start with a plain word keeps its capitals">
            <DataTable rows={[]} columns={ALL} rowKey={id} label="API keys" />
          </It>
          <It note="no rows: the caller's own line">
            <DataTable rows={[]} columns={ALL} rowKey={id} label="Traces" empty="No traces match the filter." />
          </It>
        </div>
      </>
    ),
  },
];
