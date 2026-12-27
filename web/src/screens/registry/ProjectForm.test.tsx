// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { backToForm, formAlert, GENERAL, openForm, reviewForm, saveChanges, saveForm } from '../../test/settingsForm';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// STORED holds blocks no field here touches (defaults, observability) and a key the app does not know: a save
// keeps them.
const STORED = {
  defaults: { thinking: 'low' },
  observability: { channels: { ops: { type: 'slack', url_ref: 'ops-slack' } } },
  from_a_newer_server: { kept: true },
  capture_days: 7,
  members: { 'ana@example.com': 'admin', '@example.com': 'read' },
};

interface Setup { settings?: Record<string, unknown> | null; role?: 'read' | 'change' | 'admin' }

// serve answers the registry lists, writes of objects and secrets (recorded in writes), and /admin/v1/me as
// ana@example.com with role. A real write is stored, so the page shows it after a save.
function serve({ settings = STORED, role = 'admin' }: Setup = {}) {
  const writes: ApiRequest[] = [];
  const objects: Record<string, ReturnType<typeof obj>[]> = {
    operation: [obj('operation', 'billing.charge', { group: 'billing', type: 'chat' }), obj('operation', 'support.reply', { group: 'support', type: 'chat' })],
    group: [obj('group', 'billing', {}), obj('group', 'support', {})],
    settings: settings ? [obj('settings', 'project', settings, 3)] : [],
  };
  const routes: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role } }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = objects[m![1]]?.find((o) => o.name === m![2]);
        if (body.expected_version !== (current?.version ?? 0)) return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        const saved = obj(m![1], m![2], body.spec, (current?.version ?? 0) + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) objects[m![1]] = [saved];
        return {
          body: {
            object: saved,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind: m![1], name: m![2], version: saved.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    { method: 'GET', path: '/admin/v1/secrets', reply: () => ({ body: { secrets: [{ name: 'hook-secret', updated_at: '2026-11-02T08:00:00Z' }] } }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/secrets\/([^/]+)$/,
      reply: (req) => {
        writes.push(req);
        return { body: { vendors: [] } };
      },
    },
  ];
  return { routes, writes };
}

const puts = (writes: ApiRequest[]) => writes.filter((w) => w.method === 'PUT' && w.path.startsWith('/admin/v1/objects/'));
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const section = (drawer: HTMLElement, title: string) => within(drawer).getByRole('region', { name: title }) as HTMLElement;
const headings = (drawer: HTMLElement) => [...drawer.querySelectorAll('.fsec h3')].map((h) => h.textContent);
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent ?? '');
const footerAlert = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).queryByRole('alert')?.textContent;
// memberRows are the members Settings > Access lists, each its who-part then its role.
const memberRows = () => [...document.querySelectorAll('.rg-member')].map((m) => m.textContent);
// A review line is a sentence: no brace, bracket or quote of a JSON value.
const expectWords = (lines: string[]) => {
  expect(lines.length).toBeGreaterThan(0);
  expect(lines.join(' ')).not.toMatch(/[{}[\]"]/);
};

// open presses the page header's Edit and returns the drawer: the sheet Members and roles opens, with the members
// and what only admins may change. The other sections are a form on the page, Settings > General, which the second
// group of tests opens (../../test/settingsForm.ts).
async function open(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: 'Project settings' });
}

// review presses Review changes, waits for the dry run's answer and returns the lines it says.
async function review(user: UserEvent, drawer: HTMLElement): Promise<string[]> {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
  return linesOf(drawer);
}

// save types the note when one is given, presses verb and waits for the drawer to close.
async function save(user: UserEvent, drawer: HTMLElement, note?: string, verb = 'Save project settings') {
  if (note) await user.type(within(drawer).getByLabelText('Note (optional)'), note);
  await user.click(button(drawer, verb));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
}

describe('project settings form', () => {
  it('offers Copy as JSON in the More menu, and no Delete: the settings are never deleted', async () => {
    const { routes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const writeText = vi.fn<(text: string) => Promise<void>>(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const drawer = await open(user);
    await user.click(button(drawer, 'More'));
    const items = within(await screen.findByRole('menu')).getAllByRole('menuitem');
    expect(items).toHaveLength(1);
    expect(items[0].textContent).toContain('Copy as JSON');
    await user.click(items[0]);
    expect(writeText).toHaveBeenCalledWith(JSON.stringify(STORED, null, 2));
    expect(await within(drawer).findByText('Copied the project settings as JSON.')).toBeTruthy();
  });

  it("opens the members and what only admins may change from Settings > Access's Edit", async () => {
    const { routes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const drawer = await open(user);
    expectFormFirst(drawer);
    expect(headings(drawer)).toEqual(['Members', 'Only admins may change']);
    expect([...drawer.querySelectorAll<HTMLInputElement>('[aria-label^="Email or domain"]')].map((i) => i.value))
      .toEqual(['ana@example.com', '@example.com']);
  });

  it('adds a member: a dry run, then the whole spec, and the page lists it; removing it sends the note typed', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const drawer = await open(user);
    const members = section(drawer, 'Members');
    expect(within(members).getByText('You')).toBeTruthy();
    await user.click(button(members, 'Add a member'));
    const who = within(members).getByRole('textbox', { name: 'Email or domain 3' });
    expect(document.activeElement).toBe(who);
    await user.type(who, 'bo@example.com');
    await user.selectOptions(within(members).getByRole('combobox', { name: 'Role 3' }), 'change');
    expect(within(members).getByText('Changes operations, models, prompts, experiments, evals and alerts.')).toBeTruthy();
    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toContain('bo@example.com');

    const spec = { ...STORED, members: { ...STORED.members, 'bo@example.com': 'change' } };
    const [dry] = puts(writes);
    expect(dry.path).toBe('/admin/v1/objects/settings/project');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(bodyOf(dry)).toEqual({ spec, expected_version: 3 });
    await save(user, drawer);
    const real = puts(writes).at(-1)!;
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(real)).toEqual({ spec, expected_version: 3 });
    await waitFor(() => expect(memberRows()).toEqual(['Anyone at example.comRead', 'ana@example.comAdmin', 'bo@example.comChange']));

    const again = await open(user);
    await user.click(button(section(again, 'Members'), 'Remove row 3'));
    expectWords(await review(user, again));
    await save(user, again, 'Bo left');
    const last = puts(writes).at(-1)!;
    expect(last.headers['X-Bobr-Reason']).toBe('Bo left');
    expect(bodyOf(last)).toEqual({ spec: STORED, expected_version: 4 });
    await waitFor(() => expect(memberRows()).toEqual(['Anyone at example.comRead', 'ana@example.comAdmin']));
  });

  it('writes settings/project at version 0 and asks no name when no settings are stored', async () => {
    const { routes, writes } = serve({ settings: null });
    const { user } = renderWithApp({ routes, hash: '#/access' });
    expect(await screen.findByText('No one can sign in to this project yet')).toBeTruthy();
    // With no member the empty list's Add members opens the editor, and the header draws no Edit beside it.
    await user.click(screen.getByRole('button', { name: 'Add members' }));
    const drawer = await screen.findByRole('dialog', { name: 'Project settings' });
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Name')).toBeNull();
    const members = section(drawer, 'Members');
    expect(within(members).getByText('No one can sign in to this project yet.')).toBeTruthy();
    await user.click(button(members, 'Add a member'));
    await user.type(within(members).getByRole('textbox', { name: 'Email or domain 1' }), '@example.com');
    expectWords(await review(user, drawer));
    await save(user, drawer, 'Open the app to the team', 'Create project settings');
    const real = puts(writes).at(-1)!;
    expect(real.path).toBe('/admin/v1/objects/settings/project');
    expect(real.headers['X-Bobr-Reason']).toBe('Open the app to the team');
    expect(bodyOf(real)).toEqual({ spec: { members: { '@example.com': 'read' } }, expected_version: 0 });
    await waitFor(() => expect(memberRows()).toEqual(['Anyone at example.comRead']));
  });

  it('lowercases a member as typed, and refuses a key the server would refuse or a key listed twice before any request', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const drawer = await open(user);
    const members = section(drawer, 'Members');
    await user.click(button(members, 'Add a member'));
    const who = within(members).getByRole('textbox', { name: 'Email or domain 3' }) as HTMLInputElement;
    await user.type(who, 'Bo@Example.com');
    expect(who.value).toBe('bo@example.com');

    await user.clear(who);
    await user.type(who, 'bo@');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(footerAlert(drawer)).toBe('bo@ must be a lowercase email, or @ and a domain.');
    expect(who.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(who);

    await user.clear(who);
    await user.type(who, 'ana@example.com');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(footerAlert(drawer)).toBe('ana@example.com is in row 1 already. Remove this row, or change it.');
    expect(document.activeElement).toBe(who);
    expect(puts(writes)).toHaveLength(0);
  });

  it('warns when the signed-in admin removes their own admin role, and when no member is left', async () => {
    const { routes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const drawer = await open(user);
    const role1 = () => within(section(drawer, 'Members')).getByRole('combobox', { name: 'Role 1' });
    await user.selectOptions(role1(), 'change');
    expectWords(await review(user, drawer));
    expect(within(drawer).getByText('You remove your own admin role: after saving, you can no longer change these settings.')).toBeTruthy();

    await user.click(button(drawer, 'Back'));
    await user.selectOptions(role1(), 'admin');
    await user.click(button(section(drawer, 'Members'), 'Remove row 2'));
    expectWords(await review(user, drawer));
    expect(within(drawer).queryByText(/You remove your own admin role/)).toBeNull();

    await user.click(button(drawer, 'Back'));
    // With no member left, the warning says no one signs in at all, which says the self-demote too.
    await user.click(button(section(drawer, 'Members'), 'Remove row 1'));
    await review(user, drawer);
    expect(within(drawer).getByText('You remove every member: after saving, no one can sign in with single sign-on. API keys keep working.')).toBeTruthy();
    expect(within(drawer).queryByText(/You remove your own admin role/)).toBeNull();
  });

  it('locks operations and groups from the project, and a name that does not exist yet', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/access' });
    const drawer = await open(user);
    const access = section(drawer, 'Only admins may change');
    const names = within(access).getByRole('combobox', { name: 'Names' });
    await user.click(names);
    const groups = within(screen.getByRole('listbox')).getAllByRole('group');
    expect(groups.map((g) => g.querySelector('.combo-group')?.textContent)).toEqual(['Operations', 'Groups']);
    expect(groups.map((g) => within(g).getAllByRole('option').map((o) => o.getAttribute('data-value')))).toEqual([
      ['billing.charge', 'support.reply'], ['billing', 'support'],
    ]);
    await user.type(names, 'support.reply');
    await user.keyboard('{Enter}');
    await user.type(names, 'refunds.issue');
    await user.keyboard('{Enter}');
    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toContain('refunds.issue');
    expect(bodyOf(puts(writes)[0]).spec).toEqual({ ...STORED, admin_only: ['support.reply', 'refunds.issue'] });
    await save(user, drawer);
    expect(bodyOf(puts(writes).at(-1)!)).toEqual({ spec: { ...STORED, admin_only: ['support.reply', 'refunds.issue'] }, expected_version: 3 });
  });

  it('shows no Save changes and no Edit to a read or a change user, on Settings > General or Members and roles', async () => {
    for (const role of ['read', 'change'] as const) {
      renderWithApp({ routes: serve({ role }).routes, hash: '#/settings' });
      expect(await screen.findByText('You can read these settings. Changing them needs the admin role.')).toBeTruthy();
      expect((screen.getByRole('spinbutton', { name: 'Keep captured text for' }) as HTMLInputElement).value).toBe('7');
      expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull();
      expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
      cleanup();
      renderWithApp({ routes: serve({ role }).routes, hash: '#/access' });
      expect(await screen.findByText('ana@example.com')).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
      cleanup();
    }
    renderWithApp({ routes: serve({ role: 'change', settings: null }).routes, hash: '#/access' });
    expect(await screen.findByText('No one can sign in to this project yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Add members' })).toBeNull();
  });
});

// The sections with a form on a page: Settings > General draws them, and its header's Save changes reviews and
// saves them.
describe('project settings form on Settings > General', () => {
  beforeAll(() => {
    // jsdom scrolls nothing: the form asks for the field with a problem to be put in view.
    Element.prototype.scrollIntoView ??= () => undefined;
  });

  it('draws its sections in order, asks no name and no spec, says every problem at once, and saves with no note', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: GENERAL });
    const form = await openForm();
    expectFormFirst(form);
    expect(within(form).queryByLabelText('Name')).toBeNull();
    expect(within(form).queryByLabelText('Spec')).toBeNull();
    // Every section but the two the sheet of Members and roles holds: the open ones first, then the folded ones.
    expect([...form.querySelectorAll(':scope > .fsec > .fsec-h h3')].map((h) => h.textContent)).toEqual([
      'Defaults for every operation', 'Capture and retention', 'Config change webhook',
      'Tests and evals', 'A/B experiments', 'Batch jobs', 'Model catalog', 'Prompt rules', 'Cache limits',
    ]);

    // Every section's problems at once: the line over the form shows the first, and each field is marked.
    const verdicts = within(form).getByRole('spinbutton', { name: 'Keep verdicts for' });
    await user.type(verdicts, '4000');
    const url = within(form).getByRole('textbox', { name: 'URL' });
    await user.type(url, 'ftp://hooks.example.com');
    await user.click(saveChanges());
    expect(formAlert()).toBe('Keep verdicts for 0 to 3,650 days. 1 more problem to fix.');
    expect(url.getAttribute('aria-invalid')).toBe('true');
    expect(puts(writes)).toHaveLength(0);

    await user.clear(verdicts);
    await user.clear(url);
    const capture = within(form).getByRole('spinbutton', { name: 'Keep captured text for' });
    await user.clear(capture);
    await user.type(capture, '14');
    const lines = await reviewForm(user);
    expectWords(lines);
    expect(lines.join(' ')).toContain('14');
    expect(bodyOf(puts(writes)[0])).toEqual({ spec: { ...STORED, capture_days: 14 }, expected_version: 3 });
    await saveForm(user);
    const real = puts(writes).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(real)).toEqual({ spec: { ...STORED, capture_days: 14 }, expected_version: 3 });
    // The form stands on what was saved, and so does the page when it is opened again.
    expect((within(form).getByRole('spinbutton', { name: 'Keep captured text for' }) as HTMLInputElement).value).toBe('14');
    cleanup();
    renderWithApp({ routes, hash: GENERAL });
    expect((within(await openForm()).getByRole('spinbutton', { name: 'Keep captured text for' }) as HTMLInputElement).value).toBe('14');
  });

  it('keeps captured text for the days typed, empty goes back to the default, and verdicts stop at 3,650 days', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: GENERAL });
    const form = await openForm();
    const capture = within(section(form, 'Capture and retention')).getByRole('spinbutton', { name: 'Keep captured text for' }) as HTMLInputElement;
    expect(capture.value).toBe('7');
    await user.clear(capture);
    await user.type(capture, '14');
    expectWords(await reviewForm(user));
    expect(bodyOf(puts(writes).at(-1)!).spec).toEqual({ ...STORED, capture_days: 14 });

    await backToForm(user);
    const retention = section(form, 'Capture and retention');
    await user.clear(within(retention).getByRole('spinbutton', { name: 'Keep captured text for' }));
    const verdicts = within(retention).getByRole('spinbutton', { name: 'Keep verdicts for' });
    await user.type(verdicts, '4000');
    await user.click(saveChanges());
    expect(formAlert()).toBe('Keep verdicts for 0 to 3,650 days.');
    expect(document.activeElement).toBe(verdicts);
    await user.clear(verdicts);
    await user.type(verdicts, '90');
    expectWords(await reviewForm(user));
    const { capture_days: _gone, ...rest } = STORED;
    expect(bodyOf(puts(writes).at(-1)!).spec).toEqual({ ...rest, verdict_days: 90 });
    await saveForm(user);
    expect(bodyOf(puts(writes).at(-1)!)).toEqual({ spec: { ...rest, verdict_days: 90 }, expected_version: 3 });
  });

  it('sets the change webhook with a new signing secret, stored through the secret field', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: GENERAL });
    const form = await openForm();
    const webhook = section(form, 'Config change webhook');
    const url = within(webhook).getByRole('textbox', { name: 'URL' });
    await user.type(url, 'ftp://hooks.example.com/bobr');
    await user.click(saveChanges());
    expect(formAlert()).toBe('Enter an http or https address with no login and no # part, like https://hooks.example.com/bobr.');
    // A browser reads http:host as http://host, the server finds no host in it.
    await user.clear(url);
    await user.type(url, 'http:hooks.example.com');
    await user.click(saveChanges());
    expect(formAlert()).toBe('Enter an http or https address with no login and no # part, like https://hooks.example.com/bobr.');
    await user.clear(url);
    await user.type(url, 'https://hooks.example.com/bobr');

    await user.click(button(webhook, 'Store a new one'));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    expect((within(dialog).getByLabelText('Name') as HTMLInputElement).value).toBe('change-webhook');
    await user.type(within(dialog).getByLabelText('Value'), 'whsec-demo-123');
    await user.click(button(dialog, 'Store secret'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Store a new secret' })).toBeNull());
    const stored = writes.find((w) => w.path === '/admin/v1/secrets/change-webhook')!;
    expect(JSON.parse(stored.body!)).toEqual({ value: 'whsec-demo-123' });
    expect((within(webhook).getByRole('combobox', { name: 'Signing secret' }) as HTMLInputElement).value).toBe('change-webhook');

    expectWords(await reviewForm(user));
    const spec = { ...STORED, change_webhook_url: 'https://hooks.example.com/bobr', webhook_secret_ref: 'change-webhook' };
    expect(bodyOf(puts(writes).at(-1)!).spec).toEqual(spec);
    expect(document.body.textContent).not.toContain('whsec-demo-123');
    await saveForm(user);
    expect(bodyOf(puts(writes).at(-1)!)).toEqual({ spec, expected_version: 3 });
  });
});
