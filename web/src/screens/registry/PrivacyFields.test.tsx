// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it } from 'vitest';
import { type ComponentProps, useCallback, useState } from 'react';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../../api/client';
import type { ApiObject, ObjectKind, Settings } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { type Problem, ProblemScope } from '../../ui/formContext';
import type { Registry } from './registry';
import { inheritedFor, SettingsForm } from './SettingsForm';

const obj = (kind: ObjectKind, name: string, spec: unknown = {}): ApiObject => ({
  project: 'demo', kind, name, version: 1, spec: spec as ApiObject['spec'], updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const reg = (p: Partial<Registry>): Registry => ({
  operations: [], models: [], vendors: [], groups: [], overrides: [], families: [], loading: false, reload: () => {}, ...p,
});

const MODELS = [obj('model', 'large-1', { types: ['chat'] }), obj('model', 'small-1', { types: ['chat'] })];

const routes: FixtureRoute[] = [
  { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: MODELS }) },
  ...baseFixtures(),
];

beforeEach(() => setTransport(fixtureTransport(routes)));

type Props = ComponentProps<typeof SettingsForm>;

// Harness holds the form's value as a screen would, and records each onChange.
function Harness({ start, seen = [], ...rest }: { start?: Settings; seen?: (Settings | undefined)[] } & Omit<Props, 'value' | 'onChange'>) {
  const [v, setV] = useState<Settings | undefined>(start);
  return (
    <SettingsForm {...rest} value={v} sections={['privacy']} onChange={(next) => {
      seen.push(next);
      setV(next);
    }} />
  );
}

// Scoped draws the privacy block of a group the way the object editor will: what the block holds back with
// useFormProblem is collected, shows under its field through errorFor, and is listed in "Held", in the order held.
function Scoped({ start, admin = true }: { start?: Settings; admin?: boolean }) {
  const [v, setV] = useState<Settings | undefined>(start);
  const [problems, setProblems] = useState<[string, Problem][]>([]);
  const hold = useCallback((id: string, p: Problem | undefined) => {
    setProblems((h) => (p === undefined ? h.filter(([k]) => k !== id) : [...h.filter(([k]) => k !== id), [id, p]]));
  }, []);
  const said = problems.map(([, p]) => (typeof p === 'string' ? { field: '', message: p } : p));
  return (
    <ProblemScope hold={hold}>
      <SettingsForm value={v} onChange={setV} level="group" sections={['privacy']} inherited={{}} admin={admin} stored={start ?? {}}
        errorFor={(f) => said.find((s) => s.field === f)?.message} />
      <ul aria-label="Held">{said.map((s) => <li key={`${s.field} ${s.message}`}>{s.message}</li>)}</ul>
    </ProblemScope>
  );
}

const held = () => within(screen.getByRole('list', { name: 'Held' })).queryAllByRole('listitem').map((li) => li.textContent);

const sw = (name: string | RegExp) => screen.getByRole('switch', { name }) as HTMLButtonElement;
const sel = (name: string) => screen.getByRole('combobox', { name }) as HTMLSelectElement;
const sourceOf = (key: string) => document.querySelector(`[data-field="settings.${key}"] .sf-src`)?.textContent;
const errorOf = (key: string) => document.querySelector(`[data-field="settings.${key}"] .field-err`);

describe('inheritedFor: privacy, picks, tenant keys and flex', () => {
  it('narrows privacy over the levels above, and takes the narrowest level that sets each of the rest', () => {
    const r = reg({
      groups: [obj('group', 'support', { settings: { privacy: { zdr: true, regions: ['eu-west-1'] }, tenant_keys: 'required', flex: { min_deadline_ms: 60000 } } })],
      operations: [obj('operation', 'support.reply', { group: 'support', type: 'chat', settings: { picks: { models: [{ model: 'small-1' }] } } })],
      settings: obj('settings', 'project', { defaults: { privacy: { no_training: true, regions: ['eu'] }, picks: { models: [] }, tenant_keys: 'off' } }),
    });
    expect(inheritedFor(r, { level: 'group' })).toEqual({
      privacy: { value: { no_training: true, regions: ['eu'] }, from: 'project defaults' },
      picks: { value: { models: [] }, from: 'project defaults' },
      tenant_keys: { value: 'off', from: 'project defaults' },
    });
    const op = inheritedFor(r, { level: 'operation', group: 'support' });
    expect(op.privacy).toEqual({ value: { zdr: true, no_training: true, regions: ['eu-west-1'] }, from: 'project defaults and group support' });
    expect(op.picks).toEqual({ value: { models: [] }, from: 'project defaults' });
    expect(op.tenant_keys).toEqual({ value: 'required', from: 'group support' });
    expect(op.flex).toEqual({ value: { min_deadline_ms: 60000 }, from: 'group support' });
    const over = inheritedFor(r, { level: 'override', operation: 'support.reply' });
    expect(over.picks).toEqual({ value: { models: [{ model: 'small-1' }] }, from: 'operation support.reply' });
  });

  it('reads a stored picks: {} as an empty list', () => {
    const r = reg({ groups: [obj('group', 'support', { settings: { picks: {} } })] });
    expect(inheritedFor(r, { level: 'operation', group: 'support' }).picks).toEqual({ value: { models: [] }, from: 'group support' });
  });
});

describe('privacy block', () => {
  it('says what the levels above require, never that this level sets it over them', () => {
    const r = reg({ groups: [obj('group', 'support', { settings: { privacy: { zdr: true } } })] });
    render(<Harness start={{ privacy: { zdr: true } }} level="operation" inherited={inheritedFor(r, { level: 'operation', group: 'support' })} admin />);
    const req = screen.getByText(/^Required above:/);
    expect(req.textContent).toBe('Required above: zero data retention, from group support');
    expect(within(req).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(screen.queryByText(/Set here, over/)).toBeNull();
    cleanup();
    render(<Harness level="group" inherited={{}} admin />);
    expect(screen.getByText('No level above requires anything.')).toBeTruthy();
  });

  it('keeps a stored requirement on below admin, and lets a person add one', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ privacy: { zdr: true } }} seen={seen} level="operation" inherited={{}} admin={false} />);
    expect(sw('Require zero data retention').getAttribute('aria-checked')).toBe('true');
    expect(sw('Require zero data retention').disabled).toBe(true);
    expect(screen.getByText('Removing a requirement needs the admin role.')).toBeTruthy();
    expect(sw('Require no training').disabled).toBe(false);
    await user.click(sw('Require no training'));
    expect(seen.at(-1)).toEqual({ privacy: { zdr: true, no_training: true } });
    // A requirement added in this drawer is not stored yet, so it can still be taken back.
    await user.click(sw('Require no training'));
    expect(seen.at(-1)).toEqual({ privacy: { zdr: true } });
    cleanup();
    render(<Harness start={{ privacy: { zdr: true } }} level="operation" inherited={{}} admin />);
    expect(sw('Require zero data retention').disabled).toBe(false);
    expect(screen.queryByText('Removing a requirement needs the admin role.')).toBeNull();
  });

  it('removes a privacy block left empty', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1', privacy: { no_training: true } }} seen={seen} level="group" inherited={{}} admin />);
    await user.click(sw('Require no training'));
    expect(seen.at(-1)).toEqual({ model: 'large-1' });
    const regions = screen.getByRole('combobox', { name: 'Allowed regions' });
    await user.type(regions, 'EU{Enter}');
    expect(seen.at(-1)).toEqual({ model: 'large-1', privacy: { regions: ['eu'] } });
    await user.click(screen.getByRole('button', { name: 'Remove eu' }));
    expect(seen.at(-1)).toEqual({ model: 'large-1' });
  });

  it('writes picks: {models: []} for This list with no rows, and Not set removes picks', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" inherited={{}} admin />);
    expect(sel('Models callers may pick').value).toBe('inherit');
    expect(sourceOf('picks')).toBe("Not set: no picks, so calls run the operation's model");
    await user.selectOptions(sel('Models callers may pick'), 'list');
    expect(seen.at(-1)).toEqual({ picks: { models: [] } });
    expect(sourceOf('picks')).toBe('Set here: none, so picks are off');
    await user.selectOptions(sel('Models callers may pick'), 'inherit');
    expect(seen.at(-1)).toBeUndefined();
  });

  it('reads a stored picks: {} as an empty list', () => {
    render(<Harness start={{ picks: {} as Settings['picks'] }} level="operation" inherited={{}} admin />);
    expect(sel('Models callers may pick').value).toBe('list');
    expect(screen.queryByRole('combobox', { name: 'Model 1' })).toBeNull();
    expect(sourceOf('picks')).toBe('Set here: none, so picks are off');
  });

  it('links only the group an inherited picks list comes from, and keeps the models it names plain', () => {
    render(<Harness level="operation" admin inherited={{ picks: { value: { models: [{ model: 'large-1' }] }, from: 'group support' } }} />);
    const src = document.querySelector('[data-field="settings.picks"] .sf-src') as HTMLElement;
    expect(src.textContent).toBe('Inherited: large-1, from group support');
    expect([...src.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['support', '#/operations?group=support']]);
  });

  it('starts This list from the list above, and writes own_key only when it is on', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" admin inherited={{ picks: { value: { models: [{ model: 'large-1' }] }, from: 'group support' } }} />);
    expect(sourceOf('picks')).toBe('Inherited: large-1, from group support');
    await user.selectOptions(sel('Models callers may pick'), 'list');
    expect(seen.at(-1)).toEqual({ picks: { models: [{ model: 'large-1' }] } });
    const list = screen.getByRole('group', { name: 'Models callers may pick' });
    await user.click(within(list).getByRole('button', { name: 'Add a model' }));
    await user.click(within(list).getByRole('combobox', { name: 'Model 2' }));
    await user.click(await screen.findByRole('option', { name: /^small-1/ }));
    expect(seen.at(-1)).toEqual({ picks: { models: [{ model: 'large-1' }, { model: 'small-1' }] } });
    await user.click(sw("Model 2 only on the tenant's own key"));
    expect(seen.at(-1)).toEqual({ picks: { models: [{ model: 'large-1' }, { model: 'small-1', own_key: true }] } });
    expect(sourceOf('picks')).toBe('Set here, over large-1 from group support');
    await user.click(sw("Model 2 only on the tenant's own key"));
    expect(seen.at(-1)).toEqual({ picks: { models: [{ model: 'large-1' }, { model: 'small-1' }] } });
  });

  it('offers a row only the models not picked in another row', async () => {
    const user = userEvent.setup();
    render(<Harness start={{ picks: { models: [{ model: 'large-1' }] } }} level="operation" inherited={{}} admin />);
    const list = screen.getByRole('group', { name: 'Models callers may pick' });
    await user.click(within(list).getByRole('button', { name: 'Add a model' }));
    await user.click(within(list).getByRole('combobox', { name: 'Model 2' }));
    await screen.findByRole('option', { name: /^small-1/ });
    expect(within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.getAttribute('data-value'))).toEqual(['small-1']);
    await user.keyboard('{Escape}');
    // A row still lists its own model.
    await user.click(within(list).getByRole('combobox', { name: 'Model 1' }));
    expect(within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.getAttribute('data-value'))).toEqual(['large-1', 'small-1']);
  });

  it('still refuses a model listed twice, as a list written elsewhere can hold', async () => {
    render(<Scoped start={{ picks: { models: [{ model: 'large-1' }, { model: 'large-1', own_key: true }] } }} />);
    await waitFor(() => expect(held()).toEqual(['large-1 is listed twice in the models callers may pick.']));
  });

  it("writes tenant_keys and says what the option does", async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" inherited={{}} admin />);
    expect([...sel('Tenant keys').options].map((o) => o.textContent)).toEqual(['Not set', 'Use', 'Required', 'Off']);
    expect(screen.getByText("A tenant's own key first; when it fails, the operator's key serves unless that key is exclusive.")).toBeTruthy();
    expect(sourceOf('tenant_keys')).toBe("Not set: use a tenant's own key first");
    // Not set, the line of what the option does is the one line under the select: where the value comes from says
    // the same, so it is for a screen reader alone.
    const src = () => document.querySelector('[data-field="settings.tenant_keys"] .sf-src') as HTMLElement;
    expect(src().className).toBe('sf-src sr');
    await user.selectOptions(sel('Tenant keys'), 'required');
    expect(seen.at(-1)).toEqual({ tenant_keys: 'required' });
    expect(screen.getByText("Calls need the tenant's own key.")).toBeTruthy();
    expect(src().className).toBe('sf-src sr');
    await user.selectOptions(sel('Tenant keys'), 'inherit');
    expect(seen.at(-1)).toBeUndefined();
  });

  it('writes the flex lane in seconds, stored as milliseconds', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness seen={seen} level="operation" inherited={{}} admin />);
    expect(screen.queryByRole('spinbutton', { name: 'Calls that can wait at least' })).toBeNull();
    await user.selectOptions(sel('Flex lane first'), 'set');
    expect(seen).toHaveLength(0);
    await user.type(screen.getByRole('spinbutton', { name: 'Calls that can wait at least' }), '30');
    expect(seen.at(-1)).toEqual({ flex: { min_deadline_ms: 30000 } });
    expect(sourceOf('flex')).toBe('Set here');
    await user.selectOptions(sel('Flex lane first'), 'inherit');
    expect(seen.at(-1)).toBeUndefined();
    cleanup();
    render(<Harness start={{ flex: { min_deadline_ms: 1500 } }} level="operation" admin
      inherited={{ flex: { value: { min_deadline_ms: 60000 }, from: 'group support' } }} />);
    expect((screen.getByRole('spinbutton', { name: 'Calls that can wait at least' }) as HTMLInputElement).value).toBe('1.5');
    expect(sourceOf('flex')).toBe('Set here, over 60 seconds from group support');
  });

  it('holds back a row with no model, a region the server refuses, and a flex lane with no wait', async () => {
    const user = userEvent.setup();
    render(<Scoped start={{ picks: { models: [{ model: 'small-1' }] } }} />);
    expect(held()).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Add a model' }));
    expect(held()).toEqual(['Pick a model in each row of the models callers may pick, or remove the row.']);
    await user.click(screen.getByRole('button', { name: 'Remove row 2' }));
    expect(held()).toEqual([]);
    await user.type(screen.getByRole('combobox', { name: 'Allowed regions' }), 'eu_west{Enter}');
    expect(held()).toEqual(['eu_west is not a region: use lowercase letters, digits and single dashes, like eu or eu-west-1.']);
    await user.click(screen.getByRole('button', { name: 'Remove eu_west' }));
    await user.selectOptions(sel('Flex lane first'), 'set');
    expect(held()).toEqual(['Enter how long a call must be able to wait for the flex lane, or pick Not set.']);
  });

  it('holds every problem at once, each under its field by its full path', async () => {
    const user = userEvent.setup();
    render(<Scoped />);
    await user.type(screen.getByRole('combobox', { name: 'Allowed regions' }), 'eu_west{Enter}');
    await user.selectOptions(sel('Models callers may pick'), 'list');
    await user.click(screen.getByRole('button', { name: 'Add a model' }));
    await user.selectOptions(sel('Flex lane first'), 'set');
    expect(held()).toHaveLength(3);
    expect(errorOf('privacy.regions')?.textContent).toBe('eu_west is not a region: use lowercase letters, digits and single dashes, like eu or eu-west-1.');
    expect(errorOf('picks')?.textContent).toBe('Pick a model in each row of the models callers may pick, or remove the row.');
    expect(errorOf('flex')?.textContent).toBe('Enter how long a call must be able to wait for the flex lane, or pick Not set.');
    expect(screen.getByRole('spinbutton', { name: 'Calls that can wait at least' }).getAttribute('aria-describedby')?.split(' ')).toContain(errorOf('flex')!.id);
  });

  it('below admin, locks only what is stored', async () => {
    const user = userEvent.setup();
    render(<Scoped start={{ privacy: { zdr: true } }} admin={false} />);
    expect(sw('Require zero data retention').disabled).toBe(true);
    await user.click(sw('Require no training'));
    // no_training is in the draft, not stored, so it can still be taken back; zdr stays locked.
    expect(sw('Require no training').getAttribute('aria-checked')).toBe('true');
    expect(sw('Require no training').disabled).toBe(false);
    expect(sw('Require zero data retention').disabled).toBe(true);
  });
});
