// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { type ReactElement, useState } from 'react';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../api/client';
import type { ApiObject, ObjectKind, Principal } from '../api/types';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import { SessionProvider } from '../session/session';
import { Field } from './kit';
import {
  ChannelPicker, ChannelsPicker, GroupPicker, ModelPicker, ModelsPicker, ObjectPicker, OperationPicker, PromptPicker, SecretField, TenantPicker, TenantsPicker,
  VendorPicker,
} from './pickers';

const obj = (kind: ObjectKind, name: string, spec: unknown = {}): ApiObject => ({
  project: 'demo', kind, name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const OBJECTS: Partial<Record<ObjectKind, ApiObject[]>> = {
  model: [obj('model', 'large-1', { types: ['chat', 'vision'] }), obj('model', 'small-1', { types: ['chat'] }), obj('model', 'embed-1', { types: ['embed'] })],
  vendor: [obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }), obj('vendor', 'fake-b', { adapter: 'anthropic' })],
  group: [obj('group', 'support', { settings: { model: 'large-1' } })],
  operation: [obj('operation', 'support.reply', { group: 'support', type: 'chat' })],
  settings: [obj('settings', 'project', {
    observability: { channels: { ops: { type: 'slack', url_ref: 'ops-slack' }, pager: { type: 'webhook', url: 'https://hooks.example.com/p', disabled: true } } },
  })],
};

const ADMIN: Principal = { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' };

function serve(routes: FixtureRoute[] = [], objects = OBJECTS, me: Principal = ADMIN) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([
    ...routes,
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: me }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: objects[m![1] as ObjectKind] ?? [] }) },
    ...baseFixtures(),
  ]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  return calls;
}

function Hold({ render: draw, start = null, seen = [] }: { render(v: string | null, set: (v: string | null) => void): ReactElement; start?: string | null; seen?: (string | null)[] }) {
  const [v, setV] = useState<string | null>(start);
  return draw(v, (x) => {
    seen.push(x);
    setV(x);
  });
}

async function settle(calls: ApiRequest[], path = '/admin/v1/me') {
  await waitFor(() => expect(calls.some((c) => c.path === path)).toBe(true));
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

const names = () => screen.queryAllByRole('option').map((o) => o.getAttribute('data-value'));
// notEmbed is a filter kept from render to render, as a picker asks.
const notEmbed = (o: ApiObject) => o.name !== 'embed-1';
const hints = () => screen.queryAllByRole('option').map((o) => o.querySelector('small')?.textContent ?? '');

describe('ObjectPicker', () => {
  it('lists the objects of its kind, named by its Field', async () => {
    const calls = serve();
    const user = userEvent.setup();
    render(<Hold render={(v, set) => <Field label="Vendor"><ObjectPicker kind="vendor" value={v} onChange={set} /></Field>} />);
    await settle(calls, '/admin/v1/objects/vendor');
    await user.click(screen.getByRole('combobox', { name: 'Vendor' }));
    expect(names()).toEqual(['fake-a', 'fake-b']);
    await user.click(screen.getByRole('option', { name: 'fake-b' }));
    expect((screen.getByRole('combobox', { name: 'Vendor' }) as HTMLInputElement).value).toBe('fake-b');
  });

  it('filters 400 objects as you type', async () => {
    const many = Array.from({ length: 400 }, (_, i) => obj('model', `model-${i}`, { types: ['chat'] }));
    const calls = serve([], { model: many });
    const user = userEvent.setup();
    render(<Hold render={(v, set) => <Field label="Model"><ModelPicker value={v} onChange={set} /></Field>} />);
    await settle(calls, '/admin/v1/objects/model');
    const input = screen.getByRole('combobox', { name: 'Model' });
    await user.click(input);
    expect(names()).toHaveLength(50);
    expect(screen.getByText('350 more. Type to narrow the list.')).toBeTruthy();
    await user.type(input, 'model-39');
    expect(names()).toEqual(['model-39', ...Array.from({ length: 10 }, (_, i) => `model-39${i}`)]);
    await user.keyboard('{Enter}');
    expect((input as HTMLInputElement).value).toBe('model-39');
  });

  it('says noneText when the kind has no object yet, and no match otherwise', async () => {
    const calls = serve([], { ...OBJECTS, rubric: [] });
    const user = userEvent.setup();
    render(<Hold render={(v, set) => <Field label="Rubric"><ObjectPicker kind="rubric" value={v} onChange={set} noneText="No rubrics yet" /></Field>} />);
    await settle(calls, '/admin/v1/objects/rubric');
    await user.click(screen.getByRole('combobox', { name: 'Rubric' }));
    expect(screen.getByText('No rubrics yet')).toBeTruthy();
  });

  it('says no match, not noneText, when the kind has objects', async () => {
    const calls = serve();
    const user = userEvent.setup();
    render(<Hold render={(v, set) => <Field label="Vendor"><ObjectPicker kind="vendor" value={v} onChange={set} noneText="No vendors yet" /></Field>} />);
    await settle(calls, '/admin/v1/objects/vendor');
    await user.type(screen.getByRole('combobox', { name: 'Vendor' }), 'zz');
    expect(screen.getByText('No vendor matches.')).toBeTruthy();
    expect(screen.queryByText('No vendors yet')).toBeNull();
  });

  it('applies filter and hint, and keeps a value that is not in the list', async () => {
    const calls = serve();
    const user = userEvent.setup();
    render(
      <Hold start="gone-1" render={(v, set) => (
        <Field label="Model">
          <ObjectPicker kind="model" value={v} onChange={set} filter={(o) => o.name !== 'embed-1'} hint={(o) => `about ${o.name}`} />
        </Field>
      )} />,
    );
    await settle(calls, '/admin/v1/objects/model');
    const input = screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement;
    expect(input.value).toBe('gone-1');
    await user.click(input);
    expect(names()).toEqual(['large-1', 'small-1']);
    expect(hints()).toEqual(['about large-1', 'about small-1']);
  });

  it('leaves out the models a ModelsPicker filter refuses', async () => {
    const calls = serve();
    const user = userEvent.setup();
    render(<Field label="Panel"><ModelsPicker value={[]} onChange={() => undefined} filter={notEmbed} /></Field>);
    await settle(calls, '/admin/v1/objects/model');
    await user.click(screen.getByRole('combobox', { name: 'Panel' }));
    expect(names()).toEqual(['large-1', 'small-1']);
  });

  it('reads a kind once for every picker on the page', async () => {
    const calls = serve();
    render(
      <>
        <Field label="First"><ModelPicker value={null} onChange={() => undefined} /></Field>
        <Field label="Second"><ModelPicker value={null} onChange={() => undefined} /></Field>
        <Field label="Many"><ModelsPicker value={[]} onChange={() => undefined} /></Field>
      </>,
    );
    await settle(calls, '/admin/v1/objects/model');
    expect(calls.filter((c) => c.path === '/admin/v1/objects/model')).toHaveLength(1);
  });

  it('takes a typed name when the list cannot be read', async () => {
    const calls = serve([{ method: 'GET', path: '/admin/v1/objects/vendor', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'needs the read role' } } }) }]);
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<Hold seen={seen} render={(v, set) => <Field label="Vendor"><VendorPicker value={v} onChange={set} /></Field>} />);
    await settle(calls, '/admin/v1/objects/vendor');
    await user.click(screen.getByRole('combobox', { name: 'Vendor' }));
    expect(screen.getByText(/needs the read role/)).toBeTruthy();
    await user.type(screen.getByRole('combobox', { name: 'Vendor' }), 'fake-c');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['fake-c']);
  });
});

describe('the named pickers', () => {
  it('give each object a hint: a model its types, a vendor its adapter, an operation its group', async () => {
    const calls = serve();
    const user = userEvent.setup();
    render(
      <>
        <Field label="Model"><ModelPicker value={null} onChange={() => undefined} /></Field>
        <Field label="Vendor"><VendorPicker value={null} onChange={() => undefined} /></Field>
        <Field label="Operation"><OperationPicker value={null} onChange={() => undefined} /></Field>
        <Field label="Group"><GroupPicker value={null} onChange={() => undefined} /></Field>
      </>,
    );
    await settle(calls, '/admin/v1/objects/group');
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    expect(hints()).toEqual(['chat, vision', 'chat', 'embed']);
    await user.click(screen.getByRole('combobox', { name: 'Vendor' }));
    expect(hints()).toEqual(['openai', 'anthropic']);
    await user.click(screen.getByRole('combobox', { name: 'Operation' }));
    expect(hints()).toEqual(['group support, chat']);
    await user.click(screen.getByRole('combobox', { name: 'Group' }));
    expect(hints()).toEqual(['model large-1']);
  });

  it('PromptPicker gives each prompt its type', async () => {
    const calls = serve([], { ...OBJECTS, prompt: [obj('prompt', 'support-reply', { type: 'chat' }), obj('prompt', 'search-query', { type: 'text' })] });
    const user = userEvent.setup();
    render(<Field label="Prompt"><PromptPicker value={null} onChange={() => undefined} /></Field>);
    await settle(calls, '/admin/v1/objects/prompt');
    await user.click(screen.getByRole('combobox', { name: 'Prompt' }));
    expect(names()).toEqual(['support-reply', 'search-query']);
    expect(hints()).toEqual(['chat', 'text']);
  });

  it('TenantPicker reads 90 days from 00:00 UTC, adds up a tenant\'s rows and puts the most calls first', async () => {
    const calls = serve([{
      method: 'GET', path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [{ key: 'beta-demo', calls: 1 }, { key: 'acme-demo', calls: 700 }, { key: 'gamma-demo', calls: 900 }, { key: 'acme-demo', calls: 500 }] } }),
    }]);
    const user = userEvent.setup();
    render(<Field label="Tenant"><TenantPicker value={null} onChange={() => undefined} /></Field>);
    await settle(calls, '/admin/v1/spend');
    const query = calls.find((c) => c.path === '/admin/v1/spend')!.query;
    expect(query.get('limit')).toBe('1000');
    const since = query.get('since')!;
    expect(since).toMatch(/^\d{4}-\d{2}-\d{2}T00:00:00Z$/);
    const days = (Date.now() - Date.parse(since)) / 86_400_000;
    expect(days).toBeGreaterThanOrEqual(90);
    expect(days).toBeLessThan(91);
    await user.click(screen.getByRole('combobox', { name: 'Tenant' }));
    expect(names()).toEqual(['acme-demo', 'gamma-demo', 'beta-demo']);
    expect(hints()).toEqual(['1,200 calls in 90 days', '900 calls in 90 days', '1 call in 90 days']);
  });

  it('TenantPicker lists the tenants that made calls, and takes any other name', async () => {
    const calls = serve([{
      method: 'GET', path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [{ key: 'acme-demo', calls: 1200 }, { key: '', calls: 4 }, { key: '', others: true, calls: 9 }, { key: 'beta-demo', calls: 1 }] } }),
    }]);
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<Hold seen={seen} render={(v, set) => <Field label="Tenant"><TenantPicker value={v} onChange={set} /></Field>} />);
    await settle(calls, '/admin/v1/spend');
    const spend = calls.find((c) => c.path === '/admin/v1/spend')!;
    expect(spend.query.get('by')).toBe('tenant');
    const input = screen.getByRole('combobox', { name: 'Tenant' });
    await user.click(input);
    expect(names()).toEqual(['acme-demo', 'beta-demo']);
    await user.type(input, 'gamma-demo');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['gamma-demo']);
  });

  it('reads the tenants once for every tenant picker on the page', async () => {
    const calls = serve([{ method: 'GET', path: '/admin/v1/spend', reply: () => ({ body: { rows: [{ key: 'acme-demo', calls: 3 }] } }) }]);
    render(
      <>
        {Array.from({ length: 12 }, (_, i) => <TenantPicker key={i} aria-label={`Tenant ${i}`} value={null} onChange={() => undefined} />)}
        <TenantsPicker aria-label="Tenants" value={[]} onChange={() => undefined} />
      </>,
    );
    await settle(calls, '/admin/v1/spend');
    expect(calls.filter((c) => c.path === '/admin/v1/spend')).toHaveLength(1);
  });

  it('TenantsPicker takes a listed tenant and a typed one', async () => {
    const calls = serve([{
      method: 'GET', path: '/admin/v1/spend',
      reply: () => ({ body: { rows: [{ key: 'acme-demo', calls: 1200 }, { key: 'beta-demo', calls: 1 }] } }),
    }]);
    const seen: string[][] = [];
    const user = userEvent.setup();
    function Many() {
      const [v, setV] = useState<string[]>([]);
      return (
        <Field label="Tenants">
          <TenantsPicker value={v} onChange={(x) => {
            seen.push(x);
            setV(x);
          }} />
        </Field>
      );
    }
    render(<Many />);
    await settle(calls, '/admin/v1/spend');
    expect(calls.find((c) => c.path === '/admin/v1/spend')!.query.get('by')).toBe('tenant');
    const input = screen.getByRole('combobox', { name: 'Tenants' });
    await user.click(input);
    expect(names()).toEqual(['acme-demo', 'beta-demo']);
    await user.click(screen.getByRole('option', { name: /acme-demo/ }));
    await user.type(input, 'new-demo');
    await user.keyboard('{Enter}');
    expect(seen).toEqual([['acme-demo'], ['acme-demo', 'new-demo']]);
    expect(screen.getByRole('button', { name: 'Remove new-demo' })).toBeTruthy();
  });

  it('ChannelPicker lists the settings\' notification channels, and takes any other name', async () => {
    const calls = serve();
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<Hold seen={seen} render={(v, set) => <Field label="Channel"><ChannelPicker value={v} onChange={set} /></Field>} />);
    await settle(calls, '/admin/v1/objects/settings');
    const input = screen.getByRole('combobox', { name: 'Channel' });
    await user.click(input);
    expect(names()).toEqual(['ops', 'pager']);
    expect(hints()).toEqual(['slack', 'webhook, turned off']);
    await user.type(input, 'later');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['later']);
  });

  it('ChannelPicker and ChannelsPicker offer Add a channel with onNew, to someone who may write the settings', async () => {
    const calls = serve();
    const onNew = vi.fn();
    const user = userEvent.setup();
    const { unmount } = render(
      <SessionProvider>
        <Field label="Channel"><ChannelPicker value={null} onChange={() => undefined} onNew={onNew} /></Field>
        <Field label="Channels"><ChannelsPicker value={[]} onChange={() => undefined} onNew={onNew} /></Field>
        <Field label="Plain"><ChannelPicker value={null} onChange={() => undefined} /></Field>
      </SessionProvider>,
    );
    await settle(calls);
    const adds = await screen.findAllByRole('button', { name: 'Add a channel' });
    expect(adds).toHaveLength(2);
    await user.click(adds[1]);
    expect(onNew).toHaveBeenCalledTimes(1);
    // The label still names the picker's own input.
    expect(screen.getByRole('combobox', { name: 'Channels' })).toBeTruthy();
    unmount();

    // Below admin the settings cannot be written, so there is nothing to offer.
    const below = serve([], OBJECTS, { ...ADMIN, role: 'change' });
    render(<SessionProvider><Field label="Channel"><ChannelPicker value={null} onChange={() => undefined} onNew={onNew} /></Field></SessionProvider>);
    await settle(below);
    expect(screen.queryByRole('button', { name: 'Add a channel' })).toBeNull();
  });
});

describe('SecretField', () => {
  const SECRETS = { secrets: [{ name: 'fake-a-key', updated_at: '2026-11-02T08:00:00Z' }, { name: 'ops-slack', updated_at: '2026-10-01T08:00:00Z' }] };

  function secrets(writes: ApiRequest[] = []): FixtureRoute[] {
    return [
      { method: 'GET', path: '/admin/v1/secrets', reply: () => ({ body: SECRETS }) },
      {
        method: 'PUT', path: /^\/admin\/v1\/secrets\/([^/]+)$/,
        reply: (req) => {
          writes.push(req);
          return { body: { vendors: [] } };
        },
      },
    ];
  }

  it('lists the stored secrets by name', async () => {
    const calls = serve(secrets());
    const user = userEvent.setup();
    render(<SessionProvider><Hold render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} /></Field>} /></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('combobox', { name: 'Key secret' }));
    expect(names()).toEqual(['fake-a-key', 'ops-slack']);
  });

  it('stores a new secret and never shows its value again', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    const { container } = render(
      <SessionProvider>
        <Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} suggestedName="fake-c-key" /></Field>} />
      </SessionProvider>,
    );
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    const name = within(dialog).getByLabelText('Name') as HTMLInputElement;
    expect(name.value).toBe('fake-c-key');
    const value = within(dialog).getByLabelText('Value') as HTMLInputElement;
    expect(value.type).toBe('password');
    await user.type(value, 'sk-demo-123456');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Key for fake-c');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));

    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].path).toBe('/admin/v1/secrets/fake-c-key');
    expect(JSON.parse(writes[0].body!)).toEqual({ value: 'sk-demo-123456' });
    expect(writes[0].headers['X-Bobr-Reason']).toBe('Key for fake-c');
    expect(seen).toEqual(['fake-c-key']);
    expect((screen.getByRole('combobox', { name: 'Key secret' }) as HTMLInputElement).value).toBe('fake-c-key');
    // The value is gone: not on the page, not in an input, not in the next dialog.
    expect(document.body.textContent).not.toContain('sk-demo-123456');
    expect([...document.querySelectorAll('input')].some((i) => i.value === 'sk-demo-123456')).toBe(false);
    expect(container.innerHTML).not.toContain('sk-demo-123456');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const next = await screen.findByRole('dialog', { name: 'Store a new secret' });
    expect((within(next).getByLabelText('Value') as HTMLInputElement).value).toBe('');
    // The list is read again, so it holds the new name.
    expect(calls.filter((c) => c.path === '/admin/v1/secrets')).toHaveLength(2);
  });

  it('shows the server\'s refusal and keeps the dialog open, with the focus on Store secret', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => {
      release = r;
    });
    const calls = serve([
      { method: 'GET', path: '/admin/v1/secrets', reply: () => ({ body: SECRETS }) },
      {
        method: 'PUT', path: /^\/admin\/v1\/secrets\/([^/]+)$/,
        reply: async () => {
          await gate;
          return { status: 400, body: { error: { code: 'invalid', message: 'the value has a control character' } } };
        },
      },
    ]);
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={onChange} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Name'), 'bad-key');
    await user.type(within(dialog).getByLabelText('Value'), 'x');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    const storing = within(dialog).getByRole('button', { name: 'Storing' }) as HTMLButtonElement;
    expect(storing.disabled).toBe(false);
    expect(storing.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(storing);
    release();
    expect((await within(dialog).findByRole('alert')).textContent).toBe('the value has a control character');
    expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Store secret' }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it('keeps the focus on Store secret pressed with the keyboard, holds Cancel without disabling it, and stores once', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const writes: ApiRequest[] = [];
    const [list, put] = secrets(writes);
    const slow: FixtureRoute = {
      ...put,
      reply: async (req, m) => {
        await held;
        return put.reply(req, m);
      },
    };
    const calls = serve([list, slow]);
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={onChange} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Name'), 'fake-c-key');
    await user.type(within(dialog).getByLabelText('Value'), 'sk-demo-123456');
    const puts = () => calls.filter((c) => c.method === 'PUT');

    const store = within(dialog).getByRole('button', { name: 'Store secret' }) as HTMLButtonElement;
    store.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(store.getAttribute('aria-disabled')).toBe('true'));
    expect(store.disabled).toBe(false);
    expect(store.textContent).toBe('Storing');
    expect(document.activeElement).toBe(store);
    const cancel = within(dialog).getByRole('button', { name: 'Cancel' }) as HTMLButtonElement;
    expect(cancel.getAttribute('aria-disabled')).toBe('true');
    expect(cancel.disabled).toBe(false);
    await user.keyboard('{Enter}');
    expect(puts()).toHaveLength(1);

    release();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(onChange).toHaveBeenCalledWith('fake-c-key');
  });

  it('stores a secret with no note, and sends no X-Bobr-Reason', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    expect(within(dialog).getByLabelText('Note (optional)').getAttribute('aria-required')).toBeNull();
    await user.type(within(dialog).getByLabelText('Name'), 'fake-c-key');
    await user.type(within(dialog).getByLabelText('Value'), 'sk-demo-123456');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('refuses a note that cannot travel in a header, under the note, and stores nothing', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Name'), 'fake-c-key');
    await user.type(within(dialog).getByLabelText('Value'), 'x');
    const note = within(dialog).getByLabelText('Note (optional)');
    await user.click(note);
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    expect(within(dialog).getByText(/^Too long: a request header holds at most 1,000 bytes/)).toBeTruthy();
    expect(note.getAttribute('aria-invalid')).toBe('true');
    expect(writes).toHaveLength(0);
  });

  it('stores on Enter in the note, and sends the note trimmed', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Name'), 'fake-c-key');
    await user.type(within(dialog).getByLabelText('Value'), 'sk-demo-123456');
    await user.type(within(dialog).getByLabelText('Note (optional)'), '  rotate the key  {Enter}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].headers['X-Bobr-Reason']).toBe('rotate the key');
  });

  it('sends no X-Bobr-Reason for a note of spaces only', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Name'), 'fake-c-key');
    await user.type(within(dialog).getByLabelText('Value'), 'sk-demo-123456');
    await user.type(within(dialog).getByLabelText('Note (optional)'), '   ');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('still needs a name and a value when a note is given, and stores nothing without them', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'rotate the key');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    expect(within(dialog).getByText(/^A name is 1 to 128 characters/)).toBeTruthy();
    expect(within(dialog).getByText('Paste the secret.')).toBeTruthy();
    expect(within(dialog).getByLabelText('Name').getAttribute('aria-invalid')).toBe('true');
    expect(within(dialog).getByLabelText('Value').getAttribute('aria-invalid')).toBe('true');
    expect(within(dialog).getByLabelText('Note (optional)').getAttribute('aria-invalid')).toBeNull();
    expect(writes).toHaveLength(0);
  });

  it('warns that a name in use is replaced', async () => {
    const calls = serve(secrets());
    const user = userEvent.setup();
    render(<SessionProvider><Field label="Key secret"><SecretField value={null} onChange={() => undefined} suggestedName="fake-a-key" /></Field></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    expect(await screen.findByText(/replaces its value/)).toBeTruthy();
  });

  it('asks before it stores under a name in use, with Replace and Cancel', async () => {
    const writes: ApiRequest[] = [];
    const calls = serve(secrets(writes));
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(
      <SessionProvider>
        <Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} suggestedName="fake-a-key" /></Field>} />
      </SessionProvider>,
    );
    await settle(calls, '/admin/v1/secrets');
    await user.click(screen.getByRole('button', { name: 'Store a new one' }));
    const dialog = await screen.findByRole('dialog', { name: 'Store a new secret' });
    await user.type(within(dialog).getByLabelText('Value'), 'sk-demo-rotated');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'rotate the key');
    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    let ask = await screen.findByRole('dialog', { name: 'Replace the secret fake-a-key?' });
    expect(ask.textContent).toContain('A secret named fake-a-key is already stored. Storing this replaces it for everything that uses it.');
    expect(writes).toHaveLength(0);
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Replace the secret fake-a-key?' })).toBeNull();
    expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Store secret' }));
    expect(writes).toHaveLength(0);

    await user.click(within(dialog).getByRole('button', { name: 'Store secret' }));
    ask = await screen.findByRole('dialog', { name: 'Replace the secret fake-a-key?' });
    await user.click(within(ask).getByRole('button', { name: 'Replace' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(writes).toHaveLength(1);
    expect(writes[0].path).toBe('/admin/v1/secrets/fake-a-key');
    expect(seen).toEqual(['fake-a-key']);
  });

  it('refuses typed text that is no secret name, such as a pasted key, and never shows it again', async () => {
    const calls = serve(secrets());
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<SessionProvider><Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} /></Field>} /></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    const input = screen.getByRole('combobox', { name: 'Key secret' }) as HTMLInputElement;
    await user.click(input);
    await user.paste('sk-Live_9fQ2xK');
    await user.tab();
    expect(seen).toEqual([]);
    expect(input.value).toBe('');
    expect(screen.getByText(/is not the name of a secret/).textContent).not.toContain('sk-Live');
    expect(screen.getByRole('button', { name: 'Store a new one' })).toBeTruthy();
    await user.type(input, 'fake-a-key');
    await user.tab();
    expect(seen).toEqual(['fake-a-key']);
    expect(screen.queryByText(/is not the name of a secret/)).toBeNull();
  });

  it('takes only a stored name once the list is read, so a key that looks like a name is refused too', async () => {
    const calls = serve(secrets());
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<SessionProvider><Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} /></Field>} /></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    const input = screen.getByRole('combobox', { name: 'Key secret' }) as HTMLInputElement;
    await user.click(input);
    await user.paste('pk-lf-1234-abcd');
    await user.keyboard('{Enter}');
    expect(seen).toEqual([]);
    expect(input.value).toBe('');
    const refusal = screen.getByRole('alert');
    expect(refusal.textContent).toMatch(/is not the name of a secret stored in bobr/);
    expect(refusal.textContent).toMatch(/Store a new one/);
    expect(refusal.textContent).not.toContain('pk-lf');
    await user.type(input, 'ops-slack');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['ops-slack']);
  });

  it('takes a typed name while the list of secrets cannot be read', async () => {
    const calls = serve([{ method: 'GET', path: '/admin/v1/secrets', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) }]);
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<SessionProvider><Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} /></Field>} /></SessionProvider>);
    await settle(calls, '/admin/v1/secrets');
    await user.type(screen.getByRole('combobox', { name: 'Key secret' }), 'fake-c-key');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['fake-c-key']);
  });

  it('offers no new secret below admin, and takes a typed name', async () => {
    const calls = serve(secrets(), OBJECTS, { ...ADMIN, role: 'change' });
    const seen: (string | null)[] = [];
    const user = userEvent.setup();
    render(<SessionProvider><Hold seen={seen} render={(v, set) => <Field label="Key secret"><SecretField value={v} onChange={set} /></Field>} /></SessionProvider>);
    await settle(calls);
    expect(screen.queryByRole('button', { name: 'Store a new one' })).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/secrets')).toBe(false);
    await user.type(screen.getByRole('combobox', { name: 'Key secret' }), 'fake-a-key');
    await user.keyboard('{Enter}');
    expect(seen).toEqual(['fake-a-key']);
  });
});
