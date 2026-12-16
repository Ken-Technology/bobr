// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures } from './fixtures';

const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const at = (hash: string, role: Role4Key = 'change', routes: FixtureRoute[] = []) =>
  renderWithApp({ hash, routes: [asKey(role), ...routes, ...fixtures] });

describe('a run: stop', () => {
  it('stops a running run after a confirm, then reads it again', async () => {
    const { calls, user } = at('#/evals/runs/run-q3');
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const confirm = await screen.findByRole('dialog', { name: 'Stop run run-q3?' });
    expect(within(confirm).getByText('The run ends now. The answers and scores it has are kept, and its summary covers them.')).toBeTruthy();
    const reads = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/eval/runs/run-q3').length;
    const before = reads();

    await user.click(within(confirm).getByRole('button', { name: 'Stop run' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/runs/run-q3/stop')).toHaveLength(1);
    await waitFor(() => expect(reads()).toBeGreaterThan(before));
  });

  it("shows the server's refusal in the confirm", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs/run-q3/stop',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'run run-q3 is already stopped' } } }),
    };
    const { user } = at('#/evals/runs/run-q3', 'change', [refuse]);
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const confirm = await screen.findByRole('dialog', { name: 'Stop run run-q3?' });
    await user.click(within(confirm).getByRole('button', { name: 'Stop run' }));
    expect((await within(confirm).findByRole('alert')).textContent).toBe('run run-q3 is already stopped');
  });
});

describe('a run: run again', () => {
  it('opens Start a run on a finished run of a suite, with that suite', async () => {
    const { user } = at('#/evals/runs/run-q2');
    await user.click(await screen.findByRole('button', { name: 'Run again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(within(dialog).getByText('support-quality')).toBeTruthy();
    expect(within(dialog).queryByLabelText('Suite')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
  });

  it('offers Stop and no Run again on a running run', async () => {
    at('#/evals/runs/run-q3');
    await screen.findByRole('button', { name: 'Stop' });
    expect(screen.queryByRole('button', { name: 'Run again' })).toBeNull();
  });

  it('offers neither on an imported run, which has no suite', async () => {
    at('#/evals/runs/run-imp-1');
    await screen.findAllByText('run-imp-1');
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Run again' })).toBeNull();
  });

  it('draws no Stop for the role read', async () => {
    at('#/evals/runs/run-q3', 'read');
    await screen.findAllByText('run-q3');
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
  });

  it('draws no Run again for the role read', async () => {
    at('#/evals/runs/run-q2', 'read');
    await screen.findAllByText('run-q2');
    expect(screen.queryByRole('button', { name: 'Run again' })).toBeNull();
  });
});
