// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import type { ReactNode } from 'react';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { type ApiRequest, setTransport } from '../api/client';
import type { ApiObject, ObjectKind } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import { callsHref, ENTITY_KINDS, EntityLink, entityHref } from './EntityLink';
import { HoverCard } from './HoverCard';
import { Icon } from './Icon';
import { ICONS } from './icons';

const obj = (kind: ObjectKind, name: string, spec: unknown): ApiObject => ({
  project: 'demo', kind, name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const OBJECTS: Partial<Record<ObjectKind, ApiObject[]>> = {
  operation: [obj('operation', 'support.reply', { group: 'support', type: 'chat' })],
  group: [obj('group', 'support', { settings: { model: 'large-1' } })],
  model: [
    obj('model', 'large-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'l2' }] }] }),
    // A price of its own, served by two vendors and a fallback; a batch entry is not a vendor a live call runs on.
    obj('model', 'priced-1', {
      types: ['chat'], price: { input: 3, output: 15 },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'p1' }, { vendor: 'fake-b', vendor_model: 'p1' }, { vendor: 'fake-d', vendor_model: 'p1', lane: 'batch' }] }, { vendors: [{ vendor: 'fake-c', vendor_model: 'p1' }] }],
    }),
    // No price of its own: each route vendor bills its own.
    obj('model', 'routed-1', {
      types: ['chat'],
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'r1', price: { input: 0.11, output: 0.45 } }, { vendor: 'fake-b', vendor_model: 'r1', price: { input: 0.2, output: 0.8 } }] }],
    }),
    // Priced by the unit, and one with no price and no route.
    obj('model', 'speech-1', { types: ['transcription'], price: { per_unit: 0.006, unit_kind: 'second' }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 's1' }] }] }),
    obj('model', 'bare-1', { types: ['chat'] }),
  ],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })],
};

const SUMS = { wasted_cost_usd: 0, unpriced_calls: 0, input_tokens: 0, output_tokens: 0 };

// serve answers the registry and the spend report. spend, when given, answers the report itself.
function serve(spend?: (query: URLSearchParams) => unknown) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: OBJECTS[m![1] as ObjectKind] ?? [] }) },
    {
      method: 'GET', path: '/admin/v1/spend',
      reply: (req) => (spend ? { body: spend(req.query) } : {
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

  it('links the kinds the rebuilt pages name: an agent, a user, a session, a suite, a family, a catalog model', () => {
    expect(entityHref('agent', 'key_4c1e9a02')).toBe('#/agents/key_4c1e9a02');
    expect(entityHref('user', 'u 17')).toBe('#/traces/users/u%2017');
    expect(entityHref('session', 's-9')).toBe('#/traces/sessions/s-9');
    // A suite has no page of its own: it opens the runs of the suite.
    expect(entityHref('suite', 'support-quality')).toBe('#/evals?suite=support-quality');
    expect(entityHref('family', 'large')).toBe('#/families/large');
    // A catalog identity is a path: each part of it is a part of the address.
    expect(entityHref('catalog', 'fake/large-1')).toBe('#/catalog/fake/large-1');
    expect(entityHref('budget', 'quota.caller.support-bot')).toBe('#/budget/quota.caller.support-bot');
    expect(entityHref('dataset', 'support-cases')).toBe('#/datasets/support-cases');
    expect(entityHref('experiment', 'reply-model')).toBe('#/experiments/reply-model');
  });

  it('links the kinds a list names beside a record: a key, a caller with no key, a channel, a dashboard', () => {
    // A key's page is addressed by its name; an agent's tag carries the key's id, which the page sends on.
    expect(entityHref('key', 'support-bot')).toBe('#/agents/support-bot');
    // A caller with no key has no page: its name opens its calls, quoted as the Calls page quotes a value.
    // Over all time: the record that names the caller may be older than the list's own last 24 hours.
    expect(entityHref('caller', 'ci-bot')).toBe('#/calls?q=caller%3Aci-bot&range=all');
    expect(entityHref('caller', 'my bot')).toBe('#/calls?q=caller%3A%22my+bot%22&range=all');
    expect(new URLSearchParams(entityHref('caller', 'a"b\\c').split('?')[1]).get('q')).toBe('caller:"a\\"b\\\\c"');
    // A channel has no page either: its name opens its sheet over the list.
    expect(entityHref('channel', 'ops-slack')).toBe('#/channels?edit=ops-slack');
    expect(entityHref('channel', 'on call')).toBe('#/channels?edit=on%20call');
    // The first dashboard is the section's own address.
    expect(entityHref('dashboard', 'cost-by-operation')).toBe('#/dashboards/cost-by-operation');
    expect(entityHref('dashboard', 'overview')).toBe('#/dashboards');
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
    // Catalog ids and run, trace and batch ids keep the code font; the name of anything else is plain, a model's too.
    expect((['catalog', 'run', 'trace', 'batch'] as const).map((kind) => cls(<EntityLink kind={kind} name="x1" preview={false} />))).toEqual(['ent mono', 'ent mono', 'ent mono', 'ent mono']);
    expect((['model', 'operation', 'group', 'vendor', 'tenant', 'prompt', 'budget', 'experiment', 'dataset', 'judge', 'label', 'alert', 'agent', 'key'] as const)
      .map((kind) => cls(<EntityLink kind={kind} name="x1" preview={false} />))).toEqual(Array(14).fill('ent'));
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

  it('opens a preview on hover with the facts and the last 24 hours, and closes on Escape', async () => {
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
    // The usage row and the link to the calls behind it count one window: the 24 hours, from the top of an hour.
    expect([...card.querySelectorAll('.hc-row')].at(-1)!.textContent).toBe('Last 24 hours1,204 calls · $18.50');
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href')).toMatch(/^#\/calls\?operation=support\.reply&since=\d{4}-\d{2}-\d{2}T\d{2}%3A00%3A00\.000Z$/);
    expect(card.textContent).not.toContain('7 days');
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
    expect(links.map((l) => l.textContent)).toEqual(['support', 'large-1', 'Open operation', 'Calls, last 24 hours']);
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

describe("EntityLink's last 24 hours", () => {
  // The report keeps the names that cost the most and sums the rest into its others row.
  const top = { rows: [{ key: 'acme', calls: 900, cost_usd: 40, ...SUMS }, { key: '', others: true, calls: 5000, cost_usd: 12, ...SUMS }], total: { calls: 5900, cost_usd: 52, ...SUMS } };
  const open = async (link: React.ReactElement, label: string) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(link);
    fireEvent.mouseEnter(screen.getByRole('link'));
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    return screen.findByRole('dialog', { name: label });
  };
  const spendOf = (calls: ApiRequest[]) => calls.filter((c) => c.path === '/admin/v1/spend').map((c) => Object.fromEntries(c.query));

  it('asks for the one name when the report has folded it into the others row', async () => {
    const calls = serve((q) => (q.get('tenant') === 'zeta'
      ? { rows: [{ key: 'zeta', calls: 3, cost_usd: 2.4, ...SUMS }], total: { calls: 3, cost_usd: 2.4, ...SUMS } }
      : top));
    const card = await open(<EntityLink kind="tenant" name="zeta" />, 'Tenant zeta');
    await waitFor(() => expect(within(card).getByText('3 calls · $2.40')).toBeTruthy());
    expect(within(card).queryByText('No calls')).toBeNull();
    const asked = spendOf(calls);
    expect(asked).toHaveLength(2);
    expect(asked[0]).toMatchObject({ by: 'tenant', limit: '1000' });
    expect(asked[0].tenant).toBeUndefined();
    expect(asked[1]).toMatchObject({ by: 'tenant', tenant: 'zeta', since: asked[0].since });
  });

  it('says "No calls" for a folded name only when the report for that name has none', async () => {
    serve((q) => (q.get('operation') === 'support.idle' ? { rows: [], total: { calls: 0, cost_usd: 0, ...SUMS } } : top));
    const card = await open(<EntityLink kind="operation" name="support.idle" />, 'Operation support.idle');
    await waitFor(() => expect(within(card).getByText('No calls')).toBeTruthy());
  });

  it('says "No calls" without asking again when the report holds every name', async () => {
    const calls = serve(() => ({ rows: [top.rows[0]], total: top.rows[0] }));
    const card = await open(<EntityLink kind="tenant" name="zeta" />, 'Tenant zeta');
    await waitFor(() => expect(within(card).getByText('No calls')).toBeTruthy());
    expect(spendOf(calls)).toHaveLength(1);
  });

  it('leaves the row out for a folded model, which the report cannot be asked for by name', async () => {
    const calls = serve(() => top);
    const card = await open(<EntityLink kind="model" name="large-1" />, 'Model large-1');
    await waitFor(() => expect(within(card).getByText('fake-a')).toBeTruthy());
    await waitFor(() => expect(within(card).queryByText('Loading')).toBeNull());
    // Its vendor is in the card's sentence, with its price.
    expect([...card.querySelectorAll('.hc-row')].map((r) => r.firstElementChild!.textContent)).toEqual(['Type']);
    expect(within(card).queryByText('No calls')).toBeNull();
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' })).toBeTruthy();
    expect(spendOf(calls)).toHaveLength(1);
  });

  it("counts the last 24 hours on every kind's card, the range the lists and pages of the registry count", async () => {
    vi.setSystemTime(new Date('2026-12-20T09:41:00Z'));
    const calls = serve(() => ({ rows: [{ key: 'large-1', calls: 48, cost_usd: 1.5, ...SUMS }], total: { calls: 48, cost_usd: 1.5, ...SUMS } }));
    const card = await open(<EntityLink kind="model" name="large-1" />, 'Model large-1');
    await waitFor(() => expect(within(card).getByText('48 calls · $1.50')).toBeTruthy());
    expect([...card.querySelectorAll('.hc-row')].at(-1)!.textContent).toBe('Last 24 hours48 calls · $1.50');
    expect(card.textContent).not.toContain('7 days');
    // From the top of the hour a day before, as the registry's lists ask: the row, and the link to the calls behind it.
    const asked = spendOf(calls);
    expect(asked).toHaveLength(1);
    expect(asked[0]).toMatchObject({ by: 'model', since: '2026-12-19T09:00:00.000Z' });
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href')).toBe(callsHref({ model: 'large-1', since: '2026-12-19T09:00:00.000Z' }));
    cleanup();
    // An operation's, a group's, a vendor's and a tenant's count the same window: the row's words, the report's
    // start and the link to the calls behind the number.
    const since = '2026-12-19T09:00:00.000Z';
    for (const [kind, name, label, by] of [
      ['operation', 'support.reply', 'Operation support.reply', 'operation'], ['group', 'support', 'Group support', 'group'],
      ['vendor', 'fake-a', 'Vendor fake-a', 'vendor'], ['tenant', 'acme', 'Tenant acme', 'tenant'],
    ] as const) {
      const one = await open(<EntityLink kind={kind} name={name} />, label);
      await waitFor(() => expect(within(one).getByText('Last 24 hours'), kind).toBeTruthy());
      expect(one.textContent, kind).not.toContain('7 days');
      expect(spendOf(calls).at(-1), kind).toMatchObject({ by, since });
      expect(within(one).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href'), kind).toBe(callsHref({ [by]: name, since }));
      cleanup();
    }
  });
});

describe("a model's card", () => {
  const open = async (name: string) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="model" name={name} />);
    fireEvent.mouseEnter(screen.getByRole('link', { name }));
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog', { name: `Model ${name}` });
    await waitFor(() => expect(card.querySelector('.hc-l')).not.toBeNull());
    return card;
  };
  const note = (card: HTMLElement) => card.querySelector('.hc-l')!.textContent;

  it('says the vendors that serve it and its price per 1M tokens, from the registry read it already makes', async () => {
    const calls = serve();
    const card = await open('priced-1');
    // The vendors of the route a live call runs on, every tier's in order, then the price in and out.
    expect(note(card)).toBe('Served by fake-a, fake-b and fake-c. $3.00 in and $15.00 out per 1M tokens.');
    // Each vendor is its link, and none opens a card inside the card.
    expect(within(card.querySelector<HTMLElement>('.hc-l')!).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')]))
      .toEqual([['fake-a', '#/vendors/fake-a'], ['fake-b', '#/vendors/fake-b'], ['fake-c', '#/vendors/fake-c']]);
    // The vendors are said once: the sentence took the row's place. How many tiers stand behind the first stays a row.
    await waitFor(() => expect(within(card).queryByText('Loading')).toBeNull());
    expect([...card.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual(['TypeChat', 'Fallback tiers1', 'Last 24 hoursNo calls']);
    // No request was added for the price: the registry's lists and the spend report, as before.
    expect([...new Set(calls.map((c) => c.path))].sort()).toEqual(['/admin/v1/objects/group', '/admin/v1/objects/model', '/admin/v1/objects/operation', '/admin/v1/spend']);
  });

  it('says a range when its route vendors bill their own prices, a unit price in its own words, and when it has none', async () => {
    serve();
    const routed = await open('routed-1');
    expect(note(routed)).toBe('Served by fake-a and fake-b. $0.11 to $0.20 in and $0.45 to $0.80 out per 1M tokens.');
    cleanup();
    const speech = await open('speech-1');
    expect(note(speech)).toBe('Served by fake-a. $0.006 per second.');
    cleanup();
    // No vendor and no price: the card says the one thing it knows, as the Models list does.
    const bare = await open('bare-1');
    expect(note(bare)).toBe('No price.');
  });
});

describe('EntityLink inside a card', () => {
  it('is a plain link with no card of its own, and the card around it stays', async () => {
    const calls = serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(
      <EntityLink kind="trace" name="tr_8f3a61c2" card={
        <HoverCard title="invoke_agent support-bot" rows={[['Operation', <EntityLink kind="operation" name="support.reply" />]]}
          links={[{ label: 'Open trace', href: '#/traces/t/tr_8f3a61c2' }]} />
      } />,
    );
    const a = screen.getByRole('link', { name: 'tr_8f3a61c2' });
    act(() => a.focus());
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = screen.getByRole('dialog', { name: 'Trace tr_8f3a61c2' });
    const inner = within(card).getByRole('link', { name: 'support.reply' });
    expect(inner.getAttribute('href')).toBe('#/operations/support.reply');
    // The pointer rests on the name inside the card.
    fireEvent.mouseEnter(card);
    fireEvent.mouseEnter(inner);
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getAllByRole('dialog')).toEqual([card]);
    expect(inner.isConnected).toBe(true);
    expect(inner.hasAttribute('aria-describedby')).toBe(false);
    // The keyboard reaches it: the down arrow from the name, and the focus rests there.
    fireEvent.keyDown(a, { key: 'ArrowDown' });
    expect(document.activeElement).toBe(inner);
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.getAllByRole('dialog')).toEqual([card]);
    expect(document.activeElement).toBe(inner);
    expect(calls).toHaveLength(0);
  });
});

describe('EntityLink as a tag', () => {
  it('is the one chip of a linked record: every kind is the same outlined chip, with its own icon and its whole box the link', () => {
    expect(new Set(ENTITY_KINDS).size).toBe(ENTITY_KINDS.length);
    const icons = new Map<string, string>();
    for (const kind of ENTITY_KINDS) {
      const { container, unmount } = render(<EntityLink kind={kind} name="x1" variant="tag" preview={false} />);
      const tag = container.querySelector('a')!;
      expect([kind, tag.className, tag.children[0].tagName.toLowerCase()]).toEqual([kind, 'chip ol', 'svg']);
      expect(tag.getAttribute('href')).toBe(entityHref(kind, 'x1'));
      icons.set(kind, tag.querySelector('svg')!.innerHTML);
      unmount();
    }
    // 25 kinds, and no two of them share a drawing: a tag is told by its icon.
    expect(icons.size).toBe(25);
    expect(new Set(icons.values()).size).toBe(icons.size);
  });

  it('shows every kind as a tag on the kit page, so a new kind is seen beside the others before a screen draws it', async () => {
    const { kit } = await import('./rows.kit');
    const entry = kit.find((e) => e.title === 'Linked names')!;
    const { container } = render(<>{entry.render()}</>);
    const row = container.querySelector('[data-kit="every-tag"]')!;
    expect([...row.querySelectorAll('[data-kind]')].map((el) => el.getAttribute('data-kind'))).toEqual(ENTITY_KINDS);
    // Each is one link, the outlined chip with an icon, and nothing else in the row is drawn another way.
    expect([...row.querySelectorAll('[data-kind]')].map((el) => [el.children.length, el.querySelector('a')!.className, !!el.querySelector('a > svg')])).toEqual(ENTITY_KINDS.map(() => [1, 'chip ol', true]));
    expect(row.querySelectorAll('a:not(.chip.ol)')).toHaveLength(0);
    // A chip a screen draws as a link itself (Chip with an address) stands beside them with the same look.
    expect(row.querySelector('[data-kit="chip-link"] a')!.className).toBe('chip ol');
  });

  it('is one outlined chip, the whole of it the link, with the icon of its kind', () => {
    render(<EntityLink kind="operation" name="support.reply" variant="tag" preview={false} />);
    const tag = screen.getByRole('link', { name: 'support.reply' });
    expect([tag.tagName, tag.className, tag.getAttribute('href')]).toEqual(['A', 'chip ol', '#/operations/support.reply']);
    expect(tag.querySelector('svg.i.s12')).toBeTruthy();
    // A name is plain; an id keeps the code font inside the chip.
    expect(tag.querySelector('.mono')).toBeNull();
    cleanup();
    render(<EntityLink kind="model" name="large-1" variant="tag" preview={false} className="mine" />);
    const model = screen.getByRole('link', { name: 'large-1' });
    // A model's name is a name: no code font in its tag either. A trace's id keeps it.
    expect([model.className, model.querySelector('.mono')]).toEqual(['chip ol mine', null]);
    cleanup();
    render(<EntityLink kind="trace" name="4bf92f35" variant="tag" preview={false} />);
    expect(screen.getByRole('link', { name: '4bf92f35' }).querySelector('span.mono')!.textContent).toBe('4bf92f35');
  });

  it('takes an icon in place of its kind\'s: a channel\'s tag shows its type, a Slack channel\'s hash or a webhook\'s globe', () => {
    // paths is an icon as the page draws it, to tell one icon from another.
    const paths = (name: keyof typeof ICONS) => {
      const { container, unmount } = render(<Icon name={name} size={12} />);
      const html = container.querySelector('svg')!.innerHTML;
      unmount();
      return html;
    };
    const [hash, globe, send] = [paths('hash'), paths('globe'), paths('send')];
    expect(new Set([hash, globe, send]).size).toBe(3);
    render(<><EntityLink kind="channel" name="ops-slack" variant="tag" icon="hash" /><EntityLink kind="channel" name="ops-hook" variant="tag" icon="globe" /><EntityLink kind="channel" name="ops-mail" variant="tag" /></>);
    const drawn = (name: string) => {
      const tag = screen.getByRole('link', { name });
      return [tag.className, tag.getAttribute('href'), tag.querySelectorAll('svg').length, tag.querySelector('svg.i.s12')!.innerHTML];
    };
    // The tag is the one every linked record has, the whole of it the link: only the icon is the caller's.
    expect(drawn('ops-slack')).toEqual(['chip ol', '#/channels?edit=ops-slack', 1, hash]);
    expect(drawn('ops-hook')).toEqual(['chip ol', '#/channels?edit=ops-hook', 1, globe]);
    // With none it is the kind's own.
    expect(drawn('ops-mail')).toEqual(['chip ol', '#/channels?edit=ops-mail', 1, send]);
    cleanup();
    // A name in a line of text has no icon, whatever is passed.
    render(<EntityLink kind="channel" name="ops-slack" icon="hash" />);
    expect(screen.getByRole('link', { name: 'ops-slack' }).querySelector('svg')).toBeNull();
  });

  it('draws each kind its own icon', () => {
    const icon = (kind: 'operation' | 'model' | 'vendor' | 'trace' | 'alert') => {
      const { container, unmount } = render(<EntityLink kind={kind} name="x1" variant="tag" preview={false} />);
      const html = container.querySelector('svg')!.innerHTML;
      unmount();
      return html;
    };
    const drawn = (['operation', 'model', 'vendor', 'trace', 'alert'] as const).map(icon);
    expect(new Set(drawn).size).toBe(5);
  });

  it('draws a suite as a list of checks and an experiment as a split, not as the passed mark and the Evals flask', () => {
    const icon = (kind: 'suite' | 'experiment' | 'run') => {
      const { container, unmount } = render(<EntityLink kind={kind} name="x1" variant="tag" preview={false} />);
      // As icons.ts writes a drawing: each part closed in its own tag.
      const html = container.querySelector('svg')!.innerHTML.replace(/><\/(path|circle|rect|ellipse)>/g, '/>');
      unmount();
      return html;
    };
    // A check in a circle is how a passed status looks, and the flask is the Evals section's and an eval run's.
    expect(icon('suite')).toBe(ICONS.suite);
    expect(icon('suite')).not.toContain('<circle');
    expect(icon('experiment')).toBe(ICONS.experiment);
    expect([ICONS.flask as string, ICONS.eval as string, icon('run')]).not.toContain(icon('experiment'));
  });

  it('draws the new kinds as a name or a tag with their own icon, sends nothing for a kind with no card, and names an agent by its children', async () => {
    const calls = serve();
    render(
      <>
        <EntityLink kind="agent" name="key_4c1e9a02" variant="tag">support-bot</EntityLink>
        <EntityLink kind="user" name="u-17" variant="tag" />
        <EntityLink kind="session" name="s-9" variant="tag" />
        <EntityLink kind="suite" name="support-quality" variant="tag" />
        <EntityLink kind="family" name="large" variant="tag" />
        <EntityLink kind="catalog" name="fake/large-1" />
      </>,
    );
    const agent = screen.getByRole('link', { name: 'support-bot' });
    expect([agent.className, agent.getAttribute('href')]).toEqual(['chip ol', '#/agents/key_4c1e9a02']);
    const icons = ['support-bot', 'u-17', 's-9', 'support-quality', 'large'].map((n) => screen.getByRole('link', { name: n }).querySelector('svg')!.innerHTML);
    expect(new Set(icons).size).toBe(5);
    // A catalog identity is an id, so it is in the code font; the names are plain.
    expect(screen.getByRole('link', { name: 'fake/large-1' }).className).toBe('ent mono');
    // No card of their own: resting on one asks the server nothing.
    vi.useFakeTimers({ shouldAdvanceTime: true });
    for (const link of [screen.getByRole('link', { name: 'support-quality' }), screen.getByRole('link', { name: 'large' }), screen.getByRole('link', { name: 'fake/large-1' })]) {
      fireEvent.mouseEnter(link);
      await act(() => vi.advanceTimersByTimeAsync(600));
    }
    expect(calls).toEqual([]);
    expect(document.querySelector('.hc')).toBeNull();
  });

  it('draws a key, a caller, a channel and a dashboard: each its own icon, a dashboard by its words, and no request', async () => {
    const calls = serve();
    render(
      <>
        <EntityLink kind="key" name="support-bot" variant="tag" />
        <EntityLink kind="caller" name="ci-bot" variant="tag" />
        <EntityLink kind="channel" name="ops-slack" variant="tag" />
        <EntityLink kind="dashboard" name="cost-by-operation" variant="tag" />
        <EntityLink kind="dashboard" name="cost-by-operation" />
        <EntityLink kind="dashboard" name="support-costs">Support, this month</EntityLink>
      </>,
    );
    // A dashboard is stored under a short name and read as words, as its page and the palette write it.
    const [tag, text] = screen.getAllByRole('link', { name: 'Cost by operation' });
    expect([tag.className, text.className, text.getAttribute('href')]).toEqual(['chip ol', 'ent', '#/dashboards/cost-by-operation']);
    expect(screen.getByRole('link', { name: 'Support, this month' }).getAttribute('href')).toBe('#/dashboards/support-costs');
    const tags = [screen.getByRole('link', { name: 'support-bot' }), screen.getByRole('link', { name: 'ci-bot' }), screen.getByRole('link', { name: 'ops-slack' }), tag];
    expect(tags.map((a) => a.className)).toEqual(Array(4).fill('chip ol'));
    expect(new Set(tags.map((a) => a.querySelector('svg')!.innerHTML)).size).toBe(4);
    // None is one of the icons an agent, a user or an alert has: a caller is not a traced user, a channel is not an alert.
    cleanup();
    const other = render(<><EntityLink kind="agent" name="a" variant="tag" /><EntityLink kind="user" name="b" variant="tag" /><EntityLink kind="alert" name="c" variant="tag" preview={false} /></>);
    const taken = [...other.container.querySelectorAll('svg')].map((x) => x.innerHTML);
    cleanup();
    for (const kind of ['key', 'caller', 'channel', 'dashboard'] as const) {
      const { container, unmount } = render(<EntityLink kind={kind} name="x1" variant="tag" />);
      expect(taken, kind).not.toContain(container.querySelector('svg')!.innerHTML);
      // No card of their own: resting on one asks the server nothing.
      vi.useFakeTimers({ shouldAdvanceTime: true });
      fireEvent.mouseEnter(container.querySelector('a')!);
      await act(() => vi.advanceTimersByTimeAsync(600));
      expect(document.querySelector('.hc')).toBeNull();
      vi.useRealTimers();
      unmount();
    }
    expect(calls).toEqual([]);
  });

  it("opens a screen's own card under the kind's noun: an API key, a caller, a channel, a dashboard", async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const nouns = { key: 'API key', caller: 'Caller', channel: 'Channel', dashboard: 'Dashboard' } as const;
    for (const kind of ['key', 'caller', 'channel', 'dashboard'] as const) {
      const { unmount } = render(<EntityLink kind={kind} name="x1" card={<HoverCard title="x1" rows={[['Made', 'today']]} />}>x1</EntityLink>);
      fireEvent.mouseEnter(screen.getByRole('link', { name: 'x1' }));
      await act(() => vi.advanceTimersByTimeAsync(400));
      expect(screen.getByRole('dialog', { name: `${nouns[kind]} x1` })).toBeTruthy();
      unmount();
    }
  });

  it('opens the same card as the text link does', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="vendor" name="fake-a" variant="tag" />);
    const tag = screen.getByRole('link', { name: 'fake-a' });
    fireEvent.mouseEnter(tag);
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const card = await screen.findByRole('dialog', { name: 'Vendor fake-a' });
    expect(tag.getAttribute('aria-describedby')).toBe(card.id);
    await waitFor(() => expect(within(card).getByText('openai')).toBeTruthy());
  });

  it('is the mock\'s whole-chip link in the stylesheet', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/chip.css`, 'utf8');
    expect(css).toContain('a.chip:hover,a.chip:focus-visible,a.chip[aria-describedby]{background:var(--hover);color:var(--text)}');
    expect(css).toContain('a.chip.ol:hover,a.chip.ol[aria-describedby]{box-shadow:inset 0 0 0 1px var(--line-strong)}');
  });
});

describe("EntityLink with a screen's own card", () => {
  const card = (
    <HoverCard title="invoke_agent support-bot" icon="trace" rows={[['Started', 'Dec 27, 00:40']]}
      links={[{ label: 'Open trace', href: '#/traces/t/tr_8f3a61c2' }]} />
  );

  it('opens that card for a kind that has none of its own, and asks the server nothing', async () => {
    const calls = serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="trace" name="tr_8f3a61c2" card={card} />);
    const a = screen.getByRole('link', { name: 'tr_8f3a61c2' });
    fireEvent.mouseEnter(a);
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    const open = screen.getByRole('dialog', { name: 'Trace tr_8f3a61c2' });
    // One card, not a card in a card.
    expect(open.querySelectorAll('.hc')).toHaveLength(0);
    expect(open.querySelector('.hc-h b')!.textContent).toBe('invoke_agent support-bot');
    expect(within(open).getByText('Dec 27, 00:40')).toBeTruthy();
    expect(within(open).getByRole('link', { name: 'Open trace' }).getAttribute('href')).toBe('#/traces/t/tr_8f3a61c2');
    expect(calls).toHaveLength(0);
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('replaces the built-in card of a kind that has one, and preview off still means none', async () => {
    const calls = serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { rerender } = render(<EntityLink kind="operation" name="support.reply" card={<p>Runs on large-1.</p>} />);
    fireEvent.mouseEnter(screen.getByRole('link'));
    await act(async () => {
      vi.advanceTimersByTime(400);
    });
    expect(within(screen.getByRole('dialog', { name: 'Operation support.reply' })).getByText('Runs on large-1.')).toBeTruthy();
    expect(calls).toHaveLength(0);
    fireEvent.keyDown(document, { key: 'Escape' });
    rerender(<EntityLink kind="operation" name="support.reply" card={<p>Runs on large-1.</p>} preview={false} />);
    fireEvent.mouseEnter(screen.getByRole('link'));
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('never opens on a touch screen', async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(hover: none)', media: q, addEventListener() {}, removeEventListener() {} }));
    render(<EntityLink kind="operation" name="support.reply" />);
    const a = screen.getByRole('link');
    fireEvent.mouseEnter(a);
    act(() => a.focus());
    await act(async () => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

describe('EntityLink: a version, another address, a caller with no key', () => {
  it("writes a prompt's version after its name, grey and in the code font, in one link to that version", () => {
    render(
      <>
        <EntityLink kind="prompt" name="support/reply-system" version={3} preview={false} />
        <EntityLink kind="prompt" name="support/triage" version={0} variant="tag" preview={false} />
      </>,
    );
    const link = screen.getByRole('link', { name: 'support/reply-system v3' });
    expect([link.className, link.getAttribute('href')]).toEqual(['ent', '#/prompts/support%2Freply-system?version=3']);
    expect([link.querySelector('.ent-ver')!.textContent, link.querySelector('.ent-ver')!.className]).toEqual(['v3', 'mono ent-ver']);
    // Version 0 is a draft, which has no version to open: the link goes to the prompt.
    const draft = screen.getByRole('link', { name: 'support/triage draft' });
    expect([draft.className, draft.getAttribute('href')]).toEqual(['chip ol', '#/prompts/support%2Ftriage']);
  });

  it('writes no version when none is given', () => {
    render(<EntityLink kind="prompt" name="support/reply-system" preview={false} />);
    expect(screen.getByRole('link', { name: 'support/reply-system' }).querySelector('.ent-ver')).toBeNull();
  });

  it("opens the address a list gives it, while the card's own link still opens the record's page", async () => {
    serve();
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<EntityLink kind="trace" name="4bf92f35" href="#/traces?peek=4bf92f35" card={<HoverCard title="4bf92f35" mono links={[{ label: 'Open trace', href: entityHref('trace', '4bf92f35') }]} />} />);
    const link = screen.getByRole('link', { name: '4bf92f35' });
    expect(link.getAttribute('href')).toBe('#/traces?peek=4bf92f35');
    fireEvent.mouseEnter(link);
    await act(() => vi.advanceTimersByTimeAsync(400));
    expect(within(screen.getByRole('dialog', { name: 'Trace 4bf92f35' })).getByRole('link', { name: 'Open trace' }).getAttribute('href')).toBe('#/traces/t/4bf92f35');
  });

  it('says where a caller with no key leads, a person and bobr\'s own work alike: its calls', () => {
    render(
      <>
        <EntityLink kind="caller" name="ana@example.com" />
        <EntityLink kind="caller" name="evals" variant="tag" />
        <EntityLink kind="caller" name="catalog" title="bobr's catalog probes" />
        <EntityLink kind="agent" name="ci-bot" />
      </>,
    );
    const person = screen.getByRole('link', { name: 'ana@example.com' });
    expect([person.className, person.title, person.getAttribute('href')]).toEqual(['ent', 'Calls by ana@example.com', '#/calls?q=caller%3Aana%40example.com&range=all']);
    const own = screen.getByRole('link', { name: 'evals' });
    expect([own.className, own.title, own.getAttribute('href')]).toEqual(['chip ol', 'Calls by evals', '#/calls?q=caller%3Aevals&range=all']);
    // A screen's own tooltip wins, and a key's link has none of this: it opens the agent's page.
    expect(screen.getByRole('link', { name: 'catalog' }).title).toBe("bobr's catalog probes");
    expect(screen.getByRole('link', { name: 'ci-bot' }).title).toBe('');
  });
});

describe('EntityLink: the cards of an agent, a trace, a budget, a user and a session', () => {
  const NOW = Date.parse('2026-12-20T12:00:00Z');
  const KEY = { id: 'key_4c1e9a02', project: 'demo', name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', created_at: '2026-12-01T10:00:00Z', last_used_at: '2026-12-20T11:00:00Z', client: 'claude-code' };
  const TRACE = {
    trace_id: '4bf92f3577b34da6a3ce929d0e0e4736', name: 'support.answer', started_at: '2026-12-20T10:00:00Z', ended_at: '2026-12-20T10:00:03Z', duration_ms: 3200,
    status: 'error', root_status: 'ok', errors: 1, spans: 7, calls: 3, cost_usd: 0.0412, failed_steps: ['refund_order'],
  };
  const BUDGET = { name: 'monthly-cap', spec: { metric: 'cost', limit: 500 }, def_hash: 'x', state: 'alert', window_start: '2026-12-01T00:00:00Z', resets_at: '2027-01-01T00:00:00Z', spent: 412.5, limit: 500, used: 0.825, bucket_counts: {} };
  const USER = { user_id: 'u-17', traces: 12, sessions: 3, cost_usd: 1.5, errors: 2, first_at: '2026-12-01T09:00:00Z', last_at: '2026-12-20T09:30:00Z' };
  const SESSION = { session_id: 's-9', first_at: '2026-12-19T09:00:00Z', last_at: '2026-12-19T09:20:00Z', traces: 4, calls: 9, cost_usd: 0.25, errors: 0, user_id: 'u-17' };

  // A quota is a budget on one caller, with what it has spent in its window.
  const QUOTA = { budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 3000, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 2580, share: 0.86 };
  const FAILED = { id: '0198b7b0-5c1e-7000-8000-00000000f001', call_id: '0198b7b0-5c1e-7000-8000-00000000f001', started_at: '2026-12-20T09:00:00Z', status: 'error', error_kind: 'rate_limit' };

  // cards answers each card's own read, and counts every request. quotas, changes and failed are what the agent's
  // card reads: the project's quotas, the key's change rows (a rename names the name it had), and the caller's
  // newest attempts that did not answer, asked for as q says.
  function cards(o: { keys?: 'forbidden'; quotas?: object[] | 'forbidden'; failed?: object[] | 'forbidden'; changes?: object[] | 'forbidden'; q?: string } = {}) {
    const calls: ApiRequest[] = [];
    const refuse = { status: 403, body: { error: { code: 'forbidden', message: 'needs the read role' } } };
    const answer = fixtureTransport([
      { method: 'GET', path: '/admin/v1/keys', reply: () => (o.keys === 'forbidden' ? { status: 403, body: { error: { code: 'forbidden', message: 'needs the admin role' } } } : { body: [KEY] }) },
      { method: 'GET', path: '/admin/v1/quotas', reply: () => (o.quotas === 'forbidden' ? refuse : { body: { quotas: o.quotas ?? [] } }) },
      { method: 'GET', path: '/admin/v1/calls', reply: (req) => (o.failed === 'forbidden' ? refuse : { body: {
        calls: req.query.get('q') === (o.q ?? 'caller:support-bot -status:ok') && !req.query.get('status') ? o.failed ?? [] : [],
      } }) },
      { method: 'GET', path: '/admin/v1/changes', reply: () => (o.changes === 'forbidden' ? refuse : { body: { changes: o.changes ?? [], next_cursor: '' } }) },
      { method: 'GET', path: '/admin/v1/spend', reply: (req) => ({ body: {
        rows: req.query.get('by') === 'caller' ? [{ key: 'support-bot', calls: 1481, cost_usd: 19.09, ...SUMS }] : [],
        total: { calls: 0, cost_usd: 0, ...SUMS },
      } }) },
      { method: 'GET', path: '/admin/v1/traces', reply: (req) => ({ body: { traces: req.query.get('q') === `trace_id:${TRACE.trace_id}` ? [TRACE] : [] } }) },
      { method: 'GET', path: '/admin/v1/budgets', reply: () => ({ body: { budgets: [BUDGET] } }) },
      { method: 'GET', path: '/admin/v1/users/u-17', reply: () => ({ body: { user: USER, sessions: [] } }) },
      { method: 'GET', path: '/admin/v1/sessions/s-9', reply: () => ({ body: { session: SESSION, traces: [], calls: [] } }) },
    ]);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    return calls;
  }

  // open rests the pointer on the link named name and gives its card.
  async function open(name: string, label: string): Promise<HTMLElement> {
    fireEvent.mouseEnter(screen.getByRole('link', { name }));
    await act(() => vi.advanceTimersByTimeAsync(400));
    return screen.findByRole('dialog', { name: label });
  }

  // rowsOf reads a card's facts as "label: value".
  const rowsOf = (card: HTMLElement) => [...card.querySelectorAll('.hc-row')].map((r) => `${r.firstElementChild!.textContent}: ${r.lastElementChild!.textContent}`);

  it("draws an agent's card as what its row does not say: its quota with its bar and its last failed attempt with its time, and asks nothing before it opens", async () => {
    const calls = cards({ quotas: [QUOTA, { ...QUOTA, budget: 'quota.caller.ci-bot', caller: 'ci-bot', share: 0.1 }], failed: [FAILED] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="key_4c1e9a02">support-bot</EntityLink>);
    expect(calls).toEqual([]);
    const card = await open('support-bot', 'Agent key_4c1e9a02');
    await waitFor(() => expect(within(card).getByRole('link', { name: 'Rate limit' })).toBeTruthy());
    expect(card.querySelector('.hc-h b')!.textContent).toBe('support-bot');
    // The agent's own quota: what it spent of its limit, and the kit's bar under the words, amber past the alert.
    // The label says the quota's window, so the amounts stay on one line.
    expect(rowsOf(card)).toEqual(['Monthly quota: $2,580.00 of $3,000.00', 'Last failed attempt: Rate limit 3\u00a0h\u00a0ago']);
    // What failed and when are two parts: the time goes to the next line whole when both do not fit one. The time
    // says its moment on hover.
    const at = within(card).getByText('3 h ago');
    expect([at.tagName, at.getAttribute('datetime'), at.title, at.parentElement!.parentElement!.className]).toEqual(['TIME', FAILED.started_at, 'Dec 20, 09:00 UTC', 'hc-pair']);
    const bar = within(card).getByRole('meter', { name: 'support-bot quota used' });
    expect([bar.className, bar.getAttribute('aria-valuenow'), bar.querySelector('.mtr-fill')!.className]).toEqual(['mtr sm', '86', 'mtr-fill warn']);
    // The failure is the link to its call.
    expect(within(card).getByRole('link', { name: 'Rate limit' }).getAttribute('href')).toBe(`#/calls/${FAILED.call_id}`);
    // Nothing a list's row says of an agent is said again: its client, its role, when it was last used, its week.
    expect(card.textContent).not.toMatch(/Client|Role|Last used|Last 24 hours|7 days|calls ·/);
    expect(within(card).getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe('#/agents/key_4c1e9a02');
    // Its calls of the 24 hours every card counts, from the top of the hour a day before.
    const since = new Date(Math.floor(NOW / 3_600_000) * 3_600_000 - 86_400_000).toISOString();
    expect(within(card).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href')).toBe(`#/calls?${new URLSearchParams({ q: 'caller:support-bot', since }).toString()}`);
    // Four reads, each shared by every card that asks the same: the keys, the quotas, the key's change rows, and
    // this caller's newest attempts of the last 24 hours that did not answer. The spend report is not read: the
    // card says nothing of what it spent.
    expect(calls.map((c) => c.path).sort()).toEqual(['/admin/v1/calls', '/admin/v1/changes', '/admin/v1/keys', '/admin/v1/quotas']);
    expect(Object.fromEntries(calls.find((c) => c.path === '/admin/v1/changes')!.query)).toEqual({ kind: 'key', name: 'support-bot', limit: '500' });
    // The term in q is every attempt that did not answer, a refused one too; more than one row, so the read is
    // not taken for the one-row wait for a key's first call.
    const failed = calls.find((c) => c.path === '/admin/v1/calls')!.query;
    expect(Object.fromEntries(failed)).toEqual({ q: 'caller:support-bot -status:ok', since, limit: '5' });
  });

  it("leaves an agent's quota out when it has none, and says so when no attempt of it failed in 24 hours", async () => {
    cards({ quotas: [{ ...QUOTA, budget: 'quota.caller.ci-bot', caller: 'ci-bot' }] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="support-bot" />);
    const card = await open('support-bot', 'Agent support-bot');
    await waitFor(() => expect(within(card).getByText('None in 24 hours')).toBeTruthy());
    expect(rowsOf(card)).toEqual(['Last failed attempt: None in 24 hours']);
    expect(within(card).queryByRole('meter')).toBeNull();
  });

  it("draws an agent's quota past its limit amber, and red only when it blocks the calls, with a line that says what it does", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    const over = { ...QUOTA, limit_usd: 750, spent_usd: 839.26, share: 1.119 };
    for (const [quota, text, fill] of [
      [{ ...over, at_limit: 'alert' }, 'Monthly quota: $839.26 of $750.00Over, not blocking', 'mtr-fill warn'],
      [{ ...over, at_limit: 'switch', switch_to: 'small-1' }, 'Monthly quota: $839.26 of $750.00Over, switched to small-1', 'mtr-fill warn'],
      [{ ...over, at_limit: 'block' }, 'Monthly quota: $839.26 of $750.00Over, calls blocked', 'mtr-fill fail'],
      [{ ...QUOTA, window: 'day', limit_usd: 40, spent_usd: 4, share: 0.1 }, 'Daily quota: $4.00 of $40.00', 'mtr-fill'],
    ] as const) {
      cards({ quotas: [quota] });
      render(<EntityLink kind="agent" name="support-bot" />);
      const card = await open('support-bot', 'Agent support-bot');
      await waitFor(() => expect(within(card).getByRole('meter')).toBeTruthy());
      expect(rowsOf(card)[0]).toBe(text);
      expect(within(card).getByRole('meter').querySelector('.mtr-fill')!.className).toBe(fill);
      cleanup();
    }
  });

  it("keeps an agent's last failed attempt and its ways on for a reader the key list refuses, and says which read failed", async () => {
    cards({ keys: 'forbidden', quotas: [QUOTA], failed: [{ ...FAILED, error_kind: undefined, started_at: '2026-12-18T09:00:00Z' }] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="support-bot" />);
    const card = await open('support-bot', 'Agent support-bot');
    // A failed attempt that names no kind is "Failed"; from a day back its time is the date.
    await waitFor(() => expect(within(card).getByRole('link', { name: 'Failed' })).toBeTruthy());
    expect(rowsOf(card)).toEqual(['Monthly quota: $2,580.00 of $3,000.00', 'Last failed attempt: Failed Dec 18']);
    expect(within(card).getByRole('link', { name: 'Open agent' }).getAttribute('href')).toBe('#/agents/support-bot');
    cleanup();
    // A reader the quotas or the calls refuse: no quota is drawn, and the failure's row says it could not be read.
    cards({ quotas: 'forbidden', failed: 'forbidden' });
    render(<EntityLink kind="agent" name="support-bot" />);
    const refused = await open('support-bot', 'Agent support-bot');
    await waitFor(() => expect(within(refused).getByText('Could not be read')).toBeTruthy());
    expect(rowsOf(refused)).toEqual(['Last failed attempt: Could not be read']);
  });

  it("asks for an agent's last failed attempt by its key's name, once the key list has said it", async () => {
    const calls = cards({ failed: [FAILED] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="key_4c1e9a02">support-bot</EntityLink>);
    const card = await open('support-bot', 'Agent key_4c1e9a02');
    await waitFor(() => expect(within(card).getByRole('link', { name: 'Rate limit' })).toBeTruthy());
    // Never by the id the link carries: no call names its caller by that.
    expect(calls.filter((c) => c.path === '/admin/v1/calls').map((c) => c.query.get('q'))).toEqual(['caller:support-bot -status:ok']);
  });

  it("words an agent's failure as an attempt: one that failed over and was answered names the vendor it failed on, and opens its call", async () => {
    // The call list holds a row an attempt. This call timed out on fake-b and was answered by fake-a: its newest
    // row that did not answer is the first attempt, which is no failed call.
    const attempt = { id: '0198b7b0-5c1e-7000-8000-00000000a001', call_id: '0198b7b0-5c1e-7000-8000-00000000c001', attempt: 1, vendor: 'fake-b', started_at: '2026-12-20T11:55:00Z', status: 'error', error_kind: 'timeout' };
    cards({ failed: [attempt, FAILED] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="support-bot" />);
    const card = await open('support-bot', 'Agent support-bot');
    const link = await waitFor(() => within(card).getByRole('link', { name: 'Timeout on fake-b' }));
    expect(rowsOf(card)).toEqual(['Last failed attempt: Timeout on fake-b 5\u00a0min\u00a0ago']);
    expect(card.textContent).not.toMatch(/Last failure|failed call/i);
    // The link opens the call the attempt belongs to, where its attempts are listed: never the row's own id.
    expect(link.getAttribute('href')).toBe(`#/calls/${attempt.call_id}`);
  });

  it("shows an agent's refused call as its last failed attempt", async () => {
    cards({ failed: [{ id: '0198b7b0-5c1e-7000-8000-00000000d001', call_id: '0198b7b0-5c1e-7000-8000-00000000d001', started_at: '2026-12-20T11:00:00Z', status: 'refused' }] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="support-bot" />);
    const card = await open('support-bot', 'Agent support-bot');
    await waitFor(() => expect(within(card).getByRole('link', { name: 'Refused' })).toBeTruthy());
    expect(rowsOf(card)).toEqual(['Last failed attempt: Refused 1\u00a0h\u00a0ago']);
    expect(within(card).getByRole('link', { name: 'Refused' }).getAttribute('href')).toBe('#/calls/0198b7b0-5c1e-7000-8000-00000000d001');
  });

  it("looks for a renamed key's last failed attempt under the names it had, and by its name alone when its changes cannot be read", async () => {
    // support-bot was helper-old: a call keeps the name its key had when it was made.
    const rename = { id: 91, project: 'demo', kind: 'key', name: 'support-bot', version: 2, renamed_from: 'helper-old', before: { name: 'helper-old' }, after: { name: 'support-bot' }, reason: '', actor: 'bo', actor_kind: 'user', created_at: '2026-12-14T10:00:00Z' };
    const calls = cards({ changes: [rename], q: 'caller:support-bot,helper-old -status:ok', failed: [FAILED] });
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="agent" name="key_4c1e9a02">support-bot</EntityLink>);
    const card = await open('support-bot', 'Agent key_4c1e9a02');
    await waitFor(() => expect(within(card).getByRole('link', { name: 'Rate limit' })).toBeTruthy());
    // One read of the calls, once the changes said the names: never one by the new name alone first.
    expect(calls.filter((c) => c.path === '/admin/v1/calls').map((c) => c.query.get('q'))).toEqual(['caller:support-bot,helper-old -status:ok']);
    // The way on to its calls names them too: the list it opens holds the attempt the row above it shows.
    const since = new Date(Math.floor(NOW / 3_600_000) * 3_600_000 - 86_400_000).toISOString();
    const its = (card: HTMLElement) => within(card).getByRole('link', { name: 'Calls, last 24 hours' }).getAttribute('href');
    expect(its(card)).toBe(`#/calls?${new URLSearchParams({ q: 'caller:support-bot,helper-old', since }).toString()}`);
    // One read of the key's changes serves the row and the link.
    expect(calls.filter((c) => c.path === '/admin/v1/changes')).toHaveLength(1);
    cleanup();
    cards({ changes: 'forbidden', failed: [FAILED] });
    render(<EntityLink kind="agent" name="support-bot" />);
    const plain = await open('support-bot', 'Agent support-bot');
    await waitFor(() => expect(within(plain).getByRole('link', { name: 'Rate limit' })).toBeTruthy());
    expect(its(plain)).toBe(`#/calls?${new URLSearchParams({ q: 'caller:support-bot', since }).toString()}`);
  });

  it("draws a trace's card from the trace list asked for that trace: its name, how it ended, its time, cost and steps", async () => {
    const calls = cards();
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="trace" name={TRACE.trace_id} />);
    const card = await open(TRACE.trace_id, `Trace ${TRACE.trace_id}`);
    await waitFor(() => expect(card.querySelector('.hc-h b')!.textContent).toBe('support.answer'));
    // The trace went on after its failed step: amber "Recovered", as its row in the trace list says.
    expect([card.querySelector('.hc-as')!.textContent, card.querySelector('.hc-as [data-tone]')!.getAttribute('data-tone')]).toEqual(['Recovered', 'warn']);
    expect([...card.querySelectorAll('.hc-chips .chip')].map((c) => c.textContent)).toEqual(['3.2\u00a0s', '$0.0412', '7 steps']);
    expect([...card.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual([`Trace id${TRACE.trace_id}`, 'Failed steprefund_order', 'StartedDec 20, 10:00 UTC']);
    expect(within(card).getByRole('link', { name: 'Open trace' }).getAttribute('href')).toBe(`#/traces/t/${TRACE.trace_id}`);
    expect(calls.map((c) => [c.path, c.query.get('limit')])).toEqual([['/admin/v1/traces', '1']]);
  });

  it('says so when no trace has the id, and keeps the way to its page', async () => {
    cards();
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="trace" name="00ff" />);
    const card = await open('00ff', 'Trace 00ff');
    await waitFor(() => expect(within(card).getByText('No trace has this id.')).toBeTruthy());
    expect(within(card).getByRole('link', { name: 'Open trace' })).toBeTruthy();
  });

  it("draws a budget's card from the list of budgets, which every budget's card on the page shares", async () => {
    const calls = cards();
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<><EntityLink kind="budget" name="monthly-cap" /><EntityLink kind="budget" name="gone-cap" /></>);
    const card = await open('monthly-cap', 'Budget monthly-cap');
    await waitFor(() => expect(within(card).getByText('$412.50')).toBeTruthy());
    expect([...card.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual(['Spent$412.50', 'Limit$500.00', 'ResetsJan 1, 00:00 UTC']);
    expect(card.querySelector('.hc-as')!.textContent).toBe('Alert');
    expect(within(card).getByRole('link', { name: 'Open budget' }).getAttribute('href')).toBe('#/budget/monthly-cap');
    fireEvent.mouseLeave(screen.getByRole('link', { name: 'monthly-cap' }));
    await act(() => vi.advanceTimersByTimeAsync(400));
    const none = await open('gone-cap', 'Budget gone-cap');
    await waitFor(() => expect(within(none).getByText('No budget has this name.')).toBeTruthy());
    expect(calls.filter((c) => c.path === '/admin/v1/budgets').length).toBeLessThanOrEqual(2);
  });

  it("draws a user's and a session's card from the record's own totals", async () => {
    cards();
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<><EntityLink kind="user" name="u-17" /><EntityLink kind="session" name="s-9" /></>);
    const user = await open('u-17', 'User u-17');
    await waitFor(() => expect(user.querySelectorAll('.hc-row')).toHaveLength(5));
    expect([...user.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual(['Traces12', 'Sessions3', 'Cost$1.50', 'Errors2', 'Last seenDec 20, 09:30 UTC']);
    expect(within(user).getByRole('link', { name: 'Their traces' }).getAttribute('href')).toBe('#/traces?q=user%3Au-17&since=2026-12-01T09%3A00%3A00Z');
    fireEvent.keyDown(document, { key: 'Escape' });
    const session = await open('s-9', 'Session s-9');
    await waitFor(() => expect(session.querySelectorAll('.hc-row')).toHaveLength(6));
    // A session is one record: its cost is written as its row and its page write it, four decimals under a dollar.
    // A user's is a total over time, in cents.
    expect([...session.querySelectorAll('.hc-row')].map((r) => r.textContent)).toEqual(['Traces4', 'Calls9', 'Cost$0.2500', 'Errors0', 'Useru-17', 'LastDec 19, 09:20 UTC']);
    expect(within(session).getByRole('link', { name: 'Open session' }).getAttribute('href')).toBe('#/traces/sessions/s-9');
  });

  it("draws a screen's own card in place of the built-in one, and then asks the server nothing", async () => {
    const calls = cards();
    vi.useFakeTimers({ shouldAdvanceTime: true, now: NOW });
    render(<EntityLink kind="budget" name="monthly-cap" card={<HoverCard title="monthly-cap" icon="budget" rows={[['Used', '82%']]} />} />);
    const card = await open('monthly-cap', 'Budget monthly-cap');
    expect(within(card).getByText('82%')).toBeTruthy();
    expect(calls).toEqual([]);
  });
});
