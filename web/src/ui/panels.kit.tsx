// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "panels": Peek and PeekLayout, Sheet, the folding Section, MessageCard and the value rows a
// message draws, each state once. A sheet covers the page, so it opens from a button, or by itself when the address
// ends in ?open=sheet, ?open=split, ?open=sheet-full, ?open=sheet-steps or ?open=split-layer.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { duration } from '../lib/format';
import { type Column, DataTable } from './DataTable';
import { FIELDS } from './filter.kit';
import { FilterBuilder } from './FilterBuilder';
import { ChangeDiff } from './ChangeDiff';
import { KeyValueRows, NumberField, Section, Select, TextArea } from './form';
import { Button, Card, Field, HeaderRoot, PageHeader, Panel, Pill, Segmented } from './kit';
import { MessageCard } from './MessageCard';
import { MoreMenu } from './MoreMenu';
import { BehalfField } from './ObjectEditor';
import { Peek, PeekLayout } from './Peek';
import { Popover } from './Popover';
import { RadioCards } from './RadioCards';
import { RangeChip } from './RangeChip';
import { SearchField } from './SearchField';
import { Sheet } from './Sheet';
import { Snippet } from './Snippet';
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
  { key: 'model', header: 'Model', cell: (t) => t.model },
  { key: 'vendor', header: 'Vendor', cell: (t) => t.vendor },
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
// facts gives the bar three facts, whose trace it is and when it started, as a trace's peek has.
function PeekBesideList({ size, bar, start = 0, facts }: { size: 'md' | 'wide'; bar?: boolean; start?: number | null; facts?: boolean }) {
  const [at, setAt] = useState<number | undefined>(start ?? undefined);
  const [text, setText] = useState('');
  const row = at === undefined ? undefined : TRACES[at];
  const peek = row && at !== undefined ? (
    <Peek
      title={row.name}
      size={size}
      position={`${at + 1} of ${TRACES.length}`}
      status={<StatusMark value={row.status} />}
      idChip={row.id}
      meta={facts
        ? <><span>User <span className="nm">user-8</span></span><span>Session <span className="nm">sess-50</span></span><span title="Started, UTC">{row.started}</span></>
        : row.started}
      expandHref="#/kit/panels"
      // The peek copies the page's address itself and says "Copied the link.".
      link
      // Its own action is data: a button here, a row of More on a phone, with Copy link.
      menu={[{ key: 'edit', label: 'Edit', run: () => undefined }]}
      onClose={() => setAt(undefined)}
      onPrev={at > 0 ? () => setAt(at - 1) : undefined}
      onNext={at < TRACES.length - 1 ? () => setAt(at + 1) : undefined}
    >
      <Detail short={size === 'md' || bar} />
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

// PeekWithLayers is a peek whose body holds a toolbar with a range and a filter, and a menu at its foot. Each
// layer is placed in the peek's own body, the box that scrolls it, not in the window: the filter's panel is as
// wide as the body lets it be, and the menu at the foot opens above its button. A screenshot cannot click, so
// the address says which to open: ?open=peek-filter, ?open=peek-range or ?open=peek-menu.
const STEP_RANGES = [['1h', 'Last hour'], ['24h', 'Last 24 hours'], ['7d', 'Last 7 days']].map(([value, label]) => ({ value, label }));
const LAYERS: Record<string, string> = { 'peek-filter': 'Add filter', 'peek-range': 'Time range', 'peek-menu': 'Sort steps' };
function PeekWithLayers() {
  const box = useRef<HTMLDivElement>(null);
  const [filter, setFilter] = useState('status:error');
  const [range, setRange] = useState('24h');
  const [sort, setSort] = useState('Slowest first');
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close the layer again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const name = Object.entries(LAYERS).find(([key]) => opened(key))?.[1];
    if (!name) return;
    // Once the peek has slid in: a layer measures where its button is, and the button moves until then.
    window.setTimeout(() => {
      const buttons = [...(box.current?.querySelectorAll<HTMLElement>('.panel.peek [aria-haspopup]') ?? [])];
      buttons.find((b) => (b.getAttribute('aria-label') ?? b.textContent ?? '').startsWith(name))?.click();
    }, 320);
  }, []);
  const row = TRACES[2];
  return (
    <div ref={box} className="kit-frame" style={{ display: 'flex', height: 400 }}>
      <PeekLayout peek={(
        <Peek title={row.name} status={<StatusMark value={row.status} />} idChip={row.id} onClose={() => undefined}>
          <div style={{ display: 'flex', flexDirection: 'column', minHeight: '100%' }}>
            <Toolbar label="Steps of the trace" style={{ padding: '0 0 12px' }}>
              <RangeChip value={range} options={STEP_RANGES} onChange={setRange} />
              <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
            </Toolbar>
            <KeyValues plain rows={[['Model', row.model], ['Vendor', row.vendor], ['Took', duration(row.ms)]]} />
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'flex-end', gap: 10, marginTop: 'auto', paddingTop: 16 }}>
              <span className="muted" style={{ fontSize: 12.5 }}>{sort}</span>
              <Popover label="Sort steps" align="end" button={(b) => <Button {...b} aria-label="Sort steps">Sort</Button>}>
                {(close) => ['Slowest first', 'Newest first', 'Most tokens first', 'Highest cost first', 'By name'].map((word) => (
                  <button key={word} type="button" className={word === sort ? 'menu-row on' : 'menu-row'} role="menuitemradio" aria-checked={word === sort}
                    data-autofocus={word === sort ? '' : undefined} onClick={() => { close(); setSort(word); }}>
                    <span className="pop-t">{word}</span>
                  </button>
                ))}
              </Popover>
            </div>
          </div>
        </Peek>
      )}>
        <DataTable label="Traces with a peek that holds layers" rows={TRACES} columns={COLUMNS} rowKey={(t) => t.id} activeKey={row.id} />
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
      {!tight && <p className="muted" style={{ maxWidth: 300, fontSize: 13 }}>The page under a floating peek is dimmed by its scrim. A press on the scrim closes the peek, as Escape and Close do.</p>}
      {open && (
        <Peek {...more} title={tight ? 'support.reply for a returned order' : 'A cached answer'} onClose={() => setOpen(false)}
          actions={<Button size="sm">{tight ? 'Add to dataset' : 'Purge'}</Button>}>
          <p className="muted">
            {tight
              ? 'In 452px the keys are gone and the id chip is its copy icon, then the meta goes, before the title is cut at all; then the position goes, the label of the action is cut, and the title last. Close stays.'
              : 'No previous, no next and no full page: only its own action and close.'}
          </p>
        </Peek>
      )}
    </div>
  );
}

// SidePanel is a page with a header and a side panel over it: the panel starts under the header's line, and
// when it closes the focus goes back to the button that opened it, or to the first row when nothing did.
function SidePanel() {
  const [open, setOpen] = useState(true);
  return (
    <HeaderRoot.Provider value={null}>
      <div className="kit-frame kit-page view" style={{ height: 340 }}>
        <PageHeader icon="trace" title="invoke_agent support-bot" crumbs={[{ label: 'Traces', href: '#/kit/panels' }]}
          actions={<Button size="sm" onClick={() => setOpen(true)}>Open the span</Button>} />
        <DataTable label="Steps" rows={TRACES} columns={COLUMNS} rowKey={(t) => t.id} rowHref={() => '#/kit/panels'} />
        {open && (
          <Panel title="chat large-1" onClose={() => setOpen(false)}>
            <p className="muted" style={{ fontSize: 13 }}>A side panel never covers the page's title or its actions. Escape closes it and the focus goes back to what opened it; opened from the address, to the first row.</p>
          </Panel>
        )}
      </div>
    </HeaderRoot.Provider>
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
          <Section fold title="Storage" defaultOpen={false} foldNote="2 set" hint="What is kept of each call.">
            <Field label="Keep for"><NumberField value={30} unit="days" min={1} integer onChange={() => undefined} /></Field>
          </Section>
          <Section fold title="Batch" defaultOpen={false}>
            <Field label="Window"><input className="input" defaultValue="24 hours" /></Field>
          </Section>
        </>
      )}
    </>
  );
}

// Steps is a last step's form: numbered sections, a row of radio cards, a field that only shows a value, and
// a snippet whose key is shown once.
type How = 'curl' | 'sdk' | 'agent';
const CURL = ['curl {{base_url}}/v1/chat/completions \\', '  -H "Authorization: Bearer {{key}}" \\', '  -d \'{"model":"{{model}}"}\''].join('\n');
function Steps() {
  const [how, setHow] = useState<How>('curl');
  return (
    <>
      <Section number title="How you call" hint="Pick what you have at hand. Each one sends the same call.">
        <RadioCards<How> label="How do you call?" layout="row" value={how} onChange={setHow} options={[
          { value: 'curl', title: 'curl', hint: 'From a terminal.', icon: 'terminal' },
          { value: 'sdk', title: 'An SDK', hint: 'Python or TypeScript.' },
          { value: 'agent', title: 'An agent', hint: 'Over MCP.', icon: 'bot' },
        ]} />
      </Section>
      <Section number title="Key" hint="Made here, for this snippet, and filled in below.">
        <Field label="Key name"><input className="input" readOnly defaultValue="quickstart" /></Field>
      </Section>
      <Section number title="Snippet" hint="The server's address, a model this project has and the key are filled in.">
        <Snippet label="Send your first call" once="key" tabs={[{ value: 'curl', label: 'curl', code: CURL }]}
          values={{ base_url: 'http://127.0.0.1:8080', key: 'bobr_sk_example_key', model: 'large-1' }} />
      </Section>
      <Section fold defaultOpen={false} title="More ways to call" foldNote="3 more"><p className="muted">Closed at first.</p></Section>
    </>
  );
}

// Layer is the split sheet's form with a filter builder in it, whose panel is wider than the form's column: it
// draws over the preview. With ?open=split-layer the builder opens by itself.
function Layer({ auto }: { auto: boolean }) {
  const box = useRef<HTMLDivElement>(null);
  const [filter, setFilter] = useState('');
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again. The
  // press waits until the sheet has slid in, as a person's does: the panel places itself by where its button is.
  const done = useRef(false);
  useEffect(() => {
    if (!auto || done.current) return;
    done.current = true;
    window.setTimeout(() => box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.click(), 450);
  }, [auto]);
  return (
    <>
      <Section title="Rule" hint="The alert fires when this sentence is true.">
        <Field label="Is over" hint="In the 60 minutes before."><NumberField value={5} prefix="$" unit="an hour" min={0} onChange={() => undefined} /></Field>
      </Section>
      <Section title="Only for" hint="The calls the rule counts.">
        <div ref={box}><FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} /></div>
      </Section>
    </>
  );
}

// kind picks the sheet: plain is 880px, one column of sections; split is the 1040px one with a preview; full is
// the plain one with everything its bar and its foot can hold: a line beside the title, a more menu, and a
// footer for a line that must stay in view; steps is a last step, with numbered sections and one filled Done;
// layer is the split one with a filter's panel open over the preview.
type SheetKind = 'plain' | 'split' | 'full' | 'steps' | 'layer';
const SHEET_KEYS: Record<SheetKind, string> = { plain: 'sheet', split: 'split', full: 'sheet-full', steps: 'sheet-steps', layer: 'split-layer' };
const SHEET_BUTTONS: Record<SheetKind, string> = {
  plain: 'Open the sheet', split: 'Open the sheet with a preview', full: 'Open the sheet with a full bar',
  steps: 'Open the sheet of a last step', layer: 'Open the sheet with a filter over its preview',
};
function SheetDemo({ kind }: { kind: SheetKind }) {
  const [open, setOpen] = useState(opened(SHEET_KEYS[kind]));
  const close = () => setOpen(false);
  const split = kind === 'split' || kind === 'layer';
  return (
    <>
      <Button onClick={() => setOpen(true)}>{SHEET_BUTTONS[kind]}</Button>
      {open && (
        <Sheet
          title={kind === 'full' ? 'Alert cost-over-5' : kind === 'steps' ? 'Send your first call' : 'New alert'}
          sub={kind === 'full' ? 'Version 3, changed Nov 20 by ana@example.com' : undefined}
          more={kind === 'full' ? <MoreMenu items={[{ key: 'copy', label: 'Copy as JSON', icon: 'copy', run: () => undefined }]} /> : undefined}
          onClose={close}
          done={kind === 'steps' ? 'Done' : undefined}
          primary={<Button variant="primary" onClick={close}>{kind === 'full' ? 'Review changes' : 'Create alert'}</Button>}
          footer={kind === 'full' ? <span className="muted">Someone changed this alert since you opened it.</span> : undefined}
          preview={split ? (
            <>
              <h3>Preview</h3>
              <p>The last 6 hours against this rule.</p>
              <Card style={{ padding: '14px 16px', fontSize: 13 }}>Cost is over $5.00 in the last 60 minutes. It would have fired once, at 21:48.</Card>
            </>
          ) : undefined}
        >
          {kind === 'steps' ? <Steps /> : kind === 'layer' ? <Layer auto={opened(SHEET_KEYS.layer)} /> : <Fields edges={kind !== 'split'} />}
        </Sheet>
      )}
    </>
  );
}

// FormParts is what a form is made of beyond a plain field: steps the stylesheet numbers, a title that is more
// than text, a closed fold that says what it holds, a fold inside a form its reader may not change, a number
// with a prefix, and fields that only show a value.
function FormParts() {
  return (
    <div className="kit-row">
      <div className="kit-it grow">
        <div className="kit-frame pad fsec-steps" style={{ paddingTop: 4, paddingBottom: 4 }}>
          <Section number title="Name and role" hint="The name shows in every list."><p className="muted">Step one.</p></Section>
          <Section number title={<>Key <span className="mono">key_91b7d3e4</span></>} hint="A title that is more than text."><p className="muted">Step two.</p></Section>
          <Section fold defaultOpen={false} title="Cache" foldNote="2 set"><p className="muted">Closed at first.</p></Section>
          <Section fold defaultOpen={false} title="Privacy" foldNote="Not set" aside={<Button size="xs" variant="ghost">Reset</Button>}><p className="muted">Closed at first.</p></Section>
        </div>
        <small>Section: number, a node as title, foldNote (with and without something at the right)</small>
      </div>
      <div className="kit-it grow">
        <div className="kit-frame pad" style={{ paddingTop: 4, paddingBottom: 4 }}>
          <fieldset disabled style={{ margin: 0, padding: 0, border: 0, minWidth: 0 }}>
            <Section fold defaultOpen={false} title="Limits" foldNote="1 set" hint="A reader may open this, and change nothing in it.">
              <Field label="Limit"><NumberField value={100} prefix="$" unit="a month" onChange={() => undefined} /></Field>
            </Section>
          </fieldset>
        </div>
        <small>A fold in a read-only form (a disabled fieldset) still opens</small>
      </div>
      <div className="kit-it" style={{ width: 240 }}>
        <Field label="Monthly quota"><NumberField value={5000} prefix="$" unit="a month" min={0} onChange={() => undefined} /></Field>
        <small>NumberField with a prefix</small>
      </div>
      <div className="kit-it" style={{ width: 332 }}>
        <BehalfField value="" onChange={() => undefined} />
        <small>On behalf of in a 380px dialog: the hint wraps before its example id, never inside &quot;OPS-142&quot;</small>
      </div>
      <div className="kit-it" style={{ width: 240 }}>
        <Field label="Settings section">
          <Select value="keys" onChange={() => undefined} options={[
            { value: 'general', label: 'General' },
            { value: 'keys', label: 'API keys', group: 'Access' },
            { value: 'people', label: 'People', group: 'Access' },
            { value: 'vendors', label: 'Vendors', group: 'Models' },
          ]} />
        </Field>
        <small>Select with option groups: the options that name one group are drawn under it</small>
      </div>
      <div className="kit-it" style={{ width: 240 }}>
        <Field label="Key name"><input className="input" readOnly defaultValue="quickstart" /></Field>
        <Field label="Spent"><NumberField value={412.5} prefix="$" unit="this month" readOnly onChange={() => undefined} /></Field>
        <Field label="Note"><TextArea value="Set by the template." rows={2} readOnly onChange={() => undefined} /></Field>
        <small>Read-only: an input, a NumberField, a TextArea</small>
      </div>
    </div>
  );
}

// Several peeks are on this page at once, and J and K move only the one opened last, the one Escape would close.
// A screen has one.
export const kit: { title: string; render(): ReactNode }[] = [
  { title: 'Peek that floats: it stands alone, over a scrim that dims the page', render: () => <PeekAlone /> },
  { title: 'Side panel: it starts under the page header, and gives the focus back when it closes', render: () => <SidePanel /> },
  { title: 'Peek with a bar too full: the keys go, the id chip is cut to its first letters and then to its copy icon, the facts go last first, and the position; the action is cut, the title last', render: () => <PeekAlone tight /> },
  { title: 'Peek beside its list (md): the list keeps the room the peek leaves, and the bar is the wide one\'s, K and J included while they fit', render: () => <PeekBesideList size="md" /> },
  {
    title: 'Peek beside its list (wide): the bar holds previous and next with K and J, position, status, title, id chip and start time, then its action, Copy link, the full page and close',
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
    title: 'Peek with three facts (wide): a trace\'s bar holds the user, the session and the time at 1280px; in this narrower frame the keys are gone, the id chip is its copy icon alone, and the time gave way before the session and the user',
    render: () => <PeekBesideList size="wide" facts />,
  },
  {
    title: 'Peek that holds a filter builder and menus: each layer is placed in the peek\'s body, not the window',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <PeekWithLayers />
          <small>
            Add filter&apos;s panel is as wide as the body less 8px a side and never cut at the peek&apos;s edge; Sort, at the foot, opens above its
            button (open: ?open=peek-filter, ?open=peek-range, ?open=peek-menu)
          </small>
        </div>
      </div>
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
              ['gen_ai.request.model', 'large-1'],
              ['gen_ai.usage.input_tokens.cached.read.by.the.vendor.this.month', '2,410'],
              ['http.url', 'https://fake-a.example.com/v1/chat/completions?stream=false&trace=tr_8f3a61c2d94e4b07a1c5e2f6b3d8a9c0'],
            ]} />
          </div>
          <small>KeyValues: a step's attributes, ruled</small>
        </div>
        <div className="kit-it">
          <div className="kit-frame pad" style={{ width: 200, paddingTop: 4, paddingBottom: 4 }}>
            <KeyValues rows={[['gen_ai.request.model', 'large-1'], ['http.status', '200'], ['retries', '2 of 3 allowed']]} />
          </div>
          <small>KeyValues in a narrow box on a wide screen: the keys take two fifths of the box, not 120px of it</small>
        </div>
      </div>
    ),
  },
  { title: 'Sheet: 880px, a collapse chevron, an outline Cancel and one filled button', render: () => <SheetDemo kind="plain" /> },
  { title: 'Sheet with a preview: 1040px, split', render: () => <SheetDemo kind="split" /> },
  { title: 'Sheet with a line beside its title, a more menu and a footer', render: () => <SheetDemo kind="full" /> },
  { title: 'Sheet of a last step: numbered sections, radio cards in a row, a snippet shown once, and one filled Done', render: () => <SheetDemo kind="steps" /> },
  { title: 'Sheet with a preview and a filter in its form: the open panel draws over the preview, not cut at the form\'s edge', render: () => <SheetDemo kind="layer" /> },
  { title: 'Form parts: numbered sections, a fold that says what it holds, a fold in a read-only form, a prefix, read-only fields', render: () => <FormParts /> },
  {
    title: 'ChangeDiff: the fields a change changed, each at its place: old then new on one line, the old value quiet, "+" for an added field and "−" for a removed one with a mark on every line, and a fold of what it left alone',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <div className="kit-frame pad">
            <ChangeDiff
              before={{ type: 'chat', price: { input: 0.4, output: 1.6 }, route: [{ vendor: 'fake-a', weight: 3 }, { vendor: 'fake-b', weight: 1 }], tags: ['support', 'eu'], note: 'for the pilot', timeout_ms: 10_000 }}
              after={{ type: 'chat', price: { input: 0.5, output: 1.6 }, route: [{ vendor: 'fake-a', weight: 1 }, { vendor: 'fake-b', weight: 1 }], tags: ['support', 'us'], limits: { rpm: 60, burst: { size: 5 } }, timeout_ms: 30_000 }} />
          </div>
          <small>a number and a part of a named list (old then new on one line), words of a list that left and came, a field the change removed, a field that holds fields added: a line and a mark for each of them</small>
        </div>
        <div className="kit-it" style={{ width: 300 }}>
          <div className="kit-frame pad"><ChangeDiff before={{ enabled: true }} after={{ enabled: true }} /></div>
          <small>a save that changed no field</small>
        </div>
      </div>
    ),
  },
  {
    title: 'Field: a help mark beside its label, and a row of a settings page with the label at the left',
    render: () => (
      <div className="kit-row">
        <div className="kit-it" style={{ width: 300 }}>
          <div className="kit-frame pad">
            <Field label="Reason" hint="Stored with the change." help="The note is shown in the history, beside who made the change and when.">
              <input className="input" defaultValue="Raise the cap for the launch" />
            </Field>
          </div>
          <small>help: a mark after the label says it on hover, on focus and on a press</small>
        </div>
        <div className="kit-it grow">
          <div className="kit-frame pad" style={{ display: 'flex', flexDirection: 'column', gap: 20 }}>
            <Field layout="left" label="Keep calls for" hint="How long a stored call is kept." help="0 keeps them for good. A shorter time drops older calls at the next sweep.">
              <NumberField value={30} unit="days" min={0} integer onChange={() => undefined} />
            </Field>
            <Field layout="left" label="Default model" hint="What an operation runs when it sets none." beside={<a className="qlink" href="#/kit/panels">3 set their own</a>}
              error="Pick a model the project has.">
              <Select value="" options={[{ value: 'large-1', label: 'large-1' }]} onChange={() => undefined} />
            </Field>
            <Field layout="left" control="kit-headers" group label="Headers" hint="Sent with every request.">
              <div role="group" aria-labelledby="kit-headers-l" aria-describedby="kit-headers-what">
                <KeyValueRows value={{}} keyLabel="Header" valueLabel="Value" addLabel="Add header" onChange={() => undefined} />
              </div>
            </Field>
            <Field layout="left" control="kit-show" group label="Show" hint="What a list opens on.">
              <Segmented label="Show" value="all" options={[{ value: 'all', label: 'All' }, { value: 'mine', label: 'Mine' }]} onChange={() => undefined} />
            </Field>
            <Field layout="left" label="Note" hint="Shown to every reader.">
              <TextArea value={'Two lines of a note,\nto see where its label stands.'} onChange={() => undefined} />
            </Field>
          </div>
          <small>layout left: label and help at the left, the control and its error at the right from 1024px, the label on the control&apos;s first line whatever its height; stacked when narrower. An add button starts at the controls&apos; edge</small>
        </div>
      </div>
    ),
  },
];
