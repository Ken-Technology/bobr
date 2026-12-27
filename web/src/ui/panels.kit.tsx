// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "panels": Peek and PeekLayout, Sheet, the folding Section, MessageCard and the value rows a
// message draws, each state once. A sheet covers the page, so it opens from a button, or by itself when the address
// ends in ?open=sheet or ?open=split.
import { type ReactNode, useState } from 'react';
import { duration } from '../lib/format';
import { type Column, DataTable } from './DataTable';
import { Section } from './form';
import { Button, Card, Field, Segmented } from './kit';
import { MessageCard } from './MessageCard';
import { Peek, PeekLayout } from './Peek';
import { SearchField } from './SearchField';
import { Sheet } from './Sheet';
import { StatusMark } from './StatusIcon';
import { Toolbar } from './Toolbar';
import { KeyValues, ValueRows } from './ValueRows';

const opened = (what: string) => new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open') === what;

interface Trace { id: string; name: string; model: string; vendor: string; ms: number; status: string; started: string }

const TRACES: Trace[] = [
  { id: 'tr_8f3a61c2', name: 'invoke_agent support-bot', model: 'large-1', vendor: 'fake-a', ms: 3700, status: 'recovered', started: 'Dec 27, 00:40' },
  { id: 'tr_41c09d77', name: 'invoke_agent shop-search', model: 'small-2', vendor: 'fake-a', ms: 1100, status: 'ok', started: 'Dec 26, 23:55' },
  { id: 'tr_d94e4b07', name: 'invoke_agent docs-bot', model: 'large-1', vendor: 'fake-j', ms: 2800, status: 'error', started: 'Dec 26, 18:40' },
];

// The status is first and stays beside a peek, as the name does (the table's title); Took is marked to stay too.
const COLUMNS: Column<Trace>[] = [
  { key: 'status', header: 'Status', icon: true, keep: true, cell: (t) => <StatusMark value={t.status} /> },
  { key: 'name', header: 'Name', cell: (t) => t.name },
  { key: 'model', header: 'Model', cell: (t) => t.model, mono: true },
  { key: 'vendor', header: 'Vendor', cell: (t) => t.vendor, mono: true },
  { key: 'ms', header: 'Took', cell: (t) => duration(t.ms), align: 'right', keep: true },
];

type Format = 'text' | 'json';

// The messages of one call exactly as they were sent: the JSON side prints these, the rendered side reads them.
const SYSTEM = { role: 'system', content: 'You are the support agent for an online shop. Be brief and cite the order id.' };
const USER = { role: 'user', content: 'My order 48213 arrived damaged.\nCan I get a refund?' };
const CALLS = {
  role: 'assistant', content: null, finish_reason: 'tool_calls',
  tool_calls: [{ id: 'call_1', type: 'function', function: { name: 'lookup_order', arguments: '{"order_id":"48213"}' } }],
};
const RESULT = { role: 'tool', tool_call_id: 'call_1', name: 'lookup_order', content: '{"status":"delivered","total":"64.90","refundable":true}' };
const ANSWER = { role: 'assistant', content: 'I have refunded order 48213. $64.90 goes back to your original payment method within 3 to 5 business days.' };

function Detail({ short }: { short?: boolean }) {
  const [format, setFormat] = useState<Format>('text');
  const flip = (
    <Segmented<Format> label="Format" value={format} onChange={setFormat}
      options={[{ value: 'text', label: 'Rendered' }, { value: 'json', label: 'JSON' }]} />
  );
  return (
    <>
      <Section fold title="Input" aside={flip}>
        <MessageCard role="system" fold format={format} text={SYSTEM.content} raw={SYSTEM} />
        <MessageCard role="user" format={format} text={USER.content} raw={USER} />
        {!short && <MessageCard role="assistant" format={format} meta="calls 1 tool" text={CALLS.content} raw={CALLS} />}
        {!short && <MessageCard role="tool" name="lookup_order" format={format} meta={<span>42 tokens</span>} text={RESULT.content} raw={RESULT} />}
      </Section>
      <Section fold title="Output">
        <MessageCard role="assistant" format={format} text={ANSWER.content} raw={ANSWER} />
      </Section>
      <Section fold defaultOpen={false} title="Attributes" hint="What the step carried."><p className="muted">Closed at first.</p></Section>
    </>
  );
}

// bar puts a toolbar in the layout: with a peek open its parts marked pk-hide fold, and it is as narrow as the list.
function PeekBesideList({ size, bar, start = 0 }: { size: 'md' | 'wide'; bar?: boolean; start?: number | null }) {
  const [at, setAt] = useState<number | undefined>(start ?? undefined);
  const [text, setText] = useState('');
  const [copied, setCopied] = useState(false);
  const row = at === undefined ? undefined : TRACES[at];
  const peek = row && at !== undefined ? (
    <Peek
      title={row.name}
      size={size}
      position={`${at + 1} of ${TRACES.length}`}
      status={<StatusMark value={row.status} />}
      idChip={row.id}
      meta={row.started}
      expandHref="#/kit/panels"
      onCopyLink={() => setCopied(true)}
      onClose={() => setAt(undefined)}
      onPrev={at > 0 ? () => setAt(at - 1) : undefined}
      onNext={at < TRACES.length - 1 ? () => setAt(at + 1) : undefined}
    >
      <Detail short={size === 'md' || bar} />
      {copied && <p className="muted" style={{ fontSize: 12.5 }}>The screen copies the address and says so in a toast.</p>}
    </Peek>
  ) : undefined;
  const toolbar = bar ? (
    <Toolbar label={`Traces, peek ${start === null ? 'closed' : 'open'}`} end={<Button size="sm" variant="ghost" icon="columns">Columns</Button>}>
      <Button size="sm" className="pk-hide">All traces</Button>
      <SearchField value={text} onChange={setText} placeholder="Search traces" />
      <Button size="sm" variant="ghost" icon="filter" className="pk-hide">Add filter</Button>
    </Toolbar>
  ) : undefined;
  return (
    <div className="kit-frame" style={{ display: 'flex', height: bar ? 380 : size === 'md' ? 420 : 560 }}>
      <PeekLayout peek={peek} toolbar={toolbar}>
        <DataTable label="Traces" rows={TRACES} columns={COLUMNS} rowKey={(t) => t.id}
          activeKey={row?.id} onRowClick={(t) => setAt(TRACES.indexOf(t))} />
      </PeekLayout>
    </div>
  );
}

// tight is the bar with more than it has room for: a long title, a long position, an id and an action.
function PeekAlone({ tight }: { tight?: boolean }) {
  const [open, setOpen] = useState(true);
  const more = tight
    ? {
      position: '1,204 of 12,930', expandHref: '#/kit/panels', onPrev: () => undefined, onNext: () => undefined,
      status: <StatusMark value="ok" />, idChip: 'call_9f2c41d7b3d8a9c0e7f1', meta: 'Dec 27, 00:40',
    }
    : {};
  return (
    <div className="kit-frame pad" style={{ position: 'relative', height: tight ? 180 : 300 }}>
      <Button onClick={() => setOpen(true)}>Open the peek</Button>
      {open && (
        <Peek {...more} title={tight ? 'support.reply for a returned order' : 'A cached answer'} onClose={() => setOpen(false)}
          actions={<Button size="sm">{tight ? 'Add to dataset' : 'Purge'}</Button>}>
          <p className="muted">
            {tight
              ? 'In 452px the meta is gone, then the keys and the position; the id chip and the label of the action are cut, and the title last. Close stays.'
              : 'No previous, no next and no full page: only its own action and close.'}
          </p>
        </Peek>
      )}
    </div>
  );
}

// long gives the folding section a title that wraps in the sheet's 200px column.
function Fields({ long }: { long?: boolean }) {
  return (
    <>
      <Section title="Name" hint="Letters, digits, dots and dashes. It shows in every list.">
        <Field label="Name"><input className="input mono" defaultValue="errors-high" /></Field>
      </Section>
      <Section title="Rule" hint="When the alert fires.">
        <Field label="Measure"><input className="input" defaultValue="Error rate" /></Field>
        <Field label="Is over" hint="A share of the calls in the window."><input className="input" defaultValue="5%" /></Field>
      </Section>
      <Section fold title={long ? 'Advanced options with a long folding title' : 'Advanced'} defaultOpen={false} hint="Most alerts leave these alone.">
        <Field label="For at least"><input className="input" defaultValue="5 minutes" /></Field>
      </Section>
    </>
  );
}

function SheetDemo({ split }: { split?: boolean }) {
  const [open, setOpen] = useState(opened(split ? 'split' : 'sheet'));
  return (
    <>
      <Button onClick={() => setOpen(true)}>{split ? 'Open the sheet with a preview' : 'Open the sheet'}</Button>
      {open && (
        <Sheet
          title="New alert"
          onClose={() => setOpen(false)}
          primary={<Button variant="primary" onClick={() => setOpen(false)}>Create alert</Button>}
          footer={split ? <span className="muted">Nothing is saved until you create it.</span> : undefined}
          preview={split ? (
            <>
              <h3 style={{ margin: 0, fontSize: 14, fontWeight: 600 }}>Preview</h3>
              <p className="muted" style={{ margin: '2px 0 16px', fontSize: 13 }}>The last 24 hours against this rule.</p>
              <Card style={{ height: 180 }} />
            </>
          ) : undefined}
        >
          <Fields long={split} />
        </Sheet>
      )}
    </>
  );
}

// Several peeks are on this page at once, and J and K move only the one opened last, the one Escape would close.
// A screen has one.
export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'Peek that stands alone', render: () => <PeekAlone /> },
  { title: 'Peek with a bar too full: the meta gives way, then the keys and the position; the id chip and the action are cut, the title last', render: () => <PeekAlone tight /> },
  { title: 'Peek beside its list (md): the list keeps the room the peek leaves', render: () => <PeekBesideList size="md" /> },
  {
    title: 'Peek beside its list (wide): the bar holds previous and next, position, status, title, id chip and start time, then Copy link, the full page and close',
    render: () => (
      <>
        <PeekBesideList size="wide" />
        <p className="muted" style={{ margin: '10px 0 0', fontSize: 12.5, maxWidth: 760 }}>
          A peek does not navigate: it calls onPrev, onNext and onClose. The screen pushes a history entry only when a peek opens, and
          replaces the address on previous and next, so Back closes the peek and never replays every row. Closing returns the focus to
          the row shown last. Below 1150px the peek covers the list and its bar starts with a back chevron.
        </p>
      </>
    ),
  },
  {
    title: 'A toolbar in a PeekLayout, peek closed and open: the layout marks itself data-peek, so the parts marked pk-hide fold',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
        <PeekBesideList size="wide" bar start={null} />
        <PeekBesideList size="wide" bar />
      </div>
    ),
  },
  {
    title: 'Section that folds, with a slot at the right of its title; a long title wraps',
    render: () => (
      <div className="kit-frame pad" style={{ paddingTop: 4, paddingBottom: 4 }}>
        <Detail />
        <div style={{ maxWidth: 260 }}>
          <Section fold defaultOpen={false} title="Attributes the step carried, under a long folding title" hint="The hint stays under the title.">
            <p className="muted">Closed at first.</p>
          </Section>
        </div>
      </div>
    ),
  },
  {
    title: 'MessageCard, rendered: text, a tool call (its other keys and its arguments as rows), a tool result (JSON text as rows), no text',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 640 }}>
        <MessageCard role="user" text={USER.content} raw={USER} />
        <MessageCard role="assistant" meta="calls 1 tool" text={CALLS.content} raw={CALLS} />
        <MessageCard role="tool" name="lookup_order" text={RESULT.content} raw={RESULT} />
        <MessageCard role="assistant" text="" />
      </div>
    ),
  },
  {
    title: 'MessageCard, the JSON side: the value exactly as it was sent, and code as sent',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 640 }}>
        <MessageCard role="assistant" format="json" text={CALLS.content} raw={CALLS} />
        <MessageCard role="assistant" format="code" text={'if order.shipped:\n    reply("It is on its way.")'} />
      </div>
    ),
  },
  {
    title: 'MessageCard folded to one line: a system prompt above a conversation; a press opens it',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 640 }}>
        <MessageCard role="system" fold text={SYSTEM.content} raw={SYSTEM} />
        <MessageCard role="user" text="Where is my order?" />
      </div>
    ),
  },
  {
    title: 'MessageCard with a long role, name and meta: each is cut with an ellipsis, none is dropped, the copy button stays',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 380 }}>
        <MessageCard role="tool" name="lookup_order_in_the_returns_warehouse_by_its_tracking_code" meta={<span>42 tokens</span>} text="shipped" />
        <MessageCard role="tool_result_from_the_returns_warehouse_service" name="lookup_order" meta={<span>1,204 tokens</span>} text="shipped" />
      </div>
    ),
  },
  {
    title: 'ValueRows and KeyValues: the key column is never wider than 220px, and a long key and a long value both wrap',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <div className="kit-frame pad" style={{ maxWidth: 460 }}>
            <ValueRows value={{ order_id: '48213', a_very_long_attribute_key_that_a_tracing_library_wrote_in_full: 'its value stays in view', lines: [{ sku: 'a-1', qty: 2 }] }} />
          </div>
          <small>ValueRows: a value as rows, never as JSON</small>
        </div>
        <div className="kit-it grow">
          <div className="kit-frame pad" style={{ maxWidth: 460, paddingTop: 4, paddingBottom: 4 }}>
            <KeyValues rows={[
              ['gen_ai.request.model', <span className="mono">large-1</span>],
              ['gen_ai.usage.input_tokens.cached.read.by.the.vendor.this.month', '2,410'],
              ['http.url', 'https://fake-a.example.com/v1/chat/completions?stream=false&trace=tr_8f3a61c2d94e4b07a1c5e2f6b3d8a9c0'],
            ]} />
          </div>
          <small>KeyValues: a step's attributes, ruled</small>
        </div>
      </div>
    ),
  },
  { title: 'Sheet', render: () => <SheetDemo /> },
  { title: 'Sheet with a preview and a footer', render: () => <SheetDemo split /> },
];
