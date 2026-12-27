// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { href } from '../../shell/route';
import { expectFormFirst } from '../../test/formFirst';
import { PROJECT_SHEET } from '../../test/projectSheet';
import { renderWithApp } from '../../test/render';
import { SetBy } from './ProjectBlocks';
import { ProjectEditor } from './ProjectForm';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// STORED holds observability, members and a key the app does not know: every save keeps them as they were.
const STORED = {
  observability: { channels: { ops: { type: 'slack', url_ref: 'ops-slack' } } },
  members: { 'ana@example.com': 'admin' },
  from_a_newer_server: { kept: true },
};

// serve answers the registry lists, the prompt list, and writes of settings/project (recorded in writes).
// A real write is stored, so the next open starts from it.
function serve(settings: Record<string, unknown> = STORED) {
  const writes: ApiRequest[] = [];
  const objects: Record<string, ReturnType<typeof obj>[]> = {
    model: [obj('model', 'large-2', { types: ['chat'] }), obj('model', 'small-1', { types: ['chat'] })],
    settings: [obj('settings', 'project', settings, 3)],
  };
  const routes: FixtureRoute[] = [
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'GET',
      path: '/admin/v1/prompts',
      reply: () => ({
        body: {
          prompts: [
            { name: 'support/reply', type: 'chat', newest_version: 2, labels: { production: 2, staging: 1 }, updated_at: '2026-11-20T10:00:00Z' },
            { name: 'triage', type: 'text', newest_version: 1, labels: { production: 1 }, updated_at: '2026-11-20T10:00:00Z' },
          ],
        },
      }),
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/settings\/project$/,
      reply: (req) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = objects.settings[0];
        const saved = obj('settings', 'project', body.spec, current.version + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) objects.settings = [saved];
        return {
          body: {
            object: saved,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind: 'settings', name: 'project', version: saved.version, before: current.spec, after: body.spec,
              reason: req.headers['X-Bobr-Reason'] ?? '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
  return { routes, writes };
}

const specOf = (req: ApiRequest) => (JSON.parse(req.body!) as { spec: Record<string, unknown> }).spec;
const lastSpec = (writes: ApiRequest[]) => specOf(writes.at(-1)!);
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const headings = (drawer: HTMLElement) => [...drawer.querySelectorAll('.fsec h3')].map((h) => h.textContent);
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent ?? '');
const footerAlert = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).queryByRole('alert')?.textContent;
const num = (in_: HTMLElement, name: string) => within(in_).getByRole('spinbutton', { name }) as HTMLInputElement;
// section is one block of the drawer, found by its title: four blocks have a field named Notify.
const section = (drawer: HTMLElement, title: string) => within(drawer).getByRole('region', { name: title }) as HTMLElement;
// A review line is a sentence: no brace, bracket or quote of a JSON value.
const expectWords = (lines: string[]) => {
  expect(lines.length).toBeGreaterThan(0);
  expect(lines.join(' ')).not.toMatch(/[{}[\]"]/);
};

// open opens the sheet with every section, on the tests' own screen (test/projectSheet.tsx): Settings > General
// draws the same sections as a form on the page (../settings/General.test.tsx).
async function open(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: 'Project settings' });
}

async function review(user: UserEvent, drawer: HTMLElement): Promise<string[]> {
  await user.click(button(drawer, 'Review changes'));
  await within(drawer).findByText(/dry run/);
  return linesOf(drawer);
}

async function save(user: UserEvent, drawer: HTMLElement, note?: string) {
  if (note) await user.type(within(drawer).getByLabelText('Note (optional)'), note);
  await user.click(button(drawer, 'Save project settings'));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
}

async function type(user: UserEvent, input: HTMLInputElement, text: string) {
  await user.clear(input);
  await user.type(input, text);
}

describe('project settings blocks', () => {
  it('sets how many experiments run at once, keeps every other key, and clearing it removes the block', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    expectFormFirst(drawer);
    await type(user, num(section(drawer, 'A/B experiments'), 'Running at once'), '10');
    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toContain('10');
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { max_running: 10 } });
    await save(user, drawer);
    expect(writes.at(-1)!.headers['X-Bobr-Reason']).toBeUndefined();

    const again = await open(user);
    expect(num(section(again, 'A/B experiments'), 'Running at once').value).toBe('10');
    await user.clear(num(section(again, 'A/B experiments'), 'Running at once'));
    await review(user, again);
    expect(lastSpec(writes)).toEqual(STORED);
    await user.click(button(again, 'Back'));
    await type(user, num(section(again, 'A/B experiments'), 'Report every'), '2');
    await review(user, again);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 120 } });
  });

  it('refuses a test spend cap above $1,000,000', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const tests = section(drawer, 'Tests and evals');
    const run = num(tests, 'Per run');
    await type(user, run, '2000000');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Per run: enter $0.00 to $1,000,000.00, or leave it empty for the default.');
    expect(document.activeElement).toBe(run);
    expect(writes).toHaveLength(0);
    await type(user, run, '20');
    await type(user, num(tests, 'Keep eval outputs for'), '30');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, tests: { run_cap_usd: 20, output_days: 30 } });
  });

  it('keeps eval outputs and imported eval outputs as the server reads them: 0 is taken, and at most 36,500 days', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const tests = section(drawer, 'Tests and evals');
    const output = num(tests, 'Keep eval outputs for');
    const imported = num(tests, 'Keep imported eval outputs for');
    expect(output.placeholder).toBe('90 (default)');
    expect(imported.placeholder).toBe('Not set');
    expect(within(tests).getByText("From the run's start. 0 or empty means 90 days.")).toBeTruthy();
    await type(user, output, '40000');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Keep eval outputs for: enter a whole number, 0 to 36,500 days, or leave it empty for the default.');
    expect(document.activeElement).toBe(output);
    expect(writes).toHaveLength(0);
    await type(user, output, '0');
    await type(user, imported, '0');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, tests: { output_days: 0, imported_output_days: 0 } });
  });

  it('opens a stored 0 for imported eval outputs as 0, unmarked, and clearing it removes the block', async () => {
    const { routes, writes } = serve({ ...STORED, tests: { imported_output_days: 0 } });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const imported = num(section(drawer, 'Tests and evals'), 'Keep imported eval outputs for');
    expect(imported.value).toBe('0');
    expect(imported.getAttribute('aria-invalid')).toBeNull();
    await user.clear(imported);
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual(STORED);
  });

  it('takes 36,500 days for both eval output settings, and refuses 40,000 imported days before any request', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const tests = section(drawer, 'Tests and evals');
    const imported = num(tests, 'Keep imported eval outputs for');
    await type(user, imported, '40000');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Keep imported eval outputs for: enter a whole number, 0 to 36,500 days, or leave it empty for the default.');
    expect(document.activeElement).toBe(imported);
    expect(writes).toHaveLength(0);
    await type(user, imported, '36500');
    await type(user, num(tests, 'Keep eval outputs for'), '36500');
    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, tests: { imported_output_days: 36_500, output_days: 36_500 } });
  });

  it('opens a stored 0 the form would not offer, as for batch results, prompt shapes and Report every, unmarked, and keeps it', async () => {
    // The server reads 0 as the default for each: a spec set from the CLI may hold it.
    const { routes, writes } = serve({ ...STORED, ab: { report_every_seconds: 0 }, batch: { results_days: 0 }, cache_fingerprint_days: 0 });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const fields = [
      num(section(drawer, 'A/B experiments'), 'Report every'),
      num(section(drawer, 'Batch jobs'), 'Keep results for'),
      num(section(drawer, 'Cache limits'), 'Keep prompt shapes for'),
    ];
    for (const f of fields) {
      expect(f.value).toBe('0');
      expect(f.getAttribute('aria-invalid')).toBeNull();
    }
    await type(user, num(section(drawer, 'Batch jobs'), 'Jobs at once'), '20');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 0 }, batch: { results_days: 0, max_running_jobs: 20 }, cache_fingerprint_days: 0 });
  });

  it('keeps the catalog upstream rules, which no field here draws, when the probe changes', async () => {
    const upstream = { price: 'auto', new_model: 'ignore' };
    const { routes, writes } = serve({ ...STORED, catalog: { upstream } });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    await user.click(within(section(drawer, 'Model catalog')).getByRole('switch', { name: 'Send a probe call before a move' }));
    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, catalog: { upstream, probe: false } });
  });

  it('refuses batch results kept 31 days, and writes 2.5 GiB as bytes', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const batch = section(drawer, 'Batch jobs');
    const days = num(batch, 'Keep results for');
    await type(user, days, '31');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Keep results for: enter a whole number, 1 to 30 days, or leave it empty for the default.');
    expect(document.activeElement).toBe(days);
    await user.clear(days);
    await type(user, num(batch, 'Stored request text'), '2.5');
    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, batch: { max_stored_bytes: 2684354560 } });
  });

  it('turns the catalog probe off as false, sends the note typed, and on again removes it', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const probe = within(section(drawer, 'Model catalog')).getByRole('switch', { name: 'Send a probe call before a move' });
    expect(probe.getAttribute('aria-checked')).toBe('true');
    await user.click(probe);
    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, catalog: { probe: false } });
    await save(user, drawer, 'No probe calls');
    expect(writes.at(-1)!.headers['X-Bobr-Reason']).toBe('No probe calls');

    const again = await open(user);
    await user.click(within(section(again, 'Model catalog')).getByRole('switch', { name: 'Send a probe call before a move' }));
    await review(user, again);
    expect(lastSpec(writes)).toEqual(STORED);
  });

  it('refuses latest and v2 as protected labels, and locks a prompt folder', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const prompts = section(drawer, 'Prompt rules');
    expect(within(prompts).getByText('Only an admin, or a key whose prompts grant covers them, may save these. End a name with / to lock a folder, like support/.')).toBeTruthy();
    const labels = within(prompts).getByRole('combobox', { name: 'Protected labels' });
    await user.type(labels, 'latest{Enter}');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('latest always names the newest version, so it cannot be protected.');
    await user.click(button(prompts, 'Remove latest'));
    await user.type(labels, 'v2{Enter}');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('v2 reads as a version: a label is not v and digits.');
    await user.click(button(prompts, 'Remove v2'));
    await user.type(labels, 'staging{Enter}');

    const locked = within(prompts).getByRole('combobox', { name: 'Locked prompts' });
    await user.click(locked);
    const offered = within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.getAttribute('data-value'));
    expect(offered).toEqual(['support/', 'support/reply', 'triage']);
    await user.type(locked, 'support/{Enter}');
    await user.type(locked, 'Bad Name{Enter}');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Bad Name is not a prompt name: use lowercase letters, digits, dots, dashes and underscores, with / between folders.');
    await user.click(button(prompts, 'Remove Bad Name'));
    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, prompts: { protected_labels: ['staging'], locked: ['support/'] } });
  });

  it('refuses warm above the default hot share, writes hot as a share, and says a channel is not there yet', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const cache = section(drawer, 'Cache limits');
    const warm = num(cache, 'Warm from');
    await type(user, warm, '90');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Warm must be at most hot (80%).');
    expect(document.activeElement).toBe(warm);
    await type(user, num(cache, 'Hot from'), '70');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Warm must be at most hot (70%).');
    await user.clear(warm);

    const notify = within(cache).getByRole('combobox', { name: 'Notify' });
    await user.type(notify, 'ops{Enter}');
    const noteOf = () => drawer.querySelector('[data-field="cache_notify"] .pb-note') as HTMLElement | null;
    expect(noteOf()).toBeNull();
    await user.type(notify, 'cache-pager{Enter}');
    const note = noteOf()!;
    expect(note.textContent).toBe('No channel named cache-pager yet: add it under Notifications > Channels.');
    expect(within(note).getByRole('link', { name: 'Notifications > Channels' }).getAttribute('href')).toBe('#/channels');

    expectWords(await review(user, drawer));
    expect(lastSpec(writes)).toEqual({ ...STORED, cache_hot_share: 0.7, cache_notify: ['ops', 'cache-pager'] });
  });

  it('writes a hot share with no float noise', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    await type(user, num(section(drawer, 'Cache limits'), 'Hot from'), '66.6');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, cache_hot_share: 0.666 });
  });

  it('sets the project default model in the defaults section', async () => {
    const { routes, writes } = serve({ ...STORED, defaults: { thinking: 'low' } });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const model = within(section(drawer, 'Defaults for every operation')).getByRole('combobox', { name: 'Model' });
    await user.click(model);
    await user.click(await screen.findByRole('option', { name: /large-2/ }));
    const lines = await review(user, drawer);
    expectWords(lines);
    expect(lines.join(' ')).toContain('large-2');
    expect(lastSpec(writes)).toEqual({ ...STORED, defaults: { thinking: 'low', model: 'large-2' } });
  });

  it("says every block's problems at once, one on each field", async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const run = num(section(drawer, 'Tests and evals'), 'Per run');
    await type(user, run, '2000000');
    const days = num(section(drawer, 'Batch jobs'), 'Keep results for');
    await type(user, days, '31');
    const prompts = section(drawer, 'Prompt rules');
    await user.type(within(prompts).getByRole('combobox', { name: 'Protected labels' }), 'latest{Enter}');
    await user.type(within(prompts).getByRole('combobox', { name: 'Locked prompts' }), 'Bad Name{Enter}');
    await type(user, num(section(drawer, 'Cache limits'), 'Warm from'), '90');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Per run: enter $0.00 to $1,000,000.00, or leave it empty for the default. 4 more problems to fix.');
    expect(document.activeElement).toBe(run);
    for (const field of ['tests.run_cap_usd', 'batch.results_days', 'prompts.protected_labels', 'prompts.locked', 'cache_warm_share']) {
      expect(drawer.querySelector(`[data-field="${field}"] [aria-invalid="true"]`), field).not.toBeNull();
    }
    expect(days.getAttribute('aria-invalid')).toBe('true');
    expect(writes).toHaveLength(0);
  });

  it('takes Report every in seconds from 10 up, the way the server does, with a unit choice beside it', async () => {
    const { routes, writes } = serve();
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const ab = () => section(drawer, 'A/B experiments');
    const every = () => num(ab(), 'Report every');
    const per = () => within(ab()).getByRole('combobox', { name: 'Report every, unit' }) as HTMLSelectElement;
    expect(per().value).toBe('minutes');
    expect(every().placeholder).toBe('5 (default)');
    await user.selectOptions(per(), 'seconds');
    expect(every().placeholder).toBe('300 (default)');
    await type(user, every(), '30');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 30 } });
    await user.click(button(drawer, 'Back'));
    // Under 10 seconds is the form's problem, said in the server's range.
    await type(user, every(), '5');
    await user.click(button(drawer, 'Review changes'));
    expect(footerAlert(drawer)).toBe('Report every: enter 10 seconds to 1 day, or leave it empty for the default.');
    // Switching the unit keeps the value: 120 seconds shows as 2 minutes.
    await type(user, every(), '120');
    await user.selectOptions(per(), 'minutes');
    expect(every().value).toBe('2');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 120 } });
  });

  it('opens a stored Report every that is not whole minutes in seconds', async () => {
    const { routes, writes } = serve({ ...STORED, ab: { report_every_seconds: 30 } });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const ab = section(drawer, 'A/B experiments');
    const every = num(ab, 'Report every');
    expect(every.value).toBe('30');
    expect((within(ab).getByRole('combobox', { name: 'Report every, unit' }) as HTMLSelectElement).value).toBe('seconds');
    expect(every.getAttribute('aria-invalid')).toBeNull();
    await type(user, num(ab, 'Running at once'), '10');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 30, max_running: 10 } });
  });

  it('keeps a value the server took that the form would not offer', async () => {
    // A report every 5 seconds an older server took: opening the form neither marks nor refuses it.
    const { routes, writes } = serve({ ...STORED, ab: { report_every_seconds: 5 } });
    const { user } = renderWithApp({ routes, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const ab = section(drawer, 'A/B experiments');
    const every = num(ab, 'Report every');
    expect(every.value).toBe('5');
    expect(every.getAttribute('aria-invalid')).toBeNull();
    await type(user, num(ab, 'Running at once'), '10');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, ab: { report_every_seconds: 5, max_running: 10 } });
  });

  it('takes a typed prompt name when the prompt list cannot be read, and says so', async () => {
    const { routes, writes } = serve();
    const failing = routes.map((r) => (r.path === '/admin/v1/prompts'
      ? { ...r, reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the prompt store is down' } } }) }
      : r));
    const { user } = renderWithApp({ routes: failing, hash: PROJECT_SHEET });
    const drawer = await open(user);
    const locked = within(section(drawer, 'Prompt rules')).getByRole('combobox', { name: 'Locked prompts' });
    await user.click(locked);
    expect(await within(screen.getByRole('listbox').parentElement!).findByText(/The prompts could not be read: .*Type a name instead\./)).toBeTruthy();
    await user.type(locked, 'support/{Enter}');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...STORED, prompts: { locked: ['support/'] } });
  });

  it('draws only the sections it is given, in the order given', async () => {
    setTransport(fixtureTransport([...serve().routes, ...baseFixtures()]));
    render(
      <SessionProvider>
        <ProjectEditor sections={['cache', 'ab']} onClose={() => undefined} onSaved={() => undefined} />
      </SessionProvider>,
    );
    const drawer = await screen.findByRole('dialog', { name: 'Project settings' });
    expect(headings(drawer)).toEqual(['Cache limits', 'A/B experiments']);
  });
});

describe('Set by', () => {
  const more = () => screen.getByRole('link', { name: /more$/ });

  it('links its more to the Operations list, which draws every group, and names the groups it hides in the title', () => {
    setTransport(fixtureTransport(baseFixtures()));
    render(<SetBy setters={[
      { kind: 'group', name: 'ads' }, { kind: 'group', name: 'billing' },
      { kind: 'group', name: 'search' }, { kind: 'group', name: 'support' },
    ]} />);
    expect(more().textContent).toBe('2 more');
    expect(more().getAttribute('href')).toBe(href('operations'));
    expect(more().getAttribute('title')).toBe('group search, group support');
  });

  it('links its more to the Operations list when it hides groups and operations, and names each in the title', () => {
    setTransport(fixtureTransport(baseFixtures()));
    render(<SetBy setters={[
      { kind: 'group', name: 'search' }, { kind: 'group', name: 'support' },
      { kind: 'group', name: 'billing' }, { kind: 'operation', name: 'lead.fit' }, { kind: 'operation', name: 'lead.score' },
    ]} />);
    expect(more().textContent).toBe('3 more');
    expect(more().getAttribute('href')).toBe(href('operations'));
    expect(more().getAttribute('title')).toBe('group billing, lead.fit, lead.score');
  });
});
