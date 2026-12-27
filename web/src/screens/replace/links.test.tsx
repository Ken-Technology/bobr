// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import type { ApiObject } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { renderSettled } from '../../test/render';
import { fixtures as registry } from '../registry/fixtures';
import { modelActions } from '../registry/ModelsBulk';
import type { Registry } from '../registry/registry';
import { ReplaceButton, replaceAction } from './links';

const model = (name: string) => ({ project: 'demo', kind: 'model', name, version: 4, spec: {}, updated_at: '2026-12-15T10:00:00Z', updated_by: 'ana@example.com' }) as unknown as ApiObject;

describe('ways into Replace', () => {
  it('links to the Replace page from a model', () => {
    render(<ReplaceButton from={['large-1']} primary />);
    const a = screen.getByRole('link', { name: 'Replace everywhere' });
    expect(a.getAttribute('href')).toBe('#/replace?from=large-1');
    expect(a.className).toContain('pri');
  });

  it('puts Replace with... first in the Models bar, and opens the page on the ticked models', () => {
    const r = { operations: [], models: [], vendors: [], groups: [], overrides: [], families: [], loading: false, reload: () => undefined } as Registry;
    expect(modelActions(r)[0]).toBe(replaceAction);
    expect(replaceAction.label).toBe('Replace with...');
    const onClose = vi.fn();
    const Drawer = replaceAction.Drawer;
    render(<Drawer picked={[model('small-1'), model('small-2')]} onClose={onClose} onApplied={vi.fn()} />);
    expect(location.hash).toBe('#/replace?from=small-1,small-2');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('shows Replace everywhere as one link, on the Used by card that lists the places it moves; the header has it in More', async () => {
    const { user } = await renderSettled({ hash: '#/models/large-1', routes: [...changeSetFixtures, ...registry] });
    const links = await screen.findAllByRole('link', { name: 'Replace everywhere' });
    expect(links.map((a) => [a.getAttribute('href'), a.className])).toEqual([['#/replace?from=large-1', 'btn out xs']]);
    expect(links[0].closest('.card')?.querySelector('h2, h3')?.textContent).toBe('Used by');
    await user.click(screen.getByRole('button', { name: 'More for model large-1' }));
    expect(screen.getByRole('menuitem', { name: 'Replace everywhere' })).toBeTruthy();
  });

  it('offers no Replace everywhere to a caller who cannot change models', async () => {
    const readOnly = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    await renderSettled({ hash: '#/models/large-1', routes: [readOnly, ...changeSetFixtures, ...registry] });
    expect(await screen.findByText(/name this model/)).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Replace everywhere' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'More for model large-1' })).toBeNull();
  });

  it('goes from a ticked row on Models to the Replace page', async () => {
    const { user } = await renderSettled({ hash: '#/models', routes: [...changeSetFixtures, ...registry] });
    await user.click(await screen.findByRole('checkbox', { name: 'Select small-1' }));
    await user.click(screen.getByRole('button', { name: 'Replace with...' }));
    await waitFor(() => expect(location.hash).toBe('#/replace?from=small-1'));
    expect(await screen.findByRole('heading', { name: 'Replace small-1' })).toBeTruthy();
  });
});
