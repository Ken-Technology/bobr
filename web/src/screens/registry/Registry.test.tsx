// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { unfold } from '../../test/unfold';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { fixtures } from './fixtures';
import { SettingsRows } from './Settings';

// rowText is a table row as a person reads it on a wide screen: its cells' text, without the column name a cell
// carries for a phone and a screen reader.
const rowText = (r: Element) => {
  const row = r.cloneNode(true) as Element;
  row.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
  return row.textContent;
};

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

type Objects = Record<string, ReturnType<typeof obj>[]>;

const OBJECTS: Objects = {
  operation: [
    obj('operation', 'support.classify', { group: 'support', type: 'chat' }),
    obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium', max_tokens: 512 } }, 3),
    obj('operation', 'support.draft', { group: 'support', type: 'chat', settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'] } }),
  ],
  group: [obj('group', 'support', { settings: { model: 'small-1' } })],
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'] }, price: { input: 3, output: 15 },
      route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', capabilities: { thinking_levels: ['low', 'high'] } }] },
      ],
    }),
    obj('model', 'small-1', { types: ['chat'], price: { input: 0.2, output: 0.8 }, route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' })],
  override: [],
  settings: [],
};

function routes(writes: ApiRequest[], objects: Objects = OBJECTS): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z]+)\/([a-z0-9._-]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const body = JSON.parse(req.body!);
        const current = objects[m![1]]?.find((o) => o.name === m![2]);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        }
        const version = (current?.version ?? 0) + 1;
        return {
          body: {
            object: { ...obj(m![1], m![2], body.spec, version) },
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: m![1], name: m![2], version,
              before: current?.spec ?? null, after: body.spec, reason: req.headers['X-Bobr-Reason'],
              actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

// showColumns ticks columns of the operations list that start hidden (Thinking, Type) in its columns menu.
async function showColumns(user: UserEvent, ...columns: string[]): Promise<void> {
  await user.click(screen.getByRole('button', { name: /^Columns/ }));
  const menu = await screen.findByRole('dialog', { name: 'Columns' });
  for (const c of columns) await user.click(within(menu).getByRole('checkbox', { name: c }));
  await user.keyboard('{Escape}');
}

// said is what the history says for a change, as describeChange words it, with the backticks ChangeLine draws
// as mono taken out; reviewed is what the review says for it before it is saved.
const said = (kind: Parameters<typeof describeChange>[0], before: unknown, after: unknown) =>
  describeChange(kind, before, after).map((l) => l.replace(/`/g, ''));
const reviewed = (...change: Parameters<typeof said>) => asReview(said(...change));

describe('registry', () => {
  it('shows what an operation runs, inherited values named by their source', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.classify' });
    expect(await screen.findByRole('link', { name: 'small-1' })).toBeTruthy();
    expect(screen.getAllByText('from group').length).toBeGreaterThan(0);
  });

  it('shows what an only variant sets, since every call runs it', async () => {
    const single: Objects = {
      ...OBJECTS,
      operation: [...OBJECTS.operation, obj('operation', 'support.single', {
        group: 'support', type: 'chat', settings: { model: 'large-1' }, variants: [{ name: 'only', weight: 1, settings: { model: 'small-1' } }],
      })],
    };
    renderWithApp({ routes: routes([], single), hash: '#/operations/support.single' });
    const model = await screen.findByRole('link', { name: 'small-1' });
    expect(model.parentElement?.textContent).toBe('small-1from variant');
    expect(screen.queryByText('A/B test')).toBeNull();
  });

  it('shows the eval gate on the Settings card: from the group, set off by the operation, and off when no level sets it', async () => {
    const gated: Objects = {
      ...OBJECTS,
      operation: [
        ...OBJECTS.operation,
        obj('operation', 'support.loose', { group: 'support', type: 'chat', settings: { eval_gate: 'off' } }),
        obj('operation', 'search.embed', { group: 'search', type: 'embedding' }),
      ],
      group: [obj('group', 'support', { settings: { model: 'small-1', eval_gate: 'required' } })],
    };
    const gateRow = async () => (await screen.findByText('Eval gate', { selector: 'dt' })).parentElement?.textContent;
    renderWithApp({ routes: routes([], gated), hash: '#/operations/support.classify' });
    expect(await gateRow()).toBe('Eval gateRequiredfrom group support');
    cleanup();
    renderWithApp({ routes: routes([], gated), hash: '#/operations/support.loose' });
    expect(await gateRow()).toBe('Eval gateOff');
    cleanup();
    renderWithApp({ routes: routes([], gated), hash: '#/operations/search.embed' });
    expect(await gateRow()).toBe('Eval gateNot set: off');
  });

  it("names and links the group a setting comes from, after the value, and draws the prompt as the prompt's tag with its label", async () => {
    const prompted: Objects = {
      ...OBJECTS,
      group: [obj('group', 'support', { settings: { model: 'small-1', prompt: { name: 'support/reply-system', label: 'production' } } })],
    };
    renderWithApp({ routes: routes([], prompted), hash: '#/operations/support.classify' });
    const row = (await screen.findByText('Prompt', { selector: 'dt' })).parentElement as HTMLElement;
    // One value cell: the source follows the value in it, no third column.
    expect(row.querySelectorAll('dd')).toHaveLength(1);
    expect(row.textContent).toBe('Promptsupport/reply-system productionfrom group support');
    // The prompt is the kit's tag, as an experiment's page draws the same prompt: one chip with the prompt's icon,
    // the whole of it the link to the prompt, the name in the text face and the label after it as a version is.
    const tag = within(row).getByRole('link', { name: 'support/reply-system production' });
    expect([...tag.classList]).toEqual(['chip', 'ol']);
    expect(tag.getAttribute('href')).toBe('#/prompts/support%2Freply-system');
    expect(tag.querySelector('svg')).not.toBeNull();
    expect([...row.querySelectorAll('.mono')].map((m) => [m.textContent, m.className])).toEqual([['production', 'mono ent-ver']]);
    const from = row.querySelector('dd > .rg-from') as HTMLElement;
    expect(within(from).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
  });

  it('draws the route in the vendor order the operation sets, with timeouts and own capabilities', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.draft/route' });
    expect((await screen.findByText(/^Vendor order from/)).textContent).toBe('Vendor order from the operation: fake-c, fake-a');
    expect(document.querySelector('.rv-say')?.textContent).toBe('Calls go to fake-c. If it fails or is at its limit, they go to fake-a.');
    // Tiers count from 0, as the ledger, the call filter, the CLI and the API count them; a sentence names a tier by its place.
    expect(screen.getByText('Tier 0')).toBeTruthy();
    expect(document.querySelector('.hop')?.textContent).toBe('If fake-c fails or is at its limit, the second tier');
    expect(screen.getByText('Tier 1')).toBeTruthy();
    expect(within(screen.getByRole('group', { name: 'Tier 1' })).getByText('Fallback').tagName).toBe('B');
    expect(screen.queryByText('Tier 2')).toBeNull();
    expect(screen.queryByText('fake-b')).toBeNull();
    const [c] = screen.getAllByText('fake-c');
    const [a] = screen.getAllByText('fake-a');
    expect(c.compareDocumentPosition(a) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText('Each try may take up to 30 s (a stream, up to its first chunk), then counts as failed.')).toBeTruthy();
    expect(screen.getByText(
      'A stream counts as failed when its first output takes over 3.0 s, its first answer text takes over 6.0 s or a gap between chunks passes 10 s.',
    )).toBeTruthy();
    expect(screen.getByText('Own capabilities').getAttribute('title')).toContain('low, high');
  });

  it('labels the columns of the list, so a thinking level reads as one', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/operations' });
    const table = await screen.findByRole('table', { name: 'Operations' });
    const heads = () => within(table).getAllByRole('columnheader').map((c) => c.textContent);
    expect(heads().slice(-9)).toEqual(['Status', 'Name', '', 'Model', 'Vendors', 'Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']);
    // Thinking and Type start hidden: the columns menu shows them, between Vendors and the numbers.
    await showColumns(user, 'Thinking', 'Type');
    expect(heads().slice(-11)).toEqual(['Status', 'Name', '', 'Model', 'Vendors', 'Thinking', 'Type', 'Calls, 24 hours', 'p95', 'Error rate', 'Cost, 24 hours']);
    // A row heads each group, then its operations by name.
    expect(table.querySelector('tr.dtbl-band .rg-band-n')?.textContent).toBe('support');
    expect(table.querySelector('tbody th.dtbl-title')?.textContent).toBe('support.classify');
  });

  it('gives each operation its type, its model with where it comes from, and its thinking level', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/operations' });
    const row = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
    await screen.findByRole('link', { name: 'support.reply' });
    await showColumns(user, 'Thinking', 'Type');
    // The type in the words the operation's page and form use.
    expect(within(row('support.reply')).getByText('Chat')).toBeTruthy();
    expect(within(row('support.reply')).getByText('Medium')).toBeTruthy();
    expect(within(row('support.classify')).getByText('small-1')).toBeTruthy();
    expect(within(row('support.classify')).getByText('from group')).toBeTruthy();
    expect(within(row('support.reply')).getByText('Medium').classList.contains('rg-think')).toBe(true);
  });

  it("links each operation's model in the Model column to its page, and leaves where it comes from plain", async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations' });
    const reply = (await screen.findByRole('link', { name: 'support.reply' })).closest('tr') as HTMLElement;
    const model = within(reply).getByRole('link', { name: 'large-1' });
    expect(model.getAttribute('href')).toBe('#/models/large-1');
    expect(model.className).toBe('chip ol');
    const classify = screen.getByRole('link', { name: 'support.classify' }).closest('tr') as HTMLElement;
    expect(within(classify).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(classify.querySelector('.rg-src a')).toBeNull();
  });

  it('words each thinking level, and says when the model in force does not take it', async () => {
    const levels: Objects = {
      ...OBJECTS,
      operation: [
        ...OBJECTS.operation,
        obj('operation', 'support.wide', { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'max' } }),
        obj('operation', 'support.own', { group: 'support', type: 'chat', settings: { thinking: 'high' } }),
      ],
      group: [obj('group', 'support', { settings: { model: 'small-1', thinking: 'low' } })],
    };
    const { user } = renderWithApp({ routes: routes([], levels), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.reply' });
    await showColumns(user, 'Thinking');
    const row = (name: string) => within(screen.getByRole('link', { name }).closest('tr') as HTMLElement);
    const titleOf = (el: HTMLElement) => el.closest('[title]')?.getAttribute('title');
    // small-1 has no thinking control: the group's low is not sent, nor support.own's own high.
    expect(row('support.classify').getByText('not sent')).toBeTruthy();
    expect(titleOf(row('support.classify').getByText('Low'))).toBe('small-1 has no thinking control. The level it inherits is not sent.');
    expect(titleOf(row('support.own').getByText('High'))).toBe('small-1 has no thinking control. The level set here is not sent.');
    // large-1 has low, medium and high: max is sent as high.
    expect(row('support.wide').getByText('sent as High')).toBeTruthy();
    expect(titleOf(row('support.wide').getByText('Max'))).toBe('large-1 does not have Max. Calls send High.');
    expect(row('support.reply').getByText('Medium')).toBeTruthy();
    expect(row('support.reply').queryByText(/sent/)).toBeNull();
  });

  it("reads a level against the model an only variant runs, and says nothing of one in group unsorted", async () => {
    const levels: Objects = {
      ...OBJECTS,
      operation: [
        ...OBJECTS.operation,
        // Every call runs the only variant, on large-1: the group's low is sent as it is.
        obj('operation', 'support.solo', { group: 'support', type: 'chat', variants: [{ name: 'big', weight: 1, settings: { model: 'large-1' } }] }),
        // The only variant asks max of the group's small-1: set there, so not inherited, and not sent.
        obj('operation', 'support.tuned', { group: 'support', type: 'chat', variants: [{ name: 'deep', weight: 1, settings: { thinking: 'max' } }] }),
        // In group unsorted a call names its own model, so the group's small-1 is not what calls run.
        obj('operation', 'misc.first', { group: 'unsorted', type: 'chat', settings: { thinking: 'high' } }),
      ],
      group: [
        obj('group', 'support', { settings: { model: 'small-1', thinking: 'low' } }),
        obj('group', 'unsorted', { settings: { model: 'small-1' } }),
      ],
    };
    const { user } = renderWithApp({ routes: routes([], levels), hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.solo' });
    await showColumns(user, 'Thinking');
    const row = (name: string) => within(screen.getByRole('link', { name }).closest('tr') as HTMLElement);
    const titleOf = (el: HTMLElement) => el.closest('[title]')?.getAttribute('title');
    expect(row('support.solo').getByText('Low')).toBeTruthy();
    expect(row('support.solo').queryByText(/sent/)).toBeNull();
    expect(titleOf(row('support.tuned').getByText('Max'))).toBe('small-1 has no thinking control. The level set here is not sent.');
    expect(row('misc.first').getByText('High')).toBeTruthy();
    expect(row('misc.first').queryByText(/sent/)).toBeNull();
    expect(row('support.classify').getByText('not sent')).toBeTruthy();
  });

  it('filters the operations by the model they run, and by name', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/operations?model=small-1' });
    expect(await screen.findByRole('link', { name: 'support.classify' })).toBeTruthy(); // small-1 from its group
    expect(screen.queryByRole('link', { name: 'support.reply' })).toBeNull();
    // The model is a chip of the toolbar's filter: a search keeps it, its own button takes it away.
    await user.click(screen.getByRole('button', { name: 'Remove filter: Model is small-1' }));
    expect(await screen.findByRole('link', { name: 'support.reply' })).toBeTruthy();
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'reply{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'support.classify' })).toBeNull());
    expect(screen.getByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(window.location.hash).toBe('#/operations?q=reply');
  });
});

const SSO_LATER = 'This server signs in with API keys only. The members list applies once single sign-on is set up.';

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// priceOf is what a model's price row says next to its label.
const priceOf = (label: string) => screen.getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;

describe('registry: screens', () => {
  // vendorRow is the vendor list's row of the vendor named name.
  const vendorRow = (name: string) => screen.getByRole('link', { name }).closest('tr') as HTMLElement;
  const vendors: Objects = {
    ...OBJECTS,
    vendor: [
      obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1', key_ref: 'fake-a-key', headers: { 'X-Region': 'one' } }),
      obj('vendor', 'fake-b', { adapter: 'anthropic', base_url: 'https://fake-b.example.com' }),
      obj('vendor', 'fake-c', { adapter: 'openai', base_url: 'https://fake-c.example.com/v1', key_ref: 'fake-c-key', headers: { 'X-A': '1', 'X-B': '2' } }),
    ],
  };

  it('lists the vendors with the secret that holds each key, the count of extra headers and the host, and opens a row', async () => {
    const { user } = renderWithApp({ routes: routes([], vendors), hash: '#/vendors' });
    expect(await screen.findByText('fake-a')).toBeTruthy();
    // A row is one line: under Key and headers the secret's name, then how many headers go with it. The cell's
    // tooltip says both in words, and the count names the header it stands for.
    expect(vendorRow('fake-a').textContent).toContain('fake-a-key+1');
    expect(vendorRow('fake-a').textContent).not.toContain('Key from secret');
    expect(within(vendorRow('fake-a')).getByText('fake-a-key').parentElement?.getAttribute('title')).toBe('Key from secret fake-a-key. 1 extra header.');
    expect(within(vendorRow('fake-a')).getByText('fake-a.example.com').getAttribute('title')).toBe('https://fake-a.example.com/v1');
    expect(screen.queryByRole('columnheader', { name: 'Base URL' })).toBeNull();
    expect(screen.getByRole('columnheader', { name: 'Adapter and host' })).toBeTruthy();
    expect(within(vendorRow('fake-a')).getByLabelText(/^1 more header: /).textContent).toBe('+1');
    expect(vendorRow('fake-b').textContent).toContain('No key');
    expect(within(vendorRow('fake-b')).getByText('No key').parentElement?.getAttribute('title')).toBe('No key. No extra headers.');
    expect(within(vendorRow('fake-c')).getByLabelText('2 more headers: X-A, X-B').textContent).toBe('+2');
    expect(screen.getByRole('button', { name: 'New vendor' })).toBeTruthy();
    await user.click(within(vendorRow('fake-b')).getByText('No key'));
    await waitFor(() => expect(location.hash).toBe('#/vendors/fake-b'));
  });

  it("keeps each vendor's Edit, Privacy and Mapping in one row menu", async () => {
    const mapped: Objects = { ...vendors, vendor: [...vendors.vendor, obj('vendor', 'fake-j', { adapter: 'mapped', base_url: 'https://fake-j.example.com' })] };
    const { user } = renderWithApp({ routes: routes([], mapped), hash: '#/vendors' });
    await screen.findByText('fake-j');
    const items = async (name: string) => {
      await user.click(within(vendorRow(name)).getByRole('button', { name: `More for vendor ${name}` }));
      const list = within(vendorRow(name)).getAllByRole('menuitem').map((m) => m.textContent);
      await user.keyboard('{Escape}');
      return list;
    };
    expect(await items('fake-j')).toEqual(['Edit', 'Privacy', 'Mapping']);
    expect(await items('fake-a')).toEqual(['Edit', 'Privacy']);
    expect(within(vendorRow('fake-a')).queryByRole('button', { name: /^(Edit|Privacy|Mapping)/ })).toBeNull();
  });

  it('shows no vendor edits below admin', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...routes([], vendors)], hash: '#/vendors' });
    expect(await screen.findByText('fake-a')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Edit vendor/ })).toBeNull();
    expect(screen.queryByRole('button', { name: /^More for vendor/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'New vendor' })).toBeNull();
  });

  it('vendors: a read user sees no edit control', async () => {
    const mapped: Objects = {
      ...vendors,
      vendor: [...vendors.vendor, obj('vendor', 'fake-j', {
        adapter: 'mapped', base_url: 'http://127.0.0.1:9923', mapping: { evaluation: { path: '/score', request: '{}', response: '{}' } },
        samples: [{ type: 'evaluation', request: {}, response: {} }],
      })],
    };
    renderWithApp({ routes: [signedInAs('read'), ...routes([], mapped)], hash: '#/vendors' });
    expect(await screen.findByText('fake-j')).toBeTruthy();
    expect(vendorRow('fake-j').textContent).toContain('mapped');
    for (const name of ['Add from preset', 'New vendor', /Edit/, /Mapping/, /Privacy/]) {
      expect(screen.queryByRole('button', { name })).toBeNull();
    }
  });

  it('vendors: the Vendors header has no drift link (Evals has it)', async () => {
    for (const role of ['read', 'admin'] as const) {
      renderWithApp({ routes: [signedInAs(role), ...routes([], vendors)], hash: '#/vendors' });
      expect(await screen.findByText('fake-a')).toBeTruthy();
      const header = screen.getByRole('heading', { name: 'Models' }).closest('header') as HTMLElement;
      expect(within(header).queryByRole('link', { name: 'Verdict drift' })).toBeNull();
      cleanup();
    }
  });

  it('draws the project settings as a form on Settings > General: their values in the fields, and no members', async () => {
    const settings: Objects = {
      ...OBJECTS,
      settings: [obj('settings', 'project', {
        defaults: { thinking: 'low' }, change_webhook_url: 'https://hooks.example.com/bobr', webhook_secret_ref: 'hook-secret',
        members: { 'bo@example.com': 'read', 'ana@example.com': 'admin', '@example.com': 'read' },
      })],
    };
    renderWithApp({ routes: routes([], settings), hash: '#/settings' });
    const form = await screen.findByRole('group', { name: 'Project settings' });
    // No days stored: the field is empty and shows the 30-day default.
    const days = within(form).getByRole('spinbutton', { name: 'Keep captured text for' }) as HTMLInputElement;
    expect([days.value, days.placeholder]).toEqual(['', '30 (default)']);
    expect((within(form).getByRole('textbox', { name: 'URL' }) as HTMLInputElement).value).toBe('https://hooks.example.com/bobr');
    expect((within(form).getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement).value).toBe('low');
    // The members are on Settings > Access, and the page has no Edit: its one filled button saves the form.
    expect(within(form).queryByRole('region', { name: 'Members' })).toBeNull();
    expect(screen.queryByText('ana@example.com')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => b.textContent)).toEqual(['Save changes']);
  });

  it("says a Settings object's fields in words, names in mono", () => {
    const { container } = render(<SettingsRows settings={{
      model: 'small-1', vendors: ['fake-a', 'fake-b'], thinking: 'high', max_tokens: 1024, cache: {}, capture: true, eval_gate: 'required',
    }} />);
    const row = (label: string) => within(container).getByText(label, { selector: 'dt' }).parentElement as HTMLElement;
    expect(row('Thinking').textContent).toBe('ThinkingHigh');
    expect(row('Cache').textContent).toBe('CacheNo response cache');
    expect(row('Capture').textContent).toBe('CaptureOn');
    expect(row('Eval gate').textContent).toBe('Eval gateRequired');
    expect(row('Max tokens').textContent).toBe('Max tokens1,024');
    expect(row('Temperature').textContent).toBe('TemperatureNot set');
    expect(row('Model').querySelector('.mono')?.textContent).toBe('small-1');
    expect(row('Vendors').querySelector('.mono')?.textContent).toBe('fake-a, fake-b');
    expect(container.querySelectorAll('dd.mono')).toHaveLength(0);
    cleanup();
    // With nothing set, the eval gate says what that means: off.
    const none = render(<SettingsRows settings={{ thinking: 'low' }} />).container;
    expect(within(none).getByText('Eval gate', { selector: 'dt' }).parentElement?.textContent).toBe('Eval gateNot set: off');
  });

  it('lists the members on Settings > Access, with a way to the keys', async () => {
    const settings: Objects = {
      ...OBJECTS,
      settings: [obj('settings', 'project', { members: { 'bo@example.com': 'read', 'ana@example.com': 'admin', '@example.com': 'read' } })],
    };
    const { user } = renderWithApp({ routes: routes([], settings), hash: '#/access' });
    expect(await screen.findByText('Members')).toBeTruthy();
    expect([...document.querySelectorAll('.rg-member')].map((m) => m.textContent)).toEqual(['Anyone at example.comRead', 'ana@example.comAdmin', 'bo@example.comRead']);
    expect(screen.queryByText('No one can sign in to this project yet.')).toBeNull();
    expect(screen.queryByText(SSO_LATER)).toBeNull(); // this server signs in with single sign-on
    // Every role is the same outlined chip: its word says its weight, never a fill or a color. It reads as the
    // account menu and the members form name it: "Read", "Admin".
    expect([...document.querySelectorAll('.rg-member .chip')].map((c) => [c.textContent, c.className])).toEqual([['Read', 'chip ol'], ['Admin', 'chip ol'], ['Read', 'chip ol']]);
    // An email and a domain are in the text face, as everywhere else: mono is for ids and code.
    expect(document.querySelector('.rg-member .mono')).toBeNull();
    expect(document.querySelector('.rg-member .pill')).toBeNull();
    expect(screen.getByRole('link', { name: 'Agents > API keys' }).getAttribute('href')).toBe('#/keys');
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { level: 1, name: 'Members and roles' })).toBeTruthy();
    // Settings is a page of its own: its menu, beside the page, lists the section's pages.
    const menu = screen.getByRole('navigation', { name: 'Settings' });
    expect(within(menu).getByRole('link', { name: 'Members and roles' }).getAttribute('aria-current')).toBe('page');
    expect(within(menu).getAllByRole('link').map((a) => a.textContent))
      .toEqual(['General', 'Upstream changes', 'Export', 'History', 'Members and roles', 'Channels', 'Observability']);
    await user.click(within(header).getByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'Project settings' });
    expectFormFirst(drawer);
    expect([...drawer.querySelectorAll('.fsec h3')].map((h) => h.textContent)).toEqual(['Members', 'Only admins may change']);
    expect(within(drawer).getByRole('textbox', { name: 'Email or domain 1' }).className).toBe('input');
  });

  it('says in a Roles card under the members what each role may do, a row each, and in its footer how a person is added', async () => {
    const settings: Objects = { ...OBJECTS, settings: [obj('settings', 'project', { members: { 'ana@example.com': 'admin' } })] };
    renderWithApp({ routes: routes([], settings), hash: '#/access' });
    await screen.findByText('ana@example.com');
    const card = screen.getByRole('heading', { level: 2, name: 'Roles' }).closest('.card') as HTMLElement;
    // A row per role: the role as the members list and the form name it, then one sentence.
    expect([...card.querySelectorAll('.rg-role')].map((r) => [r.querySelector('dt')!.textContent, r.querySelector('dd')!.textContent])).toEqual([
      ['Read', "Sees every screen except API keys, People and an agent's page, captured text included, and changes nothing."],
      ['Change', 'Also edits operations, groups, overrides, models, families, prompts, experiments, evals and alerts, and reverts their changes.'],
      ['Admin', 'Also edits vendors, budgets, quotas, project settings, members, upstream rules, exporters, channels, tenant keys and API keys.'],
    ]);
    // The note is the card's footer, its last child: no paragraph stands loose under the cards.
    expect(card.lastElementChild!.className).toBe('rg-roles-foot');
    expect(card.lastElementChild!.textContent).toBe(
      'To add a person, an admin presses Edit and enters an email, or @ and a domain for everyone there, with a role. API keys and connected agents are under Agents > API keys.');
    expect([...document.querySelectorAll('.rg-stack > *')].map((c) => c.className)).toEqual(['card', 'card']);
    expect([...document.querySelectorAll('.rg-stack .card-h h2')].map((h) => h.textContent)).toEqual(['Members', 'Roles']);
    // The page adds no way to add a person: the header's Edit is the one button, and it is not the filled one.
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getAllByRole('button').filter((b) => /Edit|Add/.test(b.textContent ?? '')).map((b) => [b.textContent, b.classList.contains('pri')])).toEqual([['Edit', false]]);
    expect(within(card).queryByRole('button')).toBeNull();
  });

  it('shows no Edit on Settings > Access below admin', async () => {
    const settings: Objects = { ...OBJECTS, settings: [obj('settings', 'project', { members: { 'ana@example.com': 'admin' } })] };
    renderWithApp({ routes: [signedInAs('change'), ...routes([], settings)], hash: '#/access' });
    expect(await screen.findByText('ana@example.com')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('shows a failed settings read on Settings > Access as an error with a retry, and no Edit', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    renderWithApp({ routes: [failing, ...routes([])], hash: '#/access' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByText('No one can sign in to this project yet.')).toBeNull(); // a failed read is not an empty list
  });

  it('lists the members an admin saves from Settings > Access', async () => {
    const store: Objects = { ...OBJECTS, settings: [obj('settings', 'project', { members: { 'ana@example.com': 'admin' } })] };
    const writes: ApiRequest[] = [];
    const [list, put] = routes(writes, store);
    const save: FixtureRoute = {
      ...put,
      reply: (req, m) => {
        const out = put.reply(req, m);
        if (req.query.get('dry_run') !== 'true') store.settings = [obj('settings', 'project', JSON.parse(req.body!).spec, 2)];
        return out;
      },
    };
    const { user } = renderWithApp({ routes: [list, save], hash: '#/access' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'Project settings' });
    const members = within(drawer).getByRole('region', { name: 'Members' });
    await user.click(within(members).getByRole('button', { name: 'Add a member' }));
    await user.type(within(members).getByRole('textbox', { name: 'Email or domain 2' }), 'bo@example.com');
    await user.selectOptions(within(members).getByRole('combobox', { name: 'Role 2' }), 'change');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    await within(drawer).findByText(/dry run/);
    const after = { members: { 'ana@example.com': 'admin', 'bo@example.com': 'change' } };
    expect([...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent)).toEqual(reviewed('settings', { members: { 'ana@example.com': 'admin' } }, after));
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'add bo');
    await user.click(within(drawer).getByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect([...document.querySelectorAll('.rg-member')].map((m) => m.textContent)).toEqual(['ana@example.comAdmin', 'bo@example.comChange']));
    expect(writes.map((w) => w.path)).toEqual(['/admin/v1/objects/settings/project', '/admin/v1/objects/settings/project']);
    expect(JSON.parse(writes[1].body!)).toEqual({ spec: after, expected_version: 1 });
    expect(writes[1].headers['X-Bobr-Reason']).toBe('add bo');
  });

  it('says the members wait for single sign-on on a server that signs in with keys only', async () => {
    const settings: Objects = { ...OBJECTS, settings: [obj('settings', 'project', { members: { '@example.com': 'read' } })] };
    const signIn = async (user: UserEvent) => {
      await user.type(await screen.findByLabelText('API key'), 'bobr_k');
      await user.click(screen.getByRole('button', { name: 'Sign in' }));
    };
    let { user } = renderWithApp({ routes: routes([], settings), hash: '#/access', search: '?fixture=key' });
    await signIn(user);
    const members = (await screen.findByText('Members')).closest('.card') as HTMLElement;
    expect(within(members).getByText(SSO_LATER)).toBeTruthy();
    expect([...members.querySelectorAll('.rg-member')].map((m) => m.textContent)).toEqual(['Anyone at example.comRead']);
    cleanup();

    // With no members, the card does not say that no one can sign in: a key signs in.
    ({ user } = renderWithApp({ routes: routes([]), hash: '#/access', search: '?fixture=key' }));
    await signIn(user);
    const none = (await screen.findByText('No members yet')).closest('.empty') as HTMLElement;
    // It links the docs on roles and offers nothing that adds a member.
    expect(within(none).getByRole('link', { name: 'How roles work' }).getAttribute('target')).toBe('_blank');
    expect(within(none).queryByRole('button')).toBeNull();
    expect(screen.getByText(SSO_LATER)).toBeTruthy();
    expect(screen.queryByText('No one can sign in to this project yet')).toBeNull();
  });

  it('says no one can sign in to a project without members', async () => {
    const { user } = renderWithApp({ routes: routes([]), hash: '#/access' });
    const none = (await screen.findByText('No one can sign in to this project yet')).closest('.empty') as HTMLElement;
    expect(screen.queryByText('No members yet')).toBeNull();
    // The empty list says what to do: an icon, a title with no period, a sentence and one action, the page's one
    // filled button. It opens the editor Edit opens, so the header draws no Edit beside it.
    expect(none.querySelector('.empty-i svg')).toBeTruthy();
    expect(none.textContent).toContain('Add an email, or a whole domain, with a role.');
    expect(within(none).getByRole('button', { name: 'Add members' }).className).toBe('btn pri');
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    await user.click(within(none).getByRole('button', { name: 'Add members' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Project settings' })).getByRole('button', { name: 'Cancel' }));
    await user.click(within(none).getByRole('button', { name: 'Add members' }));
    const drawer = await screen.findByRole('dialog', { name: 'Project settings' });
    expect(within(drawer).queryByLabelText('Name')).toBeNull();
    expect(within(within(drawer).getByRole('region', { name: 'Members' })).getByText('No one can sign in to this project yet.')).toBeTruthy();
  });

  it('Save changes creates the settings object when there is none', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/settings' });
    const form = await screen.findByRole('group', { name: 'Project settings' });
    expect(within(form).queryByLabelText('Name')).toBeNull();
    await user.type(within(form).getByRole('spinbutton', { name: 'Keep captured text for' }), '14');
    await user.click(screen.getByRole('button', { name: 'Save changes' }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].path).toBe('/admin/v1/objects/settings/project');
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(writes[0].body!)).toEqual({ spec: { capture_days: 14 }, expected_version: 0 });
  });

  // cellsOf is what a models list row says in each column, the checkbox, the status mark and the labels a phone
  // shows left out; listPrice is the price it shows; routeOf is its route, the vendor tags of each tier.
  const cellsOf = (name: string) => [...screen.getByRole('link', { name }).closest('tr')!.querySelectorAll('th, td')]
    .filter((c) => !c.classList.contains('dtbl-ck') && !c.classList.contains('dtbl-ic')).map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
  // listTitle is the tooltip of that price: the exact prices, where they come from and how they are kept.
  const listPrice = (name: string) => screen.getByRole('link', { name }).closest('tr')!.querySelector('.mb-price > span')!;
  const listTitle = (name: string) => listPrice(name).parentElement!.getAttribute('title');
  const routeOf = (name: string) => [...screen.getByRole('link', { name }).closest('tr')!.querySelectorAll('.rv-tier')]
    .map((t) => [...t.querySelectorAll('a')].map((a) => a.textContent));

  it('lists the models with every tier of their route and prices in cents', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    await screen.findByRole('link', { name: 'large-1' });
    expect([cellsOf('large-1')[0], cellsOf('large-1')[1]]).toEqual(['large-1', 'Chat']);
    expect(routeOf('large-1')).toEqual([['fake-a', 'fake-b'], ['fake-c']]);
    expect(listPrice('large-1').textContent).toBe('$3.00');
    expect(cellsOf('large-1')[3]).toBe('$15.00');
    expect([cellsOf('small-1')[0], cellsOf('small-1')[1]]).toEqual(['small-1', 'Chat']);
    expect(routeOf('small-1')).toEqual([['fake-b']]);
    expect(listPrice('small-1').textContent).toBe('$0.20');
    expect(cellsOf('small-1')[3]).toBe('$0.80');
    expect(screen.getByRole('columnheader', { name: 'In, per 1M' })).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Out, per 1M' })).toBeTruthy();
  });

  it("links each vendor of a model's route on the Models list, by tier", async () => {
    renderWithApp({ routes: routes([]), hash: '#/models' });
    const row = (await screen.findByRole('link', { name: 'large-1' })).closest('tr') as HTMLElement;
    expect([...row.querySelectorAll('.rv-tags a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['fake-a', '#/vendors/fake-a', 'chip ol'], ['fake-b', '#/vendors/fake-b', 'chip ol'], ['fake-c', '#/vendors/fake-c', 'chip ol'],
    ]);
    expect(routeOf('large-1')).toEqual([['fake-a', 'fake-b'], ['fake-c']]);
    expect(row.querySelector('td .rg-types')).not.toBeNull();
  });

  it("titles each route segment with its vendor and share, since a narrow one cuts them", async () => {
    renderWithApp({ routes: routes([]), hash: '#/models/large-1' });
    await screen.findByText('Tier 1');
    expect([...document.querySelectorAll('.rseg')].map((x) => x.getAttribute('title'))).toEqual(['fake-a 75%', 'fake-b 25%', 'fake-c 100%']);
  });

  it('says how a price of 0 is billed', async () => {
    renderWithApp({ routes: routes([]), hash: '#/models/small-1' });
    expect(await screen.findByText('USD per 1M tokens')).toBeTruthy();
    expect(priceOf('Input')).toBe('$0.20');
    expect(priceOf('Cache read')).toBe('Billed at input');
    expect(priceOf('Cache write, 5 minutes')).toBe('Billed at input');
    expect(priceOf('Cache write, 1 hour')).toBe('Billed as a cache write');
    expect(priceOf('Reasoning')).toBe('Billed as output');
    expect(priceOf('Output')).toBe('$0.80');
    expect(document.querySelector('.rg-source')?.textContent).toBe("The model's own price: every route vendor bills it.");
  });

  it('gives a per-unit price in its unit, not per 1M tokens', async () => {
    const perUnit: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'voice-1', {
        types: ['speech'], price: { per_unit: 0.006, unit_kind: 'second' }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-voice' }] }],
      })],
    };
    renderWithApp({ routes: routes([], perUnit), hash: '#/models/voice-1' });
    expect(await screen.findByText('USD per second')).toBeTruthy();
    expect(screen.queryByText(/per 1M tokens/)).toBeNull();
    expect(priceOf('Per second')).toBe('$0.006');
    expect(screen.queryByText('Cache read')).toBeNull();
  });

  // Prices the Price card once showed as Input $0.00 and Output $0.00, each on media-1's one route vendor, as a
  // registry priced on vendor offers has them: the card gives the rates each bills.
  const media = (types: string[], price: object): Objects => ({
    ...OBJECTS,
    model: [...OBJECTS.model, obj('model', 'media-1', { types, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-media', price }] }] })],
  });
  const priceCard = () => screen.getByText('Price', { selector: 'h2' }).closest('.card') as HTMLElement;
  const priceRows = () => [...priceCard().querySelectorAll('.rg-kvr')].map((r) => [r.querySelector('dt')?.textContent, r.querySelector('dd')?.textContent]);

  it('gives a price made only of unit rules per unit, not $0.00 per 1M tokens', async () => {
    renderWithApp({ routes: routes([], media(['image'], { unit_kind: 'image', unit_rules: [{ when: { size: '1024x1024' }, per_unit: 0.04 }] })), hash: '#/models/media-1' });
    expect(await screen.findByText('USD per image')).toBeTruthy();
    expect(priceRows()).toEqual([['Per image', '$0.04']]);
    expect(within(priceCard()).queryByText('$0.00')).toBeNull();
    expect(within(priceCard()).queryByText('USD per 1M tokens')).toBeNull();
  });

  it('gives a per-unit price and its unit rules as a range', async () => {
    const price = { per_unit: 0.04, unit_kind: 'image', unit_rules: [{ when: { size: '1024x1792' }, per_unit: 0.08 }] };
    renderWithApp({ routes: routes([], media(['image'], price)), hash: '#/models/media-1' });
    expect(await screen.findByText('USD per image')).toBeTruthy();
    expect(priceRows()).toEqual([['Per image', '$0.04 to $0.08']]);
  });

  it('gives the audio rates of an audio price', async () => {
    renderWithApp({ routes: routes([], media(['speech'], { audio_input: 32, audio_output: 64 })), hash: '#/models/media-1' });
    expect(await screen.findByText('USD per 1M tokens')).toBeTruthy();
    expect(priceRows()).toEqual([
      ['Input', '$0.00'], ['Audio input', '$32.00'], ['Cache read', 'Billed at input'], ['Cache write, 5 minutes', 'Billed at input'],
      ['Cache write, 1 hour', 'Billed as a cache write'], ['Reasoning', 'Billed as output'], ['Output', '$0.00'], ['Audio output', '$64.00'],
    ]);
  });

  it('gives the image rates of an image price', async () => {
    renderWithApp({ routes: routes([], media(['image'], { input: 5, image_input: 10, image_output: 40 })), hash: '#/models/media-1' });
    expect(await screen.findByText('USD per 1M tokens')).toBeTruthy();
    expect(priceOf('Input')).toBe('$5.00');
    expect(priceOf('Image input')).toBe('$10.00');
    expect(priceOf('Output')).toBe('$0.00');
    expect(priceOf('Image output')).toBe('$40.00');
    expect(screen.queryByText('Audio input', { selector: 'dt' })).toBeNull();
  });

  it('gives the token rates and the unit price of a price that bills both', async () => {
    renderWithApp({ routes: routes([], media(['ocr'], { input: 1, per_unit: 0.002, unit_kind: 'page' })), hash: '#/models/media-1' });
    expect(await screen.findByText('USD per 1M tokens')).toBeTruthy();
    expect(priceOf('Input')).toBe('$1.00');
    expect(priceOf('Per page')).toBe('$0.002');
  });

  // mid-1 has no price of its own: tier 0's two vendors bill one price, the fallback another. bare-1 has no price anywhere.
  // over-1 has a price, but every route vendor bills its own instead.
  const routePriced: Objects = {
    ...OBJECTS,
    model: [
      ...OBJECTS.model,
      obj('model', 'mid-1', {
        types: ['chat'],
        route: [
          { vendors: [
            { vendor: 'fake-a', vendor_model: 'a-mid', weight: 3, price: { input: 0.1113, output: 0.4451, cache_read: 0.0223 } },
            { vendor: 'fake-b', vendor_model: 'b-mid', price: { input: 0.1113, output: 0.4451, cache_read: 0.0223 } },
          ] },
          { vendors: [{ vendor: 'fake-c', vendor_model: 'c-mid', price: { input: 0.2, output: 0.8 } }] },
        ],
      }),
      obj('model', 'bare-1', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-bare' }] }] }),
      obj('model', 'over-1', {
        types: ['chat'], price: { input: 3, output: 15 },
        route: [{ vendors: [
          { vendor: 'fake-a', vendor_model: 'a-over', price: { input: 1, output: 2 } },
          { vendor: 'fake-b', vendor_model: 'b-over', price: { input: 1.5, output: 3 } },
        ] }],
      }),
    ],
  };
  const vendorRows = () => [...document.querySelectorAll('.vrow')].map((r) => [r.querySelector('.n')?.textContent, r.querySelector('.pr')?.textContent]);

  it("lists a model with no price of its own at its route's prices, and No price only when nothing bills", async () => {
    renderWithApp({ routes: routes([], routePriced), hash: '#/models' });
    await screen.findByRole('link', { name: 'mid-1' });
    expect(listPrice('mid-1').textContent).toBe('$0.11 to $0.20');
    expect(cellsOf('mid-1')[3]).toBe('$0.45 to $0.80');
    expect(listPrice('bare-1').textContent).toBe('No price');
    expect(listPrice('large-1').textContent).toBe('$3.00');
    // over-1's own price bills no call: every route vendor bills its own.
    expect(listPrice('over-1').textContent).toBe('$1.00 to $1.50');
    expect(cellsOf('over-1')[3]).toBe('$2.00 to $3.00');
    // The tooltip ends with how the price is kept, which was a line under the price.
    expect(listTitle('over-1')).toBe("Every route vendor bills its own price, not the model's. Set by hand");
    // The cents hide mid-1's digits, so its title has the exact prices too.
    expect(listTitle('mid-1'))
      .toBe("$0.1113 to $0.20 in, $0.4451 to $0.80 out per 1M tokens. The model has no price of its own: its route vendors' prices. Set by hand");
    expect(listTitle('large-1')).toBe('Set by hand');
    expect(listTitle('bare-1')).toBeNull();
  });

  // A phone has no Out column and no tooltip: its one sentence holds both prices, rounded as the columns round them.
  it("prints a phone row's prices rounded to the cent, as the wide list's columns do", async () => {
    renderWithApp({ routes: routes([], routePriced), hash: '#/models' });
    const phone = (name: string) => screen.getByRole('link', { name }).closest('tr')!.querySelector('.mb-phone')!.textContent;
    await screen.findByRole('link', { name: 'mid-1' });
    expect(phone('mid-1')).toBe('$0.11 to $0.20 in, $0.45 to $0.80 out');
    expect(phone('over-1')).toBe('$1.00 to $1.50 in, $2.00 to $3.00 out');
    expect(phone('large-1')).toBe('$3.00 in, $15.00 out');
    expect(phone('bare-1')).toBe('No price');
  });

  it("prices a model with no price of its own from tier 0, says so, and gives each route vendor's price", async () => {
    renderWithApp({ routes: routes([], routePriced), hash: '#/models/mid-1' });
    expect(await screen.findByText('USD per 1M tokens')).toBeTruthy();
    expect(priceOf('Input')).toBe('$0.1113');
    expect(priceOf('Cache read')).toBe('$0.0223');
    expect(priceOf('Output')).toBe('$0.4451');
    expect(document.querySelector('.rg-source')?.textContent).toBe(
      'From fake-a in tier 0. The model has no price of its own, so each call bills at the price of the route vendor that serves it. Other vendors bill other prices, shown on the Route card.',
    );
    expect(vendorRows()).toEqual([
      ['fake-a', '$0.1113 in, $0.4451 out, $0.0223 cache read per 1M tokens'],
      ['fake-b', '$0.1113 in, $0.4451 out, $0.0223 cache read per 1M tokens'],
      ['fake-c', '$0.20 in, $0.80 out per 1M tokens'],
    ]);
    expect(screen.getAllByText('Own price')).toHaveLength(3);
    // The note's tier is the Route card's: both count from 0.
    expect(screen.getByText('Tier 0')).toBeTruthy();
  });

  it('says No price, not $0.00, when neither the model nor a route vendor has one', async () => {
    renderWithApp({ routes: routes([], routePriced), hash: '#/models/bare-1' });
    expect(await screen.findByText('Tier 0')).toBeTruthy();
    const card = screen.getByText('Price', { selector: 'h2' }).closest('.card') as HTMLElement;
    expect(within(card).queryByText('$0.00')).toBeNull();
    expect(within(card).queryByText('USD per 1M tokens')).toBeNull();
    expect(within(card).getByText('No price')).toBeTruthy();
    expect(within(card).getByText('Neither the model nor any route vendor has a price, so its calls are recorded at no cost.')).toBeTruthy();
    expect(vendorRows()).toEqual([['fake-a', 'No price']]);
    expect(screen.queryByText('Own price')).toBeNull();
  });

  // plan-1's price is included: the operator's plan pays for its calls, which it counts in pages.
  const withIncluded: Objects = {
    ...OBJECTS,
    model: [...OBJECTS.model, obj('model', 'plan-1', {
      types: ['chat'], price: { included: true, unit_kind: 'page', unit_name: 'pages' },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-plan' }] }],
    })],
  };

  it('says Included for a price the plan pays, on the list', async () => {
    renderWithApp({ routes: routes([], withIncluded), hash: '#/models' });
    await screen.findByRole('link', { name: 'plan-1' });
    expect(listPrice('plan-1').textContent).toBe('Included');
  });

  it('draws an included price as Included with the plan note, on the Price card and the route', async () => {
    renderWithApp({ routes: routes([], withIncluded), hash: '#/models/plan-1' });
    const card = (await screen.findByText('Price', { selector: 'h2' })).closest('.card') as HTMLElement;
    expect(within(card).queryByText('No price')).toBeNull();
    expect(within(card).queryByText('USD per 1M tokens')).toBeNull();
    expect(within(card).queryByText(/^USD per/)).toBeNull();
    expect(priceOf('Price')).toBe('Included');
    expect(priceOf('Counted in')).toBe('pages');
    expect(within(card).getByText('The plan or allowance pays for these calls: each costs $0, unless the vendor reports a cost.')).toBeTruthy();
    expect(card.querySelector('.rg-source')?.textContent).toBe(
      "The model's own price: the plan pays for these calls, so each costs $0 unless the vendor reports a cost.",
    );
    expect(vendorRows()).toEqual([['fake-a', 'Included']]);
  });

  it('leaves out Counted in when an included price names no units', async () => {
    const bare: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'plan-2', { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-plan', price: { included: true } }] }] })],
    };
    renderWithApp({ routes: routes([], bare), hash: '#/models/plan-2' });
    const card = (await screen.findByText('Price', { selector: 'h2' })).closest('.card') as HTMLElement;
    expect(priceOf('Price')).toBe('Included');
    expect(within(card).queryByText('Counted in')).toBeNull();
    expect(vendorRows()).toEqual([['fake-a', 'Included']]);
  });

  it("counts an included route price in its unit kind when it has no unit name, and keeps the plan note", async () => {
    const kind: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'plan-3', {
        types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-plan', price: { included: true, unit_kind: 'page' } }] }],
      })],
    };
    renderWithApp({ routes: routes([], kind), hash: '#/models/plan-3' });
    const card = (await screen.findByText('Price', { selector: 'h2' })).closest('.card') as HTMLElement;
    expect(priceOf('Price')).toBe('Included');
    expect(priceOf('Counted in')).toBe('page');
    expect(within(card).queryByText(/^USD per/)).toBeNull();
    expect(within(card).getByText('The plan or allowance pays for these calls: each costs $0, unless the vendor reports a cost.')).toBeTruthy();
    expect(card.querySelector('.rg-source')?.textContent).toBe(
      'From fake-a in tier 0. The model has no price of its own, so each call bills at the price of the route vendor that serves it.',
    );
  });

  it('lists the billed prices, then included at some vendors, for a route that mixes them', async () => {
    const mixed: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'mix-1', {
        types: ['chat'], route: [
          { vendors: [{ vendor: 'fake-a', vendor_model: 'a-mix', price: { input: 1, output: 2 } }] },
          { vendors: [{ vendor: 'fake-b', vendor_model: 'b-mix', price: { included: true } }] },
        ],
      })],
    };
    renderWithApp({ routes: routes([], mixed), hash: '#/models' });
    await screen.findByRole('link', { name: 'mix-1' });
    expect(listPrice('mix-1').textContent).toBe('$1.00');
    expect(cellsOf('mix-1')[3]).toBe('$2.00');
    expect(listPrice('mix-1').parentElement!.querySelector('small')?.textContent).toBe('Included at some vendors');
    expect(listTitle('mix-1')).toBe("The model has no price of its own: its route vendors' prices. Included at some vendors. Set by hand");
    expect(routeOf('mix-1')).toEqual([['fake-a'], ['fake-b']]);
  });

  it('keeps a unit price the In and Out columns leave out in the title of In', async () => {
    const both: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'pic-1', {
        types: ['chat'], price: { input: 1, output: 2, per_unit: 0.002, unit_kind: 'image' }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-pic' }] }],
      })],
    };
    renderWithApp({ routes: routes([], both), hash: '#/models' });
    await screen.findByRole('link', { name: 'pic-1' });
    expect(listPrice('pic-1').textContent).toBe('$1.00');
    expect(cellsOf('pic-1')[3]).toBe('$2.00');
    expect(listTitle('pic-1')).toBe('$1.00 in, $2.00 out per 1M tokens; $0.002 per image. Set by hand');
  });

  // A price that names its units but is not included bills nothing: it still reads No price, with no plan note.
  it('still says No price for a price that only names its units and is not included', async () => {
    const units: Objects = {
      ...OBJECTS,
      model: [...OBJECTS.model, obj('model', 'units-1', {
        types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-units', price: { included: false, unit_kind: 'page', unit_name: 'pages' } }] }],
      })],
    };
    renderWithApp({ routes: routes([], units), hash: '#/models' });
    await screen.findByRole('link', { name: 'units-1' });
    expect(listPrice('units-1').textContent).toBe('No price');
    cleanup();
    renderWithApp({ routes: routes([], units), hash: '#/models/units-1' });
    const card = (await screen.findByText('Price', { selector: 'h2' })).closest('.card') as HTMLElement;
    expect(within(card).getByText('No price')).toBeTruthy();
    expect(within(card).queryByText('Included')).toBeNull();
    expect(within(card).queryByText('Counted in')).toBeNull();
    expect(within(card).queryByText(/plan or allowance/)).toBeNull();
    expect(within(card).getByText('Neither the model nor any route vendor has a price, so its calls are recorded at no cost.')).toBeTruthy();
    expect(vendorRows()).toEqual([['fake-a', 'No price']]);
  });

  it("gives every route vendor the model's own price, and names a vendor that bills its own instead", async () => {
    const override: Objects = {
      ...OBJECTS,
      model: [obj('model', 'large-1', {
        types: ['chat'], price: { input: 3, output: 15 },
        route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large', price: { input: 2, output: 10 } }] }],
      })],
    };
    renderWithApp({ routes: routes([], override), hash: '#/models/large-1' });
    expect(await screen.findByText('Tier 0')).toBeTruthy();
    expect(priceOf('Input')).toBe('$3.00');
    expect(document.querySelector('.rg-source')?.textContent).toBe("The model's own price. fake-b bills its own price instead, shown on the Route card.");
    expect(vendorRows()).toEqual([['fake-a', '$3.00 in, $15.00 out per 1M tokens'], ['fake-b', '$2.00 in, $10.00 out per 1M tokens']]);
    expect(document.querySelector('.vrow .pr')?.getAttribute('title')).toBe("The model's price");
    expect(screen.getAllByText('Own price')).toHaveLength(1);
  });

  it('greys the thinking levels the model does not accept', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.reply' });
    expect((await screen.findAllByRole('link', { name: 'large-1' })).length).toBeGreaterThan(0);
    const faint = [...document.querySelectorAll('.lad-l span.x')].map((x) => x.textContent);
    expect(faint).toEqual(['None', 'Minimal', 'Max']);
    expect(document.querySelector('.lad-l span.on')?.textContent).toBe('Medium');
    expect(screen.queryByText('This model has no thinking control.')).toBeNull();
  });

  it('says when the model has no thinking control', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/support.classify' });
    expect(await screen.findByText('This model has no thinking control.')).toBeTruthy();
    expect(document.querySelectorAll('.lad-l span.x')).toHaveLength(6);
  });

  it('lists the overrides of the operation and of its group', async () => {
    const overrides: Objects = {
      ...OBJECTS,
      override: [
        obj('override', 'tenant-7.support.reply', { tenant: 'tenant-7', operation: 'support.reply', settings: { thinking: 'low' } }),
        obj('override', 'ticket-7.support', { entity: 'ticket-7', group: 'support', settings: { max_tokens: 256 } }),
        obj('override', 'tenant-9.support.classify', { tenant: 'tenant-9', operation: 'support.classify', settings: { thinking: 'high' } }),
      ],
    };
    renderWithApp({ routes: routes([], overrides), hash: '#/operations/support.reply' });
    expect(await screen.findByText('Overrides')).toBeTruthy();
    const rows = [...document.querySelectorAll('.ov-row')].map(rowText);
    expect(rows).toEqual(['Tenant tenant-7thinking lowEdit', 'entity ticket-7 for group supportmax tokens 256Edit']);
    expect(screen.getByRole('button', { name: 'New override' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Edit override tenant-7.support.reply' })).toBeTruthy();
    expect(screen.queryByText('tenant-9')).toBeNull();
    expect(screen.queryByText('No overrides')).toBeNull();
  });

  it('shows the line of a group that has no group object, and a way to clear a filter that matches nothing', async () => {
    const searchOps: Objects = {
      ...OBJECTS,
      operation: [...OBJECTS.operation, obj('operation', 'search.embed', { group: 'search', type: 'embedding', settings: { model: 'small-1' } })],
    };
    const { user } = renderWithApp({ routes: routes([], searchOps), hash: '#/operations?group=search' });
    await screen.findByRole('link', { name: 'search.embed' });
    const line = screen.getByRole('group', { name: 'Group search' });
    expect(within(line).getByText('No group object')).toBeTruthy();
    await user.click(within(line).getByRole('button', { name: 'Edit group' }));
    expect(await screen.findByRole('dialog', { name: 'New group search' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New group search' })).toBeNull());
    window.location.hash = '#/operations?group=support';
    await waitFor(() => expect(within(screen.getByRole('group', { name: 'Group support' })).queryByText('No group object')).toBeNull());

    window.location.hash = '#/operations?q=nothing';
    expect(await screen.findByText('No operations match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/operations'));
  });

  it('moves operations only to a group that has a group object, as the server refuses any other', async () => {
    const searchOps: Objects = {
      ...OBJECTS,
      operation: [...OBJECTS.operation, obj('operation', 'search.embed', { group: 'search', type: 'embedding' })],
    };
    const { user } = renderWithApp({ routes: routes([], searchOps), hash: '#/operations' });
    await user.click(await screen.findByRole('checkbox', { name: 'Select search.embed' }));
    await user.click(within(screen.getByRole('group', { name: 'Selected operations' })).getByRole('button', { name: 'Move to group' }));
    const group = within(screen.getByRole('dialog', { name: 'Move to group · search.embed' })).getByLabelText('Group') as HTMLSelectElement;
    expect([...group.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['support', 'No group']);
  });

  it('warns in amber when a vendor of the order is not in the route, and names the group the order is from', async () => {
    const order: Objects = {
      ...OBJECTS,
      group: [...OBJECTS.group, obj('group', 'agents', { settings: { model: 'large-1', vendors: ['fake-c', 'fake-x'] } })],
      operation: [...OBJECTS.operation, obj('operation', 'agents.plan', { group: 'agents', type: 'chat' })],
    };
    renderWithApp({ routes: routes([], order), hash: '#/operations/agents.plan/route' });
    expect((await screen.findByText(/^Vendor order from/)).textContent).toBe('Vendor order from group: fake-c, fake-x');
    const warn = document.querySelector('.rv-say') as HTMLElement;
    expect(warn.textContent).toBe('Calls fail: the vendor order names fake-x, which is not in this route.');
    expect(warn.classList.contains('rv-warn')).toBe(true);
    expect(screen.queryByText('Tier 0')).toBeNull();
  });

  it('runs a family\'s current model: names the family and that model, its thinking levels and its route', async () => {
    const family: Objects = {
      ...OBJECTS,
      operation: OBJECTS.operation.map((o) => (o.name === 'support.reply'
        ? obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'swift', thinking: 'low' } })
        : o)),
      model: [...OBJECTS.model, obj('model', 'swift-2', {
        types: ['chat'], capabilities: { thinking_levels: ['low', 'high'] }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-swift-2' }] }],
      })],
      family: [obj('family', 'swift', { catalog_family: 'acme/swift', current: 'swift-2', follow: 'latest' })],
    };
    renderWithApp({ routes: routes([], family), hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'swift' });
    expect(link.getAttribute('href')).toBe('#/families/swift');
    // The Model card's lines: the model the family runs now, the family the operation names, and the route's vendors.
    const lines = [...link.closest('dl')!.querySelectorAll('.rg-kvr')].map((r) => [r.querySelector('dt')?.textContent, r.querySelector('dd')?.textContent]);
    expect(lines).toEqual([['Model', 'swift-2'], ['Family', 'swift'], ['Vendors', 'fake-a']]);
    expect(link.className).toBe('chip ol');
    expect(screen.getByRole('link', { name: 'swift-2' }).getAttribute('href')).toBe('#/models/swift-2');
    expect(screen.queryByText('This model is not in the registry.')).toBeNull();
    expect([...document.querySelectorAll('.lad-l span.x')].map((x) => x.textContent)).toEqual(['None', 'Minimal', 'Medium', 'Max']);

    cleanup();
    renderWithApp({ routes: routes([], family), hash: '#/operations/support.reply/route' });
    expect(await screen.findByText('a-swift-2')).toBeTruthy();
    expect(screen.getByText(/^Set on/).textContent).toBe('Set on swift-2, the current model of family swift');
    expect(screen.queryByText(/is in the registry/)).toBeNull();
  });
});

const CHANGES = {
  changes: [
    {
      id: 12, project: 'demo', kind: 'operation', name: 'support.reply', version: 3,
      before: { settings: { max_tokens: 256 } }, after: { settings: { max_tokens: 512 } },
      reason: 'longer answers', actor: 'ana@example.com', actor_kind: 'user', on_behalf_of: 'TASK-7', created_at: '2026-11-22T10:00:00Z',
    },
    {
      id: 11, project: 'demo', kind: 'operation', name: 'support.reply', version: 1,
      before: null, after: { group: 'support', type: 'chat' },
      reason: 'registered on its first call', actor: 'gateway', actor_kind: 'system', created_at: '2026-11-20T10:00:00Z',
    },
  ],
  next_cursor: '',
};
const changesRoute: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: CHANGES }) };

describe('registry: changes', () => {
  it('lists an operation\'s changes with what changed, who, on whose behalf and why', async () => {
    const { calls } = renderWithApp({ routes: [changesRoute, ...routes([])], hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('Raised the max tokens to 512 (was 256).')).toBeTruthy();
    expect(screen.getByText('longer answers').closest('.why')?.textContent).toBe('Note: longer answers');
    expect(screen.getByText('TASK-7')).toBeTruthy();
    expect(screen.getByText('gateway')).toBeTruthy();
    expect(screen.getByText('Created the operation.')).toBeTruthy();
    expect(screen.getByText('Set the type to chat.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    const asked = calls.find((c) => c.path === '/admin/v1/changes')!;
    expect(asked.query.get('kind')).toBe('operation');
    expect(asked.query.get('name')).toBe('support.reply');
    expect(asked.query.get('limit')).toBe('20');
  });

  it('shows a change\'s note only when it has one', async () => {
    const mixed: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: () => ({ body: { changes: [{ ...CHANGES.changes[0], reason: '' }, CHANGES.changes[1]], next_cursor: '' } }),
    };
    renderWithApp({ routes: [mixed, ...routes([])], hash: '#/operations/support.reply/changes' });
    const bare = (await screen.findByText('Raised the max tokens to 512 (was 256).')).closest('.chg') as HTMLElement;
    expect(bare.querySelector('.why')).toBeNull();
    expect(within(bare).queryByText(/Note:/)).toBeNull();
    const noted = screen.getByText('Created the operation.').closest('.chg') as HTMLElement;
    expect(noted.querySelector('.why')?.textContent).toBe('Note: registered on its first call');
  });

  it('loads the next page while there is one', async () => {
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: (req) => (req.query.get('cursor') === 'p2'
        ? { body: { changes: [CHANGES.changes[1]], next_cursor: '' } }
        : { body: { changes: [CHANGES.changes[0]], next_cursor: 'p2' } }),
    };
    const { user } = renderWithApp({ routes: [paged, ...routes([])], hash: '#/operations/support.reply/changes' });
    expect(await screen.findByText('Raised the max tokens to 512 (was 256).')).toBeTruthy();
    expect(screen.queryByText('Created the operation.')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Created the operation.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('drops a page that was still loading when the list loaded again, so no change shows twice', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const back = {
      ...CHANGES.changes[0], id: 13, version: 4, revert_of: 12, reason: 'too long', on_behalf_of: undefined,
      before: { settings: { max_tokens: 512 } }, after: { settings: { max_tokens: 256 } }, created_at: '2026-11-23T10:00:00Z',
    };
    let reverted = false;
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: async (req) => {
        if (req.query.get('cursor') === 'p2') {
          await held; // the second page answers only after the list has loaded again
          return { body: { changes: [CHANGES.changes[1]], next_cursor: 'p3' } };
        }
        return reverted
          ? { body: { changes: [back, ...CHANGES.changes], next_cursor: 'p3' } }
          : { body: { changes: [CHANGES.changes[0]], next_cursor: 'p2' } };
      },
    };
    const revert: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/changes/12/revert',
      reply: () => {
        reverted = true;
        return { body: { object: OBJECTS.operation[1], change: back } };
      },
    };
    const { user } = renderWithApp({ routes: [paged, revert, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('Raised the max tokens to 512 (was 256).')).closest('.chg') as HTMLElement;
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    // While Revert is open its preview says the same sentence, so wait for the reverted entry first.
    expect(await screen.findByText('Reverted change 12.')).toBeTruthy();
    expect(screen.getByText('Lowered the max tokens to 256 (was 512).')).toBeTruthy();
    expect(screen.getAllByText('Created the operation.')).toHaveLength(1);

    release();
    // Load more turns back on once the held page has answered.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Load more' }).hasAttribute('disabled')).toBe(false));
    expect(screen.getAllByText('Created the operation.')).toHaveLength(1);
  });

  it('shows an unknown operation as an empty state with a way back', async () => {
    renderWithApp({ routes: routes([]), hash: '#/operations/nope.op' });
    expect(await screen.findByText('No operation named nope.op')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All operations' }).getAttribute('href')).toBe('#/operations');
  });

  it('shows a failed list as an error with a retry', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    renderWithApp({ routes: [failing, ...routes([])], hash: '#/models' });
    expect(await screen.findByText(/the store is down/)).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('asks a change key on whose behalf it reverts a change, and sends it', async () => {
    const changeKey: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
    };
    const back = { ...CHANGES.changes[0], id: 13, version: 4, revert_of: 12, before: { settings: { max_tokens: 512 } }, after: { settings: { max_tokens: 256 } } };
    const revert: FixtureRoute = { method: 'POST', path: '/admin/v1/changes/12/revert', reply: () => ({ body: { object: OBJECTS.operation[1], change: back } }) };
    const { user, calls } = renderWithApp({ routes: [changeKey, changesRoute, revert, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('Raised the max tokens to 512 (was 256).')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    const field = await within(entry).findByLabelText('On behalf of');
    const reverts = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/changes/12/revert');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(reverts()).toHaveLength(0);
    expect(document.activeElement).toBe(field);
    await user.type(field, 'OPS-142');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(reverts()).toHaveLength(1));
    expect(reverts()[0].headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
  });

  it('says what a revert writes back, and that reverting an older change undoes the later ones', async () => {
    const back = {
      ...CHANGES.changes[0], id: 13, version: 4, revert_of: 12, reason: '', on_behalf_of: undefined,
      before: { settings: { max_tokens: 512 } }, after: { settings: { max_tokens: 256 } }, created_at: '2026-11-23T10:00:00Z',
    };
    const three: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [back, ...CHANGES.changes], next_cursor: '' } }) };
    const { user } = renderWithApp({ routes: [three, ...routes([])], hash: '#/operations/support.reply/changes' });
    const newest = (await screen.findByText('Reverted change 12.')).closest('.chg') as HTMLElement;
    expect(within(newest).getByText('Lowered the max tokens to 256 (was 512).')).toBeTruthy();

    // The newest change: reverting it writes back 512, and undoes nothing else.
    await user.click(within(newest).getByRole('button', { name: 'Revert' }));
    expect(within(newest).getByText('Reverting makes these changes:')).toBeTruthy();
    expect([...newest.querySelectorAll('.rg-rv li')].map((l) => l.textContent)).toEqual(['Raises the max tokens to 512 (was 256).']);
    expect(within(newest).queryByText(/not the newest change/)).toBeNull();

    // Change 12: the object already holds 256, its before, and the revert above it would be undone too.
    const edit = screen.getByText('Raised the max tokens to 512 (was 256).', { selector: '.what' }).closest('.chg') as HTMLElement;
    await user.click(within(edit).getByRole('button', { name: 'Revert' }));
    expect(within(edit).getByText('This is not the newest change: reverting it also undoes the later change above.')).toBeTruthy();
    expect(edit.querySelector('.rg-revert')?.textContent).toContain('Nothing to change: operation support.reply already holds the state before this change.');
    expect(within(edit).getByRole('button', { name: 'Revert' })).toBeTruthy(); // still allowed
  });

  it('counts the later changes a revert undoes, and offers no Revert on the change that created the object', async () => {
    const back = {
      ...CHANGES.changes[0], id: 13, version: 4, revert_of: 12, reason: '', on_behalf_of: undefined,
      before: { settings: { max_tokens: 512 } }, after: { settings: { max_tokens: 256 } }, created_at: '2026-11-23T10:00:00Z',
    };
    const warm = {
      ...back, id: 14, version: 5, revert_of: undefined,
      before: { settings: { max_tokens: 256 } }, after: { settings: { max_tokens: 256, temperature: 0.2 } }, created_at: '2026-11-24T10:00:00Z',
    };
    const four: FixtureRoute = { method: 'GET', path: '/admin/v1/changes', reply: () => ({ body: { changes: [warm, back, ...CHANGES.changes], next_cursor: '' } }) };
    const { user } = renderWithApp({ routes: [four, ...routes([])], hash: '#/operations/support.reply/changes' });

    // Change 12 has two changes above it: reverting it writes back its before, which drops the temperature set since.
    const edit = (await screen.findByText('Raised the max tokens to 512 (was 256).', { selector: '.what' })).closest('.chg') as HTMLElement;
    await user.click(within(edit).getByRole('button', { name: 'Revert' }));
    expect(within(edit).getByText('This is not the newest change: reverting it also undoes the 2 later changes above.')).toBeTruthy();
    expect([...edit.querySelectorAll('.rg-rv li')].map((l) => l.textContent)).toEqual(['Clears the temperature (was 0.2).']);

    // The change that created the object has no Revert here: Settings > History reverts it, which deletes the object.
    const created = screen.getByText('Created the operation.').closest('.chg') as HTMLElement;
    expect(within(created).queryByRole('button', { name: 'Revert' })).toBeNull();
  });

  it('offers the route a model change left, only for a change that changed the route', async () => {
    const before = { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }] };
    const after = { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }] }, { vendors: [{ vendor: 'fake-b', vendor_model: 'b-large' }] }] };
    const modelChanges: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/changes',
      reply: () => ({ body: { changes: [
        { id: 21, project: 'demo', kind: 'model', name: 'large-1', version: 3, before: after, after: { ...after, types: ['chat', 'rerank'] }, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-22T10:00:00Z' },
        { id: 20, project: 'demo', kind: 'model', name: 'large-1', version: 2, before, after, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-21T10:00:00Z' },
      ], next_cursor: '' } }),
    };
    const { user } = renderWithApp({ routes: [modelChanges, ...routes([])], hash: '#/models/large-1' });
    const typesOnly = (await screen.findByText('Changed the types to chat and rerank (was chat).')).closest('.chg') as HTMLElement;
    expect(within(typesOnly).queryByRole('button', { name: 'Route after this change' })).toBeNull();
    const moved = document.querySelectorAll('.chg')[1] as HTMLElement;
    expect(moved.querySelector('.what')?.textContent).toBe('Added fake-b to the second tier, as b-large.');
    expect(within(moved).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
    const open = within(moved).getByRole('button', { name: 'Route after this change' });
    expect(open.className).toBe('link rg-route-link');
    expect(open.closest('.meta')).toBeTruthy(); // on the meta line, after the version
    expect(open.getAttribute('aria-expanded')).toBe('false');
    expect(moved.querySelector('.rv')).toBeNull(); // drawn only when opened
    await user.click(open);
    expect(open.getAttribute('aria-expanded')).toBe('true');
    expect(moved.querySelector('.rv-say')?.textContent).toBe('Calls go to fake-a. If it fails or is at its limit, they go to fake-b.');
  });
});

describe('registry: editing', () => {
  it('edits an operation in its form: a dry run says the change, then save writes it with the version it read', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations/support.reply' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.reply' });
    unfold(drawer);
    expectFormFirst(drawer);
    const max = within(drawer).getByRole('spinbutton', { name: 'Max tokens' });
    await user.clear(max);
    await user.type(max, '1024');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByText(/dry run/);
    const before = OBJECTS.operation[1].spec as { settings: Record<string, unknown> };
    const after = { ...before, settings: { ...before.settings, max_tokens: 1024 } };
    expect([...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent)).toEqual(reviewed('operation', before, after));
    expect(writes[0].query.get('dry_run')).toBe('true');
    await user.click(within(drawer).getByRole('button', { name: 'Save operation' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(JSON.parse(writes[1].body!)).toEqual({ spec: after, expected_version: 3 });
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('hides edits from a reader', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    renderWithApp({ routes: [reader, ...routes([])], hash: '#/operations/support.reply' });
    expect((await screen.findAllByRole('link', { name: 'large-1' })).length).toBeGreaterThan(0);
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change model' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change privacy and picks' })).toBeNull();
  });

  it('creates an operation in a form: checks the name first, then writes with expected version 0 and no note', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes), hash: '#/operations' });
    await user.click(await screen.findByRole('button', { name: 'New operation' }));
    // New operation opens on its templates: the scratch card opens the form.
    await user.click(within(await screen.findByRole('dialog', { name: 'New operation' })).getByRole('button', { name: 'Empty operation' }));
    const drawer = await screen.findByRole('dialog', { name: 'New operation' });
    expectFormFirst(drawer);
    expect(within(drawer).queryByLabelText('Spec')).toBeNull();
    // Review and create waits for the group, so it is picked first: the name's problem is then the first thing said.
    await user.click(within(drawer).getByRole('combobox', { name: 'Group' }));
    await user.click(await within(drawer).findByRole('option', { name: /^support/ }));
    await user.type(within(drawer).getByLabelText('Name'), 'Bad Name');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    // The name's problem shows under the field and in the footer.
    expect((await within(drawer).findAllByText(/A name is 1 to 128 characters/)).length).toBeGreaterThan(0);
    expect(writes).toHaveLength(0);
    await user.clear(within(drawer).getByLabelText('Name'));
    await user.type(within(drawer).getByLabelText('Name'), 'support.summarize');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    await within(drawer).findByText(/dry run/);
    expect(writes[0].path).toBe('/admin/v1/objects/operation/support.summarize');
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(writes[0].body!)).toEqual({ spec: { group: 'support', type: 'chat' }, expected_version: 0 });
    await user.click(within(drawer).getByRole('button', { name: 'Create operation' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(writes[1].headers['X-Bobr-Reason']).toBeUndefined();
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New operation' })).toBeNull());
  });

  it('reverts a change with a note, then loads the list again', async () => {
    const reverts: ApiRequest[] = [];
    const revert: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/changes/12/revert',
      reply: (req) => {
        reverts.push(req);
        return { body: { object: OBJECTS.operation[1], change: { ...CHANGES.changes[0], id: 13, revert_of: 12 } } };
      },
    };
    const { user, calls } = renderWithApp({ routes: [changesRoute, revert, ...routes([])], hash: '#/operations/support.reply/changes' });
    const line = await screen.findByText('Raised the max tokens to 512 (was 256).');
    const entry = line.closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.type(within(entry).getByLabelText('Note (optional)'), 'too long');
    const listsBefore = calls.filter((c) => c.path === '/admin/v1/changes').length;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(reverts).toHaveLength(1));
    expect(reverts[0].headers['X-Bobr-Reason']).toBe('too long');
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/changes').length).toBe(listsBefore + 1));
  });

  it('reverts a change with no note, and sends no note header', async () => {
    const reverts: ApiRequest[] = [];
    const revert: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/changes/12/revert',
      reply: (req) => {
        reverts.push(req);
        return { body: { object: OBJECTS.operation[1], change: { ...CHANGES.changes[0], id: 13, revert_of: 12, reason: '' } } };
      },
    };
    const { user } = renderWithApp({ routes: [changesRoute, revert, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('Raised the max tokens to 512 (was 256).')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect((within(entry).getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('');
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await waitFor(() => expect(reverts).toHaveLength(1));
    expect(reverts[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(screen.queryByText(/Say why/)).toBeNull();
  });

  it('offers no Revert on the change that created the object, and Revert on the others', async () => {
    renderWithApp({ routes: [changesRoute, ...routes([])], hash: '#/operations/support.reply/changes' });
    const created = (await screen.findByText('Created the operation.')).closest('.chg') as HTMLElement;
    const edit = screen.getByText('Raised the max tokens to 512 (was 256).').closest('.chg') as HTMLElement;
    expect(within(created).queryByRole('button', { name: 'Revert' })).toBeNull();
    expect(within(edit).getByRole('button', { name: 'Revert' })).toBeTruthy();
  });

  it('shows the server\'s refusal of a revert under the button', async () => {
    const forbidden: FixtureRoute = {
      method: 'POST',
      path: /^\/admin\/v1\/changes\/\d+\/revert$/,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'reverting a capture change needs the admin role' } } }),
    };
    const { user } = renderWithApp({ routes: [changesRoute, forbidden, ...routes([])], hash: '#/operations/support.reply/changes' });
    const entry = (await screen.findByText('Raised the max tokens to 512 (was 256).')).closest('.chg') as HTMLElement;
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(await within(entry).findByText('reverting a capture change needs the admin role')).toBeTruthy();
  });
});

describe('registry: demo fixtures', () => {
  it("show support.reply's prompt as the prompts fixtures bind it, named as the server names it", async () => {
    renderWithApp({ routes: fixtures, hash: '#/operations/support.reply' });
    expect((await screen.findByText('Prompt', { selector: 'dt' })).parentElement?.textContent).toBe('Promptsupport/reply-system production');
  });

  it("give each model change a note that fits it", async () => {
    renderWithApp({ routes: fixtures, hash: '#/models/large-1' });
    const why = async (line: string) => ((await screen.findByText(line)).closest('.chg') as HTMLElement).querySelector('.why')?.textContent;
    expect(await why('Raised the output price to $15.00 (was $12.00).')).toContain('Vendor raised its output price');
    expect(await why('Set the types to chat.')).toContain('Added chat');
    cleanup();
    renderWithApp({ routes: fixtures, hash: '#/models/embed-1' });
    expect(await why('Raised the input price to $0.022 (was $0.016).')).toContain('Vendor raised its input price');
    cleanup();
    // mid-1 is priced only on its route vendors: its last change removed its own price, which no call billed.
    renderWithApp({ routes: fixtures, hash: '#/models/mid-1' });
    expect(await why('Raised the output price to $0.4451 (was $0.3561).')).toContain('Vendor raised its output price');
    expect(await why('Cleared the input price (was $0.1113).')).toContain("Removed the model's own price: each route vendor has its own");
    expect(priceOf('Input')).toBe('$0.1113');
  });

  it('check and save a change with no note in the form: no note header goes out, and the history shows no note line', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/operations/support.classify/changes' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.classify' });
    unfold(drawer);
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Max tokens' }), '777');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByText(/dry run/);
    expect((within(drawer).getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('');
    expect([...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent)).toEqual(['Sets the max tokens to 777.']);
    const puts = () => calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/objects/operation/support.classify');
    expect(puts()).toHaveLength(1);
    expect(puts()[0].query.get('dry_run')).toBe('true');
    expect(puts()[0].headers['X-Bobr-Reason']).toBeUndefined();

    await user.click(within(drawer).getByRole('button', { name: 'Save operation' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(puts()).toHaveLength(2);
    expect(puts()[1].query.get('dry_run')).toBeNull();
    expect(puts()[1].headers['X-Bobr-Reason']).toBeUndefined();
    // The new change has no note line; the ones before it keep theirs.
    const entry = (await screen.findByText('Set the max tokens to 777.', { selector: '.chg *' })).closest('.chg') as HTMLElement;
    expect(entry.querySelector('.why')).toBeNull();
    expect(screen.getByText('Registered on its first call').closest('.why')?.textContent).toBe('Note: Registered on its first call');
  });

  it('answer a save and a revert as the server would, with no note', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/operations/support.reply/changes' });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'operation support.reply' });
    unfold(drawer);
    const max = within(drawer).getByRole('spinbutton', { name: 'Max tokens' });
    await user.clear(max);
    await user.type(max, '2048');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByText(/dry run/);
    const after = JSON.parse(calls.filter((c) => c.method === 'PUT').at(-1)!.body!).spec;
    const before = { ...after, settings: { ...after.settings, max_tokens: 1024 } };
    const lines = reviewed('operation', before, after);
    expect([...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent)).toEqual(lines);
    await user.click(within(drawer).getByRole('button', { name: 'Save operation' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(document.querySelector('.chg')?.textContent).toContain('v5'));
    const entry = document.querySelector('.chg') as HTMLElement;
    for (const l of said('operation', before, after)) expect(entry.textContent).toContain(l);

    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    await user.click(within(entry).getByRole('button', { name: 'Revert' }));
    expect(await screen.findByText(/^Reverted change \d+\.$/)).toBeTruthy();
    await waitFor(() => expect(document.querySelector('.chg')?.textContent).toContain('v6'));
    for (const l of said('operation', after, before)) expect(document.querySelector('.chg')?.textContent).toContain(l);
  });
});
