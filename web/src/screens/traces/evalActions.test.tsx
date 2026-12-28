// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { AGENT_DETAIL, AGENT_TRACE, fixtures } from './fixtures';
import { summary } from './fixtures_list';

type Dataset = components['schemas']['Dataset'];

const HASH = `#/traces/t/${AGENT_TRACE}`;
const FROM = '/admin/v1/eval/datasets/agent-gold/from-traces';
const ENQUEUE = '/admin/v1/eval/labels/enqueue';

const dataset = (name: string, subject: Dataset['subject'], kind: Dataset['kind'] = 'cases'): Dataset => ({
  name, kind, subject, created_at: '2026-11-20T09:00:00Z', cases: 3, dev: 2, holdout: 1,
});
const rubric = (name: string, subject?: string): ApiObject => ({
  project: 'demo', kind: 'rubric', name, version: 1, updated_at: '2026-11-20T09:00:00Z', updated_by: 'ana@example.com',
  spec: { ...(subject ? { subject } : {}), criteria: [] } as unknown as ApiObject['spec'],
});

// routes answer the dataset and rubric lists, from-traces and a stateful enqueue: added, then a duplicate;
// and the agent run as a trace that is not sensitive (the demo's is: its gateway call is zero-retention).
function routes(): FixtureRoute[] {
  let queued = false;
  return [
    { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: false } } }) },
    {
      method: 'GET', path: '/admin/v1/eval/datasets',
      // labels.* are labels datasets, which from-traces always refuses: the pickers leave them out.
      reply: () => ({ body: { datasets: [dataset('agent-gold', 'trace'), dataset('gold', 'call'), dataset('sess-gold', 'session'),
        dataset('labels.agent-quality', 'trace', 'labels'), dataset('labels.session-quality', 'session', 'labels')] } }),
    },
    {
      method: 'GET', path: '/admin/v1/objects/rubric',
      reply: () => ({ body: [rubric('agent-quality', 'trace'), rubric('helpful'), rubric('session-quality', 'session')] }),
    },
    { method: 'POST', path: FROM, reply: () => ({ body: { added: 1, changed: 0, unchanged: 2, skipped: { no_text: 1 } } }) },
    {
      method: 'POST', path: ENQUEUE,
      reply: () => {
        const first = !queued;
        queued = true;
        return { body: first ? { added: 1, duplicates: 0, skipped: 0 } : { added: 0, duplicates: 1, skipped: 0 } };
      },
    },
  ];
}

const posts = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path);
const body = (c?: ApiRequest) => JSON.parse(c?.body ?? 'null') as unknown;
const action = (name: string) => screen.findByRole('button', { name });
const choices = (menu: HTMLElement) => [...menu.querySelectorAll('.menu-row .mono')].map((e) => e.textContent);

describe('eval actions', () => {
  it('adds the trace to a dataset, closes the menu and says so in a toast', async () => {
    const { user, calls } = renderWithApp({ routes: [...routes(), ...fixtures], hash: HASH });
    await screen.findByRole('list', { name: 'Steps' });
    expect(calls.some((c) => c.path === '/admin/v1/eval/datasets' || c.path === '/admin/v1/objects/rubric')).toBe(false); // read only once a button is pressed
    const button = await action('Add trace to dataset');
    expect(button.getAttribute('aria-haspopup')).toBe('dialog');
    await user.click(button);
    expect(button.getAttribute('aria-expanded')).toBe('true');
    const menu = await screen.findByRole('dialog', { name: 'Add trace to dataset' });
    await waitFor(() => expect(choices(menu)).toEqual(['agent-gold']));
    expect(screen.queryByRole('complementary', { name: 'Add trace to dataset' })).toBeNull(); // no side panel
    await user.click(within(menu).getByText('agent-gold'));
    expect(await screen.findByText('Added 1 case to the dataset agent-gold. 0 changed, 2 unchanged, 1 skipped (no text).')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'Add trace to dataset' })).toBeNull();
    expect(document.activeElement).toBe(await action('Add trace to dataset')); // the focus is back on the button
    const [post] = posts(calls, FROM);
    expect(body(post)).toEqual({ trace_ids: [AGENT_TRACE] });
    expect(post.headers['X-Bobr-Reason']).toBe('add trace invoke_agent support-bot from the app');
  });

  it('sends the trace to labels, and says when it was queued already', async () => {
    const { user, calls } = renderWithApp({ routes: [...routes(), ...fixtures], hash: HASH });
    const send = async () => {
      await user.click(await action('Send to labels'));
      const menu = await screen.findByRole('dialog', { name: 'Send to labels' });
      await waitFor(() => expect(choices(menu)).toEqual(['agent-quality']));
      await user.click(within(menu).getByText('agent-quality'));
    };
    await send();
    expect(await screen.findByText('Queued 1 trace for the rubric agent-quality.')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send to labels' })).toBeNull());
    await send();
    expect(await screen.findByText('Queued nothing for the rubric agent-quality: it is already in the queue.')).toBeTruthy();
    expect(posts(calls, ENQUEUE).map(body)).toEqual([
      { rubric: 'agent-quality', traces: { trace_ids: [AGENT_TRACE] } }, { rubric: 'agent-quality', traces: { trace_ids: [AGENT_TRACE] } },
    ]);
  });

  it('says how many traces were queued, and when all of them were skipped', async () => {
    let n = 0;
    const enqueue: FixtureRoute = {
      method: 'POST', path: ENQUEUE, reply: () => ({ body: n++ === 0 ? { added: 3, duplicates: 0, skipped: 0 } : { added: 0, duplicates: 0, skipped: 1 } }),
    };
    const { user } = renderWithApp({ routes: [enqueue, ...routes(), ...fixtures], hash: HASH });
    const send = async () => {
      await user.click(await action('Send to labels'));
      await user.click(await within(await screen.findByRole('dialog', { name: 'Send to labels' })).findByText('agent-quality'));
    };
    await send();
    expect(await screen.findByText('Queued 3 traces for the rubric agent-quality.')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send to labels' })).toBeNull());
    await send();
    expect(await screen.findByText('Queued nothing for the rubric agent-quality: it was skipped.')).toBeTruthy();
  });

  it('the keyboard opens the menu, moves through its choices and picks one; Escape closes it', async () => {
    const { user, calls } = renderWithApp({ routes: [...routes(), ...fixtures], hash: HASH });
    const button = await action('Send to labels');
    button.focus();
    await user.keyboard('{Enter}');
    const menu = await screen.findByRole('dialog', { name: 'Send to labels' });
    await waitFor(() => expect(choices(menu)).toEqual(['agent-quality']));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Send to labels' })).toBeNull();
    expect(document.activeElement).toBe(button);
    expect(posts(calls, ENQUEUE)).toHaveLength(0);
    // The rows arrive after the menu opened: the Down arrow reaches the first one all the same.
    await user.keyboard('{Enter}');
    const again = await screen.findByRole('dialog', { name: 'Send to labels' });
    await waitFor(() => expect(choices(again)).toEqual(['agent-quality']));
    await user.keyboard('{ArrowDown}');
    expect(document.activeElement).toBe(within(again).getByText('agent-quality').closest('button'));
    await user.keyboard('{Enter}');
    expect(await screen.findByText('Queued 1 trace for the rubric agent-quality.')).toBeTruthy();
    expect(posts(calls, ENQUEUE)).toHaveLength(1);
  });

  it('shows the API error in the menu, which stays open', async () => {
    const refuse: FixtureRoute = { method: 'POST', path: FROM, reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'dataset agent-gold holds trace cases' } } }) };
    const { user } = renderWithApp({ routes: [refuse, ...routes(), ...fixtures], hash: HASH });
    await user.click(await action('Add trace to dataset'));
    const menu = await screen.findByRole('dialog', { name: 'Add trace to dataset' });
    await user.click(await within(menu).findByText('agent-gold'));
    expect(await within(menu).findByText('dataset agent-gold holds trace cases')).toBeTruthy();
    expect(screen.getByRole('dialog', { name: 'Add trace to dataset' })).toBe(menu);
    expect(screen.queryByText(/^Added /)).toBeNull(); // no toast for a pick that failed
  });

  it('says why when the datasets or the rubrics cannot be read, and tries again: no loading box for ever', async () => {
    let fail = true;
    const down = (path: string, body: unknown): FixtureRoute => ({
      method: 'GET', path,
      reply: () => (fail ? { status: 403, body: { error: { code: 'forbidden', message: 'This key may not read evals.' } } } : { body }),
    });
    const lists = [down('/admin/v1/eval/datasets', { datasets: [dataset('agent-gold', 'trace')] }), down('/admin/v1/objects/rubric', [rubric('agent-quality', 'trace')])];
    const { user } = renderWithApp({ routes: [...lists, ...routes(), ...fixtures], hash: HASH });
    for (const [name, pick] of [['Add trace to dataset', 'agent-gold'], ['Send to labels', 'agent-quality']]) {
      fail = true;
      await user.click(await action(name));
      const menu = await screen.findByRole('dialog', { name });
      expect(await within(menu).findByText('This key may not read evals.')).toBeTruthy();
      expect(menu.querySelector('[aria-busy="true"]')).toBeNull();
      expect(choices(menu)).toEqual([]);
      expect(within(menu).queryByText(/yet/)).toBeNull(); // not "No trace datasets yet": the list was not read
      fail = false;
      await user.click(within(menu).getByRole('button', { name: 'Try again' }));
      await waitFor(() => expect(choices(menu)).toEqual([pick]));
      expect(within(menu).queryByText('This key may not read evals.')).toBeNull();
      await user.keyboard('{Escape}');
      await waitFor(() => expect(screen.queryByRole('dialog', { name })).toBeNull());
    }
  });

  it('is not drawn on a sensitive trace: no button that could do nothing, and a chip in the trace\'s line says why', async () => {
    const secret: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: true } } }),
    };
    const { user, calls } = renderWithApp({ routes: [secret, ...routes(), ...fixtures], hash: HASH });
    const chip = await screen.findByText('Sensitive', { selector: '.chip' });
    // The chip sits in the line of the trace's totals, under the header: no strip of its own on the page.
    expect(chip.closest('.tv-meta')).toBeTruthy();
    expect(screen.queryByRole('note')).toBeNull();
    for (const name of ['Add trace to dataset', 'Send to labels']) expect(screen.queryByRole('button', { name })).toBeNull();
    // The sentence is the chip's description, and the keyboard reaches it: the chip is a tab stop that shows it.
    const word = chip.closest<HTMLElement>('.term')!;
    const tip = document.getElementById(word.getAttribute('aria-describedby')!)!;
    expect([tip.getAttribute('role'), tip.textContent]).toEqual(['tooltip', 'A step of this trace is sensitive, so no dataset or label takes the trace.']);
    expect(tip.hidden).toBe(true);
    expect(word.tabIndex).toBe(0);
    word.focus();
    await waitFor(() => expect(tip.hidden).toBe(false));
    await user.keyboard('{Escape}');
    await waitFor(() => expect(tip.hidden).toBe(true));
    // A pointer shows it too.
    await user.hover(word);
    await waitFor(() => expect(tip.hidden).toBe(false));
    expect(calls.some((c) => c.path === '/admin/v1/eval/datasets' || c.path === '/admin/v1/objects/rubric')).toBe(false);
  });

  it('a session with a sensitive trace has no eval button and says why with the same chip, after its status', async () => {
    renderWithApp({ routes: [...routes(), ...fixtures], hash: '#/traces/sessions/sess-42' });
    const chip = await screen.findByText('Sensitive', { selector: '.chip' });
    expect(chip.closest('header')).toBe(screen.getByRole('heading', { name: 'sess-42' }).closest('header'));
    expect(document.getElementById(chip.closest('.term')!.getAttribute('aria-describedby')!)!.textContent)
      .toBe('A trace of this session is sensitive, so no dataset or label takes the session.');
    for (const name of ['Add session to dataset', 'Send to labels']) expect(screen.queryByRole('button', { name })).toBeNull();
  });

  // Both routes need the change role (POST from-traces and POST labels/enqueue), so the buttons show from it,
  // as the other eval buttons do: a button the server would refuse is not drawn.
  const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
    method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
  });
  // A session none of whose traces is sensitive: the demo's sess-42 holds the zero-retention agent run.
  const openSession: FixtureRoute = {
    method: 'GET', path: '/admin/v1/sessions/sess-42',
    reply: () => {
      const t = summary(1, { started_at: '2026-11-24T08:00:00Z' });
      return { body: { session: { session_id: 'sess-42', first_at: t.started_at, last_at: t.started_at, traces: 1, calls: 0, cost_usd: 0, errors: 0 },
        traces: [{ ...t, input: null, output: null }], calls: [] } };
    },
  };
  const PAGES = [
    { page: 'trace', hash: HASH, add: 'Add trace to dataset', drawn: 'Steps' },
    { page: 'session', hash: '#/traces/sessions/sess-42', add: 'Add session to dataset', drawn: 'Traces of this session' },
  ];
  for (const { page, hash, add, drawn } of PAGES) {
    it(`the read role sees neither button on a ${page}'s page: the server would refuse both`, async () => {
      const { calls } = renderWithApp({ routes: [signedInAs('read'), openSession, ...routes(), ...fixtures], hash });
      // The page has read its trace or session, so its header's actions are drawn.
      await screen.findByRole('list', { name: drawn });
      for (const name of [add, 'Send to labels']) expect(screen.queryByRole('button', { name })).toBeNull();
      // Nothing is sensitive here, so no chip gives a reason that is not the real one.
      expect(screen.queryByText('Sensitive', { selector: '.chip' })).toBeNull();
      expect(calls.some((c) => c.path === '/admin/v1/eval/datasets' || c.path === '/admin/v1/objects/rubric')).toBe(false);
    });
    for (const role of ['change', 'admin'] as const) {
      it(`the ${role} role sees both buttons on a ${page}'s page`, async () => {
        renderWithApp({ routes: [signedInAs(role), openSession, ...routes(), ...fixtures], hash });
        expect(await action(add)).toBeTruthy();
        expect(await action('Send to labels')).toBeTruthy();
      });
    }
  }

  it('the session view sends at most 100 traces', async () => {
    // 120 traces, the API answering them newest first: the first 100 by start are sent.
    const traces = Array.from({ length: 120 }, (_, i) => summary(i + 1, { started_at: new Date(Date.UTC(2026, 10, 24, 8) + i * 60_000).toISOString() }));
    const detail: FixtureRoute = {
      method: 'GET', path: '/admin/v1/sessions/sess-42',
      reply: () => ({ body: { session: { session_id: 'sess-42', first_at: traces[0].started_at, last_at: traces[119].started_at, traces: 120, calls: 0,
        cost_usd: 0, errors: 0 }, traces: [...traces].reverse().map((t) => ({ ...t, input: null, output: null })), calls: [] } }),
    };
    const { user, calls } = renderWithApp({ routes: [detail, ...routes(), ...fixtures], hash: '#/traces/sessions/sess-42' });
    await user.click(await action('Send to labels'));
    const menu = await screen.findByRole('dialog', { name: 'Send to labels' });
    await waitFor(() => expect(choices(menu)).toEqual(['session-quality']));
    await user.click(within(menu).getByText('session-quality'));
    expect(await screen.findByText('Queued 1 trace for the rubric session-quality.')).toBeTruthy();
    expect(body(posts(calls, ENQUEUE)[0])).toEqual({ rubric: 'session-quality', traces: { trace_ids: traces.slice(0, 100).map((t) => t.trace_id) } });

    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send to labels' })).toBeNull());
    await user.click(await action('Add session to dataset'));
    const add = await screen.findByRole('dialog', { name: 'Add session to dataset' });
    await waitFor(() => expect(choices(add)).toEqual(['sess-gold']));
  });
});
