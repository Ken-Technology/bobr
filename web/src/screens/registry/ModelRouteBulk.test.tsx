// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { ModelSpec } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const object = (kind: string, name: string, version: number, spec: unknown) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com',
});

const LARGE: ModelSpec = {
  types: ['chat'],
  route: [
    { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3 }, { vendor: 'fake-b', vendor_model: 'b-large', limits: { concurrency: 10, rpm: 600 } }] },
    { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large' }] },
  ],
};
const SMALL: ModelSpec = { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-small' }, { vendor: 'fake-b', vendor_model: 'b-small' }] }] };
const EMBED: ModelSpec = { types: ['embedding'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-embed' }] }] };
const MODELS = [object('model', 'embed-1', 7, EMBED), object('model', 'large-1', 4, LARGE), object('model', 'small-2', 3, SMALL)];
const VENDORS = ['fake-a', 'fake-b', 'fake-c'].map((n) => object('vendor', n, 1, { adapter: 'openai', base_url: `https://${n}.example.com/v1` }));

// routes answers the registry's lists, and POST /admin/v1/change-sets as the server does: one change per write,
// ids 0 on a dry run, a set when two or more change. posts records each change-set request.
function routes(posts: ApiRequest[]): FixtureRoute[] {
  return [
    {
      method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/,
      reply: (_req, m) => ({ body: m![1] === 'model' ? MODELS : m![1] === 'vendor' ? VENDORS : [] }),
    },
    {
      method: 'POST',
      path: '/admin/v1/change-sets',
      reply: (req) => {
        posts.push(req);
        const dry = req.query.get('dry_run') === 'true';
        const body = JSON.parse(req.body!) as { title?: string; writes: { kind: string; name: string; spec?: unknown }[] };
        const changes = body.writes.map((w, i) => {
          const was = MODELS.find((o) => o.name === w.name)!;
          return {
            id: dry ? 0 : 40 + i, project: 'demo', kind: w.kind, name: w.name, version: was.version + 1, before: was.spec, after: w.spec,
            reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z',
          };
        });
        const set = changes.length > 1
          ? { id: dry ? 0 : 12, project: 'demo', title: body.title ?? '', note: '', actor: 'ana@example.com', actor_kind: 'user', size: changes.length, created_at: '2026-12-15T10:00:00Z' }
          : null;
        return { body: { change_set: set, changes, unchanged: [], warnings: [] } };
      },
    },
  ];
}

const bar = () => screen.getByRole('group', { name: 'Selected models' });

// open ticks the models, clicks the action in the bar, and returns its drawer.
async function open(user: UserEvent, action: string, ...names: string[]) {
  for (const n of names) await user.click(await screen.findByRole('checkbox', { name: `Select ${n}` }));
  await user.click(within(bar()).getByRole('button', { name: action }));
  // One model is titled by its name, several by their count.
  return screen.getByRole('dialog', { name: `${action} · ${names.length === 1 ? names[0] : `${names.length} models`}` });
}
async function review(user: UserEvent, dialog: HTMLElement) {
  await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
  await within(dialog).findByRole('list', { name: 'What changes' });
}
// banner is the status line an applied action leaves over the list, found by the words its message starts with.
// Its vendor is a name, drawn in mono.
async function banner(start: RegExp) {
  const status = (await screen.findByText(start)).closest('[role="status"]') as HTMLElement;
  // The vendor is a name: the text face.
  expect(status.querySelector('.nm')?.textContent).toMatch(/^fake-[abc]$/);
  expect(status.querySelector('.mono')).toBeNull();
  return status;
}
const choices = (select: HTMLElement) => [...(select as HTMLSelectElement).options].filter((o) => o.value).map((o) => o.value);

describe('models: change vendors and set limits', () => {
  it('puts Change vendors and Set limits right after Replace with... in the bar', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    await user.click(await screen.findByRole('checkbox', { name: 'Select large-1' }));
    expect(within(bar()).getAllByRole('button').map((b) => b.textContent))
      .toEqual(['Replace with...', 'Change vendors', 'Set limits', 'Follow vendor prices', 'Rename', 'Delete', 'Clear']);
  });

  it('removes a vendor from each model, warns when one vendor is left, and applies one change set', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'large-1', 'small-2');
    expect(within(dialog).getByText('fake-a, fake-b → fake-c')).toBeTruthy();
    await user.click(within(dialog).getByRole('radio', { name: 'Remove a vendor' }));
    const vendor = within(dialog).getByRole('combobox', { name: 'Vendor to remove' });
    expect(choices(vendor)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    await user.selectOptions(vendor, 'fake-b');
    // The warning is the kit's warning note, an amber box after its icon; the choice is the kit's radio cards.
    const warn = dialog.querySelector('.note.warn') as HTMLElement;
    expect(warn.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(warn.textContent)
      .toBe('With one vendor left, a call to small-2 fails when fake-a is down or at its limit: bobr has no second place to send it.');
    const what = within(dialog).getByRole('radiogroup', { name: 'What to change' });
    expect(what.className).toBe('rcards');
    expect([...what.querySelectorAll('.rcard')].map((c) => [c.querySelector('b')?.textContent, c.classList.contains('on')]))
      .toEqual([['Add a vendor', false], ['Remove a vendor', true], ['Change the order', false]]);
    expect(dialog.querySelector('.mb-opt, .mb-warn')).toBeNull();
    await review(user, dialog);
    expect(posts[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Remove fake-b from 2 models',
      writes: [
        { kind: 'model', name: 'large-1', expected_version: 4, spec: { ...LARGE, route: [{ vendors: [LARGE.route[0].vendors[0]] }, LARGE.route[1]] } },
        { kind: 'model', name: 'small-2', expected_version: 3, spec: { ...SMALL, route: [{ vendors: [SMALL.route[0].vendors[0]] }] } },
      ],
    });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect((await banner(/^Removed/)).textContent).toContain('Removed fake-b from 2 models. One entry in history.');
  });

  it("shows the server's refusal in its own words, and stays on the form", async () => {
    const message = 'operation agents.plan: vendors names fake-c, which is not in the route of model large-1';
    const posts: ApiRequest[] = [];
    const refusing = routes([]).map((r) => (r.method !== 'POST' ? r : {
      ...r, reply: (req: ApiRequest) => {
        posts.push(req);
        return { status: 400, body: { error: { code: 'invalid', message } } };
      },
    }));
    const { user } = renderWithApp({ routes: refusing, hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'large-1');
    await user.click(within(dialog).getByRole('radio', { name: 'Remove a vendor' }));
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Vendor to remove' }), 'fake-c');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe(message);
    expect(posts.map((p) => p.query.get('dry_run'))).toEqual(['true']);
    expect(within(dialog).queryByRole('list', { name: 'What changes' })).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Review changes' })).toBeTruthy();
  });

  it('holds the review when a model would have no vendor left for calls', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'embed-1', 'large-1');
    await user.click(within(dialog).getByRole('radio', { name: 'Remove a vendor' }));
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Vendor to remove' }), 'fake-a');
    expect(within(dialog).getByText('embed-1 would have no vendor left for calls. Untick it, or add another vendor first.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("adds a vendor with each model's id there, and leaves a model that has it", async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'embed-1', 'large-1');
    expect((within(dialog).getByRole('radio', { name: 'Add a vendor' }) as HTMLInputElement).checked).toBe(true);
    const vendor = within(dialog).getByRole('combobox', { name: 'Vendor to add' });
    expect(choices(vendor)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    await user.selectOptions(vendor, 'fake-c');
    expect(dialog.textContent).toContain('large-1 already sends calls to fake-c, so it is left as is.');
    expect(within(dialog).queryByRole('textbox', { name: 'Id of large-1 at fake-c' })).toBeNull();
    const id = within(dialog).getByRole('textbox', { name: 'Id of embed-1 at fake-c' }) as HTMLInputElement;
    expect(id.value).toBe('embed-1');
    await user.clear(id);
    expect(within(dialog).getByText('Give each model its id at fake-c.')).toBeTruthy();
    await user.type(id, 'c-embed');
    await review(user, dialog);
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Add fake-c to 1 model',
      writes: [{
        kind: 'model', name: 'embed-1', expected_version: 7,
        spec: { ...EMBED, route: [{ vendors: [EMBED.route[0].vendors[0], { vendor: 'fake-c', vendor_model: 'c-embed' }] }] },
      }],
    });
  });

  it('makes calls try a vendor first by giving it a tier of its own', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'large-1', 'small-2');
    await user.click(within(dialog).getByRole('radio', { name: 'Change the order' }));
    const vendor = within(dialog).getByRole('combobox', { name: 'Vendor to move' });
    expect(choices(vendor)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    await user.selectOptions(vendor, 'fake-c');
    expect((within(dialog).getByRole('radio', { name: 'First' }) as HTMLInputElement).checked).toBe(true);
    expect(dialog.textContent).toContain('small-2 sends no calls to fake-c, so it is left as is.');
    await review(user, dialog);
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Try fake-c first on 1 model',
      writes: [{ kind: 'model', name: 'large-1', expected_version: 4, spec: { ...LARGE, route: [LARGE.route[1], LARGE.route[0]] } }],
    });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect((await banner(/^Calls to 1 model now try/)).textContent).toContain('Calls to 1 model now try fake-c first.');
  });

  it('holds the order when every model already tries the vendor there', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    const dialog = await open(user, 'Change vendors', 'large-1');
    await user.click(within(dialog).getByRole('radio', { name: 'Change the order' }));
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Vendor to move' }), 'fake-c');
    await user.click(within(dialog).getByRole('radio', { name: 'Last' }));
    expect(within(dialog).getByText('Each of these models already tries fake-c last, or sends no calls to it.')).toBeTruthy();
  });

  it('sets the limits at one vendor on each model that has it', async () => {
    const posts: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(posts), hash: '#/models' });
    const dialog = await open(user, 'Set limits', 'embed-1', 'large-1');
    expect(within(dialog).getByText('Pick a vendor.')).toBeTruthy();
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Vendor' }), 'fake-b');
    expect(dialog.textContent).toContain('embed-1 has no fake-b in its route, so it is left as is.');
    expect(within(dialog).getByText('10 at once, 600 a minute')).toBeTruthy();
    expect(within(dialog).getByText('Change at least one limit.')).toBeTruthy();
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Calls at once' }), 'Set to');
    expect(within(dialog).getByText('Enter each limit you set as a whole number above 0.')).toBeTruthy();
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Calls at once, the limit' }), '20');
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Requests a minute' }), 'No limit');
    await review(user, dialog);
    const [a, b] = LARGE.route[0].vendors;
    expect(JSON.parse(posts[0].body!)).toEqual({
      title: 'Set the limits at fake-b on 1 model',
      writes: [{
        kind: 'model', name: 'large-1', expected_version: 4,
        spec: { ...LARGE, route: [{ vendors: [a, { ...b, limits: { concurrency: 20 } }] }, LARGE.route[1]] },
      }],
    });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect((await banner(/^Set the limits at/)).textContent).toContain('Set the limits at fake-b on 1 model.');
  });

  it('leaves a model whose limits at the vendor are already as asked', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    const dialog = await open(user, 'Set limits', 'large-1', 'small-2');
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Vendor' }), 'fake-b');
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Tokens a minute' }), 'No limit');
    expect(within(dialog).getByText('Each of these models already has these limits at fake-b.')).toBeTruthy();
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Calls at once' }), 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Calls at once, the limit' }), '10');
    expect(dialog.textContent).toContain('large-1 already has these limits at fake-b, so it is left as is.');
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('picks the vendor for you when the models have only one', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/models' });
    const dialog = await open(user, 'Set limits', 'embed-1');
    expect((within(dialog).getByRole('combobox', { name: 'Vendor' }) as HTMLSelectElement).value).toBe('fake-a');
    expect(within(dialog).getByText('No limits')).toBeTruthy();
  });
});
