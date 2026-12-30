// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { SETTINGS } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { inboxRoutes } from '../inbox/fixtures';
import { sourceRoutes } from './fixtures';
import { RULE_KINDS, RULE_SHORT, ruleOf, ruleSentence, withProjectRule, withVendorRules } from './rules';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const obj = (kind: string, name: string, spec: unknown, version: number) =>
  ({ project: 'demo', kind, name, version, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com' });

const SETTINGS_SPEC = { defaults: { thinking: 'low' }, catalog: { probe: false, upstream: { new_model: 'ignore' } } };

const VENDORS = [
  obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }, 3),
  obj('vendor', 'fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' }, upstream: { price_change: 'auto' } }, 5),
];

// routes answers the settings and vendor lists and records every PUT. settings null: no settings object yet.
function routes(writes: ApiRequest[], settings: unknown = SETTINGS_SPEC, vendors = VENDORS): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: settings === null ? [] : [obj('settings', 'project', settings, 7)] }) },
    { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: vendors }) },
    {
      method: 'PUT', path: /^\/admin\/v1\/objects\/(settings|vendor)\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        return { body: { object: obj(m![1], m![2], body.spec, body.expected_version + 1), change: { id: 9 } } };
      },
    },
    ...sourceRoutes(),
  ];
}
const sent = (w: ApiRequest) => JSON.parse(w.body!) as { spec: Record<string, unknown>; expected_version: number };

describe('upstream rules', () => {
  it('sets one kind and keeps every other field', () => {
    expect(withProjectRule({ defaults: { thinking: 'low' }, catalog: { probe: false } } as never, 'price_change', 'auto')).toEqual({
      defaults: { thinking: 'low' }, catalog: { probe: false, upstream: { price_change: 'auto' } },
    });
    expect(withProjectRule({} as never, 'new_version', 'ask')).toEqual({ catalog: { upstream: { new_version: 'ask' } } });
  });

  it('keeps only the vendor rules that are set, and drops an empty block', () => {
    const v = { adapter: 'openai', upstream: { price_change: 'auto' } } as never;
    expect(withVendorRules(v, {})).toEqual({ adapter: 'openai' });
    expect(withVendorRules(v, { price_change: undefined, new_version: 'ask' })).toEqual({ adapter: 'openai', upstream: { new_version: 'ask' } });
  });

  it('reads an unset rule as ask and says what a rule does', () => {
    expect(ruleOf(undefined, 'price_change')).toBe('ask');
    expect(ruleOf({ new_model: 'ignore' }, 'new_model')).toBe('ignore');
    expect(ruleSentence('price_change', 'auto')).toBe(
      'When a vendor changes a price, bobr applies it by itself and lists it in the inbox under Applied automatically, with an undo.');
    expect(ruleSentence('new_version', 'auto')).toBe(
      'When a vendor lists a newer version of a model you use, bobr adds it to your models by itself and lists it in the inbox under Applied automatically, with an undo. Nothing moves to it until someone picks it in Replace.');
    expect(ruleSentence('new_model', 'ignore')).toBe('When a vendor lists a model it did not list before, bobr does nothing and lists nothing.');
  });

  it('says in the price change dialog that a price set by hand still asks', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    await user.click(within(price).getByRole('button', { name: 'Ignore' }));
    const dialog = screen.getByRole('dialog', { name: 'Change the rule for price changes' });
    expect(within(dialog).getByText('When a vendor changes a price, bobr does nothing and lists nothing.')).toBeTruthy();
    expect(within(dialog).getByText('A price set by hand still asks.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    // Another kind's dialog has no such line: new models are on Ignore in routes(), so Ask me opens it.
    await user.click(within(screen.getByRole('group', { name: 'New models' })).getByRole('button', { name: 'Ask me in the inbox' }));
    expect(within(screen.getByRole('dialog', { name: 'Change the rule for new models' })).queryByText('A price set by hand still asks.')).toBeNull();
    expect(writes).toHaveLength(0);
  });

  it('is a Settings page after General', () => {
    expect(SETTINGS.tabs.map((t) => t.label).slice(0, 2)).toEqual(['General', 'Upstream changes']);
  });

  it('shows the project rule per kind and the retirement row', async () => {
    renderWithApp({ hash: '#/upstream', routes: routes([]) });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    expect(within(price).getByRole('button', { name: 'Ask me in the inbox' }).getAttribute('aria-pressed')).toBe('true');
    const models = screen.getByRole('group', { name: 'New models' });
    expect(within(models).getByRole('button', { name: 'Ignore' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByText('A price you set by hand is never changed without asking.')).toBeTruthy();
    expect(screen.getByText('When applied, the new version joins your models. Moving what uses the old one is always your click, through Replace.')).toBeTruthy();
    expect(screen.getByText('When applied, it joins your models and nothing uses it yet.')).toBeTruthy();
    expect(screen.queryByText(/^Applied automatically, /)).toBeNull();
    expect(screen.getByText('Always in the inbox')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Applied automatically' }).getAttribute('href')).toBe('#/inbox?state=auto_applied');
    expect(screen.getByRole('link', { name: 'Applied automatically' }).className).toBe('link');
  });

  it("draws the project's rules in the kit's short table: a row a kind, then the retirement row", async () => {
    renderWithApp({ hash: '#/upstream', routes: routes([]) });
    const table = await screen.findByRole('table', { name: 'Project rules' });
    expect(table.className.split(' ')).toEqual(expect.arrayContaining(['dtbl', 'brief']));
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['When', 'What bobr does', 'Last 30 days']);
    expect(within(table).getAllByRole('rowheader').map((h) => h.querySelector('.up-when')!.textContent)).toEqual([
      ...RULE_KINDS.map((k) => k.when), 'A model is retiring, or a vendor no longer lists it',
    ]);
    // Each row's choice is in its own row, named by its kind.
    for (const k of RULE_KINDS) {
      expect(within(within(table).getByText(k.when).closest('tr') as HTMLElement).getByRole('group', { name: k.label })).toBeTruthy();
    }
    expect(document.querySelector('.up-rules')).toBeNull(); // the table it built by hand
  });

  it('writes the project rule with the note, after a confirm', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    await user.click(within(price).getByRole('button', { name: 'Apply automatically' }));
    const dialog = screen.getByRole('dialog', { name: 'Change the rule for price changes' });
    expect(within(dialog).getByText(ruleSentence('price_change', 'auto'))).toBeTruthy();
    expect(writes).toHaveLength(0);
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Prices move weekly');
    await user.click(within(dialog).getByRole('button', { name: 'Change rule' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/settings/project');
    expect(sent(writes[0])).toEqual({
      expected_version: 7,
      spec: { defaults: { thinking: 'low' }, catalog: { probe: false, upstream: { new_model: 'ignore', price_change: 'auto' } } },
    });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('Prices move weekly');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved the rule for price changes: Apply automatically.')).toBeTruthy();
  });

  it('says beside the rules, to who may change one, that a pick asks before it is saved; and gives the sentences the room', async () => {
    renderWithApp({ hash: '#/upstream', routes: routes([]) });
    await screen.findByRole('group', { name: 'Price changes' });
    const hint = () => screen.getByRole('heading', { name: 'What to do when something changes' }).closest('.card-h')!.querySelector('.up-hint')!.textContent;
    expect(hint()).toBe("The project's rule, for every vendor. A pick asks before it is saved.");
    // The first column holds each kind's sentence and its note: it has no width of its own and takes what the choices
    // and the narrow column of counts leave.
    const cols = [...screen.getByRole('table', { name: 'Project rules' }).querySelectorAll('col')].map((c) => (c as HTMLElement).style.width);
    expect(cols).toEqual(['', '', '22%']);
  });

  it('sends no note header when the note is empty, and creates the settings when there are none', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes, null) });
    const limits = await screen.findByRole('group', { name: 'Limit changes' });
    await user.click(within(limits).getByRole('button', { name: 'Ignore' }));
    await user.click(screen.getByRole('button', { name: 'Change rule' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(sent(writes[0])).toEqual({ expected_version: 0, spec: { catalog: { upstream: { limits_change: 'ignore' } } } });
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved the rule for limit changes: Ignore.')).toBeTruthy();
  });

  it('asks nothing when the rule picked is the one in force', async () => {
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes([]) });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    await user.click(within(price).getByRole('button', { name: 'Ask me in the inbox' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows each vendor rule or the project rule it follows, and edits one vendor', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    const b = within(table).getByText('fake-b').closest('tr') as HTMLElement;
    expect(within(b).getByText('Apply automatically')).toBeTruthy();
    expect(within(b).getByText('Apply automatically').className).toBe('up-own');
    const a = within(table).getByText('fake-a').closest('tr') as HTMLElement;
    expect(within(a).getByTitle("The project's rule: Ignore").textContent).toBe('Same as project'); // new models: the project ignores them
    expect(within(a).getByTitle("The project's rule: Ignore").className).toBe('faint');
    expect(within(a).queryByText(/^Project's: /)).toBeNull();
    await user.click(within(b).getByRole('button', { name: 'Edit rules for fake-b' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-b' });
    // The vendor is a name: in the text face, not the code font.
    const said = within(dialog).getByText(/^A rule set here wins/);
    expect(said.textContent).toBe("A rule set here wins over the project's for fake-b.");
    expect(said.querySelector('.nm')!.textContent).toBe('fake-b');
    expect(said.querySelector('.mono')).toBeNull();
    expect(within(dialog).getByRole('option', { name: "Project's rule (Ignore)" })).toBeTruthy(); // new models
    await user.selectOptions(within(dialog).getByLabelText('Price changes'), '');
    await user.selectOptions(within(dialog).getByLabelText('New versions'), 'ask');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved the rules of the vendor fake-b.')).toBeTruthy();
    expect(writes[0].path).toBe('/admin/v1/objects/vendor/fake-b');
    expect(sent(writes[0])).toEqual({
      expected_version: 5,
      spec: { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' }, upstream: { new_version: 'ask' } },
    });
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it("draws a vendor's Edit at the right of its first line on a phone", async () => {
    renderWithApp({ hash: '#/upstream', routes: routes([]) });
    const edit = await screen.findByRole('button', { name: 'Edit rules for fake-b' });
    expect(edit.closest('td')!.classList.contains('dtbl-aside')).toBe(true);
  });

  it('removes the upstream block of a vendor that sets no rule, with the note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    await user.click(within(table).getByRole('button', { name: 'Edit rules for fake-b' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('Price changes'), '');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Follow the project');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(sent(writes[0]).spec).toEqual({ adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' } });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('Follow the project');
  });

  it('shows the rules as words to someone who cannot change them', async () => {
    renderWithApp({ hash: '#/upstream', routes: [signedInAs('change'), ...routes([])] });
    await screen.findByRole('table', { name: 'Vendor rules' });
    expect(screen.queryByRole('group', { name: 'Price changes' })).toBeNull();
    expect(screen.getAllByText('Ask me in the inbox').length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: /^Edit rules for/ })).toBeNull();
  });

  it('writes nothing when the confirm is cancelled, and keeps the rule in force', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    await user.click(within(price).getByRole('button', { name: 'Ignore' }));
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(writes).toHaveLength(0);
    expect(document.querySelector('.toasts')?.textContent ?? '').toBe('');
    expect(within(price).getByRole('button', { name: 'Ask me in the inbox' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('keeps every vendor field the page does not show', async () => {
    const writes: ApiRequest[] = [];
    const rich = {
      adapter: 'openai', base_url: 'https://fake-c.example.com/v1', key_ref: 'fake-c', headers: { 'X-Region': 'one' },
      privacy: { zdr: 'request', regions: ['us'] },
    };
    const vendor = obj('vendor', 'fake-c', rich, 2);
    const base = routes(writes);
    const { user } = renderWithApp({
      hash: '#/upstream',
      routes: [base[0], { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [vendor] }) }, base[2]],
    });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    await user.click(within(table).getByRole('button', { name: 'Edit rules for fake-c' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-c' });
    await user.selectOptions(within(dialog).getByLabelText('Limit changes'), 'ignore');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/vendor/fake-c');
    expect(sent(writes[0])).toEqual({ expected_version: 2, spec: { ...rich, upstream: { limits_change: 'ignore' } } });
  });

  it('after someone else saved the vendor, says so and saves on the latest version', async () => {
    const writes: ApiRequest[] = [];
    let version = 5;
    let spec: Record<string, unknown> = { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', upstream: { price_change: 'auto' } };
    const { user } = renderWithApp({
      hash: '#/upstream',
      routes: [
        routes(writes)[0],
        { method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ body: [obj('vendor', 'fake-b', spec, version)] }) },
        {
          method: 'PUT', path: '/admin/v1/objects/vendor/fake-b',
          reply: (req) => {
            writes.push(req);
            const body = sent(req);
            if (writes.length === 1) {
              // Someone else saved fake-b meanwhile: a new header, version 6.
              spec = { ...spec, headers: { 'X-Region': 'two' } };
              version = 6;
            }
            if (body.expected_version !== version) {
              return { status: 409, body: { error: { code: 'conflict', message: `vendor fake-b is at version ${version}; the write expected version ${body.expected_version}` } } };
            }
            spec = body.spec;
            version++;
            return { body: { object: obj('vendor', 'fake-b', spec, version), change: { id: 9 } } };
          },
        },
      ],
    });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    await user.click(within(table).getByRole('button', { name: 'Edit rules for fake-b' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('New versions'), 'ignore');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe(
      'Someone else changed this vendor since you opened it. Save again to set these rules on its latest version.');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(sent(writes[1])).toEqual({
      expected_version: 6,
      spec: { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', headers: { 'X-Region': 'two' }, upstream: { price_change: 'auto', new_version: 'ignore' } },
    });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('after someone else saved the settings, says so and changes the rule on the latest version', async () => {
    const writes: ApiRequest[] = [];
    let version = 7;
    let spec: Record<string, unknown> = SETTINGS_SPEC;
    const { user } = renderWithApp({
      hash: '#/upstream',
      routes: [
        { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [obj('settings', 'project', spec, version)] }) },
        routes(writes)[1],
        {
          method: 'PUT', path: '/admin/v1/objects/settings/project',
          reply: (req) => {
            writes.push(req);
            const body = sent(req);
            if (writes.length === 1) {
              spec = { ...spec, defaults: { thinking: 'high' } };
              version = 8;
            }
            if (body.expected_version !== version) {
              return { status: 409, body: { error: { code: 'conflict', message: `settings project is at version ${version}; the write expected version ${body.expected_version}` } } };
            }
            spec = body.spec;
            version++;
            return { body: { object: obj('settings', 'project', spec, version), change: { id: 9 } } };
          },
        },
      ],
    });
    const price = await screen.findByRole('group', { name: 'Price changes' });
    await user.click(within(price).getByRole('button', { name: 'Apply automatically' }));
    const dialog = screen.getByRole('dialog', { name: 'Change the rule for price changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Change rule' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe(
      "Someone else changed the project's settings meanwhile. Change rule again to set it on their latest version.");
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Change rule' }).hasAttribute('disabled')).toBe(false));
    await user.click(within(dialog).getByRole('button', { name: 'Change rule' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(sent(writes[1])).toEqual({
      expected_version: 8,
      spec: { defaults: { thinking: 'high' }, catalog: { probe: false, upstream: { new_model: 'ignore', price_change: 'auto' } } },
    });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('says a vendor with no catalog settings has no price rule, and keeps the one it stores', async () => {
    const writes: ApiRequest[] = [];
    const vendors = [obj('vendor', 'fake-c', { adapter: 'anthropic', base_url: 'https://fake-c.example.com', upstream: { price_change: 'auto' } }, 2)];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes, SETTINGS_SPEC, vendors) });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    const c = within(table).getByText('fake-c').closest('tr') as HTMLElement;
    const none = within(c).getByText('Ignored: no catalog price');
    expect([none.title, none.className]).toEqual(['bobr never writes a price for this vendor: it has no catalog settings.', 'up-own']);
    expect(within(c).queryByText(RULE_SHORT.auto)).toBeNull();
    await user.click(within(c).getByRole('button', { name: 'Edit rules for fake-c' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-c' });
    expect(within(dialog).queryByLabelText('Price changes')).toBeNull();
    expect(within(dialog).getByText(/^Price changes: nothing to set\. bobr never writes a price/)).toBeTruthy();
    await user.selectOptions(within(dialog).getByLabelText('New versions'), 'ask');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(sent(writes[0]).spec).toEqual({ adapter: 'anthropic', base_url: 'https://fake-c.example.com', upstream: { price_change: 'auto', new_version: 'ask' } });
  });

  it("sets a bound vendor's prices by hand from its rules", async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ hash: '#/upstream', routes: routes(writes) });
    const table = await screen.findByRole('table', { name: 'Vendor rules' });
    expect(within(within(table).getByText('fake-a').closest('tr') as HTMLElement).getByText('Ignored: no catalog price')).toBeTruthy();
    await user.click(within(table).getByRole('button', { name: 'Edit rules for fake-b' }));
    const dialog = screen.getByRole('dialog', { name: 'Rules for fake-b' });
    await user.selectOptions(within(dialog).getByLabelText('Price changes'), 'manual');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(sent(writes[0]).spec).toEqual({
      adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b', prices: 'manual' }, upstream: { price_change: 'auto' },
    });
  });

  it('links the inbox to the rules', async () => {
    renderWithApp({ hash: '#/inbox', routes: inboxRoutes() });
    expect((await screen.findByRole('link', { name: 'Rules' })).getAttribute('href')).toBe('#/upstream');
  });
});

describe('whether any vendor follows catalog prices', () => {
  const line = async () => (await screen.findByText(/^No vendor follows catalog prices/)).closest('[role="note"]') as HTMLElement;

  it('says none is bound to the catalog, and where to bind one', async () => {
    renderWithApp({ hash: '#/upstream', routes: routes([], SETTINGS_SPEC, [VENDORS[0]]) });
    const note = await line();
    expect(note.textContent).toBe(
      'No vendor follows catalog prices: none is bound to the catalog. To follow them, give a vendor a catalog provider in its form on Vendors.');
    expect(within(note).getByRole('link', { name: 'Vendors' }).getAttribute('href')).toBe('#/vendors');
    expect(within(await line()).getByRole('link', { name: 'Vendors' }).className).toBe('link');
  });

  it('says each bound vendor is set by hand or ignores price changes, and names Price setting', async () => {
    const vendors = [
      obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a', prices: 'manual' } }, 3),
      obj('vendor', 'fake-b', { adapter: 'openai', base_url: 'https://fake-b.example.com/v1', catalog: { provider: 'fake-b' }, upstream: { price_change: 'ignore' } }, 5),
      obj('vendor', 'fake-c', { adapter: 'anthropic', base_url: 'https://fake-c.example.com' }, 1),
    ];
    renderWithApp({ hash: '#/upstream', routes: routes([], SETTINGS_SPEC, vendors) });
    const note = await line();
    expect(note.textContent).toBe(
      'No vendor follows catalog prices: each vendor bound to the catalog has its prices set by hand or ignores price changes. To follow them, tick vendors on Vendors and pick Price setting.');
    expect(within(note).getByRole('link', { name: 'Vendors' }).getAttribute('href')).toBe('#/vendors');
    expect(within(await line()).getByRole('link', { name: 'Vendors' }).className).toBe('link');
  });

  it('says nothing when a vendor follows, or when there are no vendors', async () => {
    const follows = [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' } }, 3)];
    renderWithApp({ hash: '#/upstream', routes: routes([], SETTINGS_SPEC, follows) });
    await screen.findByRole('table', { name: 'Vendor rules' });
    expect(screen.queryByText(/^No vendor follows catalog prices/)).toBeNull();
    cleanup();
    renderWithApp({ hash: '#/upstream', routes: routes([], SETTINGS_SPEC, []) });
    await screen.findByText('No vendors yet');
    expect(screen.queryByText(/^No vendor follows catalog prices/)).toBeNull();
  });

  it('counts the project rule: a bound vendor with no rule of its own follows unless the project ignores price changes', async () => {
    const bound = [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', catalog: { provider: 'fake-a' } }, 3)];
    renderWithApp({ hash: '#/upstream', routes: routes([], { catalog: { upstream: { price_change: 'ignore' } } }, bound) });
    expect((await line()).textContent).toContain('each vendor bound to the catalog has its prices set by hand or ignores price changes');
  });
});
