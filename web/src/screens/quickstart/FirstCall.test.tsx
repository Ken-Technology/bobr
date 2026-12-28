// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { CallRow } from '../../api/types';
import { FirstCall } from './FirstCall';
import firstCallSource from './FirstCall.tsx?raw';
import hookSource from './useFirstCall.ts?raw';

const CALL: CallRow = {
  id: 'c-1', call_id: 'c-1', started_at: '2026-11-23T12:00:05Z', operation: 'support.reply', model: 'large-1', vendor: 'fake-a',
  status: 'ok', latency_ms: 812, cost_usd: 0.0042,
};

describe('FirstCall', () => {
  it('waits with a pulse, its words and the hint, and no link yet', () => {
    const { container } = render(<FirstCall wait={{}} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('Waiting for the first call...Checks every 3 seconds. Run the snippet in your terminal.');
    expect(container.querySelector('.qs-pulse')!.getAttribute('aria-hidden')).toBe('true');
    expect(screen.queryByRole('link')).toBeNull();
    expect(container.querySelector('.qs-call')).toBeNull();
  });

  it("takes the caller's hint, and says why a poll failed while it goes on waiting", () => {
    render(<FirstCall wait={{ error: new Error('ledger is down') }} hint="Make one call with the key above." />);
    const status = screen.getByRole('status');
    expect(status.textContent).toContain('Waiting for the first call...');
    expect(status.textContent).toContain('Make one call with the key above.');
    expect(within(status).getByText('Could not check for calls: ledger is down')).toBeTruthy();
  });

  it('shows the call that arrived: its status, its id, that it arrived just now, and its operation, model, vendor, latency and cost', () => {
    const { container } = render(<FirstCall wait={{ call: CALL }} />);
    const status = screen.getByRole('status');
    // The asking has stopped, and the block says so.
    expect(status.textContent).toBe('The first call arrivedStopped checking.');
    expect(within(status).getByRole('img', { name: 'Arrived' })).toBeTruthy();
    expect(container.querySelector('.qs-pulse')).toBeNull();
    const card = container.querySelector('.qs-call') as HTMLElement;
    // The head row: the kit's mark, named by the kit's word, "Call", the id to copy, and when it arrived.
    const head = card.querySelector('.qs-call-h') as HTMLElement;
    expect(within(head).getByRole('img', { name: 'Success' })).toBeTruthy();
    expect(head.querySelector('b')!.textContent).toBe('Call');
    expect(within(head).getByRole('button', { name: 'Copy the call id c-1' })).toBeTruthy();
    const arrived = within(head).getByText('Arrived just now');
    // The exact start, as the server wrote it, is the line's tooltip.
    expect([arrived.tagName, arrived.getAttribute('datetime'), arrived.title]).toEqual(['TIME', '2026-11-23T12:00:05Z', 'Started 12:00:05 UTC']);
    // The operation, the model and the vendor are tags: one outlined chip each with its kind's icon, the whole chip
    // the link. Then the measures, as the kit's chips.
    const tags = (['support.reply', 'large-1', 'fake-a'] as const).map((name) => within(card).getByRole('link', { name }));
    expect(tags.map((t) => t.getAttribute('href'))).toEqual(['#/operations/support.reply', '#/models/large-1', '#/vendors/fake-a']);
    expect(tags.map((t) => t.classList.contains('chip') && t.classList.contains('ol') && t.querySelector('svg') !== null)).toEqual([true, true, true]);
    expect([...card.querySelector('.qs-call-m')!.children].map((c) => c.textContent)).toEqual(['support.reply', 'large-1', 'fake-a', '812\u00a0ms', '$0.0042', '', 'Open the call']);
    const open = within(card).getByRole('link', { name: 'Open the call' });
    expect(open.getAttribute('href')).toBe('#/calls/c-1');
    // A quiet link, never the violet one.
    expect([open.classList.contains('qlink'), open.classList.contains('link')]).toEqual([true, false]);
  });

  it('opens a card from the operation tag, as every linked name does', async () => {
    const user = userEvent.setup();
    const { container } = render(<FirstCall wait={{ call: CALL }} />);
    await user.hover(within(container.querySelector('.qs-call') as HTMLElement).getByRole('link', { name: 'support.reply' }));
    expect(await screen.findByRole('dialog', { name: 'Operation support.reply' })).toBeTruthy();
  });

  it('leaves the link to the call to a caller that has a button for it, and says what the caller knows comes next', () => {
    const { container } = render(<FirstCall wait={{ call: CALL }} link={false} after="Home updates when you close this sheet." />);
    expect(screen.getByRole('status').textContent).toBe('The first call arrivedStopped checking. Home updates when you close this sheet.');
    const card = container.querySelector('.qs-call') as HTMLElement;
    expect(within(card).queryByRole('link', { name: 'Open the call' })).toBeNull();
    expect(within(card).getAllByRole('link').map((a) => a.textContent)).toEqual(['support.reply', 'large-1', 'fake-a']);
    // While it waits the line is the hint alone.
    cleanup();
    render(<FirstCall wait={{}} link={false} after="Home updates when you close this sheet." />);
    expect(screen.getByRole('status').textContent).toBe('Waiting for the first call...Checks every 3 seconds. Run the snippet in your terminal.');
  });

  it('waits for "the call", not the first one, in a project that already has calls, and says that one arrived', () => {
    const { container, rerender } = render(<FirstCall wait={{}} first={false} />);
    expect(screen.getByRole('status').textContent).toBe('Waiting for the call...Checks every 3 seconds. Run the snippet in your terminal.');
    expect(container.querySelector('.qs-pulse')!.getAttribute('aria-hidden')).toBe('true');
    rerender(<FirstCall wait={{ call: CALL }} first={false} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('The call arrivedStopped checking.');
    expect(within(status).getByRole('img', { name: 'Arrived' })).toBeTruthy();
    // The call's card is the same one: only the words about "first" differ.
    const card = container.querySelector('.qs-call') as HTMLElement;
    expect(within(card).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/c-1');
    expect(container.textContent).not.toMatch(/first/i);
  });

  it('draws a call with no operation with no dash in its place, links by the row id when it has no call id, and says how it ended', () => {
    const { container } = render(<FirstCall wait={{ call: { id: 'r-9', status: 'refused', model: 'large-1' } }} />);
    const card = container.querySelector('.qs-call') as HTMLElement;
    // The card is headed by what every call has: "Call" and its id. A call with no start still arrived just now.
    expect(card.querySelector('.qs-call-h')!.textContent).toBe('Callr-9Arrived just now');
    expect(card.querySelector('time')).toBeNull();
    expect(within(card).getByRole('img', { name: 'Refused' })).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/r-9');
    // What the row does not hold is not drawn: no operation or vendor tag, no dash, no "0 ms", no "$0.00".
    expect(within(card).getAllByRole('link').map((a) => a.textContent)).toEqual(['large-1', 'Open the call']);
    expect(card.textContent).not.toMatch(/–|0 ms|\$0\.00/);
  });

  it("reads the status through the kit's one reader, whatever the server sends", () => {
    const { container } = render(<FirstCall wait={{ call: { id: 'r-1', status: 'error' } }} />);
    expect(within(container.querySelector('.qs-call') as HTMLElement).getByRole('img', { name: 'Error' })).toBeTruthy();
    expect(firstCallSource).not.toMatch(/calls\/calls|statusOf/);
  });

  it('never reads the browser clock, in the hook or in the block', () => {
    for (const source of [hookSource, firstCallSource]) expect(source).not.toMatch(/Date\.now|new Date/);
  });
});
