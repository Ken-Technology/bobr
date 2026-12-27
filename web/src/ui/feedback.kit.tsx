// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's feedback parts: Toast, CommandPalette and Checklist, each state once.
// #/kit/feedback?open=sheet opens the sheet under a toast, and ?open=palette the palette.
import { type ReactNode, useEffect, useState } from 'react';
import { money } from '../lib/format';
import { Checklist, type ChecklistStep } from './Checklist';
import { CommandPalette, type PaletteGroup } from './CommandPalette';
import { Section } from './form';
import { Button, Field } from './kit';
import { Sheet } from './Sheet';
import { dismissToast, Toast, toast } from './Toast';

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
    // A hint longer than the row has room for: the name keeps its half.
    { key: 'b2', label: 'quota.tenant.fake-a', href: '#/kit/feedback', hint: `${money(120)} of ${money(500)}, blocks calls past the cap and starts over on the first of the month`, icon: 'budget', mono: true },
  ] },
];

function Palette({ name, groups, button, empty }: { name: string; groups: PaletteGroup[]; button: string; empty?: string }) {
  const [open, setOpen] = useState(() => wants(name));
  const [picked, setPicked] = useState('');
  return (
    <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
      <Button onClick={() => setOpen(true)}>{button}</Button>
      <span className="muted" role="status" style={{ fontSize: 13 }}>{picked}</span>
      <CommandPalette open={open} onClose={() => setOpen(false)} groups={groups} placeholder="Search pages, operations, models..." empty={empty}
        onPick={(item) => {
          setPicked(`Picked ${item.label}`);
          setOpen(false);
        }} />
    </div>
  );
}

const STEPS: ChecklistStep[] = [
  { key: 'vendor', title: 'Add a vendor key', hint: 'Paste a key from a model vendor.', done: true, fact: '3 vendors', href: '#/kit/feedback' },
  { key: 'model', title: 'Add a model', hint: 'Pick models and their vendors.', done: true, fact: '12 models', href: '#/kit/feedback' },
  { key: 'call', title: 'Send your first call', hint: 'Copy a snippet, watch the call arrive.', done: true, fact: '3,902 calls', href: '#/kit/feedback' },
  { key: 'agent', title: 'Connect an agent', hint: 'Give an agent its own key and quota.', done: true, fact: '2 agents', href: '#/kit/feedback' },
  { key: 'budget', title: 'Set a budget', hint: 'Cap what an agent or a tenant may spend.', done: true, fact: '3 budgets', href: '#/kit/feedback' },
  { key: 'eval', title: 'Run your first eval', hint: 'Score answers before a model change.', done: false, href: '#/kit/feedback' },
];
// upTo is the steps with the first n done.
const upTo = (n: number, steps = STEPS): ChecklistStep[] => steps.map((s, i) => ({ ...s, done: i < n }));
// Twelve steps, and names with no place to break: the head wraps and a name is cut inside its card.
const MANY: ChecklistStep[] = [...STEPS, ...STEPS].map((s, i) => ({
  ...s,
  key: `${s.key}-${i}`,
  done: i < 9,
  title: i === 2 || i === 10 ? `support.reply.classify.escalate.billing.refund.${s.key}` : s.title,
}));
const hide = () => toast({ message: 'Hid Get started. Bring it back from Settings.', action: { label: 'Undo', run: nothing } });

// OverSheet opens a sheet with a footer and shows a toast that waits: the toasts sit over the footer.
function OverSheet() {
  const [open, setOpen] = useState(() => wants('sheet'));
  useEffect(() => {
    if (!open) return;
    const id = toast({ message: 'Edited 2 alerts. One entry in history.', action: { label: 'Undo all 2', run: nothing } });
    return () => dismissToast(id);
  }, [open]);
  return (
    <>
      <Button onClick={() => setOpen(true)}>Open a sheet under a toast</Button>
      {open && (
        <Sheet title="New alert" onClose={() => setOpen(false)} primary={<Button variant="primary">Create alert</Button>}
          footer={<span role="alert" style={{ color: 'var(--red)', fontSize: 13 }}>Give the alert a name. A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore.</span>}>
          <Section title="Alert" hint="What it watches.">
            <Field label="Name"><input className="input" /></Field>
          </Section>
        </Sheet>
      )}
    </>
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'Toast: done, with an action, with a link before the action, something failed',
    render: () => (
      <div className="toasts static">
        <Toast message="Created the alert cost-spike." onDismiss={nothing} />
        <Toast message="Moved 5 operations to small-1." action={{ label: 'Undo', run: nothing }} onDismiss={nothing} />
        <Toast message="Dismissed the item." link={{ label: 'Review switch', href: '#/kit/feedback' }} action={{ label: 'Undo', run: nothing }} onDismiss={nothing} />
        <Toast tone="fail" message="The key was not revoked: the server answered 409." onDismiss={nothing} />
      </div>
    ),
  },
  {
    title: 'Toast, how it is worded: one full sentence, the verb first, a period at the end, the object named',
    render: () => (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10, fontSize: 13 }}>
        <div className="toasts static">
          <Toast message="Saved the view failed-traces." onDismiss={nothing} />
          <Toast message="Deleted the view failed-traces." onDismiss={nothing} />
          <Toast message="Copied the project name." onDismiss={nothing} />
        </div>
        <span className="muted">Never the noun first ("View saved") and never without the period. A failure is a full sentence too, and says what did not happen.</span>
      </div>
    ),
  },
  {
    title: 'Toast, live: a plain one leaves after 4 seconds; one with an action, a failure and a line to read wait',
    render: () => (
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8 }}>
        <Button onClick={() => toast('Created the alert cost-spike.')}>Show one</Button>
        <Button onClick={() => toast({ message: 'Moved 5 operations to small-1.', action: { label: 'Undo', run: () => toast('Undid 5 changes.') } })}>Show one with Undo</Button>
        <Button onClick={() => toast({ message: 'The key was not revoked: the server answered 409.', tone: 'fail' })}>Show a failure</Button>
        <Button onClick={() => toast({ message: 'Operation support.reply is now called support.answer.', wait: true })}>Show a line to read</Button>
        <span className="muted" style={{ fontSize: 13 }}>F6 moves the focus to the newest toast and back. Escape dismisses the toast the focus is in. One that waits leaves with its screen.</span>
      </div>
    ),
  },
  {
    title: 'Toast over a sheet: the toasts sit over the footer, never on its error line or its buttons',
    render: () => <OverSheet />,
  },
  { title: 'CommandPalette: groups, a hint per row, a group still loading', render: () => <Palette name="palette" groups={GROUPS} button="Open the palette" /> },
  {
    title: 'CommandPalette: nothing to find yet, and a sentence of its own once a text matches nothing',
    render: () => <Palette name="palette-none" groups={[]} button="Open it with nothing to find" empty="Nothing matches. No page is listed here yet." />,
  },
  { title: 'Checklist: one grid of step cards, one done, the next step filled', render: () => <Checklist title="Get started" steps={upTo(1, STEPS.slice(0, 3))} onDismiss={hide} /> },
  { title: 'Checklist: a new project, the first of six steps filled', render: () => <Checklist title="Get started" steps={upTo(0)} onDismiss={hide} /> },
  {
    title: 'Checklist, folded, for a project that has calls: done steps as fact chips, the next step one filled button, a later step an outline chip',
    render: () => <Checklist folded title="Get started" steps={upTo(2, STEPS.slice(0, 4))} onDismiss={hide} />,
  },
  { title: 'Checklist, folded: one step left', render: () => <Checklist folded title="Get started" steps={upTo(5)} onDismiss={hide} /> },
  {
    title: 'Checklist: steps that are buttons, and one more line that says what a press does',
    render: () => (
      <Checklist title="Get started" onStep={(key) => toast(`Pressed the step ${key}.`)}
        steps={upTo(0, STEPS.slice(0, 3)).map((s, i) => ({ ...s, href: undefined, action: i === 0 ? 'Add a vendor' : undefined }))} />
    ),
  },
  { title: 'Checklist: twelve steps, a name with no break point', render: () => <Checklist title="Get started" steps={MANY} onDismiss={hide} /> },
  { title: 'Checklist, folded: twelve steps', render: () => <Checklist folded title="Get started" steps={MANY} onDismiss={hide} /> },
  { title: 'Checklist: every step done', render: () => <Checklist title="Get started" steps={upTo(6)} /> },
];
