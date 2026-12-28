// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { EvalRunDetail, RunVerdict } from './evals';
import { fixtures, runs } from './fixtures';
import { runVerdicts } from './fixtures.verdicts';
import { canMakeDefault } from './MakeDefault';

const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const SPEC = {
  group: 'support', type: 'chat', settings: { model: 'small-1' },
  variants: [{ name: 'default', weight: 100 }, { name: 'concise', weight: 0, settings: { model: 'large-1' } }],
};
const OP: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/operation/support.reply',
  reply: () => ({ body: { project: 'demo', kind: 'operation', name: 'support.reply', version: 7, spec: SPEC, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ci' } }),
};
const experiments = (names: string[]): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/experiments',
  reply: () => ({ body: { experiments: names.map((name) => ({ name, version: 1, spec: { operation: 'support.reply', control: 'default', state: 'running' } })) } }),
});
// SETS answers the change set as the server does for one write: no set, the one change.
const SETS: FixtureRoute = {
  method: 'POST', path: '/admin/v1/change-sets',
  reply: (req) => {
    const w = (JSON.parse(req.body ?? '{}') as { writes: { spec: unknown }[] }).writes[0];
    return { body: { change_set: null, unchanged: [], warnings: [], changes: [{
      id: req.query.get('dry_run') === 'true' ? 0 : 41, kind: 'operation', name: 'support.reply', version: 8,
      before: SPEC, after: w.spec, actor: 'ci', at: '2026-12-01T10:05:00Z',
    }] } };
  },
};
// GROUP is the operation's group, which sets the model the operation inherits; the project has no settings object.
const GROUP: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/group/support',
  reply: () => ({ body: { project: 'demo', kind: 'group', name: 'support', version: 3, spec: { settings: { model: 'small-1' } }, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ci' } }),
};
const NO_PROJECT: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/settings/project',
  reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'settings project does not exist' } } }),
};
const at = (role: Role4Key, routes: FixtureRoute[], hash = '#/evals/runs/run-q2') =>
  renderWithApp({ hash, routes: [asKey(role), ...routes, GROUP, NO_PROJECT, ...fixtures] });

// q2 is run-q2 as the run route answers it, with its verdicts.
const q2: EvalRunDetail = { ...runs['run-q2'], verdicts: runVerdicts['run-q2'] };
const LEAD = runVerdicts['run-q2'].find((v) => v.role === 'candidate')!;
const BASE = runVerdicts['run-q2'].find((v) => v.role === 'baseline')!;

describe('make it the default', () => {
  it('reviews the one write, applies it, and says where to undo it', async () => {
    const { calls, user } = at('change', [OP, experiments([]), SETS]);
    const result = await screen.findByRole('region', { name: 'Result' });
    expect(result.textContent).toContain('Every call of support.reply then runs variant:concise. One entry in history, undone with Revert.');
    // The operation is a name, in the text face; the candidate is written as the run wrote it, in the code font.
    expect([...result.querySelectorAll('.rr-go .nm')].map((e) => e.textContent)).toEqual(['support.reply']);
    expect([...result.querySelectorAll('.rr-go .mono')].map((e) => e.textContent)).toEqual(['variant:concise']);
    // the baseline's line has no button, and nothing is read before the drawer opens
    expect(within(result).getAllByRole('button', { name: 'Make it the default' })).toHaveLength(1);
    expect(calls.some((c) => c.path === '/admin/v1/objects/operation/support.reply')).toBe(false);
    await user.click(within(result).getByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    await waitFor(() => expect(drawer.textContent).toContain("Every call of support.reply then runs variant concise: its weight becomes 100 and every other variant's 0."));
    expect(calls.find((c) => c.path === '/admin/v1/experiments')!.query.toString()).toBe('operation=support.reply&state=running');

    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const posts = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect(posts()[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(posts()[0].body ?? '{}')).toEqual({
      title: 'Make variant:concise the default of support.reply',
      writes: [{ kind: 'operation', name: 'support.reply', expected_version: 7,
        spec: { ...SPEC, variants: [{ name: 'default', weight: 0 }, { name: 'concise', weight: 100, settings: { model: 'large-1' } }] } }],
    });
    expect(drawer.textContent).toContain("One entry in the operation's history, undone with Revert on its Changes tab");
    // Signed in with a change key: the dry run says the app checked it, and the write waits for on whose behalf.
    expect(posts()[0].headers['X-Bobr-On-Behalf-Of']).toBe('Checked from the app');
    await user.click(await within(drawer).findByRole('button', { name: 'Make it the default' }));
    expect(posts()).toHaveLength(1);
    await user.type(within(drawer).getByLabelText('On behalf of'), 'OPS-142');

    await user.click(await within(drawer).findByRole('button', { name: 'Make it the default' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(posts()).toHaveLength(2);
    expect(posts()[1].query.get('dry_run')).toBeNull();
    expect(posts()[1].headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
    expect(JSON.parse(posts()[1].body ?? '{}')).toEqual(JSON.parse(posts()[0].body ?? '{}'));
    // A toast says so and stays, with the way to the change; the result holds no line of its own.
    const said = (await screen.findByText('Made variant:concise the default of support.reply.')).closest('.toast') as HTMLElement;
    expect(within(result).queryByRole('status')).toBeNull();
    expect(within(result).queryByRole('button', { name: 'Make it the default' })).toBeNull();
    await user.click(within(said).getByRole('button', { name: 'See the change' }));
    expect(window.location.hash).toBe('#/operations/support.reply/changes');
  });

  it('refuses while an experiment runs on the operation', async () => {
    const { calls, user } = at('change', [OP, experiments(['reply-split']), SETS]);
    await user.click(await screen.findByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    await waitFor(() => expect(drawer.textContent).toContain('support.reply has a running experiment, reply-split'));
    expect(within(drawer).getByRole<HTMLButtonElement>('button', { name: 'Review changes' }).disabled).toBe(true);
    expect(calls.some((c) => c.path === '/admin/v1/change-sets')).toBe(false);
  });

  it('says so when it cannot read the operation, and offers nothing to review', async () => {
    const gone: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/operation/support.reply',
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'operation support.reply not found' } } }),
    };
    const { user } = at('change', [gone, experiments([])]);
    await user.click(await screen.findByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    await waitFor(() => expect(drawer.textContent).toContain('Could not read support.reply: operation support.reply not found.'));
    expect(within(drawer).getByRole<HTMLButtonElement>('button', { name: 'Review changes' }).disabled).toBe(true);
  });

  it('says a write that landed since the drawer read the operation refused, and keeps the button', async () => {
    const landed: FixtureRoute = {
      method: 'POST', path: '/admin/v1/change-sets',
      reply: (req) => (req.query.get('dry_run') === 'true'
        ? SETS.reply(req, null)
        : { status: 409, body: { error: { code: 'conflict', message: 'operation support.reply is at version 8; the write expected version 7' } } }),
    };
    const { user } = at('change', [OP, experiments([]), landed]);
    const result = await screen.findByRole('region', { name: 'Result' });
    await user.click(within(result).getByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · variant:concise' });
    await waitFor(() => expect(within(drawer).getByRole<HTMLButtonElement>('button', { name: 'Review changes' }).disabled).toBe(false));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.type(await within(drawer).findByLabelText('On behalf of'), 'OPS-142');
    await user.click(await within(drawer).findByRole('button', { name: 'Make it the default' }));
    expect((await within(drawer).findByRole('alert')).textContent).toContain(
      'operation support.reply is at version 8; the write expected version 7. Someone changed it after this page read it.');
    expect(screen.queryByText(/^Made variant:concise the default/)).toBeNull();
    expect(screen.getByRole('dialog')).toBe(drawer);
    expect(within(result).queryByRole('status')).toBeNull();
  });

  it('draws no button on an import, which has no suite, and reads nothing for it', async () => {
    const { calls } = at('change', [OP, experiments([])], '#/evals/runs/run-imp-1');
    await screen.findByRole('region', { name: 'Result' });
    expect(screen.queryByRole('button', { name: 'Make it the default' })).toBeNull();
    expect(calls.some((c) => c.path.startsWith('/admin/v1/objects/operation/') || c.path === '/admin/v1/experiments')).toBe(false);
  });

  it('draws no button for the role read', async () => {
    at('read', [OP, experiments([])]);
    await screen.findByRole('region', { name: 'Result' });
    expect(screen.queryByRole('button', { name: 'Make it the default' })).toBeNull();
  });

  it('draws no button on an undecided run', async () => {
    at('change', [OP, experiments([])], '#/evals/runs/run-pair-1');
    await screen.findByRole('region', { name: 'Result' });
    expect(screen.queryByRole('button', { name: 'Make it the default' })).toBeNull();
  });

  it("draws a small button at the end of another passed candidate's line, which lays its settings over the operation's", async () => {
    const second: RunVerdict = { ...LEAD, candidate: 'model:small-2', sentence: 'model:small-2 passed: as good as variant:default.' };
    const run: EvalRunDetail = {
      ...q2, candidates: [...q2.candidates, { kind: 'settings', raw: 'model:small-2', override: { model: 'small-2' } }],
      verdicts: [BASE, LEAD, second],
    };
    const { calls, user } = at('change', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q2', reply: () => ({ body: run }) }, OP, experiments([]), SETS]);
    const result = await screen.findByRole('region', { name: 'Result' });
    expect(within(result).getAllByRole('button', { name: 'Make it the default' })).toHaveLength(2);
    const line = [...result.querySelectorAll<HTMLElement>('.rr-others > li')].find((li) => li.textContent?.includes('model:small-2'))!;
    const small = within(line).getByRole('button', { name: 'Make it the default' });
    expect(small.className).toContain('xs');
    expect(line.textContent).not.toContain('One entry in history');

    await user.click(small);
    const drawer = await screen.findByRole('dialog', { name: 'Make it the default · model:small-2' });
    await waitFor(() => expect(drawer.textContent).toContain("Every call of support.reply then runs model:small-2: the operation's model becomes the candidate's."));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Make it the default' });
    const post = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets')!;
    expect(post.query.get('dry_run')).toBe('true');
    expect(JSON.parse(post.body ?? '{}')).toEqual({
      title: 'Make model:small-2 the default of support.reply',
      writes: [{ kind: 'operation', name: 'support.reply', expected_version: 7, spec: { ...SPEC, settings: { model: 'small-2' } } }],
    });
  });

  it("reads the group's model, so a candidate of the model in force keeps the operation's vendors", async () => {
    const own = { group: 'support', type: 'chat', settings: { vendors: ['fake-b'] } };
    const op: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/operation/support.reply',
      reply: () => ({ body: { project: 'demo', kind: 'operation', name: 'support.reply', version: 7, spec: own, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ci' } }),
    };
    const raw = 'model:small-1,temperature:0';
    const second: RunVerdict = { ...LEAD, candidate: raw, sentence: `${raw} passed: as good as variant:default.` };
    const run: EvalRunDetail = {
      ...q2, candidates: [...q2.candidates, { kind: 'settings', raw, override: { model: 'small-1', temperature: 0 } }], verdicts: [BASE, LEAD, second],
    };
    const { calls, user } = at('change', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q2', reply: () => ({ body: run }) }, op, experiments([]), SETS]);
    const result = await screen.findByRole('region', { name: 'Result' });
    const line = [...result.querySelectorAll<HTMLElement>('.rr-others > li')].find((li) => li.textContent?.includes(raw))!;
    await user.click(within(line).getByRole('button', { name: 'Make it the default' }));
    const drawer = await screen.findByRole('dialog', { name: `Make it the default · ${raw}` });
    await waitFor(() => expect(within(drawer).getByRole<HTMLButtonElement>('button', { name: 'Review changes' }).disabled).toBe(false));
    expect(calls.some((c) => c.path === '/admin/v1/objects/group/support')).toBe(true);
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Make it the default' });
    const post = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets')!;
    expect((JSON.parse(post.body ?? '{}') as { writes: { spec: { settings: unknown } }[] }).writes[0].spec.settings)
      .toEqual({ vendors: ['fake-b'], model: 'small-1', temperature: 0 });
  });
});

describe('canMakeDefault', () => {
  const settingsRun = (c: EvalRunDetail['candidates'][number]): EvalRunDetail => ({ ...q2, candidates: [q2.candidates[0], c] });
  const as = (v: RunVerdict, candidate: string): RunVerdict => ({ ...v, candidate });

  it('is a passed candidate of a run or a rescore of a suite on an operation', () => {
    expect(canMakeDefault(q2, LEAD)).toBe(true);
    expect(canMakeDefault({ ...q2, kind: 'rescore' }, LEAD)).toBe(true);
  });

  it('is never the baseline, a failed or undecided candidate, or another kind of run', () => {
    expect(canMakeDefault(q2, BASE)).toBe(false);
    expect(canMakeDefault(q2, { ...BASE, result: 'passed' })).toBe(false);
    expect(canMakeDefault(q2, { ...LEAD, result: 'failed' })).toBe(false);
    expect(canMakeDefault(q2, { ...LEAD, result: 'undecided' })).toBe(false);
    for (const kind of ['import', 'calibration', 'backfill', 'online'] as const) expect(canMakeDefault({ ...q2, kind }, LEAD), kind).toBe(false);
  });

  it('needs a suite that names an operation', () => {
    expect(canMakeDefault({ ...q2, specs: { suite: null } }, LEAD)).toBe(false);
    expect(canMakeDefault({ ...q2, specs: { suite: { ...q2.specs!.suite!, operation: '' } } }, LEAD)).toBe(false);
  });

  it('needs a candidate kind with a default to write', () => {
    expect(canMakeDefault(settingsRun({ kind: 'settings', raw: 'model:small-2', override: { model: 'small-2' } }), as(LEAD, 'model:small-2'))).toBe(true);
    expect(canMakeDefault(settingsRun({ kind: 'settings', raw: 'settings:t.json', file: 't.json', override: null }), as(LEAD, 'settings:t.json'))).toBe(false);
    expect(canMakeDefault(settingsRun({ kind: 'stable', raw: 'stable' }), as(LEAD, 'stable'))).toBe(false);
    expect(canMakeDefault(q2, as(LEAD, 'variant:gone'))).toBe(false);
  });
});
