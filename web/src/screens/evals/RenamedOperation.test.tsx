// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { EvalRunDetail } from './evals';
import { calibrationRoute, fixtures, runs } from './fixtures';
import { runTested } from './fixtures.tested';
import { runVerdicts } from './fixtures.verdicts';

// run-q2 ran on support.reply, since renamed support.answer: the run keeps its name, operation_now says the new one.
const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const answer = (method: string, path: string, body: unknown): FixtureRoute => ({ method, path, reply: () => ({ body }) });
const q2: EvalRunDetail = { ...runs['run-q2'], verdicts: runVerdicts['run-q2'], tested: { ...runTested['run-q2'], operation_now: 'support.answer' } };
const RUN = answer('GET', '/admin/v1/eval/runs/run-q2', q2);
const SPEC = {
  group: 'support', type: 'chat', settings: { model: 'small-1' },
  variants: [{ name: 'default', weight: 100 }, { name: 'concise', weight: 0, settings: { model: 'large-1' } }],
};
const obj = (kind: string, name: string, spec: unknown) => ({ project: 'demo', kind, name, version: 7, spec, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ci' });
// The operation answers under its new name only; the group and project reads are there for a drawer that reads them.
const OP = answer('GET', '/admin/v1/objects/operation/support.answer', obj('operation', 'support.answer', SPEC));
const OLD: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/operation/support.reply',
  reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'operation support.reply does not exist: it was renamed to support.answer' } } }),
};
const ABOVE = [answer('GET', '/admin/v1/objects/group/support', obj('group', 'support', {})), answer('GET', '/admin/v1/objects/settings/project', obj('settings', 'project', {}))];
const experiments = (names: string[]): FixtureRoute => answer('GET', '/admin/v1/experiments', {
  experiments: names.map((name) => ({ name, version: 1, spec: { operation: 'support.answer', control: 'default', state: 'running' } })),
});
const ds = (name: string, more: object) => ({ name, kind: 'cases', created_at: '2026-11-01T09:00:00Z', cases: 10, dev: 8, holdout: 2, ...more });
const DATASETS = answer('GET', '/admin/v1/eval/datasets', { datasets: [
  ds('support-gold', { operation: 'support.answer' }), ds('answers', { operation: 'support.answer' }), ds('old', { operation: 'support.reply' }), ds('scratch', {}),
] });
const at = (routes: FixtureRoute[]) => renderWithApp({ hash: '#/evals/runs/run-q2', routes: [asKey('change'), RUN, ...routes, ...fixtures, calibrationRoute] });

describe('a run of a renamed operation', () => {
  it('makes the default of the operation under its name now', async () => {
    const { calls, user } = at([OP, OLD, ...ABOVE, experiments([])]);
    const result = await screen.findByRole('region', { name: 'Result' });
    expect(result.textContent).toContain('Every call of support.answer then runs variant:concise.');
    await user.click(within(result).getByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    await waitFor(() => expect(drawer.textContent).toContain("Every call of support.answer then runs variant concise: its weight becomes 100 and every other variant's 0."));
    expect(calls.find((c) => c.path === '/admin/v1/experiments')!.query.toString()).toBe('operation=support.answer&state=running');
    expect(calls.some((c) => c.path === '/admin/v1/objects/operation/support.reply')).toBe(false);
    // No experiment holds it back, so the drawer links none.
    expect(within(drawer).queryByRole('link', { name: /^Open experiment/ })).toBeNull();
  });

  it('links the running experiment that holds it back', async () => {
    const { user } = at([OP, ...ABOVE, experiments(['reply-split'])]);
    await user.click(await screen.findByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    const link = await within(drawer).findByRole('link', { name: 'Open experiment reply-split' });
    expect(link.getAttribute('href')).toBe('#/experiments/reply-split');
  });

  it('offers the datasets of the operation under its name now', async () => {
    const { user } = at([DATASETS]);
    for (const id of ['c01', 'c02']) await user.click(await screen.findByRole('checkbox', { name: `Select case ${id}` }));
    await user.click(within(screen.getByRole('group', { name: 'Selected cases' })).getByRole('button', { name: 'Add to a dataset' }));
    const panel = await screen.findByRole('dialog', { name: 'Add to a dataset · 2 cases' });
    const pick = await within(panel).findByLabelText<HTMLSelectElement>('Dataset');
    expect([...pick.options].map((o) => o.value).filter(Boolean)).toEqual(['answers', 'scratch']);
  });
});
