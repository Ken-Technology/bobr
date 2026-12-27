// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
// noModels answers the model list with none, ahead of the registry fixtures.
const noModels: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/model', reply: () => ({ body: [] }) };
const header = () => document.querySelector('header.hdr') as HTMLElement;

describe('adding a model from the Models list', () => {
  it('has one filled button, last in the header, that goes where a model is added: the Catalog', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...registry, ...spend], hash: '#/models' });
    const add = within(header()).getByRole('link', { name: 'Add a model' });
    expect([add.getAttribute('href'), add.className]).toEqual(['#/catalog', 'btn pri sm']);
    // A plus before its words, as every create button of the app has.
    expect(add.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(header().querySelector('.acts')!.lastElementChild).toBe(add);
    // The screen (the header included) is drawn inside div.rg: it holds one filled button.
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([add]);
  });

  it('says where models come from when there are none, with the one filled button in the empty state and none in the header', async () => {
    await renderSettled({ routes: [signedInAs('change'), noModels, ...registry, ...spend], hash: '#/models' });
    const empty = screen.getByText('No models yet').closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('Open a model in the Catalog and pick Add to project.');
    // As the Traces list does it: the empty state holds the filled button, with its plus, and the header does not
    // repeat it. It comes back to the header with the first model.
    const add = within(empty).getByRole('link', { name: 'Add a model' });
    expect([add.getAttribute('href'), add.className]).toEqual(['#/catalog', 'btn pri']);
    expect(add.firstElementChild?.tagName.toLowerCase()).toBe('svg');
    expect(within(header()).queryByRole('link', { name: 'Add a model' })).toBeNull();
    expect([...document.querySelectorAll('.rg .btn.pri')]).toEqual([add]);
    // The toolbar stays over an empty project: the list is the same list.
    const tb = screen.getByRole('toolbar', { name: 'Models' });
    expect(within(tb).getByRole('textbox', { name: 'Search models' })).toBeTruthy();
    // The type switch would hold All alone, which picks nothing, so it is not drawn.
    expect(screen.queryByRole('group', { name: 'Types' })).toBeNull();
  });

  it('says the same under a filtered address: with no model there is nothing to match', async () => {
    await renderSettled({ routes: [signedInAs('change'), noModels, ...registry, ...spend], hash: '#/models?type=chat' });
    expect(screen.getByText('No models yet')).toBeTruthy();
    expect(screen.queryByText('No models match')).toBeNull();
    expect(within(screen.getByText('No models yet').closest('.empty') as HTMLElement).getByRole('link', { name: 'Add a model' }).className).toBe('btn pri');
    expect(within(header()).queryByRole('link', { name: 'Add a model' })).toBeNull();
  });

  it('keeps Add a model in the header while a filter matches none of the models there are', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...registry, ...spend], hash: '#/models?q=nothing-like-it' });
    expect(screen.getByText('No models match')).toBeTruthy();
    expect(within(header()).getByRole('link', { name: 'Add a model' }).className).toBe('btn pri sm');
  });

  it('tells the read role who may add, and offers it no button', async () => {
    await renderSettled({ routes: [signedInAs('read'), noModels, ...registry, ...spend], hash: '#/models' });
    const empty = screen.getByText('No models yet').closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-b')?.textContent).toBe('A person with the change role adds models from the Catalog.');
    expect(screen.queryByText('Open a model in the Catalog and pick Add to project.')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Add a model' })).toBeNull();
    expect(empty.querySelector('.empty-a')).toBeNull();
  });
});
