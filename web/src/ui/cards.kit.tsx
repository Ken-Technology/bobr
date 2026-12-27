// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's cards: Snippet, RadioCards, TemplateGrid, ChartCard and StatTile, each state once.
import { type ReactNode, useState } from 'react';
import { ApiError } from '../api/client';
import { count, delta, duration, money, NONE, percent, sig4 } from '../lib/format';
import { ChartCard } from './ChartCard';
import { Button, EmptyState, Field } from './kit';
import { RadioCards } from './RadioCards';
import { Snippet } from './Snippet';
import { StatTile } from './StatTile';
import { TemplateGrid } from './TemplateGrid';

const CURL = [
  'curl {{base_url}}/v1/chat/completions \\',
  '  -H "Authorization: Bearer {{key}}" \\',
  '  -H "X-Bobr-Operation: {{operation}}" \\',
  '  -d \'{"messages":[{"role":"user","content":"Say hello."}]}\'',
].join('\n');
const PYTHON = [
  'from openai import OpenAI',
  '',
  'client = OpenAI(base_url="{{base_url}}/v1", api_key="{{key}}")',
  'reply = client.chat.completions.create(',
  '    model="{{model}}",',
  '    messages=[{"role": "user", "content": "Say hello."}],',
  ')',
].join('\n');
const NODE = [
  'import OpenAI from "openai";',
  '',
  'const client = new OpenAI({ baseURL: "{{base_url}}/v1", apiKey: "{{key}}" });',
  'const reply = await client.chat.completions.create({ model: "{{model}}", messages: [{ role: "user", content: "Say hello." }] });',
].join('\n');
const VALUES = { base_url: 'http://127.0.0.1:8080', key: 'BOBR_KEY', operation: 'support.reply', model: 'large-1' };

// An address with a last part that has no place to break: no space, no slash, no hyphen.
const LONG = 'https://example.com/hooks/bobr_alerts_for_a_team_with_a_long_name_in_production_and_every_alert_there_is';

type Kind = 'webhook' | 'slack' | 'email';

function Radios() {
  const [kind, setKind] = useState<Kind | undefined>('webhook');
  return (
    <div style={{ maxWidth: 520 }}>
      <RadioCards<Kind>
        label="Where to send it"
        value={kind}
        onChange={setKind}
        options={[
          { value: 'webhook', title: 'Webhook', hint: 'Posts each alert to a URL of yours.', icon: 'bell',
            body: <Field label="URL"><input className="input mono" defaultValue="https://example.com/hooks/bobr" /></Field> },
          { value: 'slack', title: 'Slack', hint: 'A message in one channel.',
            body: <Field label="Channel"><input className="input" defaultValue="#ai-alerts" /></Field> },
          { value: 'email', title: 'Email', disabled: 'An admin has to set a mail server first.' },
        ]}
      />
    </div>
  );
}

function Templates() {
  const [picked, setPicked] = useState('nothing yet');
  return (
    <>
      <TemplateGrid
        label="Start from a template"
        templates={[
          { key: 'chat', title: 'Chat reply', hint: 'Answers a person in a few sentences.', icon: 'prompt' },
          { key: 'classify', title: 'Classifier', hint: 'Picks one label, with no thinking and a cache.', icon: 'label' },
          { key: 'extract', title: 'Extraction', hint: 'Pulls fields out of a document.', icon: 'table' },
          { key: 'embed', title: 'Embedding', hint: 'Turns text into a vector for search.' },
        ]}
        onPick={setPicked}
        scratch={{ label: 'Empty operation', onPick: () => setPicked('an empty operation') }}
      />
      <p className="muted" role="status" style={{ margin: '10px 0 0', fontSize: 13 }}>Picked: {picked}</p>
    </>
  );
}

// A stand-in plot in the text color: the real ones are the chart kit's.
function Plot() {
  return (
    <svg viewBox="0 0 400 150" preserveAspectRatio="none" style={{ display: 'block', width: '100%', height: 150, color: 'var(--text-2)' }} aria-hidden="true">
      <polyline points="0,120 60,96 120,104 180,60 240,72 300,34 360,48 400,22" fill="none" stroke="currentColor" strokeWidth="2" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function Charts() {
  const [said, setSaid] = useState('');
  return (
    <>
      <div className="cgrid">
        <ChartCard title="Cost" subtitle="By operation, last 7 days" onExpand={() => setSaid('Expanded Cost')}
          legend={<><span>support.reply</span><span>support.classify</span><span>Others</span></>}>
          <Plot />
        </ChartCard>
        <ChartCard title="Error rate" subtitle="A link expands this one" expandHref="#/kit/cards"
          actions={<Button size="xs" variant="ghost" onClick={() => setSaid('Removed Error rate')}>Remove</Button>}>
          <Plot />
        </ChartCard>
        <ChartCard title="Latency p95" subtitle="Loading" loading onExpand={() => undefined}><Plot /></ChartCard>
        <ChartCard title="Fallback rate" subtitle="A failed request" error={new ApiError(429, 'too_many', 'Too many queries at once. Try again in a second.')}
          onRetry={() => setSaid('Tried Fallback rate again')}>
          <Plot />
        </ChartCard>
        <ChartCard title="Tokens" subtitle="Nothing to draw"
          empty={<EmptyState className="sm" icon="chart" title="No calls in this range">Send a call and its tokens chart here.</EmptyState>}>
          <Plot />
        </ChartCard>
        <ChartCard title="No subtitle, no expand"><Plot /></ChartCard>
        <ChartCard title="Calls" subtitle="A card that spans both columns" span={2} onExpand={() => setSaid('Expanded Calls')}><Plot /></ChartCard>
      </div>
      <p className="muted" role="status" style={{ margin: '10px 0 0', fontSize: 13 }}>{said}</p>
    </>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Snippet with a tab per language, values filled in',
    render: () => <Snippet label="Send your first call" tabs={[
      { value: 'curl', label: 'curl', code: CURL },
      { value: 'python', label: 'Python', code: PYTHON, filename: 'quickstart.py' },
      { value: 'node', label: 'TypeScript', code: NODE, filename: 'quickstart.ts' },
    ]} values={VALUES} />,
  },
  {
    title: 'Snippet whose file name does not fit beside its tabs on a phone',
    render: () => <Snippet label="Send a call from a script" value="python" tabs={[
      { value: 'curl', label: 'curl', code: CURL },
      { value: 'python', label: 'Python', code: PYTHON, filename: 'examples/quickstart/send_first_call.py' },
      { value: 'node', label: 'TypeScript', code: NODE, filename: 'examples/quickstart/send_first_call.ts' },
    ]} values={VALUES} />,
  },
  {
    title: 'Snippet with one file, one value not filled in',
    render: () => <Snippet label="MCP config" tabs={[{ value: 'mcp', label: 'Any MCP client', filename: '.mcp.json', code: '{ "url": "{{base_url}}/mcp", "key": "{{secret}}" }' }]} values={VALUES} />,
  },
  { title: 'RadioCards: picked with its fields, plain, off with its reason', render: () => <Radios /> },
  { title: 'TemplateGrid with from scratch', render: () => <Templates /> },
  {
    title: 'TemplateGrid alone',
    render: () => <TemplateGrid label="Start from a template" templates={[{ key: 'chat', title: 'Chat reply', hint: 'Answers a person in a few sentences.', icon: 'prompt' }, { key: 'classify', title: 'Classifier', hint: 'Picks one label, with no thinking and a cache.', icon: 'label' }]} onPick={() => undefined} />,
  },
  { title: 'ChartCard: plot and legend, actions, loading, failed, empty, bare, spanning', render: () => <Charts /> },
  {
    title: 'StatTile: a link, good, bad, plain, nothing to show, loading',
    render: () => (
      <div className="tiles">
        <StatTile label="Spend" value={money(512.4)} delta={{ text: delta(-0.04) }} hint={`vs ${money(533.75)}`} href="#/kit/cards" />
        <StatTile label="p95 latency" value={duration(4200)} delta={{ text: duration(-300), tone: 'ok' }} hint={`vs ${duration(4500)}`} href="#/kit/cards" />
        <StatTile label="Error rate" value={percent(0.018)} delta={{ text: `${sig4(0.6, true)} pt`, tone: 'fail' }} hint={`vs ${percent(0.012)}`} href="#/kit/cards" />
        <StatTile label="Calls" value={count(3902)} delta={{ text: delta(0.061), tone: 'neutral' }} hint={`vs ${count(3678)}`} />
        <StatTile label="Cache savings" value={NONE} hint="No cached answers yet" />
        <StatTile label="Tokens" value="" loading />
      </div>
    ),
  },
  {
    title: 'StatTile: long numbers, drawn smaller before they wrap, and a line under them that wraps',
    render: () => (
      <div className="tiles">
        <StatTile label="Tokens" value={count(12345678901)} delta={{ text: delta(0.084) }} hint={`vs ${count(11388999000)}`} href="#/kit/cards" />
        <StatTile label="Spend" value={money(1234567.89)} delta={{ text: delta(0.124), tone: 'fail' }} hint={`vs ${money(1098312.07)}`} />
        <StatTile label="Time in calls" value={`${count(1234567)} ms`} hint="No calls in the week before to compare with" />
        <StatTile label="Calls" value={count(3902)} delta={{ text: delta(0.061), tone: 'neutral' }} hint={`vs ${count(3678)}`} />
      </div>
    ),
  },
  {
    title: 'RadioCards and TemplateGrid: a word longer than the card breaks inside it',
    render: () => (
      <div style={{ display: 'grid', gap: 14 }}>
        <div style={{ maxWidth: 520 }}>
          <RadioCards
            label="Where to send it, a long address"
            value="webhook"
            onChange={() => undefined}
            options={[{ value: 'webhook', title: 'Webhook', icon: 'bell', hint: `Posts each alert to ${LONG}.` }]}
          />
        </div>
        <TemplateGrid label="Start from a template" templates={[{ key: 'long', title: LONG.slice(8), hint: `Reads ${LONG}.`, icon: 'prompt' }]}
          onPick={() => undefined} scratch={{ label: 'Empty operation', onPick: () => undefined }} />
      </div>
    ),
  },
];
