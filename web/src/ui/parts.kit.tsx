// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "parts": what a phone's header and sheet look like, RadioCards as pills, a More menu with
// and without icons, the meter, a block's heading, the search field's key menu, the bulk drawer and a table cell
// whose mark carries its word. Each entry shows every state once; the phone forms show at a phone's width.
import { type ReactNode, useState } from 'react';
import type { Change } from '../api/types';
import type { BulkResult, SendOptions } from '../lib/changeSets';
import { money, percent } from '../lib/format';
import { BlockHead } from './BlockHead';
import { BulkDrawer } from './BulkDrawer';
import { Chip } from './Chip';
import { type Column, DataTable } from './DataTable';
import { Flag } from './Flag';
import { Term } from './form';
import { Button, Card, PageHeader, Pill } from './kit';
import { Meter } from './Meter';
import { MoreMenu } from './MoreMenu';
import { RadioCards } from './RadioCards';
import { SearchField } from './SearchField';
import { Sheet, SheetExtra } from './Sheet';

function It({ note, grow, children }: { note: string; grow?: boolean; children: ReactNode }) {
  return (
    <div className={grow ? 'kit-it grow' : 'kit-it'}>
      {children}
      <small>{note}</small>
    </div>
  );
}

const none = () => undefined;

const MORE = [
  { key: 'calls', label: 'Open its calls', icon: 'ext' as const, run: none },
  { key: 'rename', label: 'Rename', run: none },
  { key: 'role', label: 'Change role', hint: 'What its key may do', run: none },
  { key: 'revoke', label: 'Revoke key', danger: true, run: none },
];

// Headers are three page headers, each in a frame as wide as its place: at a phone's width the icon stays, the
// actions share the title's line and a long title takes a second line before it is cut.
function Headers() {
  return (
    <div className="kit-row">
      <It grow note="a long title: on a phone it wraps to a second line before it is cut with an ellipsis, and the More button stays beside its first line; a wide screen keeps one line">
        <div className="kit-frame">
          <PageHeader icon="bot" title="claude-code-ana-example-com-workstation" actions={<MoreMenu items={MORE} />} />
        </div>
      </It>
      <It grow note="a status after the title, and two actions">
        <div className="kit-frame">
          <PageHeader icon="ops" title="support.reply" status={<Pill tone="green">active</Pill>}
            actions={<><Button variant="primary">Edit</Button><MoreMenu items={MORE} /></>} />
        </div>
      </It>
      <It grow note="a short title keeps its own width">
        <div className="kit-frame">
          <PageHeader icon="key" title="Keys" actions={<Button icon="plus">New key</Button>} />
        </div>
      </It>
      <It grow note="outline buttons beside a menu of the page's own: on a phone, when they would take a line of their own, the page's menu lists them before its own rows, and the bar draws one More, never two">
        <div className="kit-frame">
          <PageHeader icon="bot" title="support-bot"
            actions={<><Button href="#/kit/parts">See its calls</Button><Button>Rename</Button><MoreMenu label="More for agent support-bot" items={MORE.slice(2)} /><Button variant="primary">Set quota</Button></>} />
        </div>
      </It>
    </div>
  );
}

// SheetBar opens a sheet with an outline button that only closes, and one whose outline button goes back.
function SheetBar() {
  const [open, setOpen] = useState<'cancel' | 'back' | 'close'>();
  return (
    <div className="kit-row">
      <It note="Cancel and one filled button: on a phone Cancel is not drawn, the chevron closes">
        <span className="chips"><Button onClick={() => setOpen('cancel')}>Open a sheet with Cancel</Button></span>
      </It>
      <It note="Back does what the chevron does not, so a phone keeps it">
        <span className="chips"><Button onClick={() => setOpen('back')}>Open a second step</Button></span>
      </It>
      <It note="a sheet whose one action is Close: on a phone the chevron is that Close">
        <span className="chips"><Button onClick={() => setOpen('close')}>Open a sheet that only closes</Button></span>
      </It>
      {open === 'cancel' && (
        <Sheet title="Send your first call" onClose={() => setOpen(undefined)} primary={<Button variant="primary">Create <SheetExtra>a key</SheetExtra></Button>}>
          <p className="muted" style={{ margin: '20px 0' }}>On a phone the bar holds the chevron, the title on one line, and the filled button.</p>
        </Sheet>
      )}
      {open === 'back' && (
        <Sheet title="Review the changes" onClose={() => setOpen(undefined)} cancelLabel="Back" onCancel={() => setOpen('cancel')}
          primary={<Button variant="primary">Apply 2 changes</Button>}>
          <p className="muted" style={{ margin: '20px 0' }}>Back returns to the first step; the chevron closes the sheet.</p>
        </Sheet>
      )}
      {open === 'close' && (
        <Sheet title="Key for support-bot" cancelLabel="Close" onClose={() => setOpen(undefined)} initialFocus="title">
          <p className="muted" style={{ margin: '20px 0' }}>This key is shown once.</p>
        </Sheet>
      )}
    </div>
  );
}

const WAYS = [
  { value: 'curl', title: 'curl', icon: 'terminal' as const, hint: 'One command in a terminal.', body: <p className="muted" style={{ margin: 0, fontSize: 13 }}>The chosen pill opens its own part under the row: the curl command.</p> },
  { value: 'openai', title: 'OpenAI SDK', icon: 'code' as const, body: <p className="muted" style={{ margin: 0, fontSize: 13 }}>The OpenAI SDK lines.</p> },
  { value: 'anthropic', title: 'Anthropic SDK', icon: 'code' as const },
  { value: 'langchain', title: 'LangChain', icon: 'code' as const },
  { value: 'vercel', title: 'Vercel AI SDK', icon: 'code' as const },
  { value: 'agent', title: 'An agent', icon: 'bot' as const, disabled: 'Connect an agent first.' },
];

function Pills() {
  const [way, setWay] = useState('curl');
  const [role, setRole] = useState('call');
  return (
    <div className="kit-row">
      <It grow note="pill: the icon and the label, no radio dot; the chosen one has the violet ring and icon; one that is off fades and says why in its tooltip">
        <RadioCards label="How you call" layout="row" pill value={way} onChange={setWay} options={WAYS} />
      </It>
      <It note="pills with no icon">
        <RadioCards label="Role" layout="row" pill value={role} onChange={setRole}
          options={[{ value: 'read', title: 'Read' }, { value: 'call', title: 'Call' }, { value: 'operate', title: 'Operate' }, { value: 'admin', title: 'Admin' }]} />
      </It>
    </div>
  );
}

function Menus() {
  return (
    <div className="kit-row" style={{ minHeight: 210 }}>
      <It note="one row has an icon: the others start where its label starts">
        <span style={{ display: 'flex', justifyContent: 'flex-end', width: 260, maxWidth: '100%' }}><MoreMenu label="More, some icons" items={MORE} /></span>
      </It>
      <It note="no row has an icon: every row starts at the edge">
        <span style={{ display: 'flex', justifyContent: 'flex-end', width: 260, maxWidth: '100%' }}>
          <MoreMenu label="More, no icons" items={MORE.map(({ icon: _icon, ...rest }) => rest)} />
        </span>
      </It>
    </div>
  );
}

// A use of a limit, as a list row shows it: the bar, then the share and the amounts in words.
function Used({ name, spent, limit, alertAt, blocks }: { name: string; spent: number; limit: number; alertAt?: number; blocks?: boolean }) {
  const share = spent / limit;
  const tone = share >= 1 && blocks ? 'fail' : alertAt !== undefined && share >= alertAt ? 'warn' : undefined;
  return (
    <span style={{ display: 'flex', flexDirection: 'column', gap: 5, width: 190 }}>
      <Meter value={spent} max={limit} tone={tone} ticks={alertAt === undefined ? undefined : [{ at: alertAt, title: `Alerts at ${percent(alertAt)} of the limit` }]}
        label={`${name} used`} text={`${percent(share)} used`} />
      <small className="muted" style={{ fontSize: 12 }}>{percent(share)}: {money(spent)} of {money(limit)}</small>
    </span>
  );
}

function Meters() {
  return (
    <>
      <div className="kit-row">
        <It note="no tone: the neutral fill"><Used name="support-bot quota" spent={412} limit={1000} /></It>
        <It note="warn: amber from the alert mark on, with the mark as a tick"><Used name="checkout-web quota" spent={860} limit={1000} alertAt={0.8} /></It>
        <It note="fail: red, for a limit that is spent and blocks; the bar never draws past its end"><Used name="ci-deploy quota" spent={1240} limit={1000} alertAt={0.8} blocks /></It>
        <It note="empty"><Used name="triage-agent quota" spent={0} limit={1000} /></It>
      </div>
      <div className="kit-row">
        <It note="size sm: the 4px bar of a table row">
          <span style={{ display: 'block', width: 160 }}><Meter size="sm" value={0.41} label="41% of the quota used" /></span>
        </It>
        <It note="ok and run are green: what passes or runs">
          <span style={{ display: 'flex', flexDirection: 'column', gap: 8, width: 160 }}>
            <Meter value={34} max={34} tone="ok" label="34 of 34 cases passed" />
            <Meter value={9} max={34} tone="run" label="9 of 34 cases run" />
          </span>
        </It>
      </div>
    </>
  );
}

function Heads() {
  return (
    <div className="kit-row">
      <It grow note="an icon, the title, its count, and See all at the right">
        <div style={{ width: '100%', minWidth: 280 }}><BlockHead icon="bot" title="Agents" count={4} all={{ href: '#/agents' }} /></div>
      </It>
      <It grow note="a muted line beside the title; a long title is cut before it">
        <div style={{ width: '100%', minWidth: 280 }}><BlockHead icon="coin" title="Budgets" count={1204} sub="This month, UTC" all={{ href: '#/budgets' }} /></div>
      </It>
      <It grow note="the title alone, and a card's heading with a button before the link">
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10, width: '100%', minWidth: 280 }}>
          <BlockHead title="Recent traces" />
          <Card style={{ padding: '10px 14px' }}>
            <BlockHead level={3} icon="key" title="What it may do" all={{ label: 'Open its calls', href: '#/calls' }}><Button size="xs">Change role</Button></BlockHead>
          </Card>
        </div>
      </It>
    </div>
  );
}

const KEYS = [{ key: 'role', label: 'Role' }, { key: 'client', label: 'Client' }, { key: 'status', label: 'Status' }, { key: 'quota', label: 'Quota' }];

function KeyedSearch() {
  const [text, setText] = useState('');
  const [said, setSaid] = useState('Nothing committed yet.');
  return (
    <div className="kit-row" style={{ minHeight: 200 }}>
      <It note="keyMenu: a small menu after the magnifier; a pick writes the key and a colon into the field, the caret after them">
        <span style={{ display: 'flex', flexDirection: 'column', gap: 8, width: 380, maxWidth: '100%' }}>
          <SearchField value={text} onChange={setText} onCommit={(t) => setSaid(t ? `Committed: ${t}` : 'Committed the empty text.')} placeholder="Search agents" keyMenu={KEYS} keys={KEYS.map((k) => k.key)} help />
          <span className="muted" role="status" style={{ fontSize: 12.5 }}>{said}</span>
        </span>
      </It>
      <It note="with a key already written">
        <span style={{ display: 'block', width: 300, maxWidth: '100%' }}>
          <SearchField value="role:" onChange={none} placeholder="Search keys" keyMenu={KEYS} />
        </span>
      </It>
    </div>
  );
}

const change = (name: string, before: unknown, after: unknown) => ({
  id: 0, project: 'demo', kind: 'operation', name, version: 5, before, after, reason: '',
  actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z',
}) as Change;

const DRY: BulkResult = {
  changes: [change('support.reply', { group: 'support' }, { group: 'search' }), change('agents.plan', { group: 'agents' }, { group: 'search' })],
  unchanged: ['operation search.embed'],
};

function Bulk() {
  const [open, setOpen] = useState<'many' | 'one'>();
  const [said, setSaid] = useState('Nothing applied yet.');
  const send = async (_o: SendOptions) => DRY;
  return (
    <div className="kit-row">
      <It note="several rows: titled by the action and the noun the list passes; Cancel, then Review, then Back and Apply, in the sheet's bar">
        <span className="chips"><Button onClick={() => setOpen('many')}>Move 3 operations</Button></span>
      </It>
      <It note="one row: titled by its name">
        <span className="chips"><Button onClick={() => setOpen('one')}>Move support.reply</Button></span>
      </It>
      <span className="muted" role="status" style={{ alignSelf: 'center', fontSize: 12.5 }}>{said}</span>
      {open && (
        <BulkDrawer title="Move to group" noun={open === 'one' ? '1 operation' : '3 operations'} name={open === 'one' ? 'support.reply' : undefined} send={send}
          onClose={() => setOpen(undefined)} onApplied={(r) => {
            setOpen(undefined);
            setSaid(`Applied ${r.changes.length} changes.`);
          }}>
          <label className="field"><span>Group</span><input className="input" defaultValue="search" /></label>
        </BulkDrawer>
      )}
    </div>
  );
}

interface Call { id: string; op: string; lane: 'sync' | 'flex'; model: string; ran?: string; sensitive?: 'operation' | 'retention' }

const CALLS: Call[] = [
  { id: 'c1', op: 'support.reply', lane: 'sync', model: 'large-1', sensitive: 'operation' },
  { id: 'c2', op: 'agents.plan', lane: 'flex', model: 'large-1', ran: 'small-1' },
  { id: 'c3', op: 'search.embed', lane: 'sync', model: 'small-1', sensitive: 'retention' },
  { id: 'c4', op: 'support.classify', lane: 'flex', model: 'small-1' },
];

const CALL_COLUMNS: Column<Call>[] = [
  { key: 'op', header: 'Operation', cell: (c) => c.op },
  // A cell that is only a mark: the flag's word is its text, read by a screen reader and drawn on a phone.
  {
    key: 'text', header: 'Text', phone: 'line',
    cell: (c) => (c.sensitive
      ? <Flag icon="lock" label="Not stored" help={c.sensitive === 'retention' ? 'The call asked for zero retention, so bobr keeps no text of it.' : 'Its operation is sensitive, so bobr keeps no text of the call.'} />
      : null),
  },
  // A cell that is only a term: the word is on the page, and its sentence opens on a press too.
  {
    key: 'lane', header: 'Lane', phone: 'line',
    cell: (c) => (c.lane === 'flex' ? <Term help="A queue that runs a call when capacity is free.">flex</Term> : 'sync'),
  },
  // A stale pick: the chip is the word, in a Term that says what ran.
  {
    key: 'model', header: 'Model', phone: 'line',
    cell: (c) => (
      <span className="chips">
        <span>{c.ran ?? c.model}</span>
        {c.ran && <Term help={`Picked ${c.model}; ${c.ran} ran.`}><Chip size="sm" tone="warn">stale</Chip></Term>}
      </span>
    ),
  },
];

function Marks() {
  return (
    <>
      <div className="kit-row">
        <It grow note="a lock, a term and a stale chip, each alone in its cell: hover, Tab or press one for its sentence; on a phone the lock's word is drawn">
          <Card><DataTable rows={CALLS} columns={CALL_COLUMNS} rowKey={(c) => c.id} label="Calls" /></Card>
        </It>
      </div>
      <div className="kit-row">
        <It note="a flag in a sentence, in each tone, and compact: an icon on a phone too">
          <span className="chips" style={{ gap: 14, fontSize: 13 }}>
            <span>support.reply <Flag icon="lock" label="Text not stored" help="Its operation is sensitive, so bobr keeps no text of the call." /></span>
            <Flag icon="clock" tone="warn" label="Stale" help="No calls in 7 days." />
            <Flag icon="warn" tone="fail" label="Blocked" help="Its quota is spent, so its calls are refused." />
            <span>agents.plan <Flag compact icon="lock" label="Text not stored" help="The call asked for zero retention." /></span>
          </span>
        </It>
      </div>
    </>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'PageHeader on a phone: the icon is drawn, the actions stay on the title\'s line and a long title takes two lines before it is cut', render: () => <Headers /> },
  { title: 'Sheet on a phone: the outline button that only closes is not drawn, so the title fits one line', render: () => <SheetBar /> },
  { title: 'RadioCards as pills', render: () => <Pills /> },
  { title: 'MoreMenu: a row without an icon is indented to match the rows with one', render: () => <Menus /> },
  { title: 'Meter: a value against a limit, in the status tones', render: () => <Meters /> },
  { title: 'BlockHead: a block\'s or a card\'s title with its count and its See all link', render: () => <Heads /> },
  { title: 'SearchField with the menu of filter keys', render: () => <KeyedSearch /> },
  { title: 'BulkDrawer: a sheet titled by the action and the noun, its buttons in the bar', render: () => <Bulk /> },
  { title: 'A table cell that is only a mark: a flag, a term or a stale chip carries its word', render: () => <Marks /> },
];
