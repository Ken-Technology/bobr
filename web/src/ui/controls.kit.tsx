// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "controls": the button in its variants, a button that is a link, the pill's tones, a note
// line, the switch in its two sizes, tabs that switch in place with their counts and tabs cut on a phone, the progress bar, a More menu
// with a row that is off and the meter. Each entry shows every state once.
import { type ReactNode, useState } from 'react';
import { count } from '../lib/format';
import { ChangeLine } from './ChangeLine';
import { ButtonTabs } from './form';
import { Combobox, MultiSelect } from './Combobox';
import { Button, Icon, Kbd, Pill, Segmented, Tabs } from './kit';
import { Meter } from './Meter';
import { MoreMenu } from './MoreMenu';
import { Progress } from './Progress';

function It({ note, children }: { note: string; children: ReactNode }) {
  return (
    <div className="kit-it">
      {children}
      <small>{note}</small>
    </div>
  );
}

const FORMATS = [{ value: 'rendered', label: 'Rendered' }, { value: 'json', label: 'JSON' }];
// The states of a list with how many rows each shows: the count is the option's, drawn by the kit.
const STATES = [
  { value: 'all', label: 'All', count: 1204 }, { value: 'firing', label: 'Firing', count: 2 }, { value: 'muted', label: 'Muted', count: 0 },
];
const VIEWS = [
  { value: 'tree', label: <Icon name="tree" size={14} />, title: 'Tree' },
  { value: 'timeline', label: <Icon name="timeline" size={14} />, title: 'Timeline' },
  { value: 'graph', label: <Icon name="graph" size={14} />, title: 'Graph' },
];

// GROUPS is a switch wider than a narrow sheet: an inbox's six groups with their counts.
const GROUPS = [
  { value: 'all', label: 'All', count: 13 }, { value: 'models', label: 'Models', count: 5 }, { value: 'vendors', label: 'Vendors', count: 2 },
  { value: 'spend', label: 'Spend', count: 1 }, { value: 'quality', label: 'Quality', count: 4 }, { value: 'config', label: 'Config', count: 1 },
];

// InSheet draws a switch as a sheet holds it (the class sht is the sheet's): in 320px its six options take two
// rows, and in a wide sheet one.
function InSheet() {
  const [group, setGroup] = useState('all');
  return (
    <div className="kit-row">
      {[320, 560].map((width) => (
        <div key={width} className="kit-it" style={{ width, maxWidth: '100%' }}>
          <div className="sht"><Segmented label={`Show, ${width}px`} value={group} onChange={setGroup} options={GROUPS} /></div>
          <small>{width === 320 ? 'narrower than its options: two rows in one rim, each name whole' : 'wide enough, where the screen is: one row, the pill it is everywhere'}</small>
        </div>
      ))}
    </div>
  );
}

// Switches holds the value of each switch, so a press moves it.
function Switches() {
  const [format, setFormat] = useState('rendered');
  const [view, setView] = useState('tree');
  const [state, setState] = useState('all');
  return (
    <div className="kit-row">
      <It note="the default: 28px high. One tab stop: the arrows, Home and End move between its options"><span className="chips"><Segmented label="Format" value={format} onChange={setFormat} options={FORMATS} /></span></It>
      <It note="size sm: 26px high, for a card's or a section's head">
        <span className="chips"><Segmented label="Format, small" size="sm" value={format} onChange={setFormat} options={FORMATS} /></span>
      </It>
      <It note="with a count on each option: faint, a step darker on the one that is on">
        <span className="chips"><Segmented label="State" value={state} onChange={setState} options={STATES} /></span>
      </It>
      <It note="icons only, and small"><span className="chips" style={{ gap: 10 }}>
        <Segmented label="View" iconOnly value={view} onChange={setView} options={VIEWS} />
        <Segmented label="View, small" iconOnly size="sm" value={view} onChange={setView} options={VIEWS} />
      </span></It>
      <It note="on a phone every switch is 36px high, as high as a button">
        <span className="chips" style={{ gap: 10 }}><Segmented label="Format, beside a button" size="sm" value={format} onChange={setFormat} options={FORMATS} /><Button>Apply</Button></span>
      </It>
    </div>
  );
}

// Menu is a More menu with a row that is off, and what the last press ran. The menu opens under its button toward
// the left, as at the end of a header, so the button stands at the right of its line.
function Menu() {
  const [ran, setRan] = useState('Nothing ran yet.');
  return (
    <div className="kit-row" style={{ minHeight: 190 }}>
      <It note="a row that is off is faint, says why, takes the focus and runs nothing; a danger row that is off is faint too">
        <span style={{ display: 'flex', alignItems: 'center', justifyContent: 'flex-end', gap: 12, width: 340, maxWidth: '100%' }}>
          <span className="muted" role="status" style={{ fontSize: 12.5 }}>{ran}</span>
          <MoreMenu label="More actions" items={[
            { key: 'copy', label: 'Copy key id', icon: 'copy', run: () => setRan('Copied the key id.') },
            { key: 'quota', label: 'Set quota', icon: 'gauge', disabled: true, reason: 'Only an admin can set a quota.', run: () => setRan('Set quota ran.') },
            { key: 'pause', label: 'Pause key', icon: 'pause', hint: 'Its calls answer 403 until it is resumed', run: () => setRan('Paused the key.') },
            { key: 'revoke', label: 'Revoke key', icon: 'trash', danger: true, disabled: true, reason: 'This is the key you are signed in with.', run: () => setRan('Revoke ran.') },
          ]} />
        </span>
      </It>
    </div>
  );
}

// Parts are the parts of a call as tabs that switch in place, each with how many things it holds.
function Parts() {
  const [part, setPart] = useState('input');
  return (
    <ButtonTabs label="Parts of the call" value={part} onChange={setPart} tabs={[
      { value: 'input', label: 'Input', count: 4 }, { value: 'output', label: 'Output', count: 1 },
      { value: 'attributes', label: 'Attributes' }, { value: 'feedback', label: 'Feedback', count: 0 },
    ]} />
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Button: its variants',
    render: () => (
      <div className="kit-row">
        <It note="primary, outline (the default), ghost and danger: a ghost button in the failing red, for an action that takes something away for good">
          <span className="chips" style={{ gap: 8 }}>
            <Button variant="primary">Send a call</Button>
            <Button icon="plus">New alert</Button>
            <Button variant="ghost">See all</Button>
            <Button variant="danger">Revoke key</Button>
          </span>
        </It>
        <It note="a key hint in a button: in the filled one it takes the button's text color">
          <span className="chips" style={{ gap: 8 }}>
            <Button variant="primary">Next <Kbd>Enter</Kbd></Button>
            <Button>Skip <Kbd>S</Kbd></Button>
          </span>
        </It>
        <It note="danger with an icon, small, and off: faint like any button that is off">
          <span className="chips" style={{ gap: 8 }}>
            <Button variant="danger" icon="trash">Delete view</Button>
            <Button variant="danger" size="sm" disabled title="This is the key you are signed in with.">Revoke</Button>
          </span>
        </It>
      </div>
    ),
  },
  {
    title: 'Button as a link',
    render: () => (
      <div className="kit-row">
        <It note="href: an <a> with the button's classes, in each variant">
          <span className="chips" style={{ gap: 8 }}>
            <Button href="#/kit/controls" variant="primary">Send a call</Button>
            <Button href="#/kit/controls" icon="plus">New alert</Button>
            <Button href="#/kit/controls" variant="ghost" size="sm">See all</Button>
            <Button href="#/kit/controls" variant="danger">Revoke key</Button>
          </span>
        </It>
        <It note="newTab opens a new tab; the caller picks the icon">
          <span className="chips"><Button href="https://example.com/docs" newTab icon="ext">Read the docs</Button></span>
        </It>
        <It note="off or held: no address, faint like a button that is off">
          <span className="chips" style={{ gap: 8 }}>
            <Button href="#/kit/controls" disabled title="Add a model first.">Send a call</Button>
            <Button href="#/kit/controls" variant="primary" held>Send a call</Button>
          </span>
        </It>
      </div>
    ),
  },
  {
    title: 'Pill',
    render: () => (
      <div className="kit-row">
        <It note="outline, neutral, green, amber, red, violet: red is for what is failing only">
          <span className="chips" style={{ gap: 8 }}>
            <Pill>control</Pill><Pill tone="neutral">draft</Pill><Pill tone="green">better</Pill><Pill tone="amber">stale</Pill>
            <Pill tone="red">guardrail</Pill><Pill tone="violet">selected</Pill>
          </span>
        </It>
      </div>
    ),
  },
  {
    title: 'Note line: one sentence beside a step\'s fields, a warning and a failure',
    render: () => (
      <div className="kit-row">
        <div className="kit-it grow">
          <p className="note"><Icon name="info" size={14} /><span>bobr keeps only the key&apos;s hash.</span></p>
          <small>.note: an icon, then one sentence, on the tinted surface</small>
        </div>
        <div className="kit-it grow">
          <p className="note warn"><Icon name="warn" size={14} /><span>This key is shown once. Copy it now.</span></p>
          <small>.note.warn: the amber tint and an amber icon; the words stay in the text color</small>
        </div>
        <div className="kit-it" style={{ width: 240, maxWidth: '100%' }}>
          <p className="note warn"><Icon name="warn" size={14} /><span>Summary not built yet; numbers may still change while the last steps arrive.</span></p>
          <small>a sentence that wraps: the icon stays on its first line</small>
        </div>
        <div className="kit-it grow">
          <p className="note fail" role="alert"><Icon name="x-circle" size={14} /><span><b>Purge failed:</b> the store is down</span></p>
          <small>.note.fail: what did not happen. The red tint, the failing icon and the note&apos;s word in red; the reason stays in the text color</small>
        </div>
      </div>
    ),
  },
  {
    title: 'A name in a sentence: one piece with the mark that ends it, in a note and in a paragraph',
    render: () => (
      <div className="kit-row">
        {[240, 200, 168].map((width) => (
          <div key={width} className="kit-it" style={{ width, maxWidth: '100%' }}>
            <p className="note warn"><Icon name="warn" size={14} /><span><ChangeLine text="Calls for `large-1` now go to `fake-a/nimbus-2`, then to `small-1`." /></span></p>
            <small>{width}px: a name goes to the next line whole, with its comma or full stop, never broken at its hyphen</small>
          </div>
        ))}
        <div className="kit-it" style={{ width: 150, maxWidth: '100%' }}>
          <p style={{ margin: 0, fontSize: 13 }}><ChangeLine text="Moved `tenant-a.support.classify.escalate`." /></p>
          <small>a name longer than the line still wraps inside</small>
        </div>
      </div>
    ),
  },
  { title: 'Segmented: the default and the small size', render: () => <Switches /> },
  {
    title: 'Segmented in a sheet: it wraps where its options are wider than the sheet, and keeps one row where they fit',
    render: () => <InSheet />,
  },
  {
    title: 'An add button beside a picker: its label ends where the fields end, and on a line of its own its icon starts where they start',
    render: () => (
      <div className="kit-row">
        {[420, 300].map((width) => (
          <div key={width} className="kit-it" style={{ width, maxWidth: '100%' }}>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <input className="input" aria-label={`Name, ${width}px`} defaultValue="fake-a" />
              <div className="secf">
                <Combobox aria-label={`Secret, ${width}px`} value="" options={[{ value: 'fake-a-key' }]} onChange={() => undefined} placeholder="Pick a stored secret" />
                <Button size="sm" variant="ghost" icon="plus" className="secf-add">Store a new one</Button>
              </div>
            </div>
            <small>{width === 420 ? 'beside the picker: the button\'s padding hangs outside the fields at the right' : 'in a narrow dialog the button has a line of its own, and its padding hangs outside at the left'}</small>
          </div>
        ))}
      </div>
    ),
  },
  {
    title: 'Combobox and MultiSelect: their placeholders start at one x',
    render: () => (
      <div className="kit-it" style={{ display: 'flex', flexDirection: 'column', gap: 8, width: 280 }}>
        <Combobox aria-label="Model" value="" options={[{ value: 'large-1' }, { value: 'small-1' }]} onChange={() => undefined} placeholder="Pick a model" />
        <MultiSelect aria-label="Models" value={[]} options={[{ value: 'large-1' }, { value: 'small-1' }]} onChange={() => undefined} placeholder="Pick models" />
        <MultiSelect aria-label="Models picked" value={['large-1']} options={[{ value: 'large-1' }, { value: 'small-1' }]} onChange={() => undefined} placeholder="Add a model" />
        <small>a single select, a multi-select with nothing picked, and one with a chip: the placeholder is 10px in on the first two</small>
      </div>
    ),
  },
  {
    title: 'Tabs with counts: an exact one, and one that is at least that many',
    render: () => (
      <div className="kit-row">
        <It note="a page's tab takes a count, drawn faint after its label; a count that is the rows read so far of a longer list says so with a plus, and reads '50 or more'">
          <Tabs value="runs" style={{ height: 36, margin: 0 }} tabs={[
            { value: 'runs', label: 'Runs', href: '#/kit/controls', count: 50, atLeast: true },
            { value: 'suites', label: 'Suites', href: '#/kit/controls', count: 12 },
            { value: 'judges', label: 'Judges', href: '#/kit/controls', count: 0 },
          ]} />
        </It>
      </div>
    ),
  },
  {
    title: 'ButtonTabs with counts',
    render: () => (
      <div className="kit-row">
        <It note="tabs that switch a view in place take a count per tab, drawn as a page tab's is: faint after the label, in the tab's color on the picked tab, and no number for a zero (Feedback) or for a tab that gives none (Attributes)">
          <Parts />
        </It>
        <It note="a row narrower than its tabs, as on a phone, scrolls sideways: the tab cut at an edge fades from its own start, and the tab that is on is brought into view">
          <div style={{ display: 'flex', flexDirection: 'column', gap: 16, width: 250, maxWidth: '100%' }}>
            <Parts />
            <Tabs value="families" style={{ height: 36, margin: 0, overflowX: 'auto', scrollbarWidth: 'none' }} tabs={['Models', 'Vendors', 'Catalog', 'Families', 'Review'].map((l) => ({ value: l.toLowerCase(), label: l, href: '#/kit/controls' }))} />
          </div>
        </It>
      </div>
    ),
  },
  {
    title: 'Progress',
    render: () => (
      <div className="kit-row">
        {[{ done: 38, of: 100, note: 'a value of its max: 38 of 100 rows' }, { done: 0, of: 100, note: 'nothing yet: the track alone' }, { done: 100, of: 100, note: 'all of it' }].map((b) => (
          <It key={b.note} note={`${b.note}. A progressbar named by its label, neutral: a status beside it says how it goes.`}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 10, width: 260, maxWidth: '100%' }}>
              <Progress value={b.done} max={b.of} label="Rows done" />
              <span className="muted" style={{ fontSize: 12.5, whiteSpace: 'nowrap' }}>{count(b.done)} of {count(b.of)}</span>
            </div>
          </It>
        ))}
      </div>
    ),
  },
  { title: 'MoreMenu with a row that is off', render: () => <Menu /> },
  {
    title: 'Meter: a used share, grey, amber for a warning, red for failing',
    render: () => (
      <div className="kit-row">
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={0.42} label="support-bot quota used" />
          <small>42% used: grey</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={0.86} label="checkout-web quota used" tone="warn" ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>tone warn, with a tick where its alert fires</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={1.3} label="ci-bot quota used" text="130% used" tone="fail" ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>tone fail: past the limit the bar is full</small>
        </div>
        <div className="kit-it" style={{ width: 120 }}>
          <Meter value={0.6} label="fake-a monthly used" size="sm" />
          <small>size sm: 4px, for a table's cell</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={0.91} label="tenant-a cap used" mark={0.8} markTone="warn" ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>markTone warn past a mark at 80%: only the part past the mark is tinted</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={1.2} label="tenant-b cap used" text="120% used" mark={0.8} markTone="fail" ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>markTone fail: full, and red from the mark on</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={1.3} label="metered-op used" text="130% used" limit="7 calls" mark={0.8} markTone="fail" ticks={[{ at: 0.5, title: 'Alerts at 50% of the limit' }, { at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>limit, at 130%: the bar is all that was used, the limit a mark in it, and each tick is reached from 12px around it</small>
        </div>
        <div className="kit-it" style={{ width: 200 }}>
          <Meter value={1.03} label="fake-a monthly used" text="103% used" limit="$5.00" ticks={[{ at: 0.8, title: 'Alerts at 80% of the limit' }]} />
          <small>limit, at 103%: the mark sits just short of the end</small>
        </div>
      </div>
    ),
  },
];
