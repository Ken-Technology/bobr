// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Checklist, type ChecklistStep, StepCard } from './Checklist';

const STEPS: ChecklistStep[] = [
  { key: 'vendor', title: 'Add a vendor key', hint: 'Connect a vendor with its key.', done: true, fact: '3 vendors', href: '#/vendors' },
  { key: 'model', title: 'Add a model', hint: 'Pick models from the catalog.', done: false, href: '#/models', action: 'Open the catalog' },
  { key: 'call', title: 'Send your first call', hint: 'Copy a snippet and watch the call arrive.', done: false },
];
const card = (title: string) => screen.getByText(title).closest('.stepc') as HTMLElement;

describe('Checklist', () => {
  it('is a region named by its title, with a segment per step and how many are done', () => {
    render(<Checklist title="Get started" steps={STEPS} />);
    const row = screen.getByRole('region', { name: 'Get started' });
    expect(within(row).getByRole('heading', { name: 'Get started' })).toBeTruthy();
    expect(within(row).getByText('1 of 3 done')).toBeTruthy();
    expect([...row.querySelectorAll('.cl-segs i')].map((i) => i.className)).toEqual(['on', '', '']);
    expect(within(row).getAllByRole('listitem')).toHaveLength(3);
    expect(within(row).queryByRole('button', { name: 'Dismiss' })).toBeNull();
  });

  it('draws every step in one grid, in the order given: done, next and still to do', () => {
    render(<Checklist title="Get started" steps={STEPS} />);
    const lists = screen.getAllByRole('list');
    expect(lists).toHaveLength(1);
    expect(lists[0].className).toBe('cl-steps');
    expect(document.querySelector('.cl-done')).toBeNull();
    expect([...lists[0].querySelectorAll(':scope > li > .stepc')].map((c) => c.className)).toEqual(['stepc done', 'stepc next', 'stepc']);
    expect([...lists[0].querySelectorAll('b')].map((b) => b.textContent)).toEqual(['Add a vendor key', 'Add a model', 'Send your first call']);
    expect(document.querySelector('.cl')!.className).toBe('cl');
  });

  it('folds to one row for a project that has calls: the same steps, the block marked fold', () => {
    render(<Checklist title="Get started" steps={STEPS} folded />);
    const row = screen.getByRole('region', { name: 'Get started' });
    expect(row.className).toBe('cl fold');
    expect([...row.querySelectorAll('.cl-steps > li > .stepc')].map((c) => c.className)).toEqual(['stepc done', 'stepc next', 'stepc']);
    // A done chip is still a link, named for a screen reader by its step and its fact.
    const done = screen.getByRole('link', { name: /Add a vendor key/ });
    expect(done.textContent).toBe('Step 1Add a vendor key3 vendors');
    expect(within(done).getByRole('img', { name: 'Done' })).toBeTruthy();
    // The next step keeps its sentence and its name, which the sheet draws as the one filled button.
    const next = screen.getByRole('link', { name: /Add a model/ });
    expect(next.className).toBe('stepc next');
    expect(within(next).getByText('Pick models from the catalog.')).toBeTruthy();
    expect(within(row).getByText('1 of 3 done')).toBeTruthy();
  });

  it('holds a name too long for its card whole in its title', () => {
    render(<Checklist title="Get started" steps={[{ ...STEPS[1], title: 'support.reply.classify.escalate.billing.refund' }]} />);
    expect(screen.getByText('support.reply.classify.escalate.billing.refund').getAttribute('title')).toBe('support.reply.classify.escalate.billing.refund');
  });

  it('shows a done step with its check and its fact, not its hint', () => {
    render(<Checklist title="Get started" steps={STEPS} />);
    const done = card('Add a vendor key');
    expect(done.className).toBe('stepc done');
    expect(done.tagName).toBe('A');
    expect(done.getAttribute('href')).toBe('#/vendors');
    expect(within(done).getByRole('img', { name: 'Done' })).toBeTruthy();
    expect(within(done).getByText('Step 1')).toBeTruthy();
    expect(within(done).getByText('3 vendors')).toBeTruthy();
    expect(within(done).queryByText('Connect a vendor with its key.')).toBeNull();
    expect(done.querySelector('.go')).toBeNull();
  });

  it('fills the first step that is not done, and only that one', () => {
    render(<Checklist title="Get started" steps={STEPS} />);
    const next = card('Add a model');
    expect(next.className).toBe('stepc next');
    expect(within(next).getByText('Next')).toBeTruthy();
    expect(next.querySelector('.num')!.textContent).toBe('2');
    expect(within(next).getByText('Pick models from the catalog.')).toBeTruthy();
    expect(next.querySelector('.stepc-a')!.textContent).toBe('Open the catalog');
    expect(next.querySelector('.go')).toBeTruthy();
    const later = card('Send your first call');
    expect(later.className).toBe('stepc');
    expect(within(later).getByText('Step 3')).toBeTruthy();
    // With no address and nobody to tell, a step is text: no arrow, nothing to press.
    expect(later.tagName).toBe('DIV');
    expect(later.querySelector('.go')).toBeNull();
    expect(later.querySelector('.stepc-a')).toBeNull();
  });

  it('keeps each step its own number when a later step is done before an earlier one', () => {
    render(<Checklist title="Get started" steps={[STEPS[1], STEPS[0], STEPS[2]]} />);
    expect(within(card('Add a vendor key')).getByText('Step 2')).toBeTruthy();
    expect(card('Add a model').querySelector('.num')!.textContent).toBe('1');
    expect(card('Add a model').className).toBe('stepc next');
    expect(card('Send your first call').querySelector('.num')!.textContent).toBe('3');
  });

  it('tells its caller which step was pressed: a link, or a button when the step has no address', async () => {
    const onStep = vi.fn();
    const user = userEvent.setup();
    render(<Checklist title="Get started" steps={STEPS} onStep={onStep} />);
    await user.click(screen.getByRole('button', { name: /Send your first call/ }));
    expect(onStep).toHaveBeenLastCalledWith('call');
    await user.click(screen.getByRole('link', { name: /Add a model/ }));
    expect(onStep).toHaveBeenLastCalledWith('model');
    expect(card('Send your first call').querySelector('.go')).toBeTruthy();
  });

  it('offers Dismiss only when its caller can dismiss it', async () => {
    const onDismiss = vi.fn();
    const user = userEvent.setup();
    render(<Checklist title="Get started" steps={STEPS} onDismiss={onDismiss} />);
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('holds its title, its progress and Dismiss in the head, with nothing between them that takes a gap', () => {
    render(<Checklist title="Get started" steps={STEPS} onDismiss={() => undefined} />);
    const head = document.querySelector('.cl-h')!;
    expect([...head.children].map((c) => c.tagName)).toEqual(['svg', 'H2', 'SPAN', 'BUTTON']);
    expect(head.children[0].getAttribute('aria-hidden')).toBe('true');
    expect(head.children[2].className).toBe('cl-prog');
  });

  it('fills no card when every step is done, and a done step with no fact keeps its hint', () => {
    render(<Checklist title="Get started" steps={STEPS.map((s) => ({ ...s, done: true }))} />);
    expect(screen.getByText('3 of 3 done')).toBeTruthy();
    expect(document.querySelector('.stepc.next')).toBeNull();
    const hint = within(card('Add a model')).getByText('Pick models from the catalog.');
    // The sentence is marked, so a chip can show the step's name in its place; a fact is not.
    expect(hint.hasAttribute('data-hint')).toBe(true);
    expect(within(card('Add a vendor key')).getByText('3 vendors').hasAttribute('data-hint')).toBe(false);
    expect([...document.querySelectorAll('.stepc')].map((c) => c.className)).toEqual(['stepc done', 'stepc done', 'stepc done']);
  });

  it('fills the first card of a new project, with none done', () => {
    render(<Checklist title="Get started" steps={STEPS.map((s) => ({ ...s, done: false }))} />);
    expect(screen.getByText('0 of 3 done')).toBeTruthy();
    expect([...document.querySelectorAll('.stepc')].map((c) => c.className)).toEqual(['stepc next', 'stepc', 'stepc']);
    expect(screen.getAllByRole('listitem')).toHaveLength(3);
  });

  it('draws one step card by itself', () => {
    render(<StepCard step={STEPS[1]} n={5} next />);
    expect(card('Add a model').className).toBe('stepc next');
    expect(card('Add a model').querySelector('.num')!.textContent).toBe('5');
  });
});
