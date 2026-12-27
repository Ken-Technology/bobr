// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Change model to a model whose only level is none, on the demo's fixtures. A file of its own: it adds off-1 to the
// demo store and changes support.classify, which the other drawer tests read as the demo seeds them.
import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { api, setTransport } from '../../api/client';
import type { ApiObject, OperationSpec } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { thinkingFixtures } from '../../fixtures/thinking';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

// The thinking route answers off-1's one level, none, and every other model as the demo does.
const [levels] = thinkingFixtures();
const offOne: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/thinking/levels',
  reply: (req, m) => (req.query.get('model') === 'off-1'
    ? { body: { models: [{ name: 'off-1', model: 'off-1', levels: ['none'], vendors: [] }] } }
    : levels.reply(req, m)),
};
const ROUTES: FixtureRoute[] = [...changeSetFixtures, offOne, ...fixtures];
const banner = (re: RegExp) => screen.findByText((_, el) => Boolean(el?.classList.contains('set-done-t') && re.test(el.textContent ?? '')));

describe('operations: change model to a model whose only level is none', () => {
  it('says that an operation taking a level from above gets none, and writes it', async () => {
    setTransport(fixtureTransport(ROUTES));
    await api.send('PUT', '/admin/v1/objects/model/off-1', { spec: {
      types: ['chat'], capabilities: { thinking_levels: ['none'] }, route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'fake-a/off-1' }] }],
    } });
    const { user } = renderWithApp({ routes: ROUTES, hash: '#/operations' });
    await screen.findByRole('link', { name: 'support.classify' });
    await user.click(screen.getByRole('checkbox', { name: 'Select support.classify' }));
    await user.click(within(screen.getByRole('group', { name: 'Selected operations' })).getByRole('button', { name: 'Change model' }));
    const dialog = screen.getByRole('dialog', { name: 'Change model · support.classify' });
    const input = within(dialog).getByRole('combobox', { name: 'Model' });
    await user.click(input);
    await user.type(input, 'off-1');
    await user.click(await screen.findByRole('option', { name: /^off-1/ }));
    // support.classify sets no level, and group support sets none: it would take the project defaults' low.
    await waitFor(() => expect(dialog.textContent).toContain(
      'support.classify takes a thinking level from its group or the project, which off-1 cannot take: its level is set to None.'));
    expect(dialog.textContent).not.toContain('which is what its calls get');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await within(dialog).findByRole('list', { name: 'What changes' });
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    expect(await banner(/Changed the model of 1 operation to off-1\./)).toBeTruthy();
    const after = (await api.get<ApiObject>('/admin/v1/objects/operation/support.classify')).spec as unknown as OperationSpec;
    expect(after.settings).toMatchObject({ model: 'off-1', thinking: 'none' });
  });
});
