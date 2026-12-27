// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "controls": the button in its variants, a button that is a link, the pill's tones, a note
// line, the switch in its two sizes, a More menu with a row that is off and the meter. Each entry shows every state once.
import { type ReactNode, useState } from 'react';
import { Button, Icon, Pill, Segmented } from './kit';
import { Meter } from './Meter';
import { MoreMenu } from './MoreMenu';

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
    title: 'Note line: one sentence beside a step\'s fields, and a warning',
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
      </div>
    ),
  },
  { title: 'Segmented: the default and the small size', render: () => <Switches /> },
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
      </div>
    ),
  },
];
