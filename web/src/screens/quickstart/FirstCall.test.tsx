// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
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

  it('says it is not waiting before there is a key to wait for, in the same box with a still mark, and turns into the wait', () => {
    const { container, rerender } = render(<FirstCall wait={{}} idle="Create the key, and this checks for its first call." />);
    const status = screen.getByRole('status');
    expect([status.className, status.textContent]).toEqual(['qs-wait', 'Not waiting yetCreate the key, and this checks for its first call.']);
    // No pulse: nothing is asked. The mark is decoration, as the pulse is.
    expect([container.querySelector('.qs-pulse'), container.querySelector('.qs-still')!.getAttribute('aria-hidden')]).toEqual([null, 'true']);
    // The wait begins in the same live region, so a screen reader hears it.
    rerender(<FirstCall wait={{}} hint="Checks every 3 seconds." />);
    expect(screen.getByRole('status')).toBe(status);
    expect(status.textContent).toBe('Waiting for the first call...Checks every 3 seconds.');
    expect([container.querySelector('.qs-pulse') !== null, container.querySelector('.qs-still')]).toEqual([true, null]);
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

  it('says a refused call was refused, in the failing tone, with the reason in one line and the way to a model when the call named one the project has not', () => {
    const refused: CallRow = { id: 'c-2', call_id: 'c-2', status: 'refused', model: 'your-model', error_kind: 'bad_request', error_message: 'model your-model is not registered' };
    const { container, rerender } = render(<FirstCall wait={{ call: refused }} after="Home updates when you close this sheet." />);
    const status = screen.getByRole('status');
    expect(status.className).toBe('qs-wait qs-fail');
    expect(within(status).getByRole('img', { name: 'Refused' }).getAttribute('data-tone')).toBe('fail');
    expect(status.textContent).toBe('The first call was refusedmodel your-model is not registeredAdd a model, then run it again. Still checking every 3 seconds.');
    // One line: a long reason is cut where the block ends, and its tooltip holds it whole.
    expect([status.querySelector('.qs-why')!.textContent, status.querySelector('.qs-why')!.getAttribute('title')]).toEqual([refused.error_message, refused.error_message]);
    const add = within(status).getByRole('link', { name: 'Add a model' });
    expect([add.getAttribute('href'), add.className]).toEqual(['#/models', 'link']);
    expect(status.textContent).not.toMatch(/arrived|Stopped checking|Home updates/);
    expect(within(container.querySelector('.qs-call') as HTMLElement).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/c-2');
    rerender(<FirstCall wait={{ call: refused }} first={false} />);
    expect(status.querySelector('b')!.textContent).toBe('The call was refused');
  });

  it('says a call that failed at its vendor failed, with what the row holds of why', () => {
    const failed: CallRow = { ...CALL, status: 'error', error_kind: 'auth', error_message: 'Incorrect API key provided' };
    const { rerender } = render(<FirstCall wait={{ call: failed }} />);
    const status = screen.getByRole('status');
    expect(status.className).toBe('qs-wait qs-fail');
    expect(within(status).getByRole('img', { name: 'Failed' }).getAttribute('data-tone')).toBe('fail');
    expect(status.textContent).toBe('The first call failedIncorrect API key providedFix that, then run it again. Still checking every 3 seconds.');
    expect(within(status).queryByRole('link')).toBeNull();
    // A row that keeps no message (a sensitive call's) says its kind in the words the call's page has for it.
    rerender(<FirstCall wait={{ call: { ...failed, error_message: undefined } }} first={false} />);
    expect(status.querySelector('b')!.textContent).toBe('The call failed');
    expect(status.querySelector('.qs-why')!.textContent).toBe('Key refused');
    // With neither, no line stands empty, and the call itself is where to look.
    rerender(<FirstCall wait={{ call: { ...failed, error_message: undefined, error_kind: undefined } }} />);
    expect(status.querySelector('.qs-why')).toBeNull();
    expect(status.textContent).toBe('The first call failedOpen the call to see why, then run it again. Still checking every 3 seconds.');
    // The asking goes on, so a poll that fails says so here too.
    rerender(<FirstCall wait={{ call: failed, error: new Error('ledger is down') }} />);
    expect(within(status).getByText('Could not check for calls: ledger is down')).toBeTruthy();
  });

  describe('the scroll to the call', () => {
    const before = Element.prototype.scrollIntoView;
    afterEach(() => {
      Element.prototype.scrollIntoView = before;
    });

    it('brings the arrived call into view once, with no motion of its own, and once more for the call that goes through after a failed one', () => {
      const scrolled = vi.fn<(this: Element, how?: boolean | ScrollIntoViewOptions) => void>();
      Element.prototype.scrollIntoView = scrolled;
      const { container, rerender } = render(<FirstCall wait={{}} />);
      expect(scrolled).not.toHaveBeenCalled();
      const refused: CallRow = { id: 'c-2', call_id: 'c-2', status: 'refused' };
      rerender(<FirstCall wait={{ call: refused }} />);
      // The whole block, the words and the card under them; and only as far as it takes.
      expect(scrolled.mock.contexts).toEqual([container.querySelector('.qs-first')]);
      expect(scrolled.mock.calls).toEqual([[{ block: 'nearest' }]]);
      // Later polls answer the same call in rows of their own.
      rerender(<FirstCall wait={{ call: { ...refused } }} />);
      rerender(<FirstCall wait={{ call: { ...refused }, error: new Error('ledger is down') }} />);
      // And another call may fail while the person reads the snippet again.
      rerender(<FirstCall wait={{ call: { ...refused, id: 'c-3', call_id: 'c-3', status: 'error' } }} />);
      expect(scrolled).toHaveBeenCalledTimes(1);
      rerender(<FirstCall wait={{ call: CALL }} />);
      expect(scrolled).toHaveBeenCalledTimes(2);
    });
  });

  it('draws a call with no operation with no dash in its place, links by the row id when it has no call id, and says how it ended', () => {
    const { container } = render(<FirstCall wait={{ call: { id: 'r-9', status: 'refused', model: 'large-1' } }} />);
    const card = container.querySelector('.qs-call') as HTMLElement;
    // The card is headed by what every call has: "Call" and its id. A call with no start still arrived just now.
    expect(card.querySelector('.qs-call-h')!.textContent).toBe('Callr-9Arrived just now');
    expect(card.querySelector('time')).toBeNull();
    expect(within(card).getByRole('img', { name: 'Refused' }).getAttribute('data-tone')).toBe('warn');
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
