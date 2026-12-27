// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { ToastHost } from '../../ui/Toast';
import { KeyStep, type MadeKey } from './KeyStep';
import source from './KeyStep.tsx?raw';

// An invented key, as the server would answer it once.
const SECRET = 'bobr_demo_key_shown_once';

const refuse = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });

// keyRoutes answers POST /admin/v1/keys as the server does for a name in taken (409) and for any other (201).
function keyRoutes(taken: Record<string, string> = {}): FixtureRoute[] {
  return [{
    method: 'POST',
    path: '/admin/v1/keys',
    reply: (req) => {
      const body = JSON.parse(req.body ?? '{}') as { name: string; role: string };
      if (taken[body.name]) return refuse(taken[body.name]);
      return {
        status: 201,
        body: { key: SECRET, api_key: { id: 'key-9', project: 'demo', name: body.name, role: body.role, prefix: 'bobr_demo_ke', created_at: '2026-11-23T12:00:00Z' } },
      };
    },
  }];
}

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

type Props = Omit<Parameters<typeof KeyStep>[0], 'made' | 'onMade'>;

// mount draws the step as its caller would hold it: the made key in the caller's state.
function mount(props: Props = {}, routes: FixtureRoute[] = keyRoutes()) {
  history.replaceState(null, '', '/');
  const sent: ApiRequest[] = [];
  const answer = fixtureTransport([...routes, ...baseFixtures()]);
  setTransport((req) => {
    sent.push(req);
    return answer(req);
  });
  const user = userEvent.setup();
  const onMade = vi.fn();
  function Host() {
    const [made, setMade] = useState<MadeKey>();
    return <KeyStep {...props} made={made} onMade={(k) => { onMade(k); setMade(k); }} />;
  }
  // The toast host is the app's (app.tsx mounts it once): here it draws what "Copy key" says.
  render(<SessionProvider><Host /><ToastHost /></SessionProvider>);
  const posts = () => sent.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys');
  return { user, onMade, posts };
}

const nameField = () => screen.findByLabelText('Key name') as Promise<HTMLInputElement>;

describe('KeyStep', () => {
  it('creates a key under the prefilled name with no client, then shows it once', async () => {
    const { user, onMade, posts } = mount();
    expect((await nameField()).value).toBe('quickstart');
    expect(screen.getByText('A key you already have works too: the snippet reads it from $BOBR_KEY.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('This key is shown once. Copy it now.')).toBeTruthy();
    expect(posts()).toHaveLength(1);
    // No client key at all, never client: ''.
    expect(JSON.parse(posts()[0].body!)).toEqual({ name: 'quickstart', role: 'call' });
    expect(onMade).toHaveBeenCalledWith({ name: 'quickstart', secret: SECRET });
    expect(screen.getByRole('img', { name: 'Created' })).toBeTruthy();
    // The name stays in its field, read-only and in the text font; the secret is in the code font.
    const named = screen.getByLabelText('Key name') as HTMLInputElement;
    expect([named.value, named.readOnly, named.classList.contains('mono')]).toEqual(['quickstart', true, false]);
    const key = screen.getByLabelText('Key') as HTMLInputElement;
    expect([key.value, key.readOnly, key.classList.contains('mono')]).toEqual([SECRET, true, true]);
    // Both are the kit's field: a label over an input with the class input.
    expect([named, key].map((f) => f.classList.contains('input') && f.parentElement!.classList.contains('field'))).toEqual([true, true]);
    expect(screen.queryByRole('button', { name: 'Create a key' })).toBeNull();
    // The button that had the focus is gone: the focus is on the next thing to press, not lost.
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy key' }));
  });

  it('moves no focus for a key its caller already held', () => {
    setTransport(fixtureTransport(baseFixtures()));
    render(<SessionProvider><KeyStep made={{ name: 'quickstart', secret: SECRET }} onMade={() => undefined} /></SessionProvider>);
    expect((screen.getByLabelText('Key') as HTMLInputElement).value).toBe(SECRET);
    expect(document.activeElement).toBe(document.body);
  });

  it('sends the client and the role its caller gives, and never an empty client', async () => {
    const first = mount({ defaultName: 'claude-code', role: 'change', client: 'claude-code' });
    expect((await nameField()).value).toBe('claude-code');
    await first.user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(JSON.parse(first.posts()[0].body!)).toEqual({ name: 'claude-code', role: 'change', client: 'claude-code' });
  });

  it('leaves the client out when its caller passes an empty one', async () => {
    const { user, posts } = mount({ client: '' });
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(Object.keys(JSON.parse(posts()[0].body!) as object)).toEqual(['name', 'role']);
  });

  it('has no note unless its caller asks for one, and then sends none', async () => {
    const { user, posts } = mount();
    await nameField();
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(posts()[0].headers).not.toHaveProperty('X-Bobr-Reason');
  });

  it("takes an optional note under the name and sends it as the write's reason, trimmed", async () => {
    const { user, posts } = mount({ note: true });
    const name = await nameField();
    const note = screen.getByLabelText('Note (optional)') as HTMLInputElement;
    // Under the name, over the button: the order a person fills them in.
    expect(name.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(note.compareDocumentPosition(screen.getByRole('button', { name: 'Create a key' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.type(note, '  for the docs build ');
    // Enter in the note creates, as it does in the name.
    await user.keyboard('{Enter}');
    await screen.findByText('This key is shown once. Copy it now.');
    expect(posts()).toHaveLength(1);
    expect(posts()[0].headers['X-Bobr-Reason']).toBe('for the docs build');
    expect(JSON.parse(posts()[0].body!)).toEqual({ name: 'quickstart', role: 'call' });
    // The made key shows its name and the secret: the note is in the history.
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();
  });

  it('sends no reason for a note left empty, and refuses one the header cannot hold before asking', async () => {
    const empty = mount({ note: true });
    await nameField();
    await empty.user.type(screen.getByLabelText('Note (optional)'), '   ');
    await empty.user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(empty.posts()[0].headers).not.toHaveProperty('X-Bobr-Reason');
    cleanup();
    const long = mount({ note: true });
    await nameField();
    const note = screen.getByLabelText('Note (optional)') as HTMLInputElement;
    fireEvent.change(note, { target: { value: 'x'.repeat(1001) } });
    await long.user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('Keep the note under 1000 bytes, on one line.')).toBeTruthy();
    expect(note.getAttribute('aria-invalid')).toBe('true');
    expect(long.posts()).toHaveLength(0);
    // Typing takes the problem away, and the shorter note goes with the key.
    fireEvent.change(note, { target: { value: 'short' } });
    expect(screen.queryByText('Keep the note under 1000 bytes, on one line.')).toBeNull();
    await long.user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(long.posts()[0].headers['X-Bobr-Reason']).toBe('short');
  });

  it('says a taken name under the field, clears it on typing, and creates under the next name on Enter', async () => {
    const { user, onMade, posts } = mount({}, keyRoutes({ quickstart: 'key "quickstart" already exists' }));
    const field = await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('A key named quickstart already exists. Choose another name.')).toBeTruthy();
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(onMade).not.toHaveBeenCalled();
    await user.type(field, '-2');
    expect(screen.queryByText('A key named quickstart already exists. Choose another name.')).toBeNull();
    await user.keyboard('{Enter}');
    await screen.findByText('This key is shown once. Copy it now.');
    expect(JSON.parse(posts()[1].body!)).toEqual({ name: 'quickstart-2', role: 'call' });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy key' }));
  });

  it("says any other refusal under the field, in the server's words, and one it could not reach in its own", async () => {
    const forbidden: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'only an admin creates a key' } } }),
    };
    const { user, onMade } = mount({}, [forbidden]);
    const field = await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('only an admin creates a key')).toBeTruthy();
    // It is the field's error, not a toast: the form is still there to try again.
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(screen.queryByRole('alert')?.textContent ?? '').not.toContain('only an admin');
    expect(onMade).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Create a key' }).getAttribute('aria-disabled')).toBeNull();
    cleanup();
    // No answer at all (the server is down, the network dropped) is said in bobr's own sentence.
    const down = mount({}, []);
    await nameField();
    setTransport(() => Promise.reject(new TypeError('Failed to fetch')));
    await down.user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('bobr did not answer. Try again.')).toBeTruthy();
  });

  it('holds Create a key while the request runs: a second press and Enter send nothing more', async () => {
    let answer!: () => void;
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: async (req) => {
        await new Promise<void>((done) => { answer = done; });
        const body = JSON.parse(req.body ?? '{}') as { name: string; role: string };
        return { status: 201, body: { key: SECRET, api_key: { id: 'key-9', project: 'demo', name: body.name, role: body.role, prefix: 'bobr_demo_ke', created_at: '2026-11-23T12:00:00Z' } } };
      },
    };
    const { user, onMade, posts } = mount({}, [slow]);
    const field = await nameField();
    const create = screen.getByRole('button', { name: 'Create a key' });
    await user.click(create);
    await waitFor(() => expect(posts()).toHaveLength(1));
    // Held, not disabled: it keeps the focus and says it takes no press.
    expect(create.getAttribute('aria-disabled')).toBe('true');
    await user.click(create);
    field.focus();
    await user.keyboard('{Enter}');
    expect(posts()).toHaveLength(1);
    answer();
    await screen.findByText('This key is shown once. Copy it now.');
    expect(onMade).toHaveBeenCalledTimes(1);
    expect(posts()).toHaveLength(1);
  });

  it("says a former name in the server's words", async () => {
    const { user } = mount({ defaultName: 'ci' }, keyRoutes({ ci: 'key ci is a former name of key ci-2, and its calls count there; pick another name' }));
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText('Key ci is a former name of key ci-2, and its calls count there. Choose another name.')).toBeTruthy();
  });

  it('refuses a name the server would refuse, before asking', async () => {
    const { user, posts } = mount();
    const field = await nameField();
    await user.clear(field);
    await user.type(field, 'Bad Name');
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect(await screen.findByText(/^Use 1 to 128 characters of a-z, 0-9/)).toBeTruthy();
    expect(posts()).toHaveLength(0);
  });

  it("says its caller's line for a key the person already has, and none when its caller has none", async () => {
    const first = mount({ ownKeyLine: 'A key you already have works too: the Config reads it from $BOBR_KEY.' });
    await nameField();
    expect(screen.getByText('A key you already have works too: the Config reads it from $BOBR_KEY.')).toBeTruthy();
    expect(screen.queryByText(/snippet/)).toBeNull();
    cleanup();
    void first;
    mount({ ownKeyLine: null });
    await nameField();
    expect(screen.queryByText(/A key you already have/)).toBeNull();
    expect(document.querySelector('.qs-key-line')).toBeNull();
  });

  it('tells its caller that the key exists, also when the step was closed while the create ran, and hands no secret over then', async () => {
    // answer is set when the request reaches the route; it lets the server make the key.
    let answer: (() => void) | undefined;
    const made = keyRoutes()[0];
    const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(made.reply(req, m)); }) };
    history.replaceState(null, '', '/');
    setTransport(fixtureTransport([held, ...baseFixtures()]));
    const user = userEvent.setup();
    const onMade = vi.fn();
    const onCreated = vi.fn();
    const view = render(<SessionProvider><KeyStep onMade={onMade} onCreated={onCreated} defaultName="late-key" /></SessionProvider>);
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    view.unmount();
    answer!();
    await waitFor(() => expect(onCreated).toHaveBeenCalledTimes(1));
    // Only the name: the secret is shown once, by a step that is still open.
    expect(onCreated.mock.calls[0]).toEqual(['late-key']);
    expect(onMade).not.toHaveBeenCalled();
  });

  it('tells its caller that the key exists when the step is still open, once, beside handing the key over', async () => {
    history.replaceState(null, '', '/');
    setTransport(fixtureTransport([...keyRoutes(), ...baseFixtures()]));
    const user = userEvent.setup();
    const onMade = vi.fn();
    const onCreated = vi.fn();
    render(<SessionProvider><KeyStep onMade={onMade} onCreated={onCreated} /></SessionProvider>);
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(onMade).toHaveBeenCalledWith({ name: 'quickstart', secret: SECRET }));
    expect(onCreated.mock.calls).toEqual([['quickstart']]);
  });

  it('copies the key and says so in a sentence', async () => {
    const { user } = mount();
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await user.click(await screen.findByRole('button', { name: 'Copy key' }));
    await waitFor(async () => expect(await navigator.clipboard.readText()).toBe(SECRET));
    // A toast is role="status"; nothing else in the step is.
    expect((await screen.findByRole('status')).textContent).toContain('Copied the key.');
    // Each toast is a call of its own with a literal, so the wording test reads it.
    expect(source).toContain("toast('Copied the key.')");
    expect(source).toContain("toast({ message: 'Could not copy the key. Select it in the field and copy it.', tone: 'fail' })");
  });

  it('tells anyone below admin to ask an admin, with no form', async () => {
    const { posts } = mount({}, [reader, ...keyRoutes()]);
    expect(await screen.findByText('Ask an admin for a key, then set it as $BOBR_KEY.')).toBeTruthy();
    expect(screen.queryByLabelText('Key name')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Create a key' })).toBeNull();
    expect(posts()).toHaveLength(0);
  });

  it('keeps the key out of storage and the address, and reads no clock', async () => {
    const { user } = mount();
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    const stored = [localStorage, sessionStorage].flatMap((s) => Array.from({ length: s.length }, (_, i) => s.getItem(s.key(i)!) ?? ''));
    expect(stored.join(' ')).not.toContain(SECRET);
    expect(location.href).not.toContain(SECRET);
    expect(source).not.toMatch(/Date\.now|new Date|localStorage|sessionStorage/);
  });
});
