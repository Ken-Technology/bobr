// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import { NONE } from '../../lib/format';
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

  it('shows the call that arrived: its status, operation, id, start, model, vendor, latency and cost, and a link to it', () => {
    const { container } = render(<FirstCall wait={{ call: CALL }} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('The first call arrived');
    expect(within(status).getByRole('img', { name: 'Arrived' })).toBeTruthy();
    expect(container.querySelector('.qs-pulse')).toBeNull();
    const card = container.querySelector('.qs-call') as HTMLElement;
    // The status is the kit's mark, named by the kit's word for it.
    expect(within(card).getByRole('img', { name: 'Success' })).toBeTruthy();
    // The operation is a name: plain text, a link to the operation.
    const operation = within(card).getByRole('link', { name: 'support.reply' });
    expect(operation.getAttribute('href')).toBe('#/operations/support.reply');
    expect([operation.classList.contains('ent'), operation.classList.contains('mono')]).toEqual([true, false]);
    expect(within(card).getByRole('button', { name: 'Copy the call id c-1' })).toBeTruthy();
    expect(within(card).getByText('Started 12:00:05 UTC')).toBeTruthy();
    // The model and the vendor are tags: one outlined chip each, the whole chip the link.
    const tags = (['large-1', 'fake-a'] as const).map((name) => within(card).getByRole('link', { name }));
    expect(tags.map((t) => t.getAttribute('href'))).toEqual(['#/models/large-1', '#/vendors/fake-a']);
    expect(tags.map((t) => t.classList.contains('chip') && t.classList.contains('ol'))).toEqual([true, true]);
    for (const text of ['812 ms', '$0.0042']) expect(within(card).getByText(text)).toBeTruthy();
    const open = within(card).getByRole('link', { name: 'Open the call' });
    expect(open.getAttribute('href')).toBe('#/calls/c-1');
    // A quiet link, never the violet one.
    expect([open.classList.contains('qlink'), open.classList.contains('link')]).toEqual([true, false]);
  });

  it('waits for "the call", not the first one, in a project that already has calls, and says that one arrived', () => {
    const { container, rerender } = render(<FirstCall wait={{}} first={false} />);
    expect(screen.getByRole('status').textContent).toBe('Waiting for the call...Checks every 3 seconds. Run the snippet in your terminal.');
    expect(container.querySelector('.qs-pulse')!.getAttribute('aria-hidden')).toBe('true');
    rerender(<FirstCall wait={{ call: CALL }} first={false} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('The call arrived');
    expect(within(status).getByRole('img', { name: 'Arrived' })).toBeTruthy();
    // The call's card is the same one: only the words about "first" differ.
    const card = container.querySelector('.qs-call') as HTMLElement;
    expect(within(card).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/c-1');
    expect(container.textContent).not.toMatch(/first/i);
  });

  it('draws a call with no operation as a dash, links by the row id when it has no call id, and says how it ended', () => {
    const { container } = render(<FirstCall wait={{ call: { id: 'r-9', started_at: '2026-11-23T12:00:05Z', status: 'refused', model: 'large-1' } }} />);
    const card = container.querySelector('.qs-call') as HTMLElement;
    expect(within(card).getByText(NONE)).toBeTruthy();
    expect(within(card).getByRole('img', { name: 'Refused' })).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/r-9');
    // What the row does not hold is not drawn: no vendor tag, no "0 ms", no "$0.00".
    expect(within(card).getAllByRole('link').map((a) => a.textContent)).toEqual(['large-1', 'Open the call']);
    expect(card.textContent).not.toMatch(/0 ms|\$0\.00/);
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
