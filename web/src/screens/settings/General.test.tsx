// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { unfold } from '../../test/unfold';
import { PROJECT_SECTIONS, SHEET_SECTIONS } from '../registry/ProjectForm';
import { GENERAL_SECTIONS } from './General';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// STORED holds blocks no field of the page touches (observability, members) and a key the app does not know: a
// save keeps them.
const STORED = {
  defaults: { thinking: 'low' },
  observability: { channels: { ops: { type: 'slack', url_ref: 'ops-slack' } } },
  from_a_newer_server: { kept: true },
  capture_days: 7,
  members: { 'ana@example.com': 'admin', '@example.com': 'read' },
};

interface Setup { settings?: Record<string, unknown> | null; role?: 'read' | 'change' | 'admin' }

// serve answers the registry lists and writes of settings/project (recorded in writes) as ana@example.com with
// role. A real write is stored. clash makes the next write answer a version conflict, as when someone else saved
// meanwhile: it stores theirs first.
function serve({ settings = STORED, role = 'admin' }: Setup = {}) {
  const writes: ApiRequest[] = [];
  const state = { object: settings ? obj('settings', 'project', settings, 3) : undefined, clash: undefined as Record<string, unknown> | undefined };
  const routes: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role } }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: m![1] === 'settings' && state.object ? [state.object] : [] }) },
    {
      method: 'PUT',
      path: '/admin/v1/objects/settings/project',
      reply: (req) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const dry = req.query.get('dry_run') === 'true';
        if (state.clash && !dry) {
          state.object = obj('settings', 'project', state.clash, (state.object?.version ?? 0) + 1);
          state.clash = undefined;
        }
        const current = state.object;
        if (body.expected_version !== (current?.version ?? 0)) return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        if (JSON.stringify(body.spec) === JSON.stringify(current?.spec ?? {})) return { body: { changed: false, object: current } };
        const saved = obj('settings', 'project', body.spec, (current?.version ?? 0) + 1);
        if (!dry) state.object = saved;
        return {
          body: {
            object: saved,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind: 'settings', name: 'project', version: saved.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
  return { routes, writes, state };
}

const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
const form = () => screen.findByRole('group', { name: 'Project settings' });
const saveChanges = () => screen.getByRole('button', { name: 'Save changes' }) as HTMLButtonElement;
const num = (in_: HTMLElement, name: string) => within(in_).getByRole('spinbutton', { name }) as HTMLInputElement;
const toasts = () => within(document.querySelector('.toasts') as HTMLElement);
const review = () => screen.findByRole('dialog', { name: 'Save the project settings?' });

beforeAll(() => {
  // jsdom scrolls nothing: the form asks for the field with a problem to be put in view.
  Element.prototype.scrollIntoView ??= () => undefined;
});

describe('Settings > General', () => {
  it('draws the settings as short sections of rows with their values, and one filled Save changes that waits for a change', async () => {
    const { routes } = serve();
    renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    expectFormFirst(f);
    // Every section of the project settings is on this page or in the sheet Members and roles opens, and none on
    // both: the page draws all but the sheet's two.
    expect(SHEET_SECTIONS).toEqual(['members', 'access']);
    expect([...GENERAL_SECTIONS, ...SHEET_SECTIONS].sort()).toEqual(Object.keys(PROJECT_SECTIONS).sort());
    expect([...f.querySelectorAll(':scope > .fsec > .fsec-h h3')].map((h) => h.textContent)).toEqual([
      'Defaults for every operation', 'Capture and retention', 'Config change webhook', 'Tests and evals', 'A/B experiments', 'Batch jobs',
      'Model catalog', 'Prompt rules', 'Cache limits',
    ]);
    expect([...f.querySelectorAll(':scope > .fsec > .fsec-d')].map((d) => d.textContent)).toEqual(GENERAL_SECTIONS.map((s) => PROJECT_SECTIONS[s].hint));
    expect(f.className).toBe('stg-form pf');
    // The fields hold what is stored.
    expect(num(f, 'Keep captured text for').value).toBe('7');
    expect((within(f).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement).value).toBe('low');
    // One filled button, in the header, off until something changes; no Edit, and no card of "Not set" lines.
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => [b.textContent, header.contains(b)])).toEqual([['Save changes', true]]);
    expect([saveChanges().disabled, saveChanges().title]).toEqual([true, 'Nothing changed yet.']);
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(document.querySelector('.view .card')).toBeNull();
    expect(screen.getByText('Version 3, changed Nov 20 by ana@example.com')).toBeTruthy();
  });

  it('starts the groups few projects set folded, each with a line that says what is inside and how much of it is set', async () => {
    // The upstream rules are kept in the catalog's block and set on Settings > Upstream changes: no field of this page.
    const { routes } = serve({ settings: {
      ...STORED, defaults: { thinking: 'low', capture: false }, batch: { results_days: 3, max_running_jobs: 5 }, cache_hot_share: 0.9,
      catalog: { upstream: { new_version: 'auto' } },
    } });
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    const toggle = (title: string) => within(f).getByRole('button', { name: title });
    const folds = [...f.querySelectorAll<HTMLElement>('.fsec-tg')];
    expect(folds.map((t) => t.textContent)).toEqual([
      'Cache', 'Text and evals', 'Privacy and picks', 'A/B experiments', 'Batch jobs', 'Model catalog', 'Prompt rules', 'Cache limits',
    ]);
    expect(folds.map((t) => t.getAttribute('aria-expanded'))).toEqual(folds.map(() => 'false'));
    const head = (title: string) => toggle(title).closest('.fsec-h') as HTMLElement;
    expect(folds.map((t) => t.closest('.fsec-h')!.querySelector('.sf-in')?.textContent).every(Boolean)).toBe(true);
    expect(head('Batch jobs').querySelector('.sf-in')!.textContent).toBe('Limits for batch jobs, and where a finished job is announced.');
    expect(['Text and evals', 'Batch jobs', 'Cache limits', 'Model catalog'].map((t) => head(t).querySelector('.chip')?.textContent)).toEqual(['1 set', '2 set', '1 set', undefined]);
    // A setting in a fold is one press away.
    expect(within(f).queryByRole('spinbutton', { name: 'Jobs at once' })).toBeNull();
    await user.click(toggle('Batch jobs'));
    expect(num(f, 'Jobs at once').value).toBe('5');
  });

  it('opens a folded group whose field has a problem, with the focus in the field', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    const fold = within(f).getByRole('button', { name: 'Batch jobs' });
    await user.click(fold);
    await user.type(num(f, 'Keep results for'), '99');
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    await user.click(saveChanges());
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    expect(document.activeElement).toBe(num(f, 'Keep results for'));
    expect(writes).toHaveLength(0);
  });

  it('says one line of help a field, and keeps the rest behind a help mark beside the label', async () => {
    const { routes } = serve();
    renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    unfold(f);
    const row = (field: string) => f.querySelector<HTMLElement>(`[data-field="${field}"]`)!;
    for (const field of ['defaults.model', 'defaults.thinking', 'capture_days', 'change_webhook_url', 'tests.imported_output_days', 'prompts.locked', 'cache_hot_share']) {
      expect([field, row(field).querySelectorAll('.field-hint').length]).toEqual([field, 1]);
      // The label and its help are at the left, the field at the right.
      expect(row(field).querySelector('.field-t label')).toBeTruthy();
      expect(row(field).querySelector('.field-c :is(input,select)')).toBeTruthy();
    }
    const imported = row('tests.imported_output_days');
    expect(imported.querySelector('.field-hint')!.textContent).toBe('From the import. 0 keeps them for good.');
    expect(within(imported).getByRole('tooltip', { hidden: true }).textContent)
      .toBe('Left empty, imports follow Keep eval outputs for when that is set, and are kept when it is not. Applies to imports made after it is set.');
    // The line describes the control, for a screen reader too.
    expect(num(f, 'Keep imported eval outputs for').getAttribute('aria-describedby')!.split(' ')).toContain(imported.querySelector('.field-hint')!.id);
  });

  it('says what an unset default does in the field itself, not in a line of its own', async () => {
    const { routes } = serve({ settings: {} });
    renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    unfold(f);
    expect((within(f).getByRole('combobox', { name: 'Model' }) as HTMLInputElement).placeholder).toBe('Not set: the model the request names');
    expect(num(f, 'Max tokens').placeholder).toBe("Not set: the model's default");
    const first = (name: string) => (within(f).getByRole('combobox', { name }) as HTMLSelectElement).options[0].textContent;
    expect(['Thinking', 'Capture', 'Eval gate', 'Tenant keys'].map(first))
      .toEqual(["Not set: the model's default", 'Not set: on', 'Not set: off', "Not set: use a tenant's own key first"]);
    expect([...f.querySelectorAll('.sf-src:not(.sr)')]).toEqual([]);
  });

  it('saves a change after a dry run that says it in words, with the note typed, and says so in a toast', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    expect(saveChanges().disabled).toBe(false);
    await user.click(saveChanges());
    const dialog = await review();
    expect(within(dialog).getByText('bobr checked this with a dry run. Nothing is saved yet.')).toBeTruthy();
    const lines = within(within(dialog).getByRole('list', { name: 'What changes' })).getAllByRole('listitem').map((li) => li.textContent ?? '');
    expect(lines.join(' ')).toContain('14');
    expect(lines.join(' ')).not.toMatch(/[{}[\]"]/); // sentences, never a JSON value
    expect(writes.map((w) => w.query.get('dry_run'))).toEqual(['true']);
    expect(bodyOf(writes[0])).toEqual({ spec: { ...STORED, capture_days: 14 }, expected_version: 3 });

    await user.type(within(dialog).getByLabelText('Note (optional)'), 'two weeks');
    await user.click(within(dialog).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await toasts().findByText('Saved the project settings.')).toBeTruthy();
    expect(writes).toHaveLength(2);
    expect(writes[1].query.has('dry_run')).toBe(false);
    expect(writes[1].headers['X-Bobr-Reason']).toBe('two weeks');
    expect(bodyOf(writes[1])).toEqual({ spec: { ...STORED, capture_days: 14 }, expected_version: 3 });
    // The form now stands on what was saved: nothing left to save, and the next save is on the new version.
    await waitFor(() => expect(saveChanges().disabled).toBe(true));
    expect(num(f, 'Keep captured text for').value).toBe('14');
    expect(await screen.findByText('Version 4, changed Nov 20 by ana@example.com')).toBeTruthy();
    await user.clear(num(f, 'Keep captured text for'));
    await user.click(saveChanges());
    await review();
    const { capture_days: _gone, ...rest } = STORED;
    expect(bodyOf(writes[2])).toEqual({ spec: rest, expected_version: 4 });
  });

  it('sends no note header when none is typed, and creates the settings when there are none', async () => {
    const { routes, writes } = serve({ settings: null });
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    expect(screen.queryByText(/^Version /)).toBeNull();
    await user.type(num(f, 'Keep verdicts for'), '90');
    await user.click(saveChanges());
    await user.click(within(await review()).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(writes[1])).toEqual({ spec: { verdict_days: 90 }, expected_version: 0 });
    expect(await screen.findByText('Version 1, changed Nov 20 by ana@example.com')).toBeTruthy();
  });

  it("says every problem of the form at once, marks each field and puts the focus in the first, before any request", async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    const verdicts = num(f, 'Keep verdicts for');
    await user.type(verdicts, '4000');
    const url = within(f).getByRole('textbox', { name: 'URL' });
    await user.type(url, 'ftp://hooks.example.com');
    await user.click(saveChanges());
    expect(screen.getByRole('alert').textContent).toBe('Keep verdicts for 0 to 3,650 days. 1 more problem to fix.');
    expect(screen.getByRole('alert').className).toBe('stg-note err');
    expect(url.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(verdicts);
    expect(writes).toHaveLength(0);
    expect(screen.queryByRole('dialog')).toBeNull();
    // Typing takes the problems away.
    await user.clear(verdicts);
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says there is nothing to change when the draft matches what is stored', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    // A stored default written out again is a change of the draft, and none of the settings.
    await user.selectOptions(within(f).getByRole('combobox', { name: 'Thinking' }), 'high');
    await user.selectOptions(within(f).getByRole('combobox', { name: 'Thinking' }), 'low');
    expect(saveChanges().disabled).toBe(true);
    await user.type(num(f, 'Keep verdicts for'), '0');
    await user.clear(num(f, 'Keep verdicts for'));
    expect(saveChanges().disabled).toBe(true);
    expect(writes).toHaveLength(0);
  });

  it('keeps the form and its edits when the latest version cannot be read after a conflict, and reads it on Try again', async () => {
    const { routes, writes, state } = serve();
    let down = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings',
      reply: () => (down ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : { body: [state.object] }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes], hash: '#/settings' });
    const f = await form();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    // Someone else saves meanwhile, so the dry run is refused; and the read of their version fails.
    state.object = obj('settings', 'project', { ...STORED, verdict_days: 60 }, 4);
    down = true;
    await user.click(saveChanges());
    await waitFor(() => expect(screen.getAllByRole('alert')).toHaveLength(2));
    const [line, why] = screen.getAllByRole('alert');
    expect(line.textContent).toBe('The latest version of the project settings did not load: the store did not answer. Your changes are still here.Try again');
    // Under it, why the save did not go through. That the edits are on top of the latest version waits for that version.
    expect(why.textContent).toBe('Someone changed the project settings since you opened them.');
    // The form is the one the person typed in, not a new one drawn from what is stored.
    expect(await form()).toBe(f);
    expect(num(f, 'Keep captured text for').value).toBe('14');
    expect(screen.getByRole('button', { name: 'Discard' })).toBeTruthy();
    down = false;
    await user.click(within(line).getByRole('button', { name: 'Try again' }));
    // Their days for verdicts came in, under the person's days for captured text, and the line says so again.
    await waitFor(() => expect(num(f, 'Keep verdicts for').value).toBe('60'));
    expect(num(f, 'Keep captured text for').value).toBe('14');
    expect(await form()).toBe(f);
    expect(screen.getByRole('alert').textContent)
      .toBe('Someone changed the project settings since you opened them. Your changes are on top of the latest version: save them again.');
    await user.click(saveChanges());
    await user.click(within(await review()).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(writes.filter((w) => !w.query.has('dry_run'))).toHaveLength(1));
    expect(bodyOf(writes.at(-1)!)).toEqual({ spec: { ...STORED, verdict_days: 60, capture_days: 14 }, expected_version: 4 });
  });

  it('keeps the form after a save whose read of the stored settings fails, and says which version it shows', async () => {
    const { routes, writes, state } = serve();
    let down = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings',
      reply: () => (down ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : { body: [state.object] }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes], hash: '#/settings' });
    const f = await form();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    await user.click(saveChanges());
    down = true;
    await user.click(within(await review()).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(writes.filter((w) => !w.query.has('dry_run'))).toHaveLength(1));
    expect((await screen.findByRole('alert')).textContent)
      .toBe('The latest version of the project settings did not load: the store did not answer. The page shows the last version it has.Try again');
    // What was saved is what the form holds: nothing is left to save or to discard.
    expect(await form()).toBe(f);
    expect(num(f, 'Keep captured text for').value).toBe('14');
    expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();
    down = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(await form()).toBe(f);
  });

  it('says why a save was refused under the line that says the latest version did not load', async () => {
    const { routes, writes, state } = serve();
    let down = false;
    let refuse = false;
    let same = false;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings',
      reply: () => (down ? { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } } : { body: [state.object] }),
    };
    const put = routes.find((r) => r.method === 'PUT')!;
    const strict: FixtureRoute = {
      ...put,
      reply: (req, m) => (refuse ? { status: 400, body: { error: { code: 'invalid', message: 'capture_days is more than the plan keeps' } } }
        : same ? { body: { changed: false, object: state.object } } : put.reply(req, m)),
    };
    const { user } = renderWithApp({ routes: [flaky, strict, ...routes], hash: '#/settings' });
    const f = await form();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    await user.click(saveChanges());
    down = true;
    await user.click(within(await review()).getByRole('button', { name: 'Save project settings' }));
    const stale = 'The latest version of the project settings did not load: the store did not answer.';
    await waitFor(() => expect(screen.getAllByRole('alert').map((a) => a.textContent)).toEqual([`${stale} The page shows the last version it has.Try again`]));
    // The read still fails, and the next save is refused by the dry run: the page says both, the refusal under the line.
    refuse = true;
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '9000');
    await user.click(saveChanges());
    await waitFor(() => expect(screen.getAllByRole('alert').map((a) => a.textContent)).toEqual([
      `${stale} Your changes are still here.Try again`, 'capture_days is more than the plan keeps',
    ]));
    expect(screen.queryByRole('dialog', { name: 'Save the project settings?' })).toBeNull();
    // A draft the server finds no change in says so too, as a status and no alert.
    refuse = false;
    same = true;
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '21');
    await user.click(saveChanges());
    // The toast of the save is a status too: the form's message is the one in the page.
    const said = () => [...document.querySelectorAll('.content [role="status"]')].map((n) => n.textContent);
    await waitFor(() => expect(said()).toEqual(['Nothing to change: this matches the stored project settings.']));
    expect(screen.getAllByRole('alert').map((a) => a.textContent)).toEqual([`${stale} Your changes are still here.Try again`]);
    // A change of the draft takes the form's message away; the line stays until the read answers.
    await user.selectOptions(within(f).getByRole('combobox', { name: 'Thinking' }), 'high');
    expect(said()).toEqual([]);
    down = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(writes.filter((w) => !w.query.has('dry_run'))).toHaveLength(1);
  });

  it('still says so in place of the page when the settings never loaded', async () => {
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } }) };
    renderWithApp({ routes: [down, ...serve().routes], hash: '#/settings' });
    expect(await screen.findByText('the store did not answer')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Project settings' })).toBeNull();
  });

  it("keeps the person's edits on top of a version someone else saved meanwhile, and saves on it", async () => {
    const { routes, writes, state } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    await user.click(saveChanges());
    const dialog = await review();
    state.clash = { ...STORED, verdict_days: 60 };
    await user.click(within(dialog).getByRole('button', { name: 'Save project settings' }));
    expect((await screen.findByRole('alert')).textContent)
      .toBe('Someone changed the project settings since you opened them. Your changes are on top of the latest version: save them again.');
    expect(screen.queryByRole('dialog')).toBeNull();
    // Their days for verdicts came in, the person's days for captured text stayed.
    await waitFor(() => expect(num(f, 'Keep verdicts for').value).toBe('60'));
    expect(num(f, 'Keep captured text for').value).toBe('14');
    await user.click(saveChanges());
    await user.click(within(await review()).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(writes.filter((w) => !w.query.has('dry_run'))).toHaveLength(2));
    expect(bodyOf(writes.at(-1)!)).toEqual({ spec: { ...STORED, verdict_days: 60, capture_days: 14 }, expected_version: 4 });
    expect(await toasts().findByText('Saved the project settings.')).toBeTruthy();
  });

  it('shows a refusal of the save in the dialog, which stays open', async () => {
    const { routes } = serve();
    const refuse: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/objects/settings/project',
      reply: (req) => (req.query.get('dry_run') === 'true' ? undefined as never : {
        status: 409, body: { error: { code: 'check_failed', message: 'the settings were refused', checks: [{ name: 'webhook', ok: false, message: 'The webhook did not answer.' }] } },
      }),
    };
    const put = routes.find((r) => r.method === 'PUT')!;
    const { user } = renderWithApp({ routes: [{ ...refuse, reply: (req, m) => (req.query.get('dry_run') === 'true' ? put.reply(req, m) : refuse.reply(req, m)) }, ...routes], hash: '#/settings' });
    const f = await form();
    await user.type(num(f, 'Keep verdicts for'), '90');
    await user.click(saveChanges());
    const dialog = await review();
    await user.click(within(dialog).getByRole('button', { name: 'Save project settings' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('the settings were refused The webhook did not answer.');
    expect(toasts().queryByText('Saved the project settings.')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(num(f, 'Keep verdicts for').value).toBe('90');
  });

  it('asks before leaving with unsaved changes, and leaves or stays as told', async () => {
    const { routes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    await user.type(num(f, 'Keep verdicts for'), '90');
    await user.click(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'History' }));
    const ask = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    // The router puts the address back by a step in the history, which lands a moment later.
    await waitFor(() => expect(location.hash).toBe('#/settings'));
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }));
    expect(num(f, 'Keep verdicts for').value).toBe('90');
    await user.click(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'History' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave the page' }));
    await waitFor(() => expect(location.hash).toBe('#/history'));
  });

  it('offers Discard beside Save changes while something is unsaved, and puts back what is stored without a request', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const f = await form();
    const header = document.querySelector('header.hdr') as HTMLElement;
    const discard = () => within(header).queryByRole('button', { name: 'Discard' }) as HTMLButtonElement | null;
    expect(discard()).toBeNull();
    await user.clear(num(f, 'Keep captured text for'));
    await user.type(num(f, 'Keep captured text for'), '14');
    await user.type(num(f, 'Keep verdicts for'), '4000');
    // Beside Save changes, before it, and not filled: the page keeps its one filled button.
    expect(within(header).getAllByRole('button').map((b) => b.textContent).slice(-2)).toEqual(['Discard', 'Save changes']);
    expect(discard()!.classList.contains('pri')).toBe(false);
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => b.textContent)).toEqual(['Save changes']);
    // A problem said over the form goes with the changes it was about.
    await user.click(saveChanges());
    expect(screen.getByRole('alert').textContent).toBe('Keep verdicts for 0 to 3,650 days.');
    await user.click(discard()!);
    expect(num(f, 'Keep captured text for').value).toBe('7');
    expect(num(f, 'Keep verdicts for').value).toBe('');
    expect(num(f, 'Keep verdicts for').getAttribute('aria-invalid')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(discard()).toBeNull();
    expect([saveChanges().disabled, saveChanges().title]).toEqual([true, 'Nothing changed yet.']);
    expect(writes).toHaveLength(0);
    // The button left with the changes: the focus is on the page's heading, not lost.
    expect(document.activeElement).toBe(header.querySelector('.title'));

    // Text typed in a field and not added counts as unsaved, and goes too. The fold it is in stays open.
    await user.click(within(f).getByRole('button', { name: 'Prompt rules' }));
    const labels = within(f).getByRole('combobox', { name: 'Protected labels' }) as HTMLInputElement;
    await user.type(labels, 'stag');
    await waitFor(() => expect(discard()).not.toBeNull());
    await user.click(discard()!);
    await waitFor(() => expect(discard()).toBeNull());
    expect((within(f).getByRole('combobox', { name: 'Protected labels' }) as HTMLInputElement).value).toBe('');
    // Nothing is unsaved any more: leaving the page asks nothing.
    await user.click(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'History' }));
    await waitFor(() => expect(location.hash).toBe('#/history'));
    expect(screen.queryByRole('dialog', { name: 'Leave without saving?' })).toBeNull();
  });

  it('reads to someone below admin: the same rows with every field off, a line that says why, and no Save changes', async () => {
    const { routes } = serve({ role: 'change' });
    renderWithApp({ routes, hash: '#/settings' });
    const f = await form() as HTMLFieldSetElement;
    expect(f.disabled).toBe(true);
    expect(num(f, 'Keep captured text for').value).toBe('7');
    expect(screen.getByText('You can read these settings. Changing them needs the admin role.').className).toBe('stg-note');
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'More' })).toBeNull();
    expect(document.querySelectorAll('.view .btn.pri')).toHaveLength(0);
  });

  it('copies the stored settings as JSON from the More menu, and never draws them', async () => {
    const { routes } = serve();
    const { user } = renderWithApp({ routes, hash: '#/settings' });
    const writeText = vi.fn<(text: string) => Promise<void>>(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    await form();
    await user.click(await screen.findByRole('button', { name: 'More' }));
    const items = within(await screen.findByRole('menu')).getAllByRole('menuitem');
    expect(items.map((i) => i.textContent)).toEqual([expect.stringContaining('Copy as JSON')]);
    await user.click(items[0]);
    expect(writeText).toHaveBeenCalledWith(JSON.stringify(STORED, null, 2));
    expect(await toasts().findByText('Copied the project settings as JSON.')).toBeTruthy();
    expect(document.querySelector('.view')?.textContent).not.toContain('from_a_newer_server');
  });

  it('shows a failed read as an error with a retry, and no form', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    renderWithApp({ routes: [failing, ...serve().routes], hash: '#/settings' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Project settings' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Save changes' })).toBeNull();
  });
});
