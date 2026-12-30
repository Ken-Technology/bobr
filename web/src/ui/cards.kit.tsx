// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's cards: Snippet, RadioCards, TemplateGrid, ChartCard and StatTile, each state once.
import { type ReactNode, useState } from 'react';
import { ApiError } from '../api/client';
import { count, delta, duration, money, NONE, percent, sig4 } from '../lib/format';
import { ChartCard } from './ChartCard';
import { axisText } from './charts/axis';
import { LineChart, type LineSeries } from './charts/LineChart';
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

type How = 'curl' | 'sdk' | 'agent';

function RadioRow() {
  const [how, setHow] = useState<How>('curl');
  return (
    <RadioCards<How>
      label="How do you call?"
      layout="row"
      value={how}
      onChange={setHow}
      options={[
        { value: 'curl', title: 'curl', hint: 'From a terminal.', icon: 'terminal' },
        { value: 'sdk', title: 'An SDK', hint: 'Python or TypeScript, with the client you already use.' },
        { value: 'agent', title: 'An agent', hint: 'Over MCP.', icon: 'bot', disabled: 'Connect an agent first.' },
      ]}
    />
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

// A small real chart: the card frames it, and the chart draws its own legend.
const DAYS = ['Dec 21', 'Dec 22', 'Dec 23', 'Dec 24', 'Dec 25', 'Dec 26', 'Dec 27'];
const COST: LineSeries[] = [
  { key: 'support.reply', label: 'support.reply', points: [152.1, 166.32, 148.86, 160.2, 168.48, 176.14, 170.28] },
  { key: 'support.classify', label: 'support.classify', points: [32.04, 34.56, 31.14, 33.3, 34.2, 36.1, 35.1] },
  { key: '_other', label: 'Others', points: [14.2, 15.1, 13.8, 14.9, 15.6, 16.2, 15.9], tone: 'other' },
];
function Plot({ label }: { label: string }) {
  return <LineChart series={COST} buckets={DAYS} format={money} axis={(v) => axisText(v, 'usd')} label={label} height={186} />;
}

function Charts() {
  const [said, setSaid] = useState('');
  return (
    <>
      <div className="cgrid">
        <ChartCard title="Cost" subtitle="By operation, last 7 days" total={money(1444.1)} totalHref="#/kit/cards" onExpand={() => setSaid('Expanded Cost')}>
          <Plot label="Cost by operation" />
        </ChartCard>
        <ChartCard title="Spend against the limit" subtitle="Alerts at 50%, 80% and 100% of the limit, and blocks calls from tenant-a at the limit" total={money(96.4)}>
          <div style={{ height: 40 }} />
        </ChartCard>
        <ChartCard title="Cost, with an action" subtitle="A link expands this one" total={money(1444.1)} expandHref="#/kit/cards"
          actions={<Button size="xs" variant="ghost" onClick={() => setSaid('Removed Cost')}>Remove</Button>}>
          <Plot label="Cost by operation, with an action" />
        </ChartCard>
        <ChartCard title="Latency p95" subtitle="Loading" loading onExpand={() => undefined}>{null}</ChartCard>
        <ChartCard title="Fallback rate" subtitle="A failed request" error={new ApiError(429, 'too_many', 'Too many queries at once. Try again in a second.')}
          onRetry={() => setSaid('Tried Fallback rate again')}>
          {null}
        </ChartCard>
        <ChartCard title="Tokens" subtitle="Nothing to draw"
          empty={<EmptyState className="sm" icon="chart" title="No calls in this range">Send a call and its tokens chart here.</EmptyState>}>
          {null}
        </ChartCard>
        <ChartCard title="No subtitle, no total, no expand"><Plot label="Cost by operation, bare" /></ChartCard>
        <ChartCard title="Cost" subtitle="A card that spans both columns" span={2} total={money(1444.1)} onExpand={() => setSaid('Expanded Cost, wide')}>
          <Plot label="Cost by operation, wide" />
        </ChartCard>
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
  {
    title: 'Snippet shown once: the chip beside the copy button, and the key marked in amber',
    render: () => <Snippet label="Send a call with the new key" once="key" tabs={[
      { value: 'curl', label: 'curl', code: CURL },
      { value: 'python', label: 'Python', code: PYTHON, filename: 'quickstart.py' },
    ]} values={{ ...VALUES, key: 'bobr_sk_example_key' }} />,
  },
  { title: 'RadioCards: picked with its fields, plain, off with its reason', render: () => <Radios /> },
  { title: 'RadioCards in a row: equal widths at desktop width, stacked on a phone', render: () => <RadioRow /> },
  { title: 'TemplateGrid with from scratch', render: () => <Templates /> },
  {
    title: 'TemplateGrid: a template that leaves the page ends in an arrow, one that cannot be used says why, and a scratch card with a second line and its own icon',
    render: () => (
      <TemplateGrid
        label="Start from a template"
        templates={[
          { key: 'chat', title: 'Chat reply', hint: 'Answers a person in a few sentences.', icon: 'prompt' },
          { key: 'budget', title: 'A budget near its limit', hint: 'Set on the budget itself. Opens Spend, Budgets', icon: 'budget', leaves: true },
          { key: 'judge', title: 'Judge', hint: 'Scores an answer from 1 to 5.', icon: 'check', disabled: true, reason: 'No model of this project lists the type evaluation.' },
        ]}
        onPick={() => undefined}
        scratch={{ label: 'Empty operation', hint: 'Every field as bobr starts it.', icon: 'ops', onPick: () => undefined }}
      />
    ),
  },
  {
    title: 'TemplateGrid alone',
    render: () => <TemplateGrid label="Start from a template" templates={[{ key: 'chat', title: 'Chat reply', hint: 'Answers a person in a few sentences.', icon: 'prompt' }, { key: 'classify', title: 'Classifier', hint: 'Picks one label, with no thinking and a cache.', icon: 'label' }]} onPick={() => undefined} />,
  },
  { title: 'ChartCard: a chart with its total, actions, loading, failed, empty, bare, spanning', render: () => <Charts /> },
  {
    title: 'StatTile: a link, good, bad, a second line, plain, nothing to show, loading',
    render: () => (
      <div className="tiles">
        <StatTile label="Spend" value={money(512.4)} delta={{ text: delta(-0.04) }} hint={`vs ${money(533.75)}`} href="#/kit/cards" />
        <StatTile label="p95 latency" value={duration(4200)} delta={{ text: duration(-300), tone: 'ok' }} hint={`vs ${duration(4500)}`} href="#/kit/cards" />
        <StatTile label="Error rate" value={percent(0.018)} delta={{ text: `${sig4(0.6, true)} pt`, tone: 'fail' }} hint={`vs ${percent(0.012)}`} href="#/kit/cards" />
        <StatTile label="Error rate" value={percent(0.025)} delta={{ text: `${sig4(-0.1, true)} pt`, tone: 'ok' }} hint={`vs ${percent(0.026)}`} note="96 calls with a failed attempt" href="#/kit/cards" />
        <StatTile label="Calls" value={count(3902)} delta={{ text: delta(0.061), tone: 'neutral' }} hint={`vs ${count(3678)}`} />
        <StatTile label="Cache savings" value={NONE} hint="No cached answers yet" />
        <StatTile label="Savings" value={money(-12.4)} tone="fail" hint="A value in its own tone: the batch cost more" />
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
    title: 'StatTile: the note beside the change, on one line with a dot between them',
    render: () => (
      <div className="tiles">
        <StatTile label="Calls" value={count(12580)} delta={{ text: delta(-0.035), tone: 'neutral' }} note={`${count(13040)} before`} noteTitle="Compared with the 7 days before" noteBeside href="#/kit/cards" />
        <StatTile label="Cost" value={money(751.42)} delta={{ text: delta(-0.133), tone: 'neutral' }} note={`${money(866.83)} before`} noteTitle="Compared with the 7 days before" noteBeside href="#/kit/cards" />
        <StatTile label="Error rate" value={percent(0.023)} delta={{ text: delta(-0.107), tone: 'neutral' }} note={`${percent(0.026)} before`} noteTitle="Compared with the 7 days before" noteBeside href="#/kit/cards" />
        <StatTile label="Latency p95" value={duration(4200)} note={`${duration(4200)} before`} noteBeside />
      </div>
    ),
  },
  {
    title: 'ChartCard: a caption under the chart, with the chart\'s own legend',
    render: () => (
      <div className="cgrid">
        <ChartCard title="Cost" subtitle="By operation, last 7 days" total={money(1444.1)} caption={<span>Each day is the cost of the calls that ended on it, in UTC.</span>}>
          <Plot label="Cost by operation, with a caption" />
        </ChartCard>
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
