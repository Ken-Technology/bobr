// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// More of Change model and Set thinking on the demo's fixtures: a model with no thinking control, one level for
// every operation, and what the drawers leave alone. The tests share the demo store and run in order.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { api, ApiError, setTransport } from '../../api/client';
import type { ApiObject, ChangeSetResult } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...thinkingFixtures(), ...fixtures];

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.getByRole('group', { name: 'Selected operations' });
const pressed = (group: HTMLElement) => within(group).getAllByRole('button').find((b) => b.getAttribute('aria-pressed') === 'true')?.textContent;
const lastSet = () => [...sets.values()].at(-1)!;
interface OpAfter { settings: Record<string, unknown>; variants?: { name: string; weight: number; settings?: Record<string, unknown> }[] }
const afterOf = (name: string) => lastSet().changes.find((c) => c.name === name)!.after as unknown as OpAfter;
// banner is the applied set's sentence, found by its whole text, as names in it are drawn in mono.
const banner = (re: RegExp) => screen.findByText((_, el) => Boolean(el?.classList.contains('set-done-t') && re.test(el.textContent ?? '')));

async function open(user: UserEvent, names: string[], action: string, title: string) {
  await screen.findByRole('link', { name: names[0] });
  for (const n of names) await user.click(box(n));
  await user.click(within(bar()).getByRole('button', { name: action }));
  return screen.getByRole('dialog', { name: title });
}

async function pickModel(user: UserEvent, dialog: HTMLElement, name: string) {
  const input = within(dialog).getByRole('combobox', { name: 'Model' });
  await user.click(input);
  await user.type(input, name);
  await user.click(await screen.findByRole('option', { name: new RegExp(`^${name}`) }));
}

describe('the demo thinking warning', () => {
  it('warns as the server does: a level a model lacks, never none on a model with no thinking control', async () => {
    setTransport(fixtureTransport(ROUTES));
    // Two chat operations on mid-1, a chat model with no thinking control: one asks for none, the other takes low
    // from the project defaults.
    const res = await api.send<ChangeSetResult>('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'support.reply', patch: { settings: { model: 'mid-1', thinking: 'none' } } },
      { kind: 'operation', name: 'support.classify', patch: { settings: { model: 'mid-1' } } },
    ] }, { dryRun: true });
    expect(res.changes.map((c) => c.name).sort()).toEqual(['support.classify', 'support.reply']);
    expect((res.warnings ?? []).map((w) => w.message)).toEqual([
      'operation support.classify takes thinking low from the project defaults, but model mid-1 has no thinking control: no level is sent',
    ]);
  });

  it('refuses an operation on a model that does not serve its type, as the server', async () => {
    setTransport(fixtureTransport(ROUTES));
    const err = await api.send('POST', '/admin/v1/change-sets', { writes: [
      { kind: 'operation', name: 'lead.fit', patch: { settings: { model: 'mid-1' } } },
    ] }, { dryRun: true }).catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message]).toEqual([400, 'operation lead.fit: model mid-1 does not serve evaluation calls']);
  });

  it('refuses a plain write that moves an operation to a model that does not serve its type, as the server', async () => {
    setTransport(fixtureTransport(ROUTES));
    const o = await api.get<ApiObject>('/admin/v1/objects/operation/support.draft');
    const spec = o.spec as { settings?: Record<string, unknown> };
    const err = await api.send('PUT', '/admin/v1/objects/operation/support.draft',
      { spec: { ...spec, settings: { ...spec.settings, model: 'embed-1' } }, expected_version: o.version }).catch((e: ApiError) => e);
    expect([(err as ApiError).status, (err as ApiError).message]).toEqual([400, 'operation support.draft: model embed-1 does not serve chat calls']);
  });

  it('keeps taking a plain write onto a model that serves the operation, and a model write the check does not read', async () => {
    setTransport(fixtureTransport(ROUTES));
    const o = await api.get<ApiObject>('/admin/v1/objects/operation/support.draft');
    const spec = o.spec as { settings?: Record<string, unknown> };
    const put = (path: string, body: object) => api.send<{ changed?: boolean; change?: { after: unknown } }>('PUT', path, body, { dryRun: true });
    const moved = await put('/admin/v1/objects/operation/support.draft', { spec: { ...spec, settings: { ...spec.settings, model: 'included-1' } }, expected_version: o.version });
    expect((moved.change!.after as typeof spec).settings).toMatchObject({ model: 'included-1' });
    // A model's own write passes the check, which reads operations and overrides: the same spec answers no change.
    const embed = await api.get<ApiObject>('/admin/v1/objects/model/embed-1');
    expect(await put('/admin/v1/objects/model/embed-1', { spec: embed.spec, expected_version: embed.version })).toMatchObject({ changed: false });
  });
});

describe('operations: set thinking, more', () => {
  it('asks to clear the level, in one sentence, when every ticked operation runs a model with no thinking control', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['lead.fit', 'support.classify'], 'Set thinking', 'Set thinking · 2 operations');
    expect(await within(dialog).findByText('Clear the level instead.')).toBeTruthy();
    expect(dialog.textContent!.match(/has no thinking control/g)).toHaveLength(1);
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });

  it("sets the operations' own level and leaves each variant's own level as it is", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'agents.plan'], 'Set thinking', 'Set thinking · 2 operations');
    await waitFor(() => {
      const select = within(dialog).getByLabelText('Level') as HTMLSelectElement;
      expect([...select.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['Not set', 'Low', 'Medium', 'High']);
    });
    await user.selectOptions(within(dialog).getByLabelText('Level'), 'low');
    expect(dialog.textContent).not.toContain('which has only');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await banner(/^Set thinking to Low on 2 operations\. One entry in history\.$/)).toBeTruthy();
    expect(lastSet().set.title).toBe('Set thinking to Low on 2 operations');
    expect(afterOf('support.reply').settings.thinking).toBe('low');
    expect(afterOf('support.reply').variants).toEqual([{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }]);
    expect(afterOf('agents.plan').settings).toMatchObject({ model: 'large-1', thinking: 'low', vendors: ['fake-c', 'fake-a'] });
  });
});

describe('operations: change model, more', () => {
  it('still offers every model that serves the one type the ticked operations share', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['agents.plan', 'support.classify'], 'Change model', 'Change model · 2 operations');
    expect(dialog.textContent).toContain('Lists the models that serve chat calls.');
    await user.click(within(dialog).getByRole('combobox', { name: 'Model' }));
    // An option reads the model's name, then its types.
    const names = (await screen.findAllByRole('option')).map((o) => o.textContent ?? '');
    expect(names).toEqual(expect.arrayContaining(['large-1chat', 'mid-1chat', 'small-1chat, evaluation', 'small-2chat, rerank']));
    expect(names.filter((n) => n.startsWith('embed-1'))).toEqual([]);
  });

  it('leaves a level the model has and an order its route has, and names the model in mono in the banner', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['agents.plan', 'support.classify'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'large-1');
    await within(dialog).findByRole('group', { name: 'Thinking' });
    expect(dialog.textContent).not.toContain('asks for');
    expect(dialog.textContent).not.toContain('vendor order');
    expect(dialog.textContent).toContain('support.classify takes its model from its group or the project today. After this it keeps its own, so a later change there skips it.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(within(list).queryByText('agents.plan')).toBeNull();
    expect(dialog.textContent).toContain('Already as asked, left as is: agents.plan.');
    expect(within(dialog).queryByRole('heading', { name: 'Thinking levels the model lacks' })).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const done = await banner(/^Changed the model of 1 operation to large-1\.$/);
    expect(within(done).getByText('large-1').classList.contains('mono')).toBe(true);
  });

  it('sets one level on every ticked operation', async () => {
    // A rerank and a chat operation: small-2 serves both. search.rerank runs it already, and takes the level.
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['search.rerank', 'support.classify'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'small-2');
    const thinking = await within(dialog).findByRole('group', { name: 'Thinking' });
    expect(within(thinking).getAllByRole('button').map((b) => b.textContent)).toEqual(["Keep each one's level", 'None', 'Low']);
    await user.click(within(thinking).getByRole('button', { name: 'Low' }));
    expect(pressed(thinking)).toBe('Low');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await banner(/^Changed the model of 2 operations to small-2\. One entry in history\.$/)).toBeTruthy();
    expect(lastSet().set.title).toBe('Change the model of 2 operations to small-2');
    expect(afterOf('search.rerank').settings).toMatchObject({ model: 'small-2', thinking: 'low' });
    expect(afterOf('support.classify').settings).toMatchObject({ model: 'small-2', thinking: 'low' });
  });

  it("sets none on a model with no thinking control where a level would come from the project, clears a variant's own level, and keeps an order its route has", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    const dialog = await open(user, ['support.reply', 'agents.plan'], 'Change model', 'Change model · 2 operations');
    await pickModel(user, dialog, 'mid-1');
    await waitFor(() => expect(dialog.textContent).toContain('mid-1 has no thinking control.'));
    // The project defaults set low: cleared, each would take it again, so each gets none.
    expect(dialog.textContent).toContain('agents.plan asks for Low: mid-1 has no thinking control, so its level is set to None, which is what its calls get.');
    expect(dialog.textContent).toContain('support.reply asks for Low: mid-1 has no thinking control, so its level is set to None, which is what its calls get.');
    expect(dialog.textContent).toContain('Variant low-thinking of support.reply asks for Low: mid-1 has no thinking control, so the level is cleared.');
    // Both set a level of their own: the paragraph for operations that set none is not drawn.
    expect(dialog.textContent).not.toContain('take a thinking level from');
    expect(within(dialog).queryAllByRole('group', { name: /^Level for/ })).toHaveLength(0);
    expect(dialog.textContent).not.toContain('vendor order');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    await banner(/^Changed the model of 2 operations to mid-1\./);
    expect(afterOf('agents.plan').settings).toMatchObject({ model: 'mid-1', vendors: ['fake-c', 'fake-a'], thinking: 'none' });
    expect(afterOf('support.reply').settings.thinking).toBe('none');
    expect(afterOf('support.reply').variants?.find((x) => x.name === 'low-thinking')?.settings?.thinking).toBeUndefined();
  });
});
