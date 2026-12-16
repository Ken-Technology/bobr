// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import type { EvalRun } from './evals';
import { fixtures, runs } from './fixtures';
import { type EvalRunPreview, previewLines } from './StartRun';

const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
// OPERATION is support-quality's operation with two variants, so the variant select has a choice.
const OPERATION: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/objects/operation/support.reply',
  reply: () => ({
    body: {
      project: 'demo', kind: 'operation', name: 'support.reply', version: 3, updated_at: '2026-01-01T00:00:00Z', updated_by: 'ana@example.com',
      spec: { group: 'support', type: 'chat', variants: [{ name: 'default' }, { name: 'concise', settings: { model: 'large-1' } }] },
    },
  }),
};
const at = (hash: string, role: Role4Key = 'change', routes: FixtureRoute[] = []) =>
  renderWithApp({ hash, routes: [asKey(role), OPERATION, ...routes, ...fixtures] });
const starts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/runs');
const button = (root: HTMLElement, name: string) => within(root).getByRole('button', { name }) as HTMLButtonElement;

// pvOf is a preview of run-q3's two candidates on 40 cases, with what over changes.
const pvOf = (over: { cases?: number; items?: number; run?: Partial<EvalRun> } = {}): EvalRunPreview => ({
  run: { ...runs['run-q3'], id: '', repeats: 1, cap_usd: 5, status: 'running', ...over.run },
  tested: { split: 'all', cases: over.cases ?? 40, repeats: 1, item_pass: 0.5, checks: [], sides: [] },
  items: over.items ?? 80,
});

// openOnQuality opens Start a run with Run again on run-q2, a finished run of support-quality, and picks the
// variant concise as its one candidate.
async function openOnQuality(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Run again' }));
  const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
  await within(dialog).findByRole('option', { name: 'concise · large-1' });
  await user.selectOptions(within(dialog).getByLabelText('Variant'), 'concise');
  return dialog;
}

describe('previewLines', () => {
  it('counts the answers the run makes and says its cap', () => {
    expect(previewLines(pvOf())).toEqual(['40 cases, 2 candidates: 80 answers to make and score.', 'It stops when it has spent $5.00.']);
  });

  it('says how many times each case runs when it runs more than once', () => {
    expect(previewLines(pvOf({ items: 240, run: { repeats: 3 } }))[0]).toBe('40 cases, 2 candidates, 3 times each: 240 answers to make and score.');
  });

  it('says one case, one candidate and one answer in the singular', () => {
    const one = pvOf({ cases: 1, items: 1, run: { candidates: [{ kind: 'stable', raw: 'stable' }] } });
    expect(previewLines(one)[0]).toBe('1 case, 1 candidate: 1 answer to make and score.');
  });

  it('says when there is nothing to run', () => {
    expect(previewLines(pvOf({ cases: 0, items: 0 }))[0]).toBe('Nothing to run: the dataset has no case on this split.');
  });

  it('says a run starts paused when today\'s test spend has reached the daily cap', () => {
    const paused = pvOf({ run: { status: 'paused', stop_reason: 'daily_cap', resume_at: '2026-01-02T00:00:00Z' } });
    expect(previewLines(paused)[2]).toBe("It starts paused until Jan 2, 00:00 UTC: today's test spend has reached the project's daily cap.");
  });
});

describe('Start a run', () => {
  it('previews first: the form with dry_run, then what will be tested, and only then Start run', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    expectFormFirst(document.body);
    expect(within(dialog).getByText('support-quality')).toBeTruthy();
    expect(button(dialog, 'Start run').disabled).toBe(true);

    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    const [pv] = starts(calls);
    expect(pv.query.get('dry_run')).toBe('true');
    expect(JSON.parse(pv.body!)).toEqual({ kind: 'run', suite: 'support-quality', candidates: ['variant:concise'], baseline: 'stable' });
    expect(within(dialog).getByText('40 cases, 2 candidates: 80 answers to make and score.')).toBeTruthy();
    expect(within(dialog).getByText('It stops when it has spent $5.00.')).toBeTruthy();
    expect(button(dialog, 'Start run').disabled).toBe(false);
  });

  it('starts the same body without dry_run and opens the new run', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    await user.click(button(dialog, 'Start run'));
    await waitFor(() => expect(location.hash).toBe('#/evals/runs/run-q3'));
    const [preview, start] = starts(calls);
    expect(start.query.has('dry_run')).toBe(false);
    expect(start.body).toBe(preview.body);
  });

  it('clears the preview when a field changes, and Start run waits for a new one', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');

    await user.click(within(within(dialog).getByRole('group', { name: 'Which cases' })).getByRole('button', { name: /^Dev/ }));
    expect(within(dialog).queryByText('What will be tested')).toBeNull();
    expect(button(dialog, 'Start run').disabled).toBe(true);

    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('34 cases, 2 candidates: 68 answers to make and score.');
    expect(JSON.parse(starts(calls)[1].body!).split).toBe('dev');
    expect(button(dialog, 'Start run').disabled).toBe(false);
  });

  it('drops a preview that comes back after a field changed', async () => {
    let answer: (() => void) | undefined;
    const held: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs', reply: () => new Promise((done) => {
        answer = () => done({ body: pvOf() });
      }),
    };
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [held]);
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    await waitFor(() => expect(answer).toBeDefined());
    await user.click(within(within(dialog).getByRole('group', { name: 'Which cases' })).getByRole('button', { name: /^Dev/ }));
    answer!();
    await within(dialog).findByRole('button', { name: 'Preview' });
    expect(starts(calls)).toHaveLength(1);
    expect(within(dialog).queryByText('What will be tested')).toBeNull();
    expect(button(dialog, 'Start run').disabled).toBe(true);
  });

  it('marks what is missing and sends nothing', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    await user.click(await screen.findByRole('button', { name: 'Run again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Pick a variant.')).toBeTruthy();
    expect(starts(calls)).toHaveLength(0);
  });

  it("shows the server's refusal in the dialog", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'suite support-quality has no cases on split holdout' } } }),
    };
    const { user } = at('#/evals/runs/run-q2', 'change', [refuse]);
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('suite support-quality has no cases on split holdout');
    expect(button(dialog, 'Start run').disabled).toBe(true);
  });

  it('keeps Start run off when the preview has nothing to run', async () => {
    const empty: FixtureRoute = { method: 'POST', path: '/admin/v1/eval/runs', reply: () => ({ body: pvOf({ cases: 0, items: 0 }) }) };
    const { user } = at('#/evals/runs/run-q2', 'change', [empty]);
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('Nothing to run: the dataset has no case on this split.');
    expect(button(dialog, 'Start run').disabled).toBe(true);
  });
});

describe('Start a run on the Suites tab', () => {
  it('is drawn on each suite for the role change and opens on that suite', async () => {
    const { user } = at('#/suites');
    const row = (await screen.findAllByText('support-smoke'))[0].closest('tr') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(within(dialog).getByText('support-smoke')).toBeTruthy();
    // A click in the dialog stays in the dialog: the row under it does not open.
    await user.click(within(dialog).getByText(/^Runs every case/));
    expect(location.hash).toBe('#/suites');
  });

  it('is not drawn for the role read', async () => {
    at('#/suites', 'read');
    await screen.findAllByText('support-smoke');
    expect(screen.queryAllByRole('button', { name: 'Start a run' })).toHaveLength(0);
  });
});

// The Runs tab's header draws Start a run with no suite.
describe('Start a run on the Runs tab', () => {
  it('opens on the suite to pick, and Preview asks for one first', async () => {
    const { calls, user } = at('#/evals');
    await user.click(await screen.findByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(within(dialog).getByLabelText('Suite')).toBeTruthy();
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Pick a suite.')).toBeTruthy();
    expect(starts(calls)).toHaveLength(0);
  });
});
