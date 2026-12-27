// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "panels": Peek and PeekLayout, Sheet, the folding Section and MessageCard, each state
// once. A sheet covers the page, so it opens from a button, or by itself when the address ends in ?open=sheet
// or ?open=split.
import { type ReactNode, useState } from 'react';
import { duration } from '../lib/format';
import { type Column, DataTable } from './DataTable';
import { Section } from './form';
import { Button, Card, Field, Segmented } from './kit';
import { MessageCard } from './MessageCard';
import { Peek, PeekLayout } from './Peek';
import { Sheet } from './Sheet';

const opened = (what: string) => new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open') === what;

interface Trace { id: string; name: string; model: string; vendor: string; ms: number }

const TRACES: Trace[] = [
  { id: 't1', name: 'support.reply', model: 'large-1', vendor: 'fake-a', ms: 1200 },
  { id: 't2', name: 'support.classify', model: 'small-2', vendor: 'fake-a', ms: 300 },
  { id: 't3', name: 'docs.extract', model: 'large-1', vendor: 'fake-j', ms: 2800 },
];

// Name is the table's title, which always stays beside a peek; Took is the one column marked to stay.
const COLUMNS: Column<Trace>[] = [
  { key: 'name', header: 'Name', cell: (t) => t.name },
  { key: 'model', header: 'Model', cell: (t) => t.model, mono: true },
  { key: 'vendor', header: 'Vendor', cell: (t) => t.vendor, mono: true },
  { key: 'ms', header: 'Took', cell: (t) => duration(t.ms), align: 'right', keep: true },
];

type Format = 'text' | 'json';

function Detail() {
  const [format, setFormat] = useState<Format>('text');
  const flip = (
    <Segmented<Format> label="Format" value={format} onChange={setFormat}
      options={[{ value: 'text', label: 'Rendered' }, { value: 'json', label: 'JSON' }]} />
  );
  return (
    <>
      <Section fold title="Input" aside={flip}>
        <MessageCard role="system" format={format} text="You answer support questions in two sentences." />
        <MessageCard role="user" format={format} text={'Where is my order?\nIt was due on Monday.'} />
        <MessageCard role="tool" name="lookup_order" format={format} meta={<span>42 tokens</span>} text={'{"id":7,"state":"shipped"}'} />
      </Section>
      <Section fold title="Output">
        <MessageCard role="assistant" format={format} text="Your order shipped on Monday and arrives tomorrow." />
      </Section>
      <Section fold defaultOpen={false} title="Attributes" hint="What the step carried."><p className="muted">Closed at first.</p></Section>
    </>
  );
}

function PeekBesideList({ size }: { size: 'md' | 'wide' }) {
  const [at, setAt] = useState<number | undefined>(1);
  const row = at === undefined ? undefined : TRACES[at];
  const peek = row && at !== undefined ? (
    <Peek
      title={row.name}
      size={size}
      position={`${at + 1} of ${TRACES.length}`}
      expandHref="#/kit/panels"
      onClose={() => setAt(undefined)}
      onPrev={at > 0 ? () => setAt(at - 1) : undefined}
      onNext={at < TRACES.length - 1 ? () => setAt(at + 1) : undefined}
    >
      <Detail />
    </Peek>
  ) : undefined;
  return (
    <div className="kit-frame" style={{ display: 'flex', height: 460 }}>
      <PeekLayout peek={peek}>
        <DataTable label="Traces" rows={TRACES} columns={COLUMNS} rowKey={(t) => t.id}
          activeKey={row?.id} onRowClick={(t) => setAt(TRACES.indexOf(t))} />
      </PeekLayout>
    </div>
  );
}

function PeekAlone() {
  const [open, setOpen] = useState(true);
  return (
    <div className="kit-frame pad" style={{ position: 'relative', height: 300 }}>
      <Button onClick={() => setOpen(true)}>Open the peek</Button>
      {open && (
        <Peek title="A cached answer" onClose={() => setOpen(false)} actions={<Button size="sm">Purge</Button>}>
          <p className="muted">No previous, no next and no full page: only its own action and close.</p>
        </Peek>
      )}
    </div>
  );
}

function Fields() {
  return (
    <>
      <Section title="Name" hint="Letters, digits, dots and dashes. It shows in every list.">
        <Field label="Name"><input className="input mono" defaultValue="errors-high" /></Field>
      </Section>
      <Section title="Rule" hint="When the alert fires.">
        <Field label="Measure"><input className="input" defaultValue="Error rate" /></Field>
        <Field label="Is over" hint="A share of the calls in the window."><input className="input" defaultValue="5%" /></Field>
      </Section>
      <Section fold title="Advanced" defaultOpen={false} hint="Most alerts leave these alone.">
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
          <Fields />
        </Sheet>
      )}
    </>
  );
}

// Two peeks beside a list are on this page at once, so J and K move both; a screen has one.
export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'Peek beside its list (md): press J and K', render: () => <PeekBesideList size="md" /> },
  { title: 'Peek beside its list (wide): the list keeps its kept columns', render: () => <PeekBesideList size="wide" /> },
  { title: 'Peek that stands alone', render: () => <PeekAlone /> },
  {
    title: 'Section that folds, with a slot at the right of its title',
    render: () => <div className="kit-frame pad" style={{ paddingTop: 4, paddingBottom: 4 }}><Detail /></div>,
  },
  {
    title: 'MessageCard: text, code, JSON, no text',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 640 }}>
        <MessageCard role="user" text="Where is my order?" />
        <MessageCard role="assistant" format="code" text={'if order.shipped:\n    reply("It is on its way.")'} />
        <MessageCard role="tool" name="lookup_order" format="json" text={'{"id":7,"state":"shipped"}'} />
        <MessageCard role="assistant" text="" />
      </div>
    ),
  },
  { title: 'Sheet', render: () => <SheetDemo /> },
  { title: 'Sheet with a preview and a footer', render: () => <SheetDemo split /> },
];
