// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's feedback parts: Toast, CommandPalette and Checklist, each state once.
import { type ReactNode, useState } from 'react';
import { money } from '../lib/format';
import { Checklist, type ChecklistStep } from './Checklist';
import { CommandPalette, type PaletteGroup } from './CommandPalette';
import { Button } from './kit';
import { Toast, toast } from './Toast';

const nothing = () => undefined;

// wants says the page's address asks for an overlay to be open: #/kit/feedback?open=palette.
const wants = (name: string) => new URLSearchParams(location.hash.split('?')[1] ?? '').get('open') === name;

const GROUPS: PaletteGroup[] = [
  { key: 'recent', label: 'Recently viewed', items: [
    { key: 'r1', label: 'support.reply', href: '#/kit/feedback', hint: 'Operation', icon: 'ops', mono: true },
    { key: 'r2', label: 'support-bot', href: '#/kit/feedback', hint: 'Agent', icon: 'bot', mono: true },
  ] },
  { key: 'pages', label: 'Pages', items: [
    { key: 'p1', label: 'Models', href: '#/kit/feedback', icon: 'model' },
    { key: 'p2', label: 'Vendors', href: '#/kit/feedback', icon: 'vendor' },
  ] },
  { key: 'operations', label: 'Operations', loading: true, items: [
    { key: 'o1', label: 'support.classify', href: '#/kit/feedback', hint: 'small-1', icon: 'ops', mono: true },
    { key: 'o2', label: 'support.draft', href: '#/kit/feedback', hint: 'small-1', icon: 'ops', mono: true },
  ] },
  { key: 'budgets', label: 'Budgets', items: [
    { key: 'b1', label: 'quota.caller.support-bot', href: '#/kit/feedback', hint: `${money(4075.26)} of ${money(5000)}`, icon: 'budget', mono: true },
  ] },
];

function Palette({ name, groups, button }: { name: string; groups: PaletteGroup[]; button: string }) {
  const [open, setOpen] = useState(() => wants(name));
  const [picked, setPicked] = useState('');
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
      <Button onClick={() => setOpen(true)}>{button}</Button>
      <span className="muted" role="status" style={{ fontSize: 13 }}>{picked}</span>
      <CommandPalette open={open} onClose={() => setOpen(false)} groups={groups} placeholder="Search pages, operations, models..."
        onPick={(item) => {
          setPicked(`Picked ${item.label}`);
          setOpen(false);
        }} />
    </div>
  );
}

const STEPS: ChecklistStep[] = [
  { key: 'vendor', title: 'Add a vendor key', hint: 'Connect a model vendor with its key.', done: true, fact: '3 vendors', href: '#/kit/feedback' },
  { key: 'model', title: 'Add a model', hint: 'Pick models from the catalog and say which vendors serve them.', done: true, fact: '12 models', href: '#/kit/feedback' },
  { key: 'call', title: 'Send your first call', hint: 'Copy a snippet and watch the call arrive.', done: true, fact: '3,902 calls', href: '#/kit/feedback' },
  { key: 'agent', title: 'Connect an agent', hint: 'Give a coding agent a key and the MCP server.', done: true, fact: '2 agents', href: '#/kit/feedback' },
  { key: 'budget', title: 'Set a budget', hint: 'Cap what an agent, an operation or a tenant may spend, and choose whether the cap blocks.', done: false, href: '#/kit/feedback' },
  { key: 'eval', title: 'Run your first eval', hint: 'Score a model on a dataset before you route to it.', done: false, href: '#/kit/feedback' },
];
const NEW: ChecklistStep[] = STEPS.slice(0, 3).map((s) => ({ ...s, done: false, fact: undefined, href: undefined }));

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Toast: done, with an action, something failed',
    render: () => (
      <div className="toasts static">
        <Toast message="Alert created" onDismiss={nothing} />
        <Toast message="5 operations now use small-1" action={{ label: 'Undo', run: nothing }} onDismiss={nothing} />
        <Toast tone="fail" message="The key was not revoked: the server answered 409." onDismiss={nothing} />
      </div>
    ),
  },
  {
    title: 'Toast, live: a plain one leaves after 4 seconds, the others wait',
    render: () => (
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
        <Button onClick={() => toast('Alert created')}>Show one</Button>
        <Button onClick={() => toast({ message: '5 operations now use small-1', action: { label: 'Undo', run: () => toast('Undone') } })}>Show one with Undo</Button>
        <Button onClick={() => toast({ message: 'The key was not revoked: the server answered 409.', tone: 'fail' })}>Show a failure</Button>
      </div>
    ),
  },
  { title: 'CommandPalette: groups, a hint per row, a group still loading', render: () => <Palette name="palette" groups={GROUPS} button="Open the palette" /> },
  { title: 'CommandPalette: nothing matches', render: () => <Palette name="palette-none" groups={[]} button="Open it with nothing to find" /> },
  { title: 'Checklist: four of six done, the next step filled', render: () => <Checklist title="Get started" steps={STEPS} onDismiss={() => toast('Get started is hidden')} /> },
  {
    title: 'Checklist: a new project, steps that are buttons, an action line',
    render: () => <Checklist title="Get started" steps={NEW.map((s, i) => (i === 0 ? { ...s, action: 'Add a vendor' } : s))} onStep={(key) => toast(`Step ${key} pressed`)} />,
  },
  { title: 'Checklist: every step done', render: () => <Checklist title="Get started" steps={STEPS.map((s) => ({ ...s, done: true, fact: s.fact ?? '1 so far' }))} /> },
];
