// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "panels": Peek and PeekLayout, Sheet, the folding Section and MessageCard, each state
// once. A sheet covers the page, so it opens from a button, or by itself when the address ends in ?open=sheet,
// ?open=split or ?open=sheet-full.
import { type ReactNode, useState } from 'react';
import { duration } from '../lib/format';
import { type Column, DataTable } from './DataTable';
import { NumberField, Section, Select } from './form';
import { Button, Card, Field, Pill, Segmented } from './kit';
import { MessageCard } from './MessageCard';
import { MoreMenu } from './MoreMenu';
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

// tight is the header with more than it has room for: a long title, a long position and an action.
function PeekAlone({ tight }: { tight?: boolean }) {
  const [open, setOpen] = useState(true);
  const more = tight
    ? { position: '1,204 of 12,930', expandHref: '#/kit/panels', onPrev: () => undefined, onNext: () => undefined }
    : {};
  return (
    <div className="kit-frame pad" style={{ position: 'relative', height: tight ? 180 : 300 }}>
      <Button onClick={() => setOpen(true)}>Open the peek</Button>
      {open && (
        <Peek {...more} title={tight ? 'support.reply for a returned order' : 'A cached answer'} onClose={() => setOpen(false)}
          actions={<Button size="sm">{tight ? 'Add to dataset' : 'Purge'}</Button>}>
          <p className="muted">
            {tight
              ? 'The title keeps 120px: the position is gone, the keys go next, and then the label of the action is cut.'
              : 'No previous, no next and no full page: only its own action and close.'}
          </p>
        </Peek>
      )}
    </div>
  );
}

// Fields are an alert's, as the sheet lays any form out: each section's title and help in the left column, its
// fields in the right one, each with its own help under it. edges adds what a label column must survive: a
// plain title with a tag beside it, which goes under the title where the two do not fit on one line, and a
// folding title long enough to wrap.
function Fields({ edges }: { edges?: boolean }) {
  return (
    <>
      <Section title="Name" hint="Shown in the list and in the notice.">
        <Field label="Name"><input className="input" defaultValue="Cost over $5.00 an hour" /></Field>
        <Field label="Slug" error={edges ? undefined : 'Use lowercase letters, digits and dashes.'}>
          <input className="input mono" defaultValue={edges ? 'cost-over-5' : 'cost over 5'} />
        </Field>
      </Section>
      <Section title="Rule" hint="The alert fires when this sentence is true.">
        <Field label="Measure"><Select value="cost" options={[{ value: 'cost', label: 'Cost' }, { value: 'errors', label: 'Error rate' }]} onChange={() => undefined} /></Field>
        <Field label="Is over" hint="In the 60 minutes before."><NumberField value={5} unit="USD" min={0} onChange={() => undefined} /></Field>
      </Section>
      {edges && (
        <>
          <Section title="Exemptions" aside={<Pill tone="amber">Recounts when changed</Pill>} hint="Calls the rule leaves out.">
            <Field label="Skip the tenant" hint="Its calls do not count."><Select value="" options={[{ value: 'acme', label: 'acme' }]} onChange={() => undefined} /></Field>
          </Section>
          <Section fold title="Advanced options with a long folding title" defaultOpen={false} hint="Most alerts leave these alone.">
            <Field label="For at least"><input className="input" defaultValue="5 minutes" /></Field>
          </Section>
        </>
      )}
    </>
  );
}

// kind picks the sheet: plain is 880px, one column of sections; split is the 1040px one with a preview; full is
// the plain one with everything its bar and its foot can hold: a line beside the title, a more menu, and a
// footer for a line that must stay in view.
function SheetDemo({ kind }: { kind: 'plain' | 'split' | 'full' }) {
  const key = { plain: 'sheet', split: 'split', full: 'sheet-full' }[kind];
  const [open, setOpen] = useState(opened(key));
  const close = () => setOpen(false);
  return (
    <>
      <Button onClick={() => setOpen(true)}>{{ plain: 'Open the sheet', split: 'Open the sheet with a preview', full: 'Open the sheet with a full bar' }[kind]}</Button>
      {open && (
        <Sheet
          title={kind === 'full' ? 'Alert cost-over-5' : 'New alert'}
          sub={kind === 'full' ? 'Version 3, changed Nov 20 by ana@example.com' : undefined}
          more={kind === 'full' ? <MoreMenu items={[{ key: 'copy', label: 'Copy as JSON', icon: 'copy', run: () => undefined }]} /> : undefined}
          onClose={close}
          primary={<Button variant="primary" onClick={close}>{kind === 'full' ? 'Review changes' : 'Create alert'}</Button>}
          footer={kind === 'full' ? <span className="muted">Someone changed this alert since you opened it.</span> : undefined}
          preview={kind === 'split' ? (
            <>
              <h3>Preview</h3>
              <p>The last 6 hours against this rule.</p>
              <Card style={{ padding: '14px 16px', fontSize: 13 }}>Cost is over $5.00 in the last 60 minutes. It would have fired once, at 21:48.</Card>
            </>
          ) : undefined}
        >
          <Fields edges={kind !== 'split'} />
        </Sheet>
      )}
    </>
  );
}

// Four peeks are on this page at once, and J and K move only the one opened last, the one Escape would close:
// the wide one, drawn last, until another is closed and opened again. A screen has one.
export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'Peek that stands alone', render: () => <PeekAlone /> },
  { title: 'Peek with a header too full: the title keeps 120px, the position gives way, then the keys', render: () => <PeekAlone tight /> },
  { title: 'Peek beside its list (md)', render: () => <PeekBesideList size="md" /> },
  { title: 'Peek beside its list (wide): the list keeps its kept columns. J and K move this one, the peek opened last', render: () => <PeekBesideList size="wide" /> },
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
  {
    title: 'MessageCard with a long role, name and meta: each is cut, the copy button stays',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, maxWidth: 380 }}>
        <MessageCard role="tool" name="lookup_order_in_the_returns_warehouse_by_its_tracking_code" meta={<span>42 tokens</span>} text="shipped" />
        <MessageCard role="tool_result_from_the_returns_warehouse_service" name="lookup_order" meta={<span>1,204 tokens</span>} text="shipped" />
      </div>
    ),
  },
  { title: 'Sheet: 880px, a collapse chevron, an outline Cancel and one filled button', render: () => <SheetDemo kind="plain" /> },
  { title: 'Sheet with a preview: 1040px, split', render: () => <SheetDemo kind="split" /> },
  { title: 'Sheet with a line beside its title, a more menu and a footer', render: () => <SheetDemo kind="full" /> },
];
