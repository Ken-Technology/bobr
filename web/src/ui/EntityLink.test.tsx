// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../api/client';
import type { ApiObject, ObjectKind } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import { callsHref, EntityLink, entityHref } from './EntityLink';

const obj = (kind: ObjectKind, name: string, spec: unknown): ApiObject => ({
  project: 'demo', kind, name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const OBJECTS: Partial<Record<ObjectKind, ApiObject[]>> = {
  operation: [obj('operation', 'support.reply', { group: 'support', type: 'chat' })],
  group: [obj('group', 'support', { settings: { model: 'large-1' } })],
  model: [obj('model', 'large-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'l2' }] }] })],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })],
};

function serve() {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: OBJECTS[m![1] as ObjectKind] ?? [] }) },
    {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => ({
        body: {
          rows: req.query.get('by') === 'operation' ? [{ key: 'support.reply', calls: 1204, cost_usd: 18.5, wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, output_tokens: 0 }] : [],
          total: { calls: 0, cost_usd: 0, wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, output_tokens: 0 },
        },
      }),
    },
  ]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  return calls;
}

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('entityHref and callsHref', () => {
  it('links each kind to its page', () => {
    expect(entityHref('operation', 'support.reply')).toBe('#/operations/support.reply');
    expect(entityHref('group', 'support')).toBe('#/operations?group=support');
    expect(entityHref('run', 'run-q3')).toBe('#/evals/runs/run-q3');
    expect(entityHref('prompt', 'support/triage')).toBe('#/prompts/support%2Ftriage');
    expect(entityHref('vendor', 'fake-a')).toBe('#/vendors/fake-a');
  });

  it('writes the call list with its filters, leaving out empty ones', () => {
    expect(callsHref({ operation: 'support.reply', since: '2026-12-01', model: undefined })).toBe('#/calls?operation=support.reply&since=2026-12-01');
    expect(callsHref()).toBe('#/calls');
  });
});

describe('EntityLink', () => {
  it('is a link to the page: an id in the code font, a name plain', () => {
    const cls = (ui: ReactNode) => {
      const { container, unmount } = render(ui);
      const found = container.querySelector('a')!.className;
      unmount();
      return found;
    };
    render(<EntityLink kind="model" name="large-1" />);
    expect(screen.getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    cleanup();
    // Catalog ids and run, trace and batch ids keep the code font; the name of anything else is plain.
    expect((['model', 'run', 'trace', 'batch'] as const).map((kind) => cls(<EntityLink kind={kind} name="x1" />))).toEqual(['ent mono', 'ent mono', 'ent mono', 'ent mono']);
    expect((['operation', 'group', 'vendor', 'tenant', 'prompt', 'budget', 'experiment', 'dataset', 'judge', 'label', 'alert'] as const)
      .map((kind) => cls(<EntityLink kind={kind} name="x1" />))).toEqual(Array(11).fill('ent'));
    // The caller still decides either way.
    expect(cls(<EntityLink kind="vendor" name="fake-a" mono />)).toBe('ent mono');
    expect(cls(<EntityLink kind="model" name="large-1" mono={false} className="mine" />)).toBe('ent mine');
  });

  it("opens a vendor's page, from the name and from its preview", async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="vendor" name="fake-a" />);
    const a = screen.getByRole('link', { name: 'fake-a' });
    expect(a.getAttribute('href')).toBe('#/vendors/fake-a');
    fireEvent.mouseEnter(a);
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog', { name: 'Vendor fake-a' });
    await waitFor(() => expect(within(card).getByText('openai')).toBeTruthy());
    expect(within(card).getByRole('link', { name: 'Open vendor' }).getAttribute('href')).toBe('#/vendors/fake-a');
  });

  it('opens a preview on hover with the facts and the last 7 days, and closes on Escape', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="operation" name="support.reply" />);
    const a = screen.getByRole('link', { name: 'support.reply' });
    fireEvent.mouseEnter(a);
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog', { name: 'Operation support.reply' });
    expect(a.getAttribute('aria-describedby')).toBe(card.id);
    await waitFor(() => expect(within(card).getByText('1,204 calls · $18.50')).toBeTruthy());
    expect(within(card).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(within(card).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
    expect(within(card).getByText('from group')).toBeTruthy();
    expect(within(card).getByRole('link', { name: 'Calls, last 7 days' }).getAttribute('href')).toMatch(/^#\/calls\?operation=support\.reply&since=\d{4}-\d{2}-\d{2}$/);
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('sends nothing until a preview opens, and has none with preview off', async () => {
    const calls = serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="operation" name="support.reply" preview={false} />);
    fireEvent.mouseEnter(screen.getByRole('link'));
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(calls).toHaveLength(0);
  });

  it('still calls the caller\'s mouse and focus handlers with the preview on', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const onMouseEnter = vi.fn();
    const onMouseLeave = vi.fn();
    const onFocus = vi.fn();
    const onBlur = vi.fn();
    render(<EntityLink kind="operation" name="support.reply" onMouseEnter={onMouseEnter} onMouseLeave={onMouseLeave} onFocus={onFocus} onBlur={onBlur} />);
    const a = screen.getByRole('link', { name: 'support.reply' });
    fireEvent.mouseEnter(a);
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    expect(await screen.findByRole('dialog')).toBeTruthy();
    fireEvent.mouseLeave(a);
    fireEvent.focus(a);
    fireEvent.blur(a);
    expect(onMouseEnter).toHaveBeenCalledTimes(1);
    expect(onMouseLeave).toHaveBeenCalledTimes(1);
    expect(onFocus).toHaveBeenCalledTimes(1);
    expect(onBlur).toHaveBeenCalledTimes(1);
  });

  it('places the card again when its size changes, so a card over the link stays over it', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const observed: { cb: ResizeObserverCallback; el?: Element }[] = [];
    vi.stubGlobal('ResizeObserver', class {
      cb: ResizeObserverCallback;
      constructor(cb: ResizeObserverCallback) {
        this.cb = cb;
        observed.push({ cb });
      }
      observe(el: Element) {
        observed[observed.length - 1].el = el;
      }
      unobserve() {}
      disconnect() {}
    });
    let h = 100;
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('hc') ? h : 0;
    });
    vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
      return this.classList.contains('hc') ? 300 : 0;
    });
    render(<EntityLink kind="operation" name="support.reply" />);
    const a = screen.getByRole('link', { name: 'support.reply' });
    // The link sits near the bottom of a 768px window, so the card opens over it.
    vi.spyOn(a, 'getBoundingClientRect').mockReturnValue({ left: 20, right: 120, top: 700, bottom: 720, width: 100, height: 20, x: 20, y: 700, toJSON: () => ({}) });
    fireEvent.mouseEnter(a);
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog');
    expect(card.style.top).toBe('594px');
    expect(observed.at(-1)?.el).toBe(card);
    h = 200;
    act(() => observed.at(-1)!.cb([], {} as ResizeObserver));
    expect(card.style.top).toBe('494px');
    expect(card.style.left).toBe('20px');
  });

  // openByFocus opens the preview the way a keyboard does, and waits for its rows.
  async function openByFocus() {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<><EntityLink kind="operation" name="support.reply" /><button type="button">Next</button></>);
    const a = screen.getByRole('link', { name: 'support.reply' });
    expect(fireEvent.keyDown(a, { key: 'ArrowDown' })).toBe(true);
    act(() => a.focus());
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog', { name: 'Operation support.reply' });
    await waitFor(() => expect(within(card).getByText('1,204 calls · $18.50')).toBeTruthy());
    const links = within(card).getAllByRole('link');
    expect(links.map((l) => l.textContent)).toEqual(['support', 'large-1', 'Open operation', 'Calls, last 7 days']);
    return { a, card, links };
  }

  it('moves focus into the card with the down arrow, and keeps it open while focus is inside', async () => {
    const { a, card, links } = await openByFocus();
    expect(a.getAttribute('aria-describedby')).toBe(card.id);
    expect(fireEvent.keyDown(a, { key: 'ArrowDown' })).toBe(false);
    expect(document.activeElement).toBe(links[0]);
    act(() => links[3].focus());
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    expect(screen.getByRole('dialog')).toBe(card);
    expect(document.activeElement).toBe(links[3]);
    act(() => screen.getByRole('button', { name: 'Next' }).focus());
    await act(async () => {
      vi.advanceTimersByTime(200);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes on Escape from inside the card and brings focus back to the link, without opening it again', async () => {
    const { a, links } = await openByFocus();
    act(() => links[2].focus());
    fireEvent.keyDown(links[2], { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(a);
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('brings focus back to the link on Tab past the last link or Shift+Tab before the first', async () => {
    const { a, links } = await openByFocus();
    act(() => links[1].focus());
    expect(fireEvent.keyDown(links[1], { key: 'Tab' })).toBe(true);
    act(() => links[3].focus());
    expect(fireEvent.keyDown(links[3], { key: 'Tab' })).toBe(false);
    expect(document.activeElement).toBe(a);
    expect(screen.queryByRole('dialog')).toBeNull();
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('dialog')).toBeNull();

    act(() => a.blur());
    act(() => a.focus());
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog');
    fireEvent.keyDown(a, { key: 'ArrowDown' });
    const first = within(card).getAllByRole('link')[0];
    expect(document.activeElement).toBe(first);
    expect(fireEvent.keyDown(first, { key: 'Tab', shiftKey: true })).toBe(false);
    expect(document.activeElement).toBe(a);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('still calls the caller\'s onKeyDown with the preview on', async () => {
    serve();
    const onKeyDown = vi.fn();
    render(<EntityLink kind="operation" name="support.reply" onKeyDown={onKeyDown} />);
    fireEvent.keyDown(screen.getByRole('link'), { key: 'ArrowDown' });
    expect(onKeyDown).toHaveBeenCalledTimes(1);
  });

  it('says so when the registry has no such object', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="model" name="gone-1" />);
    fireEvent.mouseEnter(screen.getByRole('link'));
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    expect(await screen.findByText('Not in the registry. Calls can still name it.')).toBeTruthy();
  });
});
