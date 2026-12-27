// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject, ModelSpec } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { SessionProvider } from '../../session/session';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { ADAPTERS } from './fixtures';
import { capabilitiesProblems, ModelEditor, modelProblem, priceProblems } from './ModelForm';

const obj = (kind: string, name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind, name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});
type Obj = ReturnType<typeof obj>;
type Objects = Record<string, Obj[]>;

// LARGE is a stored model whose route sets keys no form draws yet (limits, a pool, a first-token timeout, a
// reasoning level, an entry price and privacy, a retry, a lane), with aliases, a reserve and a key the form
// does not know: the form must write every one of them back as stored.
const LARGE = {
  family: 'large', catalog: 'acme/swift-3', types: ['chat'], aliases: ['large-latest'], reserve_ms: 2000,
  capabilities: { thinking_levels: ['low', 'medium', 'high'], thinking_budgets: { low: 1024, high: 8192 }, tools: true },
  price: { input: 3, output: 15, cache_write: 3.75 },
  route: [
    {
      vendors: [{
        vendor: 'fake-a', vendor_model: 'a-large', weight: 3, limits: { concurrency: 10, rpm: 600 }, first_token_ms: 3000,
        reasoning: 'low', max_tokens: 4096, price: { input: 2, output: 10 }, privacy: { regions: ['eu-west-1'] },
      }],
      pool: { initial: 4, queue_ms: 500 },
    },
    { vendors: [{ vendor: 'fake-b', vendor_model: 'b-large', on: { rate_limit: 'retry' }, retry_ms: 20000, lane: 'flex' }] },
  ],
  x_note: 'kept as it is',
};
const VOICE = { types: ['speech'], price: { per_unit: 0.006, unit_kind: 'second' }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-voice' }] }] };

const seed = (more: Partial<Objects> = {}): Objects => ({
  model: [obj('model', 'large-1', LARGE, 4), obj('model', 'voice-1', VOICE, 2)],
  vendor: [
    obj('vendor', 'fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }),
    obj('vendor', 'fake-b', { adapter: 'anthropic', base_url: 'https://fake-b.example.com/v1' }),
  ],
  family: [obj('family', 'large', { catalog_family: 'acme/swift', current: 'large-1' })],
  operation: [obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1' } })],
  group: [], override: [], settings: [],
  ...more,
});

// routes answers the object lists, one object, and writes (stored unless a dry run).
function routes(writes: ApiRequest[], objects: Objects): FixtureRoute[] {
  return [
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)$/, reply: (_req, m) => ({ body: objects[m![1]] ?? [] }) },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (_req, m) => {
        const o = objects[m![1]]?.find((x) => x.name === decodeURIComponent(m![2]));
        return o ? { body: o } : { status: 404, body: { error: { code: 'not_found', message: 'not found' } } };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/]+)$/,
      reply: (req, m) => {
        writes.push(req);
        const [kind, name] = [m![1], decodeURIComponent(m![2])];
        const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
        const current = objects[kind]?.find((o) => o.name === name);
        if (body.expected_version !== (current?.version ?? 0)) {
          return { status: 409, body: { error: { code: 'conflict', message: 'the object changed' } } };
        }
        const saved = obj(kind, name, body.spec, (current?.version ?? 0) + 1);
        const dry = req.query.get('dry_run') === 'true';
        if (!dry) objects[kind] = [...(objects[kind] ?? []).filter((o) => o.name !== name), saved];
        return {
          body: {
            object: saved,
            change: {
              id: dry ? 0 : 99, project: 'demo', kind, name, version: saved.version, before: current?.spec ?? null, after: body.spec,
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
  ];
}

const reader: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
const lastSpec = (calls: ApiRequest[]) => bodyOf(puts(calls).at(-1)!).spec;
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const spin = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('spinbutton', { name }) as HTMLInputElement;
const alertOf = (drawer: HTMLElement) => within(drawer.querySelector('.oe-foot') as HTMLElement).getByRole('alert');

// plain is a review line as the drawer shows it: ChangeLine draws the backticked names in mono, without the backticks.
const plain = (s: string) => s.replaceAll('`', '');
const reviewLines = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);

async function openEdit(user: UserEvent, name: string): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: `model ${name}` });
}

async function setNumber(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  await user.type(input, text);
}

// The button is Review changes on an edit and Review and create on a new model: each test says which it expects.
async function review(user: UserEvent, drawer: HTMLElement, label: 'Review changes' | 'Review and create' = 'Review changes') {
  await user.click(within(drawer).getByRole('button', { name: label }));
  await within(drawer).findByText(/dry run/);
}

async function save(user: UserEvent, drawer: HTMLElement, note = '', verb = 'Save model') {
  if (note) await user.type(within(drawer).getByLabelText('Note (optional)'), note);
  await user.click(button(drawer, verb));
}

describe('model form', () => {
  it('edits a price with no note and writes the route, its entries, aliases, reserve and an unknown key back as they were', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openEdit(user, 'large-1');
    expectFormFirst(drawer);
    expect(drawer.querySelector('textarea')).toBeNull();
    expect(within(drawer).getByText('The levels it accepts. Leave it empty when the model has no thinking control.')).toBeTruthy();
    expect(spin(drawer, 'Cache write, 5 minutes').value).toBe('3.75');
    const output = spin(drawer, 'Output');
    expect(output.value).toBe('15');
    await setNumber(user, output, '12');
    await review(user, drawer);
    const after = { ...LARGE, price: { ...LARGE.price, output: 12 } };
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('model', LARGE, after)).map(plain));
    await save(user, drawer);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'model large-1' })).toBeNull());
    expect(puts(writes)).toHaveLength(2);
    expect(puts(writes)[0].query.get('dry_run')).toBe('true');
    const real = puts(writes).at(-1)!;
    expect(real.query.get('dry_run')).toBeNull();
    expect(bodyOf(real)).toEqual({ spec: after, expected_version: 4 });
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it('saves a realtime model whose unit rules use agent and realtime facts, and refuses a list fact with a comma', async () => {
    const writes: ApiRequest[] = [];
    const AGENT = {
      types: ['realtime'],
      price: { per_unit: 0.1, unit_kind: 'second', unit_rules: [{ when: { agent_listen: 'fake-ear' }, per_unit: 0.2 }, { when: { realtime: 'true' }, per_unit: 0.15 }] },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-agent' }] }],
    };
    const { user } = renderWithApp({ routes: routes(writes, seed({ model: [obj('model', 'agent-1', AGENT, 3)] })), hash: '#/models/agent-1' });
    const drawer = await openEdit(user, 'agent-1');
    expect(within(drawer).getByText('Realtime')).toBeTruthy();
    await setNumber(user, spin(drawer, 'Price per unit'), '0.12');
    await review(user, drawer);
    expect(lastSpec(writes)).toEqual({ ...AGENT, price: { ...AGENT.price, per_unit: 0.12 } });
    await user.click(button(drawer, 'Back'));
    const rule1 = within(within(drawer).getByRole('group', { name: 'Unit rules' })).getByRole('group', { name: 'Rule 1' });
    const value = within(rule1).getByRole('textbox', { name: 'Value 1' });
    await user.clear(value);
    await user.type(value, 'fake-ear,fake-ear-2');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('Rule 1: agent_listen names one value, with no comma.');
  });

  it('includes a price in a plan: every rate and unit rule goes, the unit stays', async () => {
    const writes: ApiRequest[] = [];
    const VOICE2 = {
      types: ['speech'], price: { per_unit: 0.006, unit_kind: 'second', unit_rules: [{ when: { voice: 'calm' }, per_unit: 0.01 }] },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-voice' }] }],
    };
    const { user } = renderWithApp({ routes: routes(writes, seed({ model: [obj('model', 'voice-2', VOICE2, 2)] })), hash: '#/models/voice-2' });
    const drawer = await openEdit(user, 'voice-2');
    const included = within(drawer).getByRole('switch', { name: 'Included in a plan' });
    expect(included.getAttribute('aria-checked')).toBe('false');
    await user.click(included);
    expect(spin(drawer, 'Price per unit').disabled).toBe(true);
    expect(within(drawer).queryByRole('group', { name: 'Unit rules' })).toBeNull();
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ included: true, unit_kind: 'second' });
    await user.click(button(drawer, 'Back'));
    await user.click(included);
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ unit_kind: 'second' });
  });

  it('has no Edit as JSON: every field of the model has a form', async () => {
    const { user } = renderWithApp({ routes: routes([], seed()), hash: '#/models/large-1' });
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit as JSON' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    expect(screen.queryByLabelText('Spec')).toBeNull();
  });

  it('shows a reader neither Edit nor Edit as JSON', async () => {
    renderWithApp({ routes: [reader, ...routes([], seed())], hash: '#/models/large-1' });
    expect(await screen.findByText('Used by')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit as JSON' })).toBeNull();
  });

  it('creates a model from its first vendor when it opens with no object', async () => {
    const writes: ApiRequest[] = [];
    setTransport(fixtureTransport([...routes(writes, seed()), ...baseFixtures()]));
    const saved: ApiObject[] = [];
    const user = userEvent.setup();
    render(<SessionProvider><ModelEditor onClose={() => {}} onSaved={(o) => saved.push(o)} /></SessionProvider>);
    const drawer = await screen.findByRole('dialog', { name: 'New model' });
    // The name takes typing once the session says the person may change models.
    await waitFor(() => expect((within(drawer).getByLabelText('Name') as HTMLInputElement).readOnly).toBe(false));
    await user.type(within(drawer).getByLabelText('Name'), 'small-9');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(alertOf(drawer).textContent).toMatch(/^Pick the vendor that serves this model\./);
    expect(puts(writes)).toHaveLength(0);
    await user.type(within(drawer).getByRole('combobox', { name: 'Vendor' }), 'fake-a');
    await user.keyboard('{Enter}');
    await user.type(within(drawer).getByRole('textbox', { name: "Vendor's model id" }), 'a-small');
    await review(user, drawer, 'Review and create');
    await save(user, drawer, '', 'Create model');
    await waitFor(() => expect(saved).toHaveLength(1));
    expect(bodyOf(puts(writes).at(-1)!)).toEqual({
      spec: { types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-small' }] }] }, expected_version: 0,
    });
  });

  it('makes a price the catalog set a person\'s when the person changes it, unless they pick Set by', async () => {
    const writes: ApiRequest[] = [];
    const listed = seed();
    const CAT = { ...LARGE, price: { input: 3, output: 15, source: 'catalog', as_of: '2026-11-01' } };
    listed.model.push(obj('model', 'cat-1', CAT, 2));
    const { user } = renderWithApp({ routes: routes(writes, listed), hash: '#/models/cat-1' });
    const drawer = await openEdit(user, 'cat-1');
    const setBy = within(drawer).getByRole('combobox', { name: 'Set by' }) as HTMLSelectElement;
    expect(setBy.value).toBe('catalog');
    await setNumber(user, spin(drawer, 'Input'), '2.5');
    expect(setBy.value).toBe('manual');
    await review(user, drawer);
    const price = { input: 2.5, output: 15, source: 'manual', as_of: '2026-11-01' };
    expect(lastSpec(writes).price).toEqual(price);
    expect(reviewLines(drawer)).toEqual(asReview(describeChange('model', CAT, { ...CAT, price })).map(plain));
    // A person who picks Set by keeps their pick when they change a price after it.
    await user.click(button(drawer, 'Back'));
    await user.selectOptions(setBy, 'catalog');
    await setNumber(user, spin(drawer, 'Output'), '14');
    expect(setBy.value).toBe('catalog');
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ input: 2.5, output: 14, source: 'catalog', as_of: '2026-11-01' });
  });

  it('marks a thinking budget out of range on its own level', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openEdit(user, 'large-1');
    const budgets = within(drawer).getByRole('group', { name: 'Thinking budgets' });
    await setNumber(user, spin(budgets, 'High'), '2000000');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('The thinking budget at High is 0 to 1,000,000 tokens.');
    expect(document.activeElement).toBe(spin(budgets, 'High'));
    expect(spin(budgets, 'Low').getAttribute('aria-invalid')).toBeNull();
    expect(puts(writes)).toHaveLength(0);
  });

  it('drops the budget of a thinking level that is no longer picked, and keeps the levels in ladder order', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openEdit(user, 'large-1');
    const budgets = within(drawer).getByRole('group', { name: 'Thinking budgets' });
    expect(spin(budgets, 'Low').value).toBe('1024');
    expect(spin(budgets, 'High').value).toBe('8192');
    await user.click(button(drawer, 'Remove High'));
    expect(within(budgets).queryByRole('spinbutton', { name: 'High' })).toBeNull();
    await user.type(within(drawer).getByRole('combobox', { name: 'Thinking levels it accepts' }), 'Minimal');
    await user.keyboard('{Enter}');
    await user.type(spin(budgets, 'Minimal'), '512');
    await review(user, drawer);
    expect(lastSpec(writes).capabilities).toEqual({
      thinking_levels: ['minimal', 'low', 'medium'], thinking_budgets: { minimal: 512, low: 1024 }, tools: true,
    });
  });

  it('switches between Per token and Per unit without losing the prices of the other', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openEdit(user, 'large-1');
    expect(within(drawer).getByRole('tab', { name: 'Per token' }).getAttribute('aria-selected')).toBe('true');
    await user.click(within(drawer).getByRole('tab', { name: 'Per unit' }));
    expect(within(drawer).queryByRole('spinbutton', { name: 'Output' })).toBeNull();
    expect(within(drawer).getByText('Also set: 3 prices per token.')).toBeTruthy();
    await user.type(spin(drawer, 'Price per unit'), '0.5');
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Unit' }), 'request');
    // Unit name is only for the vendor's own unit.
    expect(within(drawer).queryByRole('textbox', { name: 'Unit name' })).toBeNull();
    await user.click(within(drawer).getByRole('tab', { name: 'Per token' }));
    expect(spin(drawer, 'Output').value).toBe('15');
    expect(within(drawer).getByText('Also set: 1 price per unit.')).toBeTruthy();
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ input: 3, output: 15, cache_write: 3.75, per_unit: 0.5, unit_kind: 'request' });
  });

  it('opens a model priced per unit on Per unit, and asks for the unit name only for the vendor\'s own unit', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/voice-1' });
    const drawer = await openEdit(user, 'voice-1');
    expect(within(drawer).getByRole('tab', { name: 'Per unit' }).getAttribute('aria-selected')).toBe('true');
    expect(spin(drawer, 'Price per unit').value).toBe('0.006');
    const unit = within(drawer).getByRole('combobox', { name: 'Unit' }) as HTMLSelectElement;
    expect(unit.value).toBe('second');
    await user.selectOptions(unit, 'vendor_unit');
    await user.type(within(drawer).getByRole('textbox', { name: 'Unit name' }), 'credits');
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ per_unit: 0.006, unit_kind: 'vendor_unit', unit_name: 'credits' });
  });

  it('refuses a unit rule with a fact the server does not know', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/voice-1' });
    const drawer = await openEdit(user, 'voice-1');
    const rules = within(drawer).getByRole('group', { name: 'Unit rules' });
    await user.click(button(rules, 'Add a rule'));
    await user.click(button(rules, 'Add a fact'));
    await user.type(within(rules).getByRole('textbox', { name: 'Fact 1' }), 'colour');
    await user.type(within(rules).getByRole('textbox', { name: 'Value 1' }), 'red');
    await user.type(spin(rules, 'Price per unit, rule 1'), '0.01');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe(
      'Rule 1: "colour" is not a fact a rule can match. Use agent_listen, agent_speak, agent_think, bridge, diarize, language, quality, '
        + 'realtime, resolution, size or voice.',
    );
    // The rule is marked as a whole, with its message under it, and the focus goes into it.
    const rule = within(rules).getByRole('group', { name: 'Rule 1' });
    expect(rule.getAttribute('data-field')).toBe('price.unit_rules.0');
    expect(within(rule).getByText(/"colour" is not a fact/).id).toBe(rule.getAttribute('aria-describedby'));
    expect(rule.contains(document.activeElement)).toBe(true);
    expect(puts(writes)).toHaveLength(0);
    // With a known fact, the rule is written.
    const fact = within(rules).getByRole('textbox', { name: 'Fact 1' });
    await user.clear(fact);
    await user.type(fact, 'voice');
    await review(user, drawer);
    expect((lastSpec(writes).price as Record<string, unknown>).unit_rules).toEqual([{ when: { voice: 'red' }, per_unit: 0.01 }]);
  });

  it('refuses a unit name without the vendor\'s own unit', async () => {
    const writes: ApiRequest[] = [];
    const named = seed();
    named.model.push(obj('model', 'odd-1', { ...VOICE, price: { per_unit: 1, unit_kind: 'second', unit_name: 'credits' } }));
    const { user } = renderWithApp({ routes: routes(writes, named), hash: '#/models/odd-1' });
    const drawer = await openEdit(user, 'odd-1');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe("A unit name is only for the vendor's own unit. Pick that unit, or clear the name.");
    expect(document.activeElement).toBe(within(drawer).getByRole('textbox', { name: 'Unit name' }));
    expect(puts(writes)).toHaveLength(0);
  });

  it('shows the tab of a price field with a problem, and still lets the person switch tabs', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes(writes, seed()), hash: '#/models/large-1' });
    const drawer = await openEdit(user, 'large-1');
    await user.click(within(drawer).getByRole('tab', { name: 'Per unit' }));
    await user.selectOptions(within(drawer).getByRole('combobox', { name: 'Unit' }), 'vendor_unit');
    await user.type(within(drawer).getByRole('textbox', { name: 'Unit name' }), 'Credits');
    await user.click(within(drawer).getByRole('tab', { name: 'Per token' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(alertOf(drawer).textContent).toBe('A unit name is 1 to 64 characters of a-z, 0-9 and _.');
    expect(within(drawer).getByRole('tab', { name: 'Per unit' }).getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(within(drawer).getByRole('textbox', { name: 'Unit name' }));
    await user.click(within(drawer).getByRole('tab', { name: 'Per token' }));
    expect(within(drawer).getByRole('tab', { name: 'Per token' }).getAttribute('aria-selected')).toBe('true');
    expect(puts(writes)).toHaveLength(0);
  });

  it('makes a price the catalog set a person\'s when the person includes it in a plan', async () => {
    const writes: ApiRequest[] = [];
    const listed = seed();
    listed.model.push(obj('model', 'cat-2', { ...VOICE, price: { per_unit: 0.006, unit_kind: 'second', source: 'catalog', as_of: '2026-11-01' } }, 2));
    const { user } = renderWithApp({ routes: routes(writes, listed), hash: '#/models/cat-2' });
    const drawer = await openEdit(user, 'cat-2');
    await user.click(within(drawer).getByRole('switch', { name: 'Included in a plan' }));
    expect((within(drawer).getByRole('combobox', { name: 'Set by' }) as HTMLSelectElement).value).toBe('manual');
    await review(user, drawer);
    expect(lastSpec(writes).price).toEqual({ included: true, unit_kind: 'second', source: 'manual', as_of: '2026-11-01' });
  });

  // The form must not rewrite what it only shows: levels out of ladder order, an empty budget map, an
  // included price the catalog set, a family no family object names and a key it does not know all go back
  // as stored when the person reviews without a change.
  it('sends a stored spec back untouched but for the one field the person changed', async () => {
    const writes: ApiRequest[] = [];
    const ODD = {
      family: 'other', types: ['chat', 'realtime'],
      capabilities: { thinking_levels: ['high', 'low'], thinking_budgets: {}, no_temperature: false },
      price: { included: true, unit_kind: 'second', source: 'catalog' },
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-odd', limits: { rpm: 60 } }] }],
      x_keep: { nested: [1, 2] },
    };
    const { user } = renderWithApp({ routes: routes(writes, seed({ model: [obj('model', 'odd-2', ODD, 7)] })), hash: '#/models/odd-2' });
    const drawer = await openEdit(user, 'odd-2');
    expect(within(drawer).getByRole('switch', { name: 'Included in a plan' }).getAttribute('aria-checked')).toBe('true');
    expect(spin(drawer, 'Input').disabled).toBe(true);
    // An unchanged form has nothing to review, so one field changes: the rest goes back as stored.
    expect(button(drawer, 'Review changes').disabled).toBe(true);
    await user.click(button(drawer, 'Remove Low'));
    await review(user, drawer);
    expect(bodyOf(puts(writes).at(-1)!)).toEqual({
      spec: { ...ODD, capabilities: { ...ODD.capabilities, thinking_levels: ['high'] } }, expected_version: 7,
    });
  });
});

describe('model form checks', () => {
  // A later form runs these on a route entry's own price and capabilities: every field is under at.
  const at = 'route.0.vendors.1.price';

  it('words every price problem on its field under at', () => {
    const nine = Object.fromEntries(['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i'].map((k) => [k, 'x']));
    expect(priceProblems({
      input: -1, per_unit: -0.5, unit_kind: 'second', unit_name: 'credits',
      unit_rules: [
        { when: {}, per_unit: 1 },
        { when: { voice: 'calm', ...nine }, per_unit: 1 },
        { when: { voice: ' ' }, per_unit: 1 },
        { when: { agent_speak: 'a,b' }, per_unit: 1 },
        { when: { realtime: 'true' } } as never,
        { when: { size: '1024x1024' }, per_unit: -1 },
        { when: { agent_think: 'plan' }, per_unit: 0.2 },
      ],
      source_url: 'https://ana:secret@prices.example.com/list',
    }, at)).toEqual([
      { field: `${at}.input`, message: 'A price cannot be below 0.' },
      { field: `${at}.per_unit`, message: 'A price cannot be below 0.' },
      { field: `${at}.unit_name`, message: "A unit name is only for the vendor's own unit. Pick that unit, or clear the name." },
      { field: `${at}.unit_rules.0`, message: 'Rule 1: give it 1 to 8 facts.' },
      { field: `${at}.unit_rules.1`, message: expect.stringMatching(/^Rule 2: "a" is not a fact a rule can match\./) },
      { field: `${at}.unit_rules.2`, message: 'Rule 3: give each fact a value of 1 to 64 characters.' },
      { field: `${at}.unit_rules.3`, message: 'Rule 4: agent_speak names one value, with no comma.' },
      { field: `${at}.unit_rules.4`, message: 'Rule 5: enter its price per unit.' },
      { field: `${at}.unit_rules.5`, message: 'Rule 6: a price cannot be below 0.' },
      { field: `${at}.source_url`, message: 'Leave the user name and password out of the address.' },
    ]);
    expect(priceProblems({ unit_kind: 'vendor_unit', unit_name: 'Credits', source_url: 'ftp://prices.example.com' }, at)).toEqual([
      { field: `${at}.unit_name`, message: 'A unit name is 1 to 64 characters of a-z, 0-9 and _.' },
      { field: `${at}.source_url`, message: 'Enter the page as a web address that starts with https://.' },
    ]);
    expect(priceProblems({ source_url: `https://prices.example.com/${'a'.repeat(2048)}` }, at)).toEqual([
      { field: `${at}.source_url`, message: 'The address is too long: at most 2,048 characters.' },
    ]);
    expect(priceProblems(undefined, at)).toEqual([]);
    expect(priceProblems({ included: true, unit_kind: 'second' }, at)).toEqual([]);
  });

  it('words every capabilities problem on its field under at', () => {
    const caps = 'route.0.vendors.1.capabilities';
    expect(capabilitiesProblems({
      thinking_levels: ['minimal', 'max'], thinking_budgets: { minimal: -1, max: 1_000_001 }, max_output_tokens: -1, context_window: -5,
    }, caps)).toEqual([
      { field: `${caps}.thinking_budgets.minimal`, message: 'The thinking budget at Minimal is 0 to 1,000,000 tokens.' },
      { field: `${caps}.thinking_budgets.max`, message: 'The thinking budget at Max is 0 to 1,000,000 tokens.' },
      { field: `${caps}.max_output_tokens`, message: 'Enter 0 tokens or more, or leave it empty.' },
      { field: `${caps}.context_window`, message: 'Enter 0 tokens or more, or leave it empty.' },
    ]);
    expect(capabilitiesProblems({ thinking_budgets: { high: 1_000_000, low: 0 } }, caps)).toEqual([]);
  });

  it('asks a stored model for a type only, and a new one for its first vendor too', () => {
    const stored = LARGE as unknown as ModelSpec;
    expect(modelProblem(stored, stored)).toBeUndefined();
    // A stored model's route is the route editor's: an entry with no vendor is the server's to refuse.
    const noVendor = { ...stored, types: [], route: [{ vendors: [{ vendor: '', vendor_model: '' }] }] } as unknown as ModelSpec;
    expect(modelProblem(noVendor, stored)).toEqual([{ field: 'types', message: 'Pick at least one type.' }]);
    expect(modelProblem({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: '  ' }] }] } as ModelSpec)).toEqual([
      { field: 'route.0.vendors.0.vendor_model', message: 'Enter the id this vendor gives the model.' },
    ]);
  });
});
