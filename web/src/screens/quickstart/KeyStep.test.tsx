// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { ToastHost } from '../../ui/Toast';
import shownOnce from '../agents/Agents.tsx?raw';
import { CreateKeyButton, KeyStep, type KeyStepState, type MadeKey, toastKeyCreated } from './KeyStep';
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
    expect(onMade).toHaveBeenCalledWith({ name: 'quickstart', secret: SECRET, role: 'call' });
    expect(screen.getByRole('img', { name: 'Created' })).toBeTruthy();
    // The name's field went with the form: the name is said by the done card. The secret is in the code font, in
    // the kit's field: a label over an input with the class input.
    expect(screen.queryByLabelText('Key name')).toBeNull();
    const key = screen.getByLabelText('Key') as HTMLInputElement;
    expect([key.value, key.readOnly, key.classList.contains('mono')]).toEqual([SECRET, true, true]);
    expect(key.classList.contains('input') && key.parentElement!.classList.contains('field')).toBe(true);
    expect(screen.queryByRole('button', { name: 'Create a key' })).toBeNull();
    // The button that had the focus is gone: the focus is on the next thing to press, not lost.
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy key' }));
    // The warning is the kit's amber note, and the one sentence the app says of a new key.
    expect(screen.getByText('This key is shown once. Copy it now.').closest('p')!.className).toBe('note warn');
    // The step itself says nothing in a toast: the surface that holds it does, when it closes.
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('says a made key in a done card: the passing mark, its name, "Created just now" and a labelled Copy key', async () => {
    const { user } = mount({ defaultName: 'ci-runner' });
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    const mark = await screen.findByRole('img', { name: 'Created' });
    const card = mark.closest('.qs-made') as HTMLElement;
    // The card reads in order: the mark, the name the server answered over when it was made, then the button.
    expect([...card.children].map((c) => c.textContent)).toEqual(['', 'ci-runnerCreated just now', 'Copy key']);
    const name = within(card).getByText('ci-runner');
    expect([name.tagName, name.className]).toEqual(['B', '']); // a name, so in the text face: the key itself is the code
    expect(within(card).getByText('Created just now').tagName).toBe('SMALL');
    // One button copies, and its name is the words on it: the kit's small outline button with the copy icon.
    const copies = screen.getAllByRole('button', { name: 'Copy key' });
    expect(copies).toHaveLength(1);
    expect([card.contains(copies[0]), copies[0].textContent, copies[0].className, copies[0].getAttribute('aria-label'), copies[0].querySelector('svg') !== null])
      .toEqual([true, 'Copy key', 'btn out sm', null, true]);
    expect(document.activeElement).toBe(copies[0]);
    // The key itself is under the card as before: once, in its read-only field, over the same warning.
    const key = screen.getByLabelText('Key') as HTMLInputElement;
    const warning = screen.getByText('This key is shown once. Copy it now.');
    expect([key.value, key.readOnly]).toEqual([SECRET, true]);
    expect(card.compareDocumentPosition(key) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(key.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getAllByText('This key is shown once. Copy it now.')).toHaveLength(1);
    await user.click(copies[0]);
    await waitFor(async () => expect(await navigator.clipboard.readText()).toBe(SECRET));
  });

  it('leaves the field of a made key out when told to, and keeps its card, its Copy key and the warning', async () => {
    const { user } = mount({ defaultName: 'ci-runner', keyField: false });
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    const mark = await screen.findByRole('img', { name: 'Created' });
    // For a caller that shows the key in a place of its own: here it is in no field, so on the screen once.
    expect(screen.queryByLabelText('Key')).toBeNull();
    expect(document.querySelector('.ag-shown-row')).toBeNull();
    expect(document.body.textContent).not.toContain(SECRET);
    expect(screen.getByText('This key is shown once. Copy it now.')).toBeTruthy();
    // The done card still copies it.
    await user.click(within(mark.closest('.qs-made') as HTMLElement).getByRole('button', { name: 'Copy key' }));
    await waitFor(async () => expect(await navigator.clipboard.readText()).toBe(SECRET));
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
    expect(await screen.findByText('Use 1 to 128 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit.')).toBeTruthy();
    expect(posts()).toHaveLength(0);
  });

  it('shows any other error in the form, not under the name, and takes it away on the next try', async () => {
    let refuse403 = true;
    const made = keyRoutes()[0];
    const flaky: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: (req, m) => (refuse403 ? { status: 403, body: { error: { code: 'forbidden', message: 'this key cannot create keys' } } } : made.reply(req, m)),
    };
    const { user, onMade, posts } = mount({}, [flaky]);
    const field = await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    const alert = await screen.findByRole('alert');
    expect([alert.textContent, alert.className]).toEqual(['this key cannot create keys', 'field-err']);
    // The name is not what was wrong: its field is not marked, and the button can be pressed again.
    expect(field.getAttribute('aria-invalid')).toBeNull();
    expect(field.getAttribute('aria-describedby')).toBeNull();
    expect(onMade).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'Create a key' }).getAttribute('aria-disabled')).toBeNull();
    refuse403 = false;
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await screen.findByText('This key is shown once. Copy it now.');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(posts()).toHaveLength(2);
  });

  it('says bobr did not answer when the request never reached it', async () => {
    const down: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: () => Promise.reject(new TypeError('Failed to fetch')) };
    const { user } = mount({}, [down]);
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    expect((await screen.findByRole('alert')).textContent).toBe('bobr did not answer. Try again.');
  });

  it('disables Create a key while the request runs: a second press and Enter send nothing more', async () => {
    let answer: (() => void) | undefined;
    const made = keyRoutes()[0];
    const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(made.reply(req, m)); }) };
    const { user, posts } = mount({}, [held]);
    const field = await nameField();
    const button = screen.getByRole('button', { name: 'Create a key' });
    expect(button.getAttribute('aria-disabled')).toBeNull();
    await user.click(button);
    await waitFor(() => expect(answer).toBeDefined());
    // Held, not gone: the button keeps the focus and takes no press.
    expect(button.getAttribute('aria-disabled')).toBe('true');
    await user.click(button);
    field.focus();
    await user.keyboard('{Enter}');
    expect(posts()).toHaveLength(1);
    answer!();
    await screen.findByText('This key is shown once. Copy it now.');
    expect(posts()).toHaveLength(1);
  });

  it('turns the name off while the request runs, and on again when the server refuses', async () => {
    let answer: (() => void) | undefined;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: () => new Promise((r) => { answer = () => r(refuse('key "quickstart" already exists')); }),
    };
    const { user, posts } = mount({}, [held]);
    const field = await nameField();
    expect(field.readOnly).toBe(false);
    field.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(answer).toBeDefined());
    // Read-only, not disabled: the field keeps the focus, so the refusal lands under the field the person is in.
    expect([field.readOnly, field.disabled]).toEqual([true, false]);
    await user.keyboard('-2');
    expect(field.value).toBe('quickstart');
    await act(async () => answer!());
    expect(await screen.findByText('A key named quickstart already exists. Choose another name.')).toBeTruthy();
    expect(field.readOnly).toBe(false);
    expect(document.activeElement).toBe(field);
    expect(posts()).toHaveLength(1);
  });

  it('hands over the role the server answered for the key, not the one its caller holds now', async () => {
    // A server that made the key with another role than the one asked for.
    const asRead: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: (req) => ({
        status: 201,
        body: { key: SECRET, api_key: { id: 'key-9', project: 'demo', name: (JSON.parse(req.body!) as { name: string }).name, role: 'read', prefix: 'bobr_demo_ke', created_at: '2026-11-23T12:00:00Z' } },
      }),
    };
    const { user, onMade, posts } = mount({ role: 'admin' }, [asRead]);
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(onMade).toHaveBeenCalledWith({ name: 'quickstart', secret: SECRET, role: 'read' }));
    expect(JSON.parse(posts()[0].body!)).toEqual({ name: 'quickstart', role: 'admin' });
  });

  it("says its caller's line for a key the person already has, and none when its caller has none", async () => {
    const first = mount({ ownKeyLine: 'A key you already have works too: the config reads it from $BOBR_KEY.' });
    await nameField();
    expect(screen.getByText('A key you already have works too: the config reads it from $BOBR_KEY.')).toBeTruthy();
    expect(screen.queryByText(/snippet/)).toBeNull();
    cleanup();
    void first;
    mount({ ownKeyLine: null });
    await nameField();
    expect(screen.queryByText(/A key you already have/)).toBeNull();
    expect(document.querySelector('.qs-key-line')).toBeNull();
  });

  it('tells its caller that the key exists, also when the step was closed while the create ran: no secret then, and a toast in its place', async () => {
    // answer is set when the request reaches the route; it lets the server make the key.
    let answer: (() => void) | undefined;
    const made = keyRoutes()[0];
    const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(made.reply(req, m)); }) };
    history.replaceState(null, '', '/');
    setTransport(fixtureTransport([held, ...baseFixtures()]));
    const user = userEvent.setup();
    const onMade = vi.fn();
    const onCreated = vi.fn();
    // The surface closes, and the app with its toasts stays.
    function Host() {
      const [open, setOpen] = useState(true);
      return (
        <>
          {open && <KeyStep onMade={onMade} onCreated={onCreated} defaultName="late-key" />}
          <button type="button" onClick={() => setOpen(false)}>Close the surface</button>
          <ToastHost />
        </>
      );
    }
    render(<SessionProvider><Host /></SessionProvider>);
    await nameField();
    await user.click(screen.getByRole('button', { name: 'Create a key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(screen.getByRole('button', { name: 'Close the surface' }));
    expect(screen.queryByRole('status')).toBeNull();
    answer!();
    await waitFor(() => expect(onCreated).toHaveBeenCalledTimes(1));
    // Only the name: the secret is shown once, by a step that is still open.
    expect(onCreated.mock.calls[0]).toEqual(['late-key']);
    expect(onMade).not.toHaveBeenCalled();
    // Nothing on screen says "Created" any more, so the toast does.
    expect((await screen.findByRole('status')).textContent).toContain('Created the key late-key.');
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
    await waitFor(() => expect(onMade).toHaveBeenCalledWith({ name: 'quickstart', secret: SECRET, role: 'call' }));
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
    // Each toast is a call of its own with a literal, so the wording test reads it. They are the shown-once
    // part's, which every way to make a key draws.
    expect(shownOnce).toContain("toast('Copied the key.')");
    expect(shownOnce).toContain("toast({ message: 'Could not copy the key. Select it in the field and copy it.', tone: 'fail' })");
  });

  it('says a made key in one toast, a sentence with the article and a period', () => {
    render(<ToastHost />);
    act(() => toastKeyCreated('ci-runner'));
    expect(screen.getByRole('status').textContent).toContain('Created the key ci-runner.');
    expect(source).toContain('toast(`Created the key ${name}.`)');
  });

  it('tells anyone below admin to ask an admin, with no form', async () => {
    const { posts } = mount({}, [reader, ...keyRoutes()]);
    expect(await screen.findByText('Ask an admin for a key, then set it as $BOBR_KEY.')).toBeTruthy();
    expect(screen.queryByLabelText('Key name')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Create a key' })).toBeNull();
    expect(posts()).toHaveLength(0);
  });

  describe('as the form of a sheet', () => {
    // A sheet holds the step as a form and draws its filled button in its own bar.
    function sheet(props: Props = {}, routes: FixtureRoute[] = keyRoutes()) {
      history.replaceState(null, '', '/');
      const sent: ApiRequest[] = [];
      const answer = fixtureTransport([...routes, ...baseFixtures()]);
      setTransport((req) => {
        sent.push(req);
        return answer(req);
      });
      const states: KeyStepState[] = [];
      function Host() {
        const [made, setMade] = useState<MadeKey>();
        const [state, setState] = useState<KeyStepState>({ busy: false, named: false });
        return (
          <>
            <header>{!made && <CreateKeyButton form="key-form" state={state} />}</header>
            <KeyStep {...props} form="key-form" made={made} onMade={setMade} onState={(s) => { states.push(s); setState(s); }} />
          </>
        );
      }
      render(<SessionProvider><Host /></SessionProvider>);
      return { user: userEvent.setup(), states, posts: () => sent.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys') };
    }

    it('draws no button of its own: the bar\'s filled one submits it', async () => {
      const { user, posts } = sheet({ note: true });
      const field = await nameField();
      const form = field.closest('form')!;
      expect(form.id).toBe('key-form');
      expect(form.querySelector('button')).toBeNull();
      const button = screen.getByRole('button', { name: 'Create a key' }) as HTMLButtonElement;
      expect([button.className, button.type, button.getAttribute('form'), button.closest('header') !== null]).toEqual(['btn pri', 'submit', 'key-form', true]);
      await user.click(button);
      await screen.findByText('This key is shown once. Copy it now.');
      expect(posts()).toHaveLength(1);
      expect(JSON.parse(posts()[0].body!)).toEqual({ name: 'quickstart', role: 'call' });
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Copy key' }));
    });

    it('creates once on Enter in the name', async () => {
      const { user, posts } = sheet();
      (await nameField()).focus();
      await user.keyboard('{Enter}');
      await screen.findByText('This key is shown once. Copy it now.');
      expect(posts()).toHaveLength(1);
    });

    it('tells the bar when it has a name and while the request runs', async () => {
      let answer: (() => void) | undefined;
      const made = keyRoutes()[0];
      const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(made.reply(req, m)); }) };
      const { user, states } = sheet({ defaultName: '' }, [held]);
      const field = await nameField();
      const button = screen.getByRole('button', { name: 'Create a key' }) as HTMLButtonElement;
      expect(states.at(-1)).toEqual({ busy: false, named: false });
      expect(button.disabled).toBe(true);
      // Spaces are no name.
      await user.type(field, '  ');
      expect(button.disabled).toBe(true);
      await user.type(field, 'ci-runner');
      expect(states.at(-1)).toEqual({ busy: false, named: true });
      expect(button.disabled).toBe(false);
      await user.click(button);
      await waitFor(() => expect(states.at(-1)).toEqual({ busy: true, named: true }));
      expect(button.getAttribute('aria-disabled')).toBe('true');
      answer!();
      await screen.findByText('This key is shown once. Copy it now.');
    });

    it('sends the name trimmed, and a tenant with a call key only', async () => {
      const call = sheet({ defaultName: ' shop-web ', tenant: ' tenant-a ' });
      await nameField();
      await call.user.click(screen.getByRole('button', { name: 'Create a key' }));
      await screen.findByText('This key is shown once. Copy it now.');
      expect(JSON.parse(call.posts()[0].body!)).toEqual({ name: 'shop-web', role: 'call', tenant: 'tenant-a' });
      cleanup();
      const change = sheet({ defaultName: 'release-bot', role: 'change', tenant: 'tenant-a' });
      await nameField();
      await change.user.click(screen.getByRole('button', { name: 'Create a key' }));
      await screen.findByText('This key is shown once. Copy it now.');
      expect(JSON.parse(change.posts()[0].body!)).toEqual({ name: 'release-bot', role: 'change' });
      cleanup();
      const none = sheet({ tenant: '   ' });
      await nameField();
      await none.user.click(screen.getByRole('button', { name: 'Create a key' }));
      await screen.findByText('This key is shown once. Copy it now.');
      expect(JSON.parse(none.posts()[0].body!)).toEqual({ name: 'quickstart', role: 'call' });
    });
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
