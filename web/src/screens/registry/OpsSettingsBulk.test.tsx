// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Edit settings and Rename on the operations bar, on the demo's own fixtures.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';
import { LEAVE_ALL, type SettingsEdit, settingsPatch, settingsProblem } from './OpsSettingsBulk';

const ROUTES: FixtureRoute[] = [...changeSetFixtures, ...fixtures];

const box = (name: string) => screen.getByRole('checkbox', { name: `Select ${name}` });
const bar = () => screen.getByRole('group', { name: 'Selected operations' });
const edit = (e: Partial<SettingsEdit>): SettingsEdit => ({ ...LEAVE_ALL, ...e });

async function tick(user: UserEvent, names: string[]) {
  await screen.findByRole('link', { name: names[0] });
  for (const n of names) await user.click(box(n));
}

describe('settingsPatch and settingsProblem', () => {
  it('writes only what is set or cleared, a clear as null', () => {
    expect(settingsPatch(LEAVE_ALL)).toEqual({});
    expect(settingsPatch(edit({ max_tokens: { mode: 'set', value: 2048 }, temperature: { mode: 'clear', value: 0.3 } })))
      .toEqual({ max_tokens: 2048, temperature: null });
    expect(settingsPatch(edit({ eval_gate: { mode: 'set', value: 'advisory' } }))).toEqual({ eval_gate: 'advisory' });
    expect(settingsPatch(edit({ temperature: { mode: 'set', value: 0 } }))).toEqual({ temperature: 0 });
  });

  it('asks for a field, and for a value each set field accepts', () => {
    expect(settingsProblem(LEAVE_ALL)).toBe('Pick a field to set or clear.');
    for (const value of [null, 0, 1.5, -3]) {
      expect(settingsProblem(edit({ max_tokens: { mode: 'set', value } }))).toBe('Max tokens is a whole number above 0.');
    }
    expect(settingsProblem(edit({ temperature: { mode: 'set', value: -0.1 } }))).toBe('Temperature is 0 or more.');
    expect(settingsProblem(edit({ temperature: { mode: 'set', value: null } }))).toBe('Temperature is 0 or more.');
    expect(settingsProblem(edit({ eval_gate: { mode: 'set', value: '' } }))).toBe('Pick an eval gate.');
    expect(settingsProblem(edit({ max_tokens: { mode: 'set', value: 512 }, eval_gate: { mode: 'clear', value: '' } }))).toBeUndefined();
  });
});

describe('operations: edit settings', () => {
  it('puts Edit settings before Move to group and Rename before Delete, and takes Rename with two rows ticked', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['support.reply', 'agents.plan']);
    const names = within(bar()).getAllByRole('button').map((b) => b.textContent);
    expect(names.indexOf('Edit settings')).toBe(names.indexOf('Move to group') - 1);
    expect(names.indexOf('Rename')).toBe(names.indexOf('Delete') - 1);
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    expect(rename.title).toBe('');
    await user.click(rename);
    const dialog = await screen.findByRole('dialog', { name: 'Rename · 2 operations' });
    expect(within(dialog).getByRole('table', { name: 'New names' })).toBeTruthy();
  });

  it('sets max tokens and temperature on two operations as one change set, and leaves every other setting', async () => {
    const before = sets.size;
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['support.reply', 'agents.plan']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 operations' });
    expect(within(dialog).getByText('Pick a field to set or clear.')).toBeTruthy();
    expect(within(dialog).queryByRole('spinbutton', { name: 'Max tokens' })).toBeNull();
    await user.click(within(within(dialog).getByRole('group', { name: 'Max tokens' })).getByRole('button', { name: 'Set to' }));
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Max tokens' }), '2048');
    await user.click(within(within(dialog).getByRole('group', { name: 'Temperature' })).getByRole('button', { name: 'Set to' }));
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Temperature' }), '0.3');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.reply')).toBeTruthy();
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(list.textContent).toMatch(/max tokens/i);
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    const done = (await screen.findByText(/Changed the settings of 2 operations\./)).closest('[role="status"]') as HTMLElement;
    expect(done.textContent).toContain('One entry in history.');
    expect(sets.size).toBe(before + 1);
    const last = [...sets.values()].at(-1)!;
    expect(last.set.title).toBe('Edit the settings of 2 operations');
    const after = (name: string) => (last.changes.find((c) => c.name === name)!.after as unknown as { settings: Record<string, unknown> }).settings;
    expect(after('support.reply')).toMatchObject({ model: 'large-1', thinking: 'medium', max_tokens: 2048, temperature: 0.3 });
    expect(after('agents.plan')).toMatchObject({ model: 'large-1', vendors: ['fake-c', 'fake-a'], max_tokens: 2048, temperature: 0.3 });
  });

  it("clears one operation's own eval gate with a null in the patch", async () => {
    const { calls, user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['lead.fit']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · lead.fit' });
    await user.click(within(within(dialog).getByRole('group', { name: 'Eval gate' })).getByRole('button', { name: 'Clear' }));
    expect(dialog.textContent).toContain("The operation then takes its group's or the project's eval gate, or off when neither sets one.");
    expect(dialog.textContent).not.toContain('Each one');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText(/Changed the settings of 1 operation\./)).toBeTruthy();
    const applied = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets' && c.query.get('dry_run') !== 'true');
    expect(JSON.parse(applied.at(-1)!.body as string).writes).toEqual([
      expect.objectContaining({ kind: 'operation', name: 'lead.fit', patch: { settings: { eval_gate: null } } }),
    ]);
  });

  it("says what a cleared field falls back to on each of several operations, each field in its own words", async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['support.reply', 'agents.plan']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 operations' });
    await user.click(within(within(dialog).getByRole('group', { name: 'Max tokens' })).getByRole('button', { name: 'Clear' }));
    expect(within(dialog).getByText("Each operation then takes its group's or the project's max tokens, or the model's default when neither sets one."))
      .toBeTruthy();
    await user.click(within(within(dialog).getByRole('group', { name: 'Temperature' })).getByRole('button', { name: 'Clear' }));
    expect(within(dialog).getByText("Each operation then takes its group's or the project's temperature, or the model's default when neither sets one."))
      .toBeTruthy();
  });

  it('picks an eval gate from its three words', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['search.embed']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · search.embed' });
    await user.click(within(within(dialog).getByRole('group', { name: 'Eval gate' })).getByRole('button', { name: 'Set to' }));
    expect(within(dialog).getByText('Pick an eval gate.')).toBeTruthy();
    const gate = within(dialog).getByRole('combobox', { name: 'Eval gate' }) as HTMLSelectElement;
    expect([...gate.options].filter((o) => !o.hidden).map((o) => o.text)).toEqual(['Required', 'Advisory', 'Off']);
    await user.selectOptions(gate, 'advisory');
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(false);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });

  it("says up front that lowering the eval gate needs the admin role, and shows the server's refusal", async () => {
    // The server refuses a non-admin a write that lowers an operation's gate, naming the operation.
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/change-sets',
      reply: (req) => {
        const writes = (JSON.parse(req.body as string) as { writes: { name: string; patch?: { settings?: { eval_gate?: unknown } } }[] }).writes;
        const lowered = writes.find((w) => w.patch?.settings?.eval_gate !== undefined && w.patch.settings.eval_gate !== 'required');
        if (!lowered) return { body: { change_set: null, changes: [], warnings: [] } };
        return { status: 403, body: { error: { code: 'forbidden', message: `this change to operation ${lowered.name} needs the admin role` } } };
      },
    };
    const before = sets.size;
    const { user } = renderWithApp({ routes: [refuse, ...ROUTES], hash: '#/operations' });
    await tick(user, ['support.reply']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · support.reply' });
    expect(dialog.textContent).toContain('Lowering it needs the admin role.');
    await user.click(within(within(dialog).getByRole('group', { name: 'Eval gate' })).getByRole('button', { name: 'Set to' }));
    await user.selectOptions(within(dialog).getByRole('combobox', { name: 'Eval gate' }), 'off');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('this change to operation support.reply needs the admin role');
    expect(within(dialog).queryByRole('list', { name: 'What changes' })).toBeNull();
    expect(sets.size).toBe(before);
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  });
});

describe('operations: rename from the bar', () => {
  it('renames the one ticked operation, and the list shows the new name', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['support.classify']);
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    await user.click(rename);
    const dialog = screen.getByRole('dialog');
    const field = within(dialog).getAllByRole('textbox')[0];
    await user.clear(field);
    await user.type(field, 'support.triage');
    await user.click(within(dialog).getByRole('button', { name: /^Review/ }));
    await user.click(await within(dialog).findByRole('button', { name: /^Apply/ }));
    await waitFor(() => expect(screen.getByRole('link', { name: 'support.triage' })).toBeTruthy());
    expect(screen.queryByRole('link', { name: 'support.classify' })).toBeNull();
  });
});

describe('operations: edit settings, what is left as is', () => {
  const applied = (calls: { method: string; path: string; query: URLSearchParams; body?: unknown }[]) =>
    calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets' && c.query.get('dry_run') !== 'true');
  const mode = (user: UserEvent, dialog: HTMLElement, field: string, m: string) =>
    user.click(within(within(dialog).getByRole('group', { name: field })).getByRole('button', { name: m }));

  it('keeps Review changes off until a field is set or cleared, and writes nothing for a field put back to Leave as is', async () => {
    const { calls, user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await tick(user, ['search.embed', 'search.rerank']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 operations' });
    const review = () => within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    expect(review().disabled).toBe(true);
    await mode(user, dialog, 'Max tokens', 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Max tokens' }), '4096');
    await mode(user, dialog, 'Temperature', 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Temperature' }), '0.7');
    await mode(user, dialog, 'Max tokens', 'Leave as is');
    expect(within(dialog).queryByRole('spinbutton', { name: 'Max tokens' })).toBeNull();
    expect(review().disabled).toBe(false);
    await user.click(review());
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).not.toMatch(/max tokens/i);
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    await screen.findByText(/Changed the settings of 2 operations\./);
    const writes = (JSON.parse(applied(calls).at(-1)!.body as string) as { writes: { name: string; patch: unknown }[] }).writes;
    expect(writes.map((w) => [w.name, w.patch])).toEqual([
      ['search.embed', { settings: { temperature: 0.7 } }],
      ['search.rerank', { settings: { temperature: 0.7 } }],
    ]);
  });

  it('counts in the banner only the operations that changed', async () => {
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    // First search.rerank alone, so that the second edit finds it already as asked.
    await tick(user, ['search.rerank']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    let dialog = screen.getByRole('dialog', { name: 'Edit settings · search.rerank' });
    await mode(user, dialog, 'Temperature', 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Temperature' }), '1.1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    await screen.findByText(/Changed the settings of 1 operation\./);

    await waitFor(() => expect((box('search.rerank') as HTMLInputElement).checked).toBe(false));
    await tick(user, ['search.rerank', 'agents.plan']);
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 operations' });
    await mode(user, dialog, 'Temperature', 'Set to');
    await user.type(within(dialog).getByRole('spinbutton', { name: 'Temperature' }), '1.1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(within(list).queryByText('search.rerank')).toBeNull();
    expect(dialog.textContent).toContain('Already as asked, left as is: search.rerank.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText(/Changed the settings of 1 operation\./)).toBeTruthy();
  });
});
