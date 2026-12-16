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
  it('links the header to the Catalog for a role that may add models', async () => {
    await renderSettled({ routes: [signedInAs('change'), ...registry, ...spend], hash: '#/models' });
    expect(within(header()).getByRole('link', { name: 'Add from the Catalog' }).getAttribute('href')).toBe('#/catalog');
  });

  it('says where models come from when there are none', async () => {
    await renderSettled({ routes: [signedInAs('change'), noModels, ...registry, ...spend], hash: '#/models' });
    expect(screen.getByText('No models yet.')).toBeTruthy();
    expect(screen.getByText('Open a model in the Catalog and pick Add to project.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Add one from the Catalog' }).getAttribute('href')).toBe('#/catalog');
  });

  it('offers the read role no way to add', async () => {
    await renderSettled({ routes: [signedInAs('read'), noModels, ...registry, ...spend], hash: '#/models' });
    expect(screen.getByText('No models yet.')).toBeTruthy();
    expect(screen.queryByText('Open a model in the Catalog and pick Add to project.')).toBeNull();
    expect(screen.queryByRole('link', { name: /from the Catalog/ })).toBeNull();
  });
});
