// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ApiObject, CallRow } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { navigate } from '../../shell/route';
import { renderSettled, renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import { keyFixtures } from '../keys/fixtures';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { QUICKSTART } from './Quickstart';
import source from './Quickstart.tsx?raw';
import { POLL_MS } from './useFirstCall';

// An invented key, as the server would answer it once.
const SECRET = 'bobr_demo_key_shown_once';
const ONCE = 'This key is shown once. Copy it now.';

const obj = (kind: string, name: string, spec: object) =>
  ({ project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-23T10:00:00Z', updated_by: 'ana@example.com' }) as unknown as ApiObject;
const OPERATIONS = [obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } })];
const MODELS = [obj('model', 'embed-1', { types: ['embedding'] }), obj('model', 'large-1', { types: ['chat'] })];
const ARRIVED: CallRow = {
  id: 'c-1', call_id: 'c-1', started_at: '2026-11-23T12:00:05Z', operation: 'support.reply', model: 'large-1', vendor: 'fake-a',
  status: 'ok', latency_ms: 812, cost_usd: 0.0042,
};

// world is a project: its operations and models, a ledger the test adds calls to, and a server that makes keys.
// Anything else the Calls page behind the sheet asks answers 404, which it draws as an error or as nothing.
function world(over: { operations?: ApiObject[]; models?: ApiObject[]; role?: string } = {}) {
  const ledger: CallRow[] = [];
  const routes: FixtureRoute[] = [
    ...(over.role
      ? [{ method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: over.role } }) }]
      : []),
    {
      method: 'GET',
      path: '/admin/v1/calls',
      reply: (req) => {
        const caller = /^caller:(.+)$/.exec(req.query.get('q') ?? '')?.[1];
        const rows = ledger.filter((r) => !caller || r.caller === caller);
        return { body: { calls: rows.slice(0, Number(req.query.get('limit') ?? 50)), next_cursor: '' } };
      },
    },
    { method: 'GET', path: '/admin/v1/objects/operation', reply: () => ({ body: over.operations ?? OPERATIONS }) },
    { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: over.models ?? MODELS }) },
    {
      method: 'POST',
      path: '/admin/v1/keys',
      reply: (req) => {
        const body = JSON.parse(req.body ?? '{}') as { name: string; role: string };
        return {
          status: 201,
          body: { key: SECRET, api_key: { id: 'key-9', project: 'demo', name: body.name, role: body.role, prefix: 'bobr_demo_ke', created_at: '2026-11-23T12:00:00Z' } },
        };
      },
    },
  ];
  return { ledger, routes };
}

const sheet = () => screen.findByRole('dialog', { name: 'Send your first call' });
// code is the snippet as it reads, its filled values included.
const code = (el: HTMLElement) => within(el).getByRole('group', { name: 'Snippet' }).querySelector('pre')!.textContent!;
const stored = () => [localStorage, sessionStorage].flatMap((s) => Array.from({ length: s.length }, (_, i) => s.getItem(s.key(i)!) ?? '')).join(' ');

describe('the quickstart sheet', () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('opens at its address with four steps, curl picked, and a snippet filled with the address, the operation and its model', async () => {
    expect(QUICKSTART).toBe('#/quickstart');
    await renderSettled({ routes: world().routes, hash: QUICKSTART });
    const s = await sheet();
    expect(within(s).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['How you call', 'Key', 'Snippet', 'First call']);
    const group = within(s).getByRole('radiogroup', { name: 'How you call' });
    expect(within(group).getAllByRole('radio').map((r) => [r.getAttribute('value'), (r as HTMLInputElement).checked])).toEqual([
      ['curl', true], ['openai', false], ['anthropic', false], ['langchain', false], ['vercel', false],
    ]);
    const agent = within(s).getByRole('link', { name: 'An agent' });
    // It is the kit's outline button as a link, never a violet link.
    expect([agent.getAttribute('href'), agent.classList.contains('link'), agent.classList.contains('out')]).toEqual(['#/agents?connect=', false, true]);
    expect(group.querySelectorAll('label svg')).toHaveLength(5);
    await waitFor(() => expect(code(s)).toContain('"model": "large-1"'));
    expect(code(s)).toContain(`curl ${location.origin}/v1/chat/completions`);
    expect(code(s)).toContain('-H "X-Bobr-Operation: support.reply"');
    // No key was made here: the snippet reads the one the person has.
    expect(code(s)).toContain('-H "Authorization: Bearer $BOBR_KEY"');
    expect(within(s).getByRole('status').textContent).toContain('Waiting for the first call...');
    expect(within(s).getByText('Stay on this sheet. The call shows here when it lands.')).toBeTruthy();
  });

  it('has the bar of a sheet a person reads: the title, one button named Close and the one filled button', async () => {
    await renderSettled({ routes: world().routes, hash: QUICKSTART });
    const s = await sheet();
    expect(within(s).getByRole('heading', { level: 2 }).textContent).toBe('Send your first call');
    // The outline button is the one named Close. The sheet's chevron is still drawn after it, for the pointer:
    // a screen reader and the Tab key do not get a second Close.
    const closes = within(s).getAllByRole('button', { name: 'Close' });
    expect(closes.map((b) => b.classList.contains('out'))).toEqual([true]);
    expect(s.querySelector('.ph-x')!.getAttribute('aria-hidden')).toBe('true');
    const filled = [...s.querySelectorAll('.btn.pri')];
    expect(filled.map((b) => b.textContent)).toEqual(['Copy snippet']);
    expect(within(s).queryByRole('button', { name: 'Open the call' })).toBeNull();
    // Nothing on the sheet is a violet link.
    expect(s.querySelector('a.link')).toBeNull();
  });

  it('shows the languages of the way picked, and Copy snippet copies the tab that shows', async () => {
    const { user } = await renderSettled({ routes: world().routes, hash: QUICKSTART });
    const s = await sheet();
    await user.click(within(s).getByRole('radio', { name: 'OpenAI SDK' }));
    const snippet = within(s).getByRole('group', { name: 'Snippet' });
    expect(within(snippet).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Python', 'TypeScript']);
    expect(code(s)).toContain('from openai import OpenAI');
    await user.click(within(snippet).getByRole('tab', { name: 'TypeScript' }));
    await user.click(within(s).getByRole('button', { name: 'Copy snippet' }));
    // The toast is a sentence: verb first, with its period.
    expect(await screen.findByText('Copied the snippet.')).toBeTruthy();
    const copied = await navigator.clipboard.readText();
    expect(copied).toContain('import OpenAI from "openai";');
    expect(copied).toContain(`baseURL: "${location.origin}/v1",`);
    expect(copied).toContain('apiKey: process.env.BOBR_KEY,');
    expect(copied).toContain('model: "large-1",');
    expect(copied).not.toContain('{{');
    // A way with one language has no tabs, and the first way's tab is not carried into it.
    await user.click(within(s).getByRole('radio', { name: 'LangChain' }));
    expect(within(snippet).queryByRole('tab')).toBeNull();
    expect(code(s)).toContain('from langchain_openai import ChatOpenAI');
  });

  it('says in a sentence that the copy failed, and where to copy instead', async () => {
    const { user } = await renderSettled({ routes: world().routes, hash: QUICKSTART });
    const s = await sheet();
    await waitFor(() => expect(code(s)).toContain('"model": "large-1"'));
    // The browser refuses the clipboard, as it does on plain http.
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(new Error('denied'));
    await user.click(within(s).getByRole('button', { name: 'Copy snippet' }));
    const said = await screen.findByText('Could not copy the snippet. Use the copy button on it.');
    // A toast that says something failed is an alert, and stays until it is dismissed.
    expect(said.closest('[role="alert"]')).toBeTruthy();
    // Each toast is a call of its own with a literal, so the wording test reads it.
    expect(source).toContain("toast('Copied the snippet.')");
    expect(source).toContain("toast({ message: 'Could not copy the snippet. Use the copy button on it.', tone: 'fail' })");
  });

  it('fills the key made here into the snippet, waits for that key, and opens the call that arrives', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const w = world();
    const { user, calls } = renderWithApp({ routes: w.routes, hash: QUICKSTART });
    const s = await sheet();
    expect(((await within(s).findByLabelText('Key name')) as HTMLInputElement).value).toBe('quickstart');
    await user.click(within(s).getByRole('button', { name: 'Create a key' }));
    expect(await within(s).findByText(ONCE)).toBeTruthy();
    const sent = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/keys')!;
    expect(JSON.parse(sent.body!)).toEqual({ name: 'quickstart', role: 'call' });
    expect(code(s)).toContain(`-H "Authorization: Bearer ${SECRET}"`);
    expect(code(s)).not.toContain('$BOBR_KEY');
    const polls = () => calls.filter((c) => c.path === '/admin/v1/calls' && c.query.get('q') === 'caller:quickstart');
    await waitFor(() => expect(polls().length).toBeGreaterThan(0));
    expect(polls()[0].query.get('limit')).toBe('1');
    w.ledger.unshift({ ...ARRIVED, caller: 'quickstart' });
    await act(() => vi.advanceTimersByTimeAsync(POLL_MS));
    expect(await within(s).findByText('The first call arrived')).toBeTruthy();
    const card = s.querySelector('.qs-call') as HTMLElement;
    for (const text of ['support.reply', 'large-1', '812 ms', '$0.0042']) expect(within(card).getByText(text)).toBeTruthy();
    // The one filled button is now the way to the call.
    expect(within(s).queryByRole('button', { name: 'Copy snippet' })).toBeNull();
    const open = within(s).getByRole('button', { name: 'Open the call' });
    expect(open.className).toContain('pri');
    await user.click(open);
    await waitFor(() => expect(location.hash).toBe('#/calls/c-1'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send your first call' })).toBeNull());
  });

  it('is "Send a call" in a project that has calls: the sheet and its last step wait for the call, not the first one', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const w = world();
    // The ledger holds a call another key sent, before the sheet opens.
    w.ledger.push({ ...ARRIVED, id: 'c-0', call_id: 'c-0', started_at: '2026-11-23T11:00:00Z', caller: 'checkout-web' });
    const { user, calls } = renderWithApp({ routes: w.routes, hash: QUICKSTART });
    // The title is the words of the button that opens the sheet.
    const s = await screen.findByRole('dialog', { name: 'Send a call' });
    expect(within(s).getByRole('heading', { level: 2 }).textContent).toBe('Send a call');
    expect(within(s).getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual(['How you call', 'Key', 'Snippet', 'The call']);
    const last = within(s).getByRole('region', { name: 'The call' });
    expect(within(last).getByRole('status').textContent).toContain('Waiting for the call...');
    expect(within(last).getByText('Stay on this sheet. The call shows here when it lands.')).toBeTruthy();
    // The call already in the ledger is not the one the sheet waits for.
    expect(s.querySelector('.qs-call')).toBeNull();
    await user.click(await within(s).findByRole('button', { name: 'Create a key' }));
    expect(await within(s).findByText(ONCE)).toBeTruthy();
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/calls' && c.query.get('q') === 'caller:quickstart')).toBe(true));
    expect(within(last).getByRole('status').textContent).toContain('Waiting for the call...');
    w.ledger.unshift({ ...ARRIVED, caller: 'quickstart' });
    await act(() => vi.advanceTimersByTimeAsync(POLL_MS));
    expect(await within(last).findByText('The call arrived')).toBeTruthy();
    expect(within(s.querySelector('.qs-call') as HTMLElement).getByRole('button', { name: 'Copy the call id c-1' })).toBeTruthy();
    // Nothing on the sheet said "first call", before the ledger answered or after.
    expect(s.textContent).not.toMatch(/first call/i);
    expect(screen.queryByRole('dialog', { name: 'Send your first call' })).toBeNull();
    expect(screen.getByRole('dialog', { name: 'Send a call' })).toBe(s);
  });

  it('returns to the page it was opened from when it closes: Home, not Calls', async () => {
    const { user } = await renderSettled({ routes: world().routes, hash: '#/home' });
    await screen.findByRole('heading', { level: 1, name: 'Home' });
    // Home's first-call step is a link to the sheet's address.
    act(() => navigate(QUICKSTART));
    const s = await sheet();
    const entries = history.length;
    await user.click(within(s).getAllByRole('button', { name: 'Close' })[0]);
    await waitFor(() => expect(location.hash).toBe('#/home'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send your first call' })).toBeNull());
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeTruthy();
    // Closing went back: it added no entry, so Back from Home does not open the sheet again.
    expect(history.length).toBe(entries);
  });

  it('forgets the key when it closes: reopened, it shows none, and no storage or address ever held it', async () => {
    const { user } = await renderSettled({ routes: world().routes, hash: QUICKSTART });
    let s = await sheet();
    await user.click(await within(s).findByRole('button', { name: 'Create a key' }));
    await within(s).findByText(ONCE);
    expect((within(s).getByLabelText('Key', { selector: 'input' }) as HTMLInputElement).value).toBe(SECRET);
    expect(code(s)).toContain(SECRET);
    expect(stored()).not.toContain(SECRET);
    expect(location.href).not.toContain(SECRET);
    await user.click(within(s).getAllByRole('button', { name: 'Close' })[0]);
    await waitFor(() => expect(location.hash).toBe('#/calls'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Send your first call' })).toBeNull());
    act(() => navigate(QUICKSTART));
    s = await sheet();
    // The step starts over: the name can be typed again, and no key shows.
    const name = (await within(s).findByLabelText('Key name')) as HTMLInputElement;
    expect([name.value, name.readOnly]).toEqual(['quickstart', false]);
    // The section is named "Key" too, so the field is asked for as an input.
    expect(within(s).queryByLabelText('Key', { selector: 'input' })).toBeNull();
    expect(within(s).queryByText(ONCE)).toBeNull();
    expect(code(s)).not.toContain(SECRET);
    expect(code(s)).toContain('$BOBR_KEY');
    expect(stored()).not.toContain(SECRET);
  });

  it('closes to Calls on Escape', async () => {
    const { user } = await renderSettled({ routes: world().routes, hash: QUICKSTART });
    await sheet();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(location.hash).toBe('#/calls'));
  });

  it('gives anyone below admin no key form, and a snippet that reads their own key', async () => {
    await renderSettled({ routes: world({ role: 'read' }).routes, hash: QUICKSTART });
    const s = await sheet();
    expect(await within(s).findByText('Ask an admin for a key, then set it as $BOBR_KEY.')).toBeTruthy();
    expect(within(s).queryByRole('button', { name: 'Create a key' })).toBeNull();
    expect(code(s)).toContain('Bearer $BOBR_KEY');
  });

  it('says to add a model when the project has none, and names no operation', async () => {
    await renderSettled({ routes: world({ operations: [], models: [] }).routes, hash: QUICKSTART });
    const s = await sheet();
    expect(await within(s).findByText(/This project has no chat model yet\./)).toBeTruthy();
    expect(within(s).getByRole('link', { name: 'Add a model' }).getAttribute('href')).toBe('#/models');
    expect(code(s)).toContain('"model": "your-model"');
    expect(code(s)).not.toContain('X-Bobr-Operation');
  });

  it('does not say the project has no model when its models could not be read', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) };
    await renderSettled({ routes: [down, ...world({ operations: [] }).routes], hash: QUICKSTART });
    const s = await sheet();
    expect(code(s)).toContain('"model": "your-model"');
    expect(within(s).queryByText(/This project has no chat model yet\./)).toBeNull();
    expect(within(s).queryByRole('link', { name: 'Add a model' })).toBeNull();
  });

  it('finishes in the emptied demo too: every list is empty, and the call of the key made here still arrives', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { user } = renderWithApp({ routes: [...callFixtures, ...keyFixtures(), ...registryFixtures], search: 'fixture=empty', hash: QUICKSTART });
    const s = await sheet();
    // The emptied project has no model and no operation.
    expect(await within(s).findByText(/This project has no chat model yet\./)).toBeTruthy();
    expect(code(s)).not.toContain('X-Bobr-Operation');
    await user.click(await within(s).findByRole('button', { name: 'Create a key' }));
    await within(s).findByText(ONCE);
    expect(within(s).getByRole('status').textContent).toContain('Waiting for the first call...');
    // The demo's ledger answers the third read for a new key with a call by it (src/screens/calls/fixtures.ts),
    // and the emptied demo keeps the calls of a key made in it (src/fixtures/empty.ts).
    await act(() => vi.advanceTimersByTimeAsync(POLL_MS * 2));
    expect(await within(s).findByText('The first call arrived')).toBeTruthy();
    expect(within(s).getByRole('button', { name: 'Open the call' })).toBeTruthy();
  });
});
