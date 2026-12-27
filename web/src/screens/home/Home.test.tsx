// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { api } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { inboxRoutes } from '../inbox/fixtures';
import { sentenceText } from '../inbox/Sentence';
import type { InboxList } from '../inbox/types';

const get = (path: string, body: unknown): FixtureRoute => ({ method: 'GET', path, reply: () => ({ body }) });
const NO_INBOX = get('/admin/v1/inbox', { items: [], counts: { open: 0, auto_applied: 0, dismissed: 0, by_kind: {}, by_group: {} }, next_cursor: '', unavailable: [], truncated: false });
const signedInAs = (role: 'read' | 'admin'): FixtureRoute =>
  get('/admin/v1/me', { project: 'demo', name: 'bo@example.com', kind: 'user', role });

// project answers the row's six reads, nothing by default or what a test puts in, and then the summary's three
// routes with nothing.
const project = (has: { vendors?: unknown[]; models?: unknown[]; calls?: unknown[]; keys?: unknown[]; budgets?: unknown[]; runs?: unknown[] } = {}): FixtureRoute[] => [
  get('/admin/v1/objects/vendor', has.vendors ?? []),
  get('/admin/v1/objects/model', has.models ?? []),
  get('/admin/v1/calls', { calls: has.calls ?? [], next_cursor: '' }),
  get('/admin/v1/keys', has.keys ?? []),
  get('/admin/v1/budgets', { budgets: has.budgets ?? [] }),
  get('/admin/v1/eval/runs', { runs: has.runs ?? [] }),
  { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: { columns: [], rows: [], totals: { keys: [], values: [] } } }) },
  get('/admin/v1/spend', { rows: [], total: {} }),
  get('/admin/v1/traces', { traces: [] }),
];
const VENDOR = { kind: 'vendor', name: 'fake-a', version: 1, spec: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', key_ref: 'fake-a-key' } };
const MODEL = { kind: 'model', name: 'large-1', version: 1, spec: { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'large-1' }] }] } };
const CALL = { call_id: 'c1', started_at: new Date().toISOString() };
// A whole budget row, as the API sends it: the Budgets table draws it.
const QUOTA = { name: 'quota.caller.support-bot', spec: { limit: 5, hard: true, match: { caller: ['support-bot'] } }, state: 'ok', spent: 1, limit: 5, used: 0.2, bucket_counts: {} };
const EVERYTHING = {
  vendors: [VENDOR],
  models: [MODEL],
  calls: [CALL],
  keys: [{ id: 'k1', project: 'demo', name: 'support-bot', role: 'change', client: 'claude-code', prefix: 'bobr_x', created_at: '2026-03-01T00:00:00Z', last_used_at: new Date().toISOString() }],
  budgets: [QUOTA],
  runs: [{ id: 'r1', created_at: new Date().toISOString() }],
};
const ROW = ['/admin/v1/objects/vendor', '/admin/v1/objects/model', '/admin/v1/calls', '/admin/v1/keys', '/admin/v1/budgets', '/admin/v1/eval/runs'];
const KEY = 'bobr-home-start:demo';
// The checklist: one region named by its title, one list, one .stepc per step.
const started = () => screen.queryByRole('region', { name: 'Get started' });
const cards = () => [...started()!.querySelectorAll<HTMLElement>('.cl-steps > li > .stepc')];
const names = () => cards().map((c) => c.querySelector('b')!.textContent);

describe('Home', () => {
  it('opens for an empty address, under the project in the breadcrumb line, with no header button', async () => {
    await renderSettled({ hash: '#', routes: [NO_INBOX, ...project()] });
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Sections' })).getByRole('link', { name: 'Home' }).getAttribute('aria-current')).toBe('page');
    const line = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(line).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['demo', '#/home']]);
    expect(line.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('Home');
    // No actions holder is drawn when the page passes none, and nothing on the page is a filled button.
    expect(document.querySelector('header.hdr .acts')).toBeNull();
    expect(document.querySelector('main .btn.pri')).toBeNull();
  });

  it('shows six cards on a new project, none done, the first one filled', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    expect(started()!.className).toBe('cl');
    expect(within(started()!).getAllByRole('list')).toHaveLength(1);
    expect(within(started()!).getByText('0 of 6 done')).toBeTruthy();
    expect(names()).toEqual(['Add a vendor key', 'Add a model', 'Send your first call', 'Connect an agent', 'Set a budget', 'Run your first eval']);
    expect(cards().map((c) => c.className)).toEqual(['stepc next', 'stepc', 'stepc', 'stepc', 'stepc', 'stepc']);
    expect(cards().map((c) => c.getAttribute('href'))).toEqual(['#/vendors', '#/models', '#/quickstart', '#/agents?connect=', '#/budgets', '#/evals']);
    expect(within(started()!).queryByRole('img', { name: 'Done' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull();
  });

  it('checks a step the project has, with its fact, and fills the next one', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR] })] });
    expect(cards().map((c) => c.className).slice(0, 3)).toEqual(['stepc done', 'stepc next', 'stepc']);
    expect(within(cards()[0]).getByRole('img', { name: 'Done' })).toBeTruthy();
    expect(cards()[0].textContent).toContain('1 vendor');
    expect(within(started()!).getByText('1 of 6 done')).toBeTruthy();
    expect(names()[1]).toBe('Add a model');
    // No call yet: still the grid.
    expect(started()!.className).toBe('cl');
  });

  it('folds to one row once the project has a call, with the next step still a link', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ vendors: [VENDOR], models: [MODEL], calls: [CALL] })] });
    expect(started()!.className).toBe('cl fold');
    expect(within(started()!).getByText('3 of 6 done')).toBeTruthy();
    expect(cards().map((c) => c.className)).toEqual(['stepc done', 'stepc done', 'stepc done', 'stepc next', 'stepc', 'stepc']);
    expect(cards()[2].getAttribute('href')).toBe('#/calls');
    expect(cards()[3].getAttribute('href')).toBe('#/agents?connect=');
  });

  it("counts an agent's quota as a budget", async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project({ budgets: [QUOTA] })] });
    const budget = cards()[4];
    expect([budget.className, budget.querySelector('b')!.textContent]).toEqual(['stepc done', 'Set a budget']);
    expect(budget.textContent).toContain('1 budget');
  });

  it("sends the row's six requests once each, in the row's order, and shares the sidebar's inbox read", async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    expect(calls.filter((c) => ROW.includes(c.path)).map((c) => c.path)).toEqual(ROW);
    expect(calls.filter((c) => c.path === '/admin/v1/calls' || c.path === '/admin/v1/eval/runs').map((c) => c.query.get('limit'))).toEqual(['1', '1']);
    expect(calls.filter((c) => c.path === '/admin/v1/inbox').map((c) => c.query.get('limit'))).toEqual(['3']);
    // Everything Home sends is what the app sends here and not at an address with no screen.
    const here = calls.map((c) => `${c.method} ${c.path}`);
    cleanup();
    const shell = (await renderSettled({ hash: '#/nothing', routes: [NO_INBOX] })).calls.map((c) => `${c.method} ${c.path}`);
    expect(here.filter((c) => !shell.includes(c))).toEqual([
      ...ROW.map((p) => `GET ${p}`), 'POST /admin/v1/query', 'GET /admin/v1/spend', 'POST /admin/v1/query', 'GET /admin/v1/traces',
    ]);
  });

  it('leaves out Connect an agent, and the keys read, for a person who is no admin', async () => {
    const { calls } = await renderSettled({ hash: '#/home', routes: [signedInAs('read'), NO_INBOX, ...project()] });
    expect(within(started()!).getByText('0 of 5 done')).toBeTruthy();
    expect(names()).not.toContain('Connect an agent');
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
  });

  it('leaves out a step whose read failed, and keeps the row', async () => {
    const routes = [NO_INBOX, ...project(EVERYTHING).filter((r) => r.path !== '/admin/v1/budgets')];
    await renderSettled({ hash: '#/home', routes });
    expect(within(started()!).getByText('5 of 5 done')).toBeTruthy();
    expect(localStorage.getItem(KEY)).toBeNull();
  });

  it('hides the row on Dismiss, for this project, and Undo shows it again', async () => {
    const { user } = await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project()] });
    await user.click(within(started()!).getByRole('button', { name: 'Dismiss' }));
    expect(started()).toBeNull();
    expect(localStorage.getItem(KEY)).toBe('true');
    const said = screen.getByText('Hid Get started.').closest('.toast') as HTMLElement;
    await user.click(within(said).getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(started()).toBeTruthy());
    expect(localStorage.getItem(KEY)).toBe('false');
  });

  it('hides the row once every step is done, and remembers it', async () => {
    await renderSettled({ hash: '#/home', routes: [NO_INBOX, ...project(EVERYTHING)] });
    await waitFor(() => expect(localStorage.getItem(KEY)).toBe('true'));
    expect(started()).toBeNull();
  });

  it("sends only the keys and the budgets of the row's requests while the row is hidden: the tables list them", async () => {
    // renderSettled clears the storage first, so the answer that signs the person in hides the row before Home mounts.
    const me: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me',
      reply: () => {
        localStorage.setItem(KEY, 'true');
        return { body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };
      },
    };
    const { calls } = await renderSettled({ hash: '#/home', routes: [me, NO_INBOX, ...project()] });
    expect(started()).toBeNull();
    expect(calls.filter((c) => ROW.includes(c.path)).map((c) => c.path)).toEqual(['/admin/v1/keys', '/admin/v1/budgets']);
  });

  describe('Needs you', () => {
    const block = () => screen.getByRole('region', { name: 'Needs you' });
    const rows = () => within(block()).getAllByRole('listitem');
    const said = (li: HTMLElement) => li.querySelector('.hm-it-s')!.textContent;

    it('lists the first three open items the Inbox has, above Get started, with the count and a link to the rest', async () => {
      await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
      const first = await api.get<InboxList>('/admin/v1/inbox', { limit: 3 });
      expect(first.items).toHaveLength(3);
      expect(rows().map(said)).toEqual(first.items.map((it) => sentenceText(it.title)));
      expect(within(block()).getByText(`3 of ${first.counts.open}`)).toBeTruthy();
      const all = within(block()).getByRole('link', { name: `See all ${first.counts.open}` });
      expect([all.getAttribute('href'), all.className]).toEqual(['#/inbox', 'qlink']);
      // Above the row: it comes first in the page.
      expect(block().compareDocumentPosition(started()!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      // The sidebar's count is the same number.
      const nav = screen.getByRole('navigation', { name: 'Sections' });
      expect(within(nav).getByRole('link', { name: /Inbox/ }).querySelector('.count')?.textContent).toBe(String(first.counts.open));
    });

    it('gives each item a status and its own actions, and a toast with Undo after Dismiss', async () => {
      const { user, calls } = await renderSettled({ hash: '#/home', routes: [...inboxRoutes(), ...project()] });
      for (const li of rows()) {
        const mark = li.querySelector('.hm-it-i [role="img"]')!;
        expect(['Failing fail', 'Waiting warn']).toContain(`${mark.getAttribute('aria-label')} ${mark.getAttribute('data-tone')}`);
        expect(within(li).getByRole('button', { name: 'Dismiss' })).toBeTruthy();
        // Home's one filled button is the next step of Get started: an item's actions are drawn as outlines.
        expect(li.querySelector('.hm-it-a > div')?.className).toBe('ib-acts ib-outline');
      }
      const before = said(rows()[0]);
      await user.click(within(rows()[0]).getByRole('button', { name: 'Dismiss' }));
      await waitFor(() => expect(said(rows()[0])).not.toBe(before));
      expect(calls.some((c) => c.method === 'POST' && c.path === '/admin/v1/inbox/dismiss')).toBe(true);
      // The toast is the Inbox's own, in its words.
      const undo = await screen.findByRole('button', { name: 'Undo' });
      expect(undo.closest('.toast')?.querySelector('.toast-m')?.textContent).toBe('Dismissed 1 item. It is under Dismissed.');
      await user.click(undo);
      await waitFor(() => expect(said(rows()[0])).toBe(before));
    });

    it('shows a person with the read role no Dismiss', async () => {
      await renderSettled({ hash: '#/home', routes: [signedInAs('read'), ...inboxRoutes(), ...project()] });
      expect(within(block()).queryByRole('button', { name: 'Dismiss' })).toBeNull();
      expect(within(rows()[0]).getAllByRole('link').length).toBeGreaterThan(0);
    });
  });
});
