// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { type ComponentProps, useState } from 'react';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../../api/client';
import type { ApiObject, ObjectKind, OperationSpec, Settings } from '../../api/types';
import { thinkingFixtures } from '../../fixtures/thinking';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import type { Registry } from './registry';
import { FoldSection, inheritedFor, settingsFields, SettingsForm } from './SettingsForm';

const obj = (kind: ObjectKind, name: string, spec: unknown = {}): ApiObject => ({
  project: 'demo', kind, name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const reg = (p: Partial<Registry>): Registry => ({
  operations: [], models: [], vendors: [], groups: [], overrides: [], families: [], loading: false, reload: () => {}, ...p,
});

// The objects the form's pickers list: large-1 lists three thinking levels and has a flex-lane vendor its
// live route leaves out; small-1 takes no temperature; swift is a family on large-1.
const OBJECTS: Partial<Record<ObjectKind, ApiObject[]>> = {
  model: [
    obj('model', 'large-1', {
      types: ['chat'], capabilities: { thinking_levels: ['low', 'medium', 'high'], max_output_tokens: 32000 }, price: { input: 3, output: 15 },
      route: [
        { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large' }, { vendor: 'fake-b', vendor_model: 'b-large' }, { vendor: 'fake-f', vendor_model: 'f-large', lane: 'flex' }] },
        { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large' }] },
      ],
    }),
    obj('model', 'small-1', { types: ['chat'], capabilities: { no_temperature: true }, route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'b-small' }] }] }),
  ],
  family: [obj('family', 'swift', { catalog_family: 'acme/swift', current: 'large-1' })],
  vendor: [obj('vendor', 'fake-a'), obj('vendor', 'fake-b'), obj('vendor', 'fake-c'), obj('vendor', 'fake-z')],
  prompt: [obj('prompt', 'support/reply-system', { type: 'text', text: 'Hello.' })],
  prompt_labels: [obj('prompt_labels', 'support/reply-system', { labels: { production: 3, staging: 4 } })],
};

const routes: FixtureRoute[] = [
  { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: OBJECTS[m![1] as ObjectKind] ?? [] }) },
];

beforeEach(() => setTransport(fixtureTransport(routes)));

type Props = ComponentProps<typeof SettingsForm>;

// Harness holds the form's value as a screen would, and records each onChange.
function Harness({ start, seen = [], ...rest }: { start?: Settings; seen?: (Settings | undefined)[] } & Omit<Props, 'value' | 'onChange'>) {
  const [v, setV] = useState<Settings | undefined>(start);
  return (
    <SettingsForm {...rest} value={v} onChange={(next) => {
      seen.push(next);
      setV(next);
    }} />
  );
}

const fieldOf = (key: string) => document.querySelector<HTMLElement>(`[data-field="settings.${key}"]`)!;
const sourceOf = (key: string) => fieldOf(key).querySelector('.sf-src')!.textContent;
const choices = (select: HTMLElement) => [...(select as HTMLSelectElement).options].filter((o) => o.value !== '').map((o) => o.value);

describe('inheritedFor', () => {
  it('names where each value of an operation comes from: its group, then the project defaults', () => {
    const r = reg({
      groups: [obj('group', 'support', { settings: { model: 'small-1' } })],
      settings: obj('settings', 'project', { defaults: { thinking: 'low' } }),
    });
    expect(inheritedFor(r, { level: 'operation', group: 'support' })).toEqual({
      model: { value: 'small-1', from: 'group support' },
      thinking: { value: 'low', from: 'project defaults' },
    });
    expect(inheritedFor(r, { level: 'group' })).toEqual({ thinking: { value: 'low', from: 'project defaults' } });
    expect(inheritedFor(r, { level: 'project' })).toEqual({});
  });

  it('drops the vendor order above a group that sets another model', () => {
    const r = reg({
      groups: [obj('group', 'support', { settings: { model: 'small-1' } })],
      settings: obj('settings', 'project', { defaults: { model: 'large-1', vendors: ['fake-c', 'fake-a'] } }),
    });
    expect(inheritedFor(r, { level: 'group' }).vendors).toEqual({ value: ['fake-c', 'fake-a'], from: 'project defaults' });
    const op = inheritedFor(r, { level: 'operation', group: 'support' });
    expect(op.model).toEqual({ value: 'small-1', from: 'group support' });
    expect(op.vendors).toBeUndefined();
  });

  it('never gives a variant or an override an eval gate, and names the operation an override is for', () => {
    const r = reg({
      groups: [obj('group', 'support', { settings: { model: 'small-1', eval_gate: 'advisory' } })],
      operations: [obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { thinking: 'high' } })],
      settings: obj('settings', 'project', { defaults: { eval_gate: 'off', max_tokens: 2048 } }),
    });
    const op: OperationSpec = { group: 'support', type: 'chat', settings: { eval_gate: 'required', thinking: 'high' } };
    expect(inheritedFor(r, { level: 'variant', operation: op })).toEqual({
      model: { value: 'small-1', from: 'group support' },
      thinking: { value: 'high', from: 'the operation' },
      max_tokens: { value: 2048, from: 'project defaults' },
    });
    expect(inheritedFor(r, { level: 'operation', group: 'support' }).eval_gate).toEqual({ value: 'advisory', from: 'group support' });
    expect(inheritedFor(r, { level: 'override', group: 'support' }).eval_gate).toBeUndefined();
    expect(inheritedFor(r, { level: 'override', operation: 'support.reply' })).toEqual({
      model: { value: 'small-1', from: 'group support' },
      thinking: { value: 'high', from: 'operation support.reply' },
      max_tokens: { value: 2048, from: 'project defaults' },
    });
    expect(inheritedFor(r, { level: 'override' })).toEqual({ max_tokens: { value: 2048, from: 'project defaults' } });
  });
});

describe('SettingsForm', () => {
  it('draws the eval gate only at the project, a group and an operation', () => {
    for (const level of ['project', 'group', 'operation'] as const) {
      render(<Harness level={level} inherited={{}} admin />);
      expect(screen.getByRole('combobox', { name: 'Eval gate' })).toBeTruthy();
      cleanup();
    }
    for (const level of ['variant', 'override'] as const) {
      render(<Harness level={level} inherited={{}} admin />);
      expect(screen.queryByRole('combobox', { name: 'Eval gate' })).toBeNull();
      expect(screen.getByRole('combobox', { name: 'Capture' })).toBeTruthy();
      cleanup();
    }
  });

  it('names each field by its full dot path, so two forms in one drawer do not share one', () => {
    render(<Harness level="group" inherited={{}} admin />);
    const fields = () => [...document.querySelectorAll<HTMLElement>('[data-field]')].map((el) => el.dataset.field);
    expect(fields()).toEqual([
      'settings.model', 'settings.vendors', 'settings.thinking', 'settings.max_tokens', 'settings.temperature', 'settings.prompt',
      'settings.cache', 'settings.capture', 'settings.eval_gate',
      'settings.privacy.zdr', 'settings.privacy.no_training', 'settings.privacy.regions', 'settings.picks', 'settings.tenant_keys', 'settings.flex',
    ]);
    cleanup();
    render(<Harness level="variant" path="variants.0.settings" inherited={{}} admin
      errorFor={(f) => (f === 'variants.0.settings.max_tokens' ? 'Max tokens is a whole number, 0 or more.' : undefined)} />);
    expect(fields()[0]).toBe('variants.0.settings.model');
    expect(fields()).not.toContain('variants.0.settings.eval_gate');
    // A problem the editor shows is written under its field, and the input points at it.
    const max = screen.getByRole('spinbutton', { name: 'Max tokens' });
    const err = document.querySelector<HTMLElement>('[data-field="variants.0.settings.max_tokens"] .field-err')!;
    expect(err.textContent).toBe('Max tokens is a whole number, 0 or more.');
    expect(max.getAttribute('aria-describedby')?.split(' ')).toContain(err.id);
    expect(document.querySelectorAll('.field-err')).toHaveLength(1);
  });

  it('writes a model and a thinking level, and keeps every field it does not draw', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    const start = { cache: { ttl_seconds: 60 }, future_knob: 'kept' } as Settings;
    render(<Harness start={start} seen={seen} level="group" inherited={{}} admin />);
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    await user.click(await screen.findByRole('option', { name: /^large-1/ }));
    await user.selectOptions(screen.getByRole('combobox', { name: 'Thinking' }), 'High');
    expect(seen.at(-1)).toEqual({ cache: { ttl_seconds: 60 }, future_knob: 'kept', model: 'large-1', thinking: 'high' });
    expect(sourceOf('model')).toBe('Set here');
  });

  it('lists families with the model each follows', async () => {
    const user = userEvent.setup();
    render(<Harness level="operation" inherited={{}} admin />);
    await user.click(screen.getByRole('combobox', { name: 'Model' }));
    const family = await screen.findByRole('option', { name: /^swift/ });
    expect(family.textContent).toBe('swiftfollows large-1');
    expect(family.closest('[role="group"]')?.textContent).toMatch(/^Families/);
  });

  it('clears a field set here back to what the level above gives, and the last one to no settings at all', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1', thinking: 'high' }} seen={seen} level="operation" admin
      inherited={{ model: { value: 'small-1', from: 'group support' } }} />);
    expect(sourceOf('model')).toBe('Set here, over small-1 from group support');
    expect(sourceOf('max_tokens')).toBe("Uses the model's default.");
    expect(sourceOf('eval_gate')).toBe('The gate is off.');
    await user.click(screen.getByRole('button', { name: 'Clear Model' }));
    expect(seen.at(-1)).toEqual({ thinking: 'high' });
    expect(sourceOf('model')).toBe('Inherited: small-1, from group support');
    expect(screen.queryByRole('button', { name: 'Clear Model' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear Thinking' }));
    expect(seen).toHaveLength(2);
    expect(seen.at(-1)).toBeUndefined();
  });

  it('picks a thinking level from Not set and the six levels, and Not set leaves it to the level above', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1' }} seen={seen} level="operation" admin
      inherited={{ thinking: { value: 'low', from: 'group support' } }} />);
    const thinking = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect([...thinking.options].map((o) => o.textContent)).toEqual(['Not set', 'None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(thinking.value).toBe('');
    expect(sourceOf('thinking')).toBe('Inherited: Low, from group support');
    await user.selectOptions(thinking, 'High');
    expect(seen.at(-1)).toEqual({ model: 'large-1', thinking: 'high' });
    expect(sourceOf('thinking')).toBe('Set here, over Low from group support');
    await user.selectOptions(thinking, 'Not set');
    expect(seen.at(-1)).toEqual({ model: 'large-1' });
    expect(sourceOf('thinking')).toBe('Inherited: Low, from group support');
  });

  it('turns thinking off on a model with no thinking control, says why, and still clears a level set here', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'small-1', thinking: 'low' }} seen={seen} level="operation" inherited={{}} admin />);
    const thinking = () => screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    // small-1 lists no thinking level: bobr sends it none, so the select is off and shows what is stored.
    await waitFor(() => expect(thinking().disabled).toBe(true));
    expect(thinking().value).toBe('low');
    expect(within(fieldOf('thinking')).getByText(
      'bobr sends small-1 no thinking level. Pick a model that lists thinking levels to set one.',
    )).toBeTruthy();
    expect(sourceOf('thinking')).toBe('Set here: Low, but this model ignores it');
    await user.click(screen.getByRole('button', { name: 'Clear Thinking' }));
    expect(seen.at(-1)).toEqual({ model: 'small-1' });
    expect(thinking().value).toBe('');
    expect(sourceOf('thinking')).toBe("Uses the model's default.");
    cleanup();

    // A level from above says the same.
    render(<Harness start={{ model: 'small-1' }} level="operation" admin inherited={{ thinking: { value: 'high', from: 'project defaults' } }} />);
    await waitFor(() => expect(sourceOf('thinking')).toBe('Inherited: High, from project defaults, but this model ignores it'));
    expect(thinking().disabled).toBe(true);
    cleanup();

    // A group's level reaches operations that pick another model: its select stays on, with a note.
    render(<Harness start={{ model: 'small-1' }} level="group" admin inherited={{}} />);
    await waitFor(() => expect(within(fieldOf('thinking')).getByText(
      'small-1 has no thinking control: calls on it ignore this level. It applies to operations that pick a model with thinking levels.',
    )).toBeTruthy());
    expect(thinking().disabled).toBe(false);
  });

  it('turns thinking off at the variant level too, and leaves it on at the project', async () => {
    const thinking = () => screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    render(<Harness start={{ model: 'small-1' }} level="variant" path="variants.0.settings" inherited={{}} admin />);
    // The next forms reach the select by its field's full path.
    await waitFor(() => expect(document.querySelector<HTMLSelectElement>('[data-field="variants.0.settings.thinking"] select')?.disabled).toBe(true));
    expect(document.querySelector('[data-field="variants.0.settings.thinking"] select')).toBe(thinking());
    cleanup();
    // An override's own model is said by the select itself: see 'the thinking select' below.
    render(<Harness start={{ model: 'small-1' }} level="project" inherited={{}} admin />);
    await waitFor(() => expect(within(fieldOf('thinking')).getByText(/small-1 has no thinking control: calls on it ignore this level/)).toBeTruthy());
    expect(thinking().disabled).toBe(false);
  });

  it('keeps a stored cache when the last other field is cleared, and draws the cache block set here', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    const cache: Settings['cache'] = { ttl_seconds: 60, buckets: 3 };
    render(<Harness start={{ cache, thinking: 'high' }} seen={seen} level="group" inherited={{}} admin />);
    expect(screen.getByRole('heading', { name: 'Cache' })).toBeTruthy();
    expect((screen.getByRole('combobox', { name: 'Cache settings' }) as HTMLSelectElement).value).toBe('set');
    await user.click(screen.getByRole('button', { name: 'Clear Thinking' }));
    expect(seen.at(-1)).toEqual({ cache: { ttl_seconds: 60, buckets: 3 } });
  });

  it('keeps a stored thinking level it does not list, as itself, when another field changes', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1', thinking: 'xhigh' as Settings['thinking'] }} seen={seen} level="operation" inherited={{}} admin />);
    const thinking = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect(thinking.value).toBe('xhigh');
    expect(thinking.selectedOptions[0].textContent).toBe('xhigh (not in this list)');
    await user.type(screen.getByRole('spinbutton', { name: 'Max tokens' }), '512');
    expect(seen.at(-1)).toEqual({ model: 'large-1', thinking: 'xhigh', max_tokens: 512 });
  });

  it("offers only the vendors of the model's live route, each once, and reorders them with Up and Down", async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1' }} seen={seen} level="operation" inherited={{}} admin />);
    const order = screen.getByRole('group', { name: 'Vendor order' });
    const add = within(order).getByRole('button', { name: 'Add a vendor' }) as HTMLButtonElement;
    await waitFor(() => expect(add.disabled).toBe(false));
    await user.click(add);
    const first = within(order).getByRole('combobox', { name: 'Vendor 1' });
    expect(choices(first)).toEqual(['fake-a', 'fake-b', 'fake-c']);
    await user.selectOptions(first, 'fake-c');
    expect(seen.at(-1)).toEqual({ model: 'large-1', vendors: ['fake-c'] });
    await user.click(add);
    const second = within(order).getByRole('combobox', { name: 'Vendor 2' });
    expect(choices(second)).toEqual(['fake-a', 'fake-b']);
    await user.selectOptions(second, 'fake-a');
    expect(seen.at(-1)).toEqual({ model: 'large-1', vendors: ['fake-c', 'fake-a'] });
    await user.click(within(order).getByRole('button', { name: 'Move row 2 up' }));
    expect(seen.at(-1)).toEqual({ model: 'large-1', vendors: ['fake-a', 'fake-c'] });
    await user.click(within(order).getByRole('button', { name: 'Move row 1 down' }));
    expect(seen.at(-1)).toEqual({ model: 'large-1', vendors: ['fake-c', 'fake-a'] });
  });

  it('says when a vendor of the order is not in the live route of the model in force', async () => {
    render(<Harness start={{ model: 'small-1', vendors: ['fake-c'] }} level="group" inherited={{}} admin />);
    expect(await within(fieldOf('vendors')).findByText('Vendor fake-c is not in the live route of small-1. Remove it, or pick another model.')).toBeTruthy();
    expect(choices(screen.getByRole('combobox', { name: 'Vendor 1' }))).toEqual(['fake-c', 'fake-b']);
  });

  it('shows no inherited vendor order under a model set here that differs from the one above', () => {
    const inherited = { model: { value: 'large-1', from: 'project defaults' }, vendors: { value: ['fake-c'], from: 'project defaults' } };
    render(<Harness level="group" inherited={inherited} admin />);
    expect(sourceOf('vendors')).toBe('Inherited: fake-c, from project defaults');
    cleanup();
    render(<Harness start={{ model: 'small-1' }} level="group" inherited={inherited} admin />);
    expect(sourceOf('vendors')).toBe("Uses the model's own route.");
  });

  it("says what the model in force allows: its most output tokens, and no temperature", async () => {
    render(<Harness start={{ model: 'large-1' }} level="operation" inherited={{}} admin />);
    expect(await within(fieldOf('max_tokens')).findByText('large-1 writes at most 32,000 tokens')).toBeTruthy();
    cleanup();
    render(<Harness level="operation" inherited={{ model: { value: 'small-1', from: 'group support' } }} admin />);
    expect(await within(fieldOf('temperature')).findByText('small-1 takes no temperature')).toBeTruthy();
  });

  it('writes max tokens and temperature, and empty removes them', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" inherited={{}} admin />);
    const max = screen.getByRole('spinbutton', { name: 'Max tokens' });
    await user.type(max, '1024');
    expect(seen.at(-1)).toEqual({ max_tokens: 1024 });
    const temp = screen.getByRole('spinbutton', { name: 'Temperature' });
    await user.type(temp, '0');
    expect(seen.at(-1)).toEqual({ max_tokens: 1024, temperature: 0 });
    await user.clear(max);
    expect(seen.at(-1)).toEqual({ temperature: 0 });
    await user.clear(temp);
    expect(seen.at(-1)).toBeUndefined();
  });

  it('leaves capture read-only below admin, and says why', () => {
    render(<Harness start={{ capture: false }} level="group" inherited={{}} admin={false} />);
    const capture = screen.getByRole('combobox', { name: 'Capture' }) as HTMLSelectElement;
    expect(capture.disabled).toBe(true);
    expect(capture.value).toBe('off');
    expect(screen.getByText('Changing capture needs the admin role.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clear Capture' })).toBeNull();
    cleanup();
    render(<Harness level="group" inherited={{}} admin />);
    expect((screen.getByRole('combobox', { name: 'Capture' }) as HTMLSelectElement).disabled).toBe(false);
    expect(screen.queryByText('Changing capture needs the admin role.')).toBeNull();
    expect(sourceOf('capture')).toBe('Capture is on.');
  });

  it('writes a prompt by label or by pinned version, never both', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" inherited={{}} admin />);
    await user.click(screen.getByRole('combobox', { name: 'Prompt' }));
    await user.click(await screen.findByRole('option', { name: /^support\/reply-system/ }));
    expect(seen.at(-1)).toEqual({ prompt: { name: 'support/reply-system' } });
    await user.click(screen.getByRole('combobox', { name: 'Prompt label' }));
    await user.click(await screen.findByRole('option', { name: /^staging/ }));
    expect(seen.at(-1)).toEqual({ prompt: { name: 'support/reply-system', label: 'staging' } });
    const by = screen.getByRole('combobox', { name: 'Pick the prompt by' });
    await user.selectOptions(by, 'version');
    expect(seen.at(-1)).toEqual({ prompt: { name: 'support/reply-system' } });
    await user.type(screen.getByRole('spinbutton', { name: 'Prompt version' }), '3');
    expect(seen.at(-1)).toEqual({ prompt: { name: 'support/reply-system', version: 3 } });
    await user.selectOptions(by, 'label');
    expect(seen.at(-1)).toEqual({ prompt: { name: 'support/reply-system' } });
    expect(seen.some((s) => s?.prompt?.label !== undefined && s.prompt.version !== undefined)).toBe(false);
  });
});

// The thinking select offers the levels of the one model a level set here runs on, as the server reads it, from
// GET /admin/v1/thinking/levels (the demo's rows: large-1 has low, medium and high, and fake-c is sent High for
// medium; small-1 has no thinking control; swift follows large-1). Where a level reaches several models it offers
// the six levels.
describe('SettingsForm: the thinking select', () => {
  // asked is the model of each levels request, so a level that offers the six is seen to ask for none.
  let asked: string[] = [];
  beforeEach(() => {
    asked = [];
    const answer = fixtureTransport([...routes, ...thinkingFixtures()]);
    setTransport((req) => {
      if (req.path === '/admin/v1/thinking/levels') asked.push(req.query.get('model') ?? '');
      return answer(req);
    });
  });

  const SIX = ['Not set', 'None', 'Minimal', 'Low', 'Medium', 'High', 'Max'];
  const LARGE = ['Not set', 'Low', 'Medium', 'High'];
  const thinking = () => screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
  const texts = () => [...thinking().options].map((o) => o.textContent);
  // offers waits for the levels to come, then checks the select offers no other.
  const offers = async (want: string[]) => {
    await waitFor(() => expect(document.querySelectorAll('[data-field="settings.thinking"] option').length).toBe(want.length));
    expect(texts()).toEqual(want);
  };
  const support = { model: { value: 'large-1', from: 'group support' } };

  it('offers the levels of an operation\'s model, its own or inherited, in the vendors\' words', async () => {
    render(<Harness start={{ model: 'large-1', thinking: 'medium' }} level="operation" inherited={{}} admin />);
    await offers(LARGE);
    expect(within(fieldOf('thinking')).getByText('fake-a gets Medium, fake-b gets Medium, fake-c gets High')).toBeTruthy();
    cleanup();
    render(<Harness level="operation" group="support" inherited={support} admin />);
    await offers(LARGE);
    cleanup();
    // A family is passed as written: the server answers it with its current model.
    render(<Harness start={{ model: 'swift' }} level="variant" inherited={{}} admin />);
    await offers(LARGE);
  });

  it('offers the six levels where calls may run another model: the project, a group, group unsorted, an override with no model', async () => {
    // Each of these asks for no model's levels, so the six are not a wait for an answer.
    render(<Harness start={{ model: 'large-1' }} level="project" inherited={{}} admin />);
    expect(texts()).toEqual(SIX);
    cleanup();
    render(<Harness start={{ model: 'large-1' }} level="group" inherited={{}} admin />);
    expect(texts()).toEqual(SIX);
    cleanup();
    // In group unsorted a call names its own model, which beats the group's.
    render(<Harness level="operation" group="unsorted" inherited={{ model: { value: 'large-1', from: 'group unsorted' } }} admin />);
    expect(texts()).toEqual(SIX);
    cleanup();
    render(<Harness level="override" inherited={support} admin />);
    expect(texts()).toEqual(SIX);
    cleanup();
    expect(asked).toEqual([]);
    // A model the operation sets wins over a call's, and an override's own model is the one its calls run.
    render(<Harness level="variant" group="unsorted" inherited={{ model: { value: 'large-1', from: 'the operation' } }} admin />);
    await offers(LARGE);
    cleanup();
    render(<Harness start={{ model: 'large-1' }} level="override" inherited={{}} admin />);
    await offers(LARGE);
    expect(asked).toEqual(['large-1', 'large-1']);
  });

  it('leaves the select on in group unsorted when only the group\'s model has no thinking control, and says calls name their own', async () => {
    // In group unsorted a call names its own model, so small-1 from the group is not the one its calls run.
    render(<Harness start={{ thinking: 'high' }} level="operation" group="unsorted" inherited={{ model: { value: 'small-1', from: 'group unsorted' } }} admin />);
    await waitFor(() => expect(within(fieldOf('thinking')).getByText(
      'small-1 has no thinking control: calls on it ignore this level. It applies to calls that name a model with thinking levels.',
    )).toBeTruthy());
    expect(thinking().disabled).toBe(false);
    expect(texts()).toEqual(SIX);
    expect(sourceOf('thinking')).toBe('Set here');
    expect(asked).toEqual([]);
  });

  it('says once that an override\'s own model has no thinking control, and clears a level set on it', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'small-1', thinking: 'low' }} seen={seen} level="override" inherited={{}} admin />);
    const field = fieldOf('thinking');
    await waitFor(() => expect(field.querySelector('.th-none')?.textContent).toBe('small-1 has no thinking control.'));
    expect(within(field).queryByRole('combobox')).toBeNull();
    expect(within(field).getByText(/takes no thinking level\. Calls send none\./)).toBeTruthy();
    expect(within(field).queryByText(/calls on it ignore this level/)).toBeNull();
    await user.click(within(field).getByRole('button', { name: 'Clear' }));
    expect(seen.at(-1)).toEqual({ model: 'small-1' });
    expect(within(field).queryByText(/takes no thinking level/)).toBeNull();
  });

  it('leaves the form\'s own note and Clear on an operation whose model has no thinking control, and draws only the line', async () => {
    render(<Harness start={{ model: 'small-1', thinking: 'low' }} level="operation" inherited={{}} admin />);
    const field = fieldOf('thinking');
    await waitFor(() => expect(field.querySelector('.th-none')?.textContent).toBe('small-1 has no thinking control.'));
    expect(within(field).getByText('bobr sends small-1 no thinking level. Pick a model that lists thinking levels to set one.')).toBeTruthy();
    // The select's line says it; the note does not say it again.
    expect(within(field).getAllByText(/has no thinking control/)).toHaveLength(1);
    expect(within(field).queryByText(/takes no thinking level/)).toBeNull();
    expect(within(field).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['Clear Thinking']);
  });

  it('says what calls send when the model lacks the level, and picks it in one click', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'small-2', thinking: 'high' }} seen={seen} level="operation" inherited={{}} admin />);
    const field = fieldOf('thinking');
    expect(await within(field).findByText(/does not have High\. Calls send Low\./)).toBeTruthy();
    expect(thinking().selectedOptions[0].textContent).toBe('High (not on small-2)');
    await user.click(within(field).getByRole('button', { name: 'Use Low' }));
    expect(seen.at(-1)).toEqual({ model: 'small-2', thinking: 'low' });
    expect(within(field).queryByText(/does not have/)).toBeNull();
    expect(document.activeElement).toBe(thinking());
  });
});

// A level set here that the model lacks, against the stored settings: a change says it will not save; a stored one
// says it is ignored, as before. The levels route answers for small-2 (none, low); small-1 is known from the
// registry objects only, so the form falls back to the model's route while it has no answer.
describe('SettingsForm: a level the model lacks', () => {
  beforeEach(() => setTransport(fixtureTransport([...routes, ...thinkingFixtures()])));
  const thinking = () => screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;

  it('says a changed level will not save, and keeps the select on so it can be cleared', async () => {
    render(<Harness start={{ model: 'small-2', thinking: 'high' }} stored={{ model: 'large-1', thinking: 'high' }} level="operation" inherited={{}} admin />);
    const field = fieldOf('thinking');
    expect(await within(field).findByText(/does not have High: pick a level it has to save\./)).toBeTruthy();
    expect(within(field).getByRole('button', { name: 'Use Low' })).toBeTruthy();
    expect(sourceOf('thinking')).toBe('Set here: High, which small-2 does not take');
    cleanup();

    render(<Harness start={{ model: 'small-1', thinking: 'low' }} stored={{ model: 'large-1', thinking: 'low' }} level="operation" inherited={{}} admin />);
    await waitFor(() => expect(fieldOf('thinking').querySelector('.th-none')?.textContent).toBe('small-1 has no thinking control.'));
    expect(within(fieldOf('thinking')).getByText(/clear the level to save\./)).toBeTruthy();
    expect(within(fieldOf('thinking')).getByRole('button', { name: 'Clear' })).toBeTruthy();
    expect(sourceOf('thinking')).toBe('Set here: Low, which small-1 does not take');
    // The select says it already: the form adds no note of its own that the model ignores a level.
    expect(fieldOf('thinking').querySelector('.sf-note')).toBeNull();
  });

  it('reads the levels a route entry adds, not only the model\'s own', async () => {
    // large-2 declares no level itself; its one route entry's own capabilities have low and high.
    const entryOnly = obj('model', 'large-2', {
      types: ['chat'], capabilities: { max_output_tokens: 1000 },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-large-2', capabilities: { thinking_levels: ['low', 'high'] } }] }],
    });
    setTransport(fixtureTransport([
      { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [...OBJECTS.model!, entryOnly] }) },
      ...routes,
    ]));
    render(<Harness start={{ model: 'large-2' }} level="group" inherited={{}} admin />);
    // The max output note shows once the model list has answered, so the check below is not read before it.
    expect(await within(fieldOf('max_tokens')).findByText('large-2 writes at most 1,000 tokens')).toBeTruthy();
    expect(within(fieldOf('thinking')).queryByText(/has no thinking control/)).toBeNull();
    expect(thinking().disabled).toBe(false);
  });

  it('labels the levels and says what each vendor gets in the vendor order in force', async () => {
    render(<Harness start={{ model: 'large-1', vendors: ['fake-c', 'fake-a'], thinking: 'medium' }} level="operation" inherited={{}} admin />);
    expect(await within(fieldOf('thinking')).findByText('fake-c gets High, fake-a gets Medium')).toBeTruthy();
  });
});

describe('SettingsForm: help under its field, and one word for unset', () => {
  it('draws a field in two parts: its label and one line of what it is, then its control and where its value comes from', () => {
    render(<Harness level="operation" inherited={{}} admin />);
    const first = (el: Element) => (el.tagName === 'LABEL' ? 'label' : el.className.split(' ')[0]);
    const [left, right] = [...fieldOf('max_tokens').children];
    // A sheet draws the two side by side, in its two columns: the help is under the label, not under the control.
    expect([first(left), first(right)]).toEqual(['sf-fl', 'sf-fc']);
    expect([...left.children].map(first)).toEqual(['sf-lh', 'sf-what']);
    expect([...left.querySelector('.sf-lh')!.children].map(first)).toEqual(['label']);
    expect([...right.children].map(first)).toEqual(['numf', 'sf-src']);
    expect(left.querySelectorAll('.sf-what')).toHaveLength(1);
  });

  it('says Set here once, on the label\'s row, with the x that clears the field: one quiet control, and no line under the control', () => {
    render(<Harness start={{ model: 'large-1' }} level="operation" inherited={{}} admin />);
    const clear = screen.getByRole('button', { name: 'Clear Model' });
    const set = clear.closest('.sf-set') as HTMLElement;
    // The control that clears says what it does, in a word: "Set here", then Clear.
    expect([...set.children].map((c) => c.textContent)).toEqual(['Set here', 'Clear']);
    expect([clear.tagName, clear.textContent, clear.querySelector('svg')]).toEqual(['BUTTON', 'Clear', null]);
    expect(set.parentElement?.className).toBe('sf-lh');
    expect(set.parentElement?.querySelector('label')?.textContent).toBe('Model');
    // The line describes the control, so a word that is no part of it would be read with it. A plain "Set here"
    // is for a screen reader alone there: the label's row shows it.
    const control = screen.getByRole('combobox', { name: 'Model' });
    const lines = control.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!);
    const said = lines.map((l) => l.textContent).join(' ');
    expect(said).toContain('Set here');
    expect(said).not.toContain('Clear');
    expect(fieldOf('model').querySelector('.sf-src')?.className).toBe('sf-src sr');
    // A field this level does not set has neither the words nor the x, and its line says what a call runs with.
    expect(fieldOf('thinking').querySelector('.sf-set')).toBeNull();
    expect(fieldOf('thinking').querySelector('.sf-src')?.className).toBe('sf-src');
  });

  it('says under the control only what a value set here stands over', () => {
    render(<Harness start={{ thinking: 'high' }} level="operation" inherited={{ thinking: { value: 'low', from: 'group support' } }} admin />);
    const src = fieldOf('thinking').querySelector('.sf-src') as HTMLElement;
    expect(src.className).toBe('sf-src');
    // Read whole by a screen reader; the two words the label's row shows are not drawn twice.
    expect(src.textContent).toBe('Set here, over Low from group support');
    expect(src.querySelector('.sr')?.textContent).toBe('Set here, ');
    expect(src.querySelector('.sf-more')?.textContent).toBe('over Low from group support');
    expect(fieldOf('thinking').querySelector('.sf-set > [aria-hidden]')?.textContent).toBe('Set here');
  });

  it('keeps to one line under the vendor order: a note about the model stands in for what an empty order uses', async () => {
    render(<Harness level="operation" inherited={{}} admin />);
    const field = fieldOf('vendors');
    expect(await within(field).findByText('Pick a model first: the vendors come from its route.')).toBeTruthy();
    // The line of an unset order is still what the control is described by, for a screen reader alone.
    expect(field.querySelector('.sf-src')?.className).toBe('sf-src sr');
    const shown = [...field.querySelectorAll('.sf-fc > :is(.sf-note, .sf-src):not(.sr)')].map((l) => l.textContent);
    expect(shown).toEqual(['Pick a model first: the vendors come from its route.']);
    cleanup();
    // With a model, nothing is to be said about it: the one line says what an empty order uses.
    render(<Harness start={{ model: 'large-1' }} level="operation" inherited={{}} admin />);
    await waitFor(() => expect(fieldOf('vendors').querySelector('.sf-note')).toBeNull());
    expect(fieldOf('vendors').querySelector('.sf-src')?.className).toBe('sf-src');
    expect(sourceOf('vendors')).toBe("Uses the model's own route.");
  });

  it('draws a block of a sheet as the kit\'s section, and a field in it as the kit\'s field: what it is behind the mark after its label', () => {
    render(<Harness fold level="operation" inherited={{}} admin />);
    const section = screen.getByRole('region', { name: 'Model and thinking' });
    expect(section.className).toBe('fsec sf-sec');
    const field = fieldOf('model');
    // The label's row: the label, then the kit's help mark, which says what the field is on hover, focus and a press.
    const mark = within(field).getByText('About Model').closest('[tabindex]') as HTMLElement;
    expect(mark.closest('.sf-lh')).not.toBeNull();
    fireEvent.focus(mark);
    expect(screen.getByRole('tooltip').textContent).toBe('The model calls run on. Pick a family to follow its current model.');
    // No line of help stands in the form beside it; the control is still described by it for a screen reader.
    const what = field.querySelector('.sf-what') as HTMLElement;
    expect(what.className).toBe('sf-what sr');
    expect(screen.getByRole('combobox', { name: 'Model' }).getAttribute('aria-describedby')!.split(' ')).toContain(what.id);
    // One mark a field: the eval gate's says what it is and what each choice does.
    cleanup();
    render(<Harness fold level="operation" inherited={{}} admin sections={['data']} />);
    const marks = fieldOf('eval_gate').querySelectorAll('.flag');
    expect(marks).toHaveLength(1);
    fireEvent.focus(marks[0].querySelector('[tabindex]')!);
    expect(screen.getByRole('tooltip').textContent).toMatch(/^Whether evals must pass before a production move\. Advisory shows what the evals say/);
  });

  it('says in one line what the eval gate is, and what each choice does behind a help mark', () => {
    render(<Harness level="operation" inherited={{}} admin />);
    const field = fieldOf('eval_gate');
    expect(field.querySelector('.sf-what')?.textContent).toBe('Whether evals must pass before a production move.');
    fireEvent.focus(within(field).getByText('About Eval gate').closest('[tabindex]')!);
    const tip = screen.getByRole('tooltip').textContent!;
    expect(tip).toContain('Advisory shows what the evals say and never refuses the move.');
    expect(tip).toContain('Lowering the gate needs the admin role.');
  });

  it('says Not set once for a value nobody set, in the control: the line under it says only what a call then runs with', () => {
    render(<Harness level="operation" inherited={{}} admin />);
    const first = (name: string) => (screen.getByRole('combobox', { name }) as HTMLSelectElement).options[0].textContent;
    expect(['Thinking', 'Capture', 'Eval gate', 'Models callers may pick', 'Tenant keys', 'Flex lane first', 'Cache settings'].map(first))
      .toEqual(['Not set', 'Not set', 'Not set', 'Not set', 'Not set', 'Not set', 'Not set']);
    expect((screen.getByRole('combobox', { name: 'Model' }) as HTMLInputElement).placeholder).toBe('Not set');
    expect((screen.getByRole('combobox', { name: 'Allowed regions' }) as HTMLInputElement).placeholder).toBe('Not set');
    expect((screen.getByLabelText('Max tokens') as HTMLInputElement).placeholder).toBe('Not set');
    expect((screen.getByLabelText('Temperature') as HTMLInputElement).placeholder).toBe('Not set');
    expect(sourceOf('max_tokens')).toBe("Uses the model's default.");
    expect(sourceOf('model')).toBe('Uses the model the request names.');
    expect(sourceOf('prompt')).toBe("Uses the request's own messages.");
    // No line under a control of the form says "Not set" a second time to a person who sees the control: where the
    // words are there, they are for a screen reader, before what the line says.
    for (const line of document.querySelectorAll('.sf-src:not(.sr)')) {
      const shown = line.cloneNode(true) as HTMLElement;
      for (const hidden of shown.querySelectorAll('.sr')) hidden.remove();
      expect(shown.textContent).not.toMatch(/^Not set/);
    }
    expect(document.body.textContent).not.toMatch(/\bInherit\b/);
  });

  it('keeps a value from the level above as the placeholder, and says where it comes from under the field', () => {
    render(<Harness level="operation" admin inherited={{ max_tokens: { value: 1024, from: 'group support' } }} />);
    expect((screen.getByLabelText('Max tokens') as HTMLInputElement).placeholder).toBe('1,024');
    expect(sourceOf('max_tokens')).toBe('Inherited: 1,024, from group support');
  });
});

describe('SettingsForm with fold: the blocks most levels leave alone start closed', () => {
  const FOLDS = ['Answer', 'Cache', 'Text and evals', 'Privacy and picks'];
  const toggle = (title: string) => screen.getByRole('button', { name: title });
  const open = () => FOLDS.filter((t) => toggle(t).getAttribute('aria-expanded') === 'true');

  it('keeps Model and thinking open with no way to close it, and folds the other four', () => {
    render(<Harness fold about="Each field set here wins over the group and the project defaults." level="operation" inherited={{}} admin />);
    const first = screen.getByRole('region', { name: 'Model and thinking' });
    expect(first.querySelector('.fsec-tg')).toBeNull();
    expect(first.querySelector('.fsec-d')?.textContent)
      .toBe('What the calls run on, through which vendors, and how hard the model thinks. Each field set here wins over the group and the project defaults.');
    expect(open()).toEqual([]);
    expect(screen.getByRole('combobox', { name: 'Model' })).toBeTruthy();
    expect(screen.queryByRole('spinbutton', { name: 'Max tokens' })).toBeNull();
    // A closed fold keeps its fields drawn, so nothing typed is lost and a problem still finds its field.
    expect(fieldOf('max_tokens')).toBeTruthy();
    expect(document.querySelector('.sf-block')).toBeNull();
  });

  it('says beside a closed fold\'s title what is inside it', () => {
    render(<Harness fold level="operation" inherited={{}} admin />);
    expect(FOLDS.map((t) => toggle(t).closest('.fsec')!.querySelector('.sf-in')?.textContent)).toEqual([
      'Max tokens, temperature and the stored prompt.', 'Saved answers for repeated requests, and prompt-cache plans.',
      'Capture and the eval gate.', 'Vendor rules, regions, model picks, tenant keys and the flex lane.',
    ]);
  });

  it('opens a fold that holds a value set here, and a closed one says how many it holds', async () => {
    const user = userEvent.setup();
    render(<Harness fold start={{ max_tokens: 512, temperature: 0, capture: false }} level="operation" inherited={{}} admin />);
    expect(open()).toEqual(['Answer', 'Text and evals']);
    const chip = (title: string) => toggle(title).closest('.fsec')!.querySelector('.fsec-h .chip')?.textContent;
    // Open, a fold says nothing beside its title; so does a closed one that holds nothing.
    expect([chip('Answer'), chip('Cache')]).toEqual([undefined, undefined]);
    await user.click(toggle('Answer'));
    expect(open()).toEqual(['Text and evals']);
    expect(chip('Answer')).toBe('2 set');
    await user.click(toggle('Text and evals'));
    expect(chip('Text and evals')).toBe('1 set');
  });

  it('keeps what was typed in a fold that is closed and opened again', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness fold seen={seen} level="operation" inherited={{}} admin />);
    await user.click(toggle('Answer'));
    await user.type(screen.getByRole('spinbutton', { name: 'Max tokens' }), '256');
    await user.click(toggle('Answer'));
    expect(screen.queryByRole('spinbutton', { name: 'Max tokens' })).toBeNull();
    await user.click(toggle('Answer'));
    expect((screen.getByRole('spinbutton', { name: 'Max tokens' }) as HTMLInputElement).value).toBe('256');
    expect(seen.at(-1)).toEqual({ max_tokens: 256 });
  });

  it('opens a fold when a problem names one of its fields, and keeps it open while it does', async () => {
    const user = userEvent.setup();
    const errorFor = (f: string) => (f === 'settings.flex' ? 'Flex lane first is 0 to 600 seconds.' : undefined);
    render(<Harness fold level="operation" inherited={{}} admin errorFor={errorFor} />);
    expect(open()).toEqual(['Privacy and picks']);
    await user.click(toggle('Privacy and picks'));
    expect(open()).toEqual(['Privacy and picks']);
  });

  it('opens and closes a fold of a form nobody can change, by the pointer and by the keyboard', () => {
    render(<Harness fold start={{ max_tokens: 512 }} level="operation" inherited={{}} admin disabled />);
    // The folds start as in any form: open where this level sets a value.
    expect(open()).toEqual(['Answer']);
    // A browser sends this click: a fieldset turns off form controls only. (user-event sends none inside one.)
    fireEvent.click(toggle('Cache'));
    expect(open()).toEqual(['Answer', 'Cache']);
    fireEvent.keyDown(toggle('Text and evals'), { key: 'Enter' });
    expect(open()).toEqual(['Answer', 'Cache', 'Text and evals']);
    fireEvent.keyDown(toggle('Text and evals'), { key: ' ' });
    expect(open()).toEqual(['Answer', 'Cache']);
    // The fields inside stay off.
    expect((screen.getByRole('spinbutton', { name: 'Max tokens' }) as HTMLInputElement).matches(':disabled')).toBe(true);
  });

  it('lists in settingsFields every field the form can draw, so no problem misses its fold', async () => {
    const user = userEvent.setup();
    render(<Harness start={{ cache: { response: true }, picks: { models: [] } }} level="operation" inherited={{}} admin />);
    await user.selectOptions(screen.getByRole('combobox', { name: 'Keep answers for' }), 'custom');
    const drawn = [...document.querySelectorAll<HTMLElement>('[data-field]')].map((el) => el.dataset.field!);
    expect(drawn.length).toBeGreaterThan(20);
    expect(drawn.filter((f) => !settingsFields('settings').includes(f))).toEqual([]);
    expect(settingsFields('variants.0.settings', ['output']))
      .toEqual(['variants.0.settings.max_tokens', 'variants.0.settings.temperature', 'variants.0.settings.prompt']);
  });
});

describe('FoldSection', () => {
  const toggle = () => screen.getByRole('button', { name: 'Variants' });
  const noteOf = () => document.querySelector('.fsec-h .chip')?.textContent;

  it('starts closed with nothing in it, and open when startOpen says the editor was opened at it', () => {
    const { unmount } = render(<FoldSection title="Variants" held={0} fields={['variants']}><button type="button">Add variant</button></FoldSection>);
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByRole('button', { name: 'Add variant' })).toBeNull();
    expect(noteOf()).toBeUndefined();
    unmount();
    render(<FoldSection title="Variants" held={0} startOpen fields={['variants']}><button type="button">Add variant</button></FoldSection>);
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByRole('button', { name: 'Add variant' })).toBeTruthy();
  });

  it('says what a closed fold holds with its own noun, one or many, and the chip describes the title', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<FoldSection title="Variants" held={1} noun={['variant', 'variants']} fields={[]}>rows</FoldSection>);
    expect(noteOf()).toBeUndefined();
    await user.click(toggle());
    expect(noteOf()).toBe('1 variant');
    expect(toggle().getAttribute('aria-describedby')).toBe(document.querySelector('.fsec-h .chip')!.id);
    rerender(<FoldSection title="Variants" held={1200} noun={['variant', 'variants']} fields={[]}>rows</FoldSection>);
    expect(noteOf()).toBe('1,200 variants');
  });

  it('opens when a problem names one of its fields after it was drawn', () => {
    const problem = (f: string) => (f === 'variants.0.weight' ? 'A weight is a whole number from 0 to 1,000,000.' : undefined);
    const fold = (errorFor?: (f: string) => string | undefined) => (
      <FoldSection title="Variants" held={0} fields={['variants', 'variants.0.weight']} errorFor={errorFor}>rows</FoldSection>
    );
    const { rerender } = render(fold(() => undefined));
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
    rerender(fold(problem));
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    // Once the problem is gone the fold stays as it is, and can be closed again.
    rerender(fold(() => undefined));
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
  });

  it('stays open under a press while a problem names one of its fields, and closes on one after', async () => {
    const user = userEvent.setup();
    const problem = (f: string) => (f === 'variants' ? 'Add a variant, or remove the split.' : undefined);
    const fold = (errorFor: (f: string) => string | undefined) => <FoldSection title="Variants" held={0} fields={['variants']} errorFor={errorFor}>rows</FoldSection>;
    const { rerender } = render(fold(problem));
    await user.click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('true');
    rerender(fold(() => undefined));
    await user.click(toggle());
    expect(toggle().getAttribute('aria-expanded')).toBe('false');
  });

  it('is the kit\'s Section and nothing of its own: no class, and no rule here for a closed fold or a first section\'s line', async () => {
    render(<FoldSection title="Variants" held={0} fields={[]} className="sf-sec">rows</FoldSection>);
    expect(screen.getByRole('region', { name: 'Variants' }).className).toBe('fsec fold closed sf-sec');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const own = fs.readFileSync(`${dir}/settings-form.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // The kit owns both now (sheet.css, form.css): a closed fold takes the sheet's width, and the first section of
    // the settings keeps its line after the operation's own section.
    expect(own).not.toMatch(/sf-fold(?!s)/);
    expect(own).not.toContain('grid-template-columns');
    expect(own).not.toMatch(/\.sf-sec:first-child/);
    // A block of the form is the kit's section as it is, open too: its title and hint in the sheet's left column, its
    // fields in the right. Nothing here lays a section out its own way, or puts a field's label in the left column.
    expect(own).not.toMatch(/\.fsec\.sf-sec[^{]*\{[^}]*(display|flex-direction)/);
    expect(own).not.toMatch(/\.sf-fl\{flex/);
    const read = (name: string) => fs.readFileSync(`${dir}/../../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(read('sheet.css')).toContain('.panel.sht .fsec.fold.closed{grid-template-columns:minmax(0,1fr);grid-template-rows:auto;padding:8px 0}');
    expect(read('form.css')).toContain('.fsec:first-child:not(:where(.fsec ~ * > .fsec)){padding-top:4px;border-top:0}');
  });
});
