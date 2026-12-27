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
// MODELS is the model list the Model picker offers.
const MODELS: FixtureRoute = {
  method: 'GET',
  path: '/admin/v1/objects/model',
  reply: () => ({
    body: ['large-1', 'small-1'].map((name, i) => ({
      project: 'demo', kind: 'model', name, version: i + 1, updated_at: '2026-01-01T00:00:00Z', updated_by: 'ana@example.com', spec: { types: ['chat'] },
    })),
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

  it("says the server's notes as sentences, after the counts", () => {
    const notes = ['this run is on the all split, and the result reads the holdout split: the run will read undecided'];
    expect(previewLines({ ...pvOf(), notes }).at(-1)).toBe('This run is on the all split, and the result reads the holdout split: the run will read undecided.');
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
    expect(within(dialog).getByText('34 cases, 2 candidates: 68 answers to make and score.')).toBeTruthy();
    expect(within(dialog).getByText('It stops when it has spent $5.00.')).toBeTruthy();
    expect(button(dialog, 'Start run').disabled).toBe(false);
  });

  it('starts the same body without dry_run and opens the new run', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    await user.click(button(dialog, 'Start run'));
    await waitFor(() => expect(location.hash).toMatch(/^#\/evals\/runs\/run-new-\d+$/));
    // The new run's page says so, by the run's id.
    const said = await screen.findByText(/^Started the run run-new-\d+\.$/);
    expect(said.closest('.toast')).toBeTruthy();
    expect(said.textContent).toBe(`Started the run ${location.hash.split('/').pop()}.`);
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

  // support-quality's gate reads dev: the form opens there and leaves the split to the server, which picks the same.
  it("opens on the split the suite's result reads and sends none", async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    const split = within(dialog).getByRole('group', { name: 'Which cases' });
    expect(within(split).getByRole('button', { name: /^Dev/ }).getAttribute('aria-pressed')).toBe('true');
    expect(within(dialog).getByText('Tune on dev. Held out gives the honest score.')).toBeTruthy();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!)).not.toHaveProperty('split');
    expect(within(dialog).queryByText(/the run will read undecided/)).toBeNull();
  });

  it('says a run on another split will read undecided, and the preview says it too', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(within(within(dialog).getByRole('group', { name: 'Which cases' })).getByRole('button', { name: /^All/ }));
    const line = 'This run is on the all split, and the result reads the dev split: the run will read undecided.';
    expect(within(dialog).getByText(line, { selector: '.field-hint' })).toBeTruthy();
    await user.click(button(dialog, 'Preview'));
    const pv = within(dialog).getByRole('region', { name: 'Preview' });
    expect(await within(pv).findByText(line)).toBeTruthy();
    expect(JSON.parse(starts(calls)[0].body!).split).toBe('all');
  });

  // support-gold has 6 held-out cases and support-quality's gate needs 20: the demo's preview says so, as the server's does.
  it('says a run on too few cases will read undecided', async () => {
    const { user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(within(within(dialog).getByRole('group', { name: 'Which cases' })).getByRole('button', { name: /^Held out/ }));
    await user.click(button(dialog, 'Preview'));
    const pv = within(dialog).getByRole('region', { name: 'Preview' });
    expect(await within(pv).findByText('This run scores 6 cases, fewer than the 20 its gate needs (min_n): the run will read undecided.')).toBeTruthy();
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
  it("is in each suite's menu for the role change and opens on that suite", async () => {
    const { user } = at('#/suites');
    const row = (await screen.findAllByText('support-smoke'))[0].closest('tr') as HTMLElement;
    await user.click(within(row).getByRole('button', { name: 'More for suite support-smoke' }));
    await user.click(screen.getByRole('menuitem', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(within(dialog).getByText('support-smoke')).toBeTruthy();
    // support-smoke sets no gate: its result reads the held-out cases, so the form opens on them.
    const split = within(dialog).getByRole('group', { name: 'Which cases' });
    expect(within(split).getByRole('button', { name: /^Held out/ }).getAttribute('aria-pressed')).toBe('true');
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

describe('Start a run: what the form sends', () => {
  const PREVIEW: FixtureRoute = { method: 'POST', path: '/admin/v1/eval/runs', reply: () => ({ body: pvOf() }) };

  it('sends a model candidate with its thinking level, and with none when it is not set', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [MODELS]);
    await user.click(await screen.findByRole('button', { name: 'Run again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    const row = within(dialog).getByRole('group', { name: 'Candidate 1' });
    await user.selectOptions(within(row).getByLabelText('Kind'), 'model');
    const model = within(row).getByRole('combobox', { name: 'Model' });
    await user.click(model);
    await user.type(model, 'large-1');
    await user.keyboard('{Enter}');
    expect(await within(row).findByText('model:large-1')).toBeTruthy();
    expect(row.querySelector('.srun-sent')!.textContent).toBe('The run names it model:large-1.');
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!).candidates).toEqual(['model:large-1']);

    await user.selectOptions(within(row).getByLabelText('Thinking'), 'high');
    expect(within(dialog).queryByText('What will be tested')).toBeNull();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[1].body!)).toEqual({
      kind: 'run', suite: 'support-quality', candidates: ['model:large-1,thinking=high'], baseline: 'stable',
    });
  });

  it('runs a trace suite on its recorded traces only, with no baseline', async () => {
    const traceSuite = {
      project: 'demo', kind: 'suite', name: 'support-traces', version: 9, updated_at: '2026-01-01T00:00:00Z', updated_by: 'ana@example.com',
      spec: { subject: 'trace', dataset: 'support-trace-set', scorers: [{ name: 'format', type: 'regex', pattern: '^GOOD' }] },
    };
    const SUITES: FixtureRoute = { method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: [traceSuite] }) };
    const { calls, user } = at('#/evals', 'change', [SUITES, PREVIEW]);
    await user.click(await screen.findByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    const suite = within(dialog).getByRole('combobox', { name: 'Suite' });
    await user.click(suite);
    await user.type(suite, 'support-traces');
    await user.keyboard('{Enter}');
    expect(await within(dialog).findByText('recorded')).toBeTruthy();
    expect(within(dialog).queryByRole('group', { name: 'Compare with' })).toBeNull();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!)).toEqual({ kind: 'run', suite: 'support-traces', candidates: ['recorded'] });
  });

  it('opens in a sheet, the form in sections and the preview under them', async () => {
    const { user } = at('#/evals');
    await user.click(await screen.findByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(dialog.classList.contains('sht')).toBe(true);
    // Drawn in the body, so a table cell's styles do not reach it from a suite's row.
    expect(dialog.closest('.ev-page')).toBeNull();
    expect(['The suite', 'What to test', 'Compare with', 'Cases and limits'].every((t) => within(dialog).getByRole('region', { name: t }))).toBe(true);
    expect(within(dialog).getByRole('button', { name: 'Close' })).toBeTruthy();
    // The first field has the focus, not a term of a section's hint.
    await waitFor(() => expect(document.activeElement).toBe(within(dialog).getByLabelText('Suite')));
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Pick a suite.')).toBeTruthy();
    expect(screen.queryByText(/^Started the run /)).toBeNull();
  });

  it('closes on Cancel and sends nothing', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    const dialog = await openOnQuality(user);
    await user.click(button(dialog, 'Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(starts(calls)).toHaveLength(0);
    expect(location.hash).toBe('#/evals/runs/run-q2');
  });

  it('is not drawn in the Runs tab header for the role read, which keeps Verdict drift', async () => {
    at('#/evals', 'read');
    await screen.findByRole('link', { name: 'Verdict drift' });
    expect(screen.queryByRole('button', { name: 'Start a run' })).toBeNull();
  });
});

describe('Start a run: dataset, seed and a model options', () => {
  const ds = (name: string, more: object) => ({ name, kind: 'cases', created_at: '2026-11-01T09:00:00Z', cases: 10, dev: 8, holdout: 2, ...more });
  const DATASETS: FixtureRoute = {
    method: 'GET', path: '/admin/v1/eval/datasets',
    reply: () => ({ body: { datasets: [
      ds('support-gold', { operation: 'support.reply' }), ds('from-prod', { operation: 'support.reply' }), ds('scratch', {}),
      ds('search-gold', { operation: 'search.rerank' }), ds('labels.helpful', { kind: 'labels', rubric: 'helpful' }),
      ds('flows', { subject: 'trace' }),
    ] } }),
  };
  // FROM_PROD is from-prod's counts, which the split reads once it is picked.
  const FROM_PROD: FixtureRoute = {
    method: 'GET', path: '/admin/v1/eval/datasets/from-prod', reply: () => ({ body: ds('from-prod', { operation: 'support.reply', dev: 7, holdout: 3 }) }),
  };

  it('runs on another dataset of the operation, picked under Cases from', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [DATASETS, FROM_PROD]);
    const dialog = await openOnQuality(user);
    await within(dialog).findByRole('option', { name: 'from-prod' });
    const from = within(dialog).getByLabelText<HTMLSelectElement>('Cases from');
    expect([...from.options].map((o) => o.textContent)).toEqual(["The suite's dataset (support-gold)", 'from-prod', 'scratch']);
    await user.selectOptions(from, 'from-prod');
    await waitFor(() => expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/eval/datasets/from-prod')).toBe(true));
    // The split counts are from-prod's.
    const split = within(dialog).getByRole('group', { name: 'Which cases' });
    expect(await within(split).findByRole('button', { name: 'Dev 7' })).toBeTruthy();
    expect(within(split).getByRole('button', { name: 'All 10' })).toBeTruthy();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!)).toMatchObject({ suite: 'support-quality', dataset: 'from-prod' });

    await user.selectOptions(from, '');
    expect(within(dialog).queryByText('What will be tested')).toBeNull();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[1].body!).dataset).toBeUndefined();
  });

  it('takes a seed only with a sample', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [DATASETS]);
    const dialog = await openOnQuality(user);
    const seed = within(dialog).getByLabelText<HTMLInputElement>('Seed');
    expect(seed.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText('Only some cases'), '10');
    expect(seed.disabled).toBe(false);
    await user.type(seed, '7');
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!)).toMatchObject({ sample: 10, seed: 7 });

    // A seed past what a whole number holds exactly is refused, and nothing more is sent.
    await user.type(seed, '00000000000000000000');
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Seed takes a whole number.')).toBeTruthy();
    expect(starts(calls)).toHaveLength(1);

    // Without a sample the seed is not sent.
    await user.clear(seed);
    await user.type(seed, '7');
    await user.clear(within(dialog).getByLabelText('Only some cases'));
    expect(seed.disabled).toBe(true);
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[1].body!)).not.toHaveProperty('seed');
  });

  it("sends a model's longest reply and temperature, and refuses ones the server would", async () => {
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [MODELS, DATASETS]);
    await user.click(await screen.findByRole('button', { name: 'Run again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    const row = within(dialog).getByRole('group', { name: 'Candidate 1' });
    await user.selectOptions(within(row).getByLabelText('Kind'), 'model');
    const model = within(row).getByRole('combobox', { name: 'Model' });
    await user.click(model);
    await user.type(model, 'large-1');
    await user.keyboard('{Enter}');
    await user.type(within(row).getByLabelText('Temperature'), '3');
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Temperature takes a number from 0 to 2.')).toBeTruthy();
    expect(starts(calls)).toHaveLength(0);

    await user.clear(within(row).getByLabelText('Temperature'));
    await user.type(within(row).getByLabelText('Temperature'), '0.7');
    await user.type(within(row).getByLabelText('Longest reply'), '512');
    expect(await within(row).findByText('model:large-1,max_tokens=512,temperature=0.7')).toBeTruthy();
    await user.click(button(dialog, 'Preview'));
    await within(dialog).findByText('What will be tested');
    expect(JSON.parse(starts(calls)[0].body!).candidates).toEqual(['model:large-1,max_tokens=512,temperature=0.7']);

    // Another model keeps them.
    await user.clear(model);
    await user.type(model, 'small-1');
    await user.keyboard('{Enter}');
    expect(await within(row).findByText('model:small-1,max_tokens=512,temperature=0.7')).toBeTruthy();
  });

  it('refuses a longest reply under 1 token', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [MODELS, DATASETS]);
    await user.click(await screen.findByRole('button', { name: 'Run again' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    const row = within(dialog).getByRole('group', { name: 'Candidate 1' });
    await user.selectOptions(within(row).getByLabelText('Kind'), 'model');
    const model = within(row).getByRole('combobox', { name: 'Model' });
    await user.click(model);
    await user.type(model, 'large-1');
    await user.keyboard('{Enter}');
    await user.type(within(row).getByLabelText('Longest reply'), '0');
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Longest reply takes a whole number of tokens, at least 1.')).toBeTruthy();
    expect(document.activeElement).toBe(within(row).getByLabelText('Longest reply'));
    expect(starts(calls)).toHaveLength(0);

    // One too long to be a whole number the server reads is refused the same way.
    await user.clear(within(row).getByLabelText('Longest reply'));
    await user.type(within(row).getByLabelText('Longest reply'), '1000000000000000000000');
    await user.click(button(dialog, 'Preview'));
    expect(await within(dialog).findByText('Longest reply takes a whole number of tokens, at least 1.')).toBeTruthy();
    expect(starts(calls)).toHaveLength(0);
  });

  it("goes back to the suite's dataset on a suite of another operation, and a trace suite has no Cases from", async () => {
    const suite = (name: string, spec: object) => ({
      project: 'demo', kind: 'suite', name, version: 1, updated_at: '2026-01-01T00:00:00Z', updated_by: 'ana@example.com', spec: { scorers: [], ...spec },
    });
    const SUITES: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: [
        suite('search-smoke', { operation: 'search.rerank', dataset: 'search-gold' }),
        suite('support-quality', { operation: 'support.reply', dataset: 'support-gold' }),
        suite('support-smoke', { operation: 'support.reply', dataset: 'support-gold' }),
        suite('support-traces', { subject: 'trace', dataset: 'flows' }),
      ] }),
    };
    const { user } = at('#/evals', 'change', [SUITES, DATASETS]);
    await user.click(await screen.findByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    expect(within(dialog).queryByLabelText('Cases from')).toBeNull();
    const pick = async (name: string) => {
      const box = within(dialog).getByRole('combobox', { name: 'Suite' });
      await user.click(box);
      await user.clear(box);
      await user.type(box, name);
      await user.keyboard('{Enter}');
    };
    const from = () => within(dialog).getByLabelText<HTMLSelectElement>('Cases from');

    await pick('support-quality');
    await within(dialog).findByRole('option', { name: 'from-prod' });
    await user.selectOptions(from(), 'from-prod');
    // A suite of the same operation keeps the dataset.
    await pick('support-smoke');
    await waitFor(() => expect(within(dialog).getByRole<HTMLInputElement>('combobox', { name: 'Suite' }).value).toBe('support-smoke'));
    expect(from().value).toBe('from-prod');
    // One of another operation goes back to its own.
    await pick('search-smoke');
    await within(dialog).findByRole('option', { name: "The suite's dataset (search-gold)" });
    expect(from().value).toBe('');
    expect([...from().options].map((o) => o.value)).toEqual(['', 'scratch']);
    // A trace suite has none.
    await pick('support-traces');
    expect(await within(dialog).findByText('recorded')).toBeTruthy();
    expect(within(dialog).queryByLabelText('Cases from')).toBeNull();
  });

  it("goes back to the suite's dataset when the one picked is the next suite's own", async () => {
    const suite = (name: string, dataset: string) => ({
      project: 'demo', kind: 'suite', name, version: 1, updated_at: '2026-01-01T00:00:00Z', updated_by: 'ana@example.com',
      spec: { operation: 'support.reply', dataset, scorers: [] },
    });
    const SUITES: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/suite',
      reply: () => ({ body: [suite('support-fresh', 'from-prod'), suite('support-quality', 'support-gold')] }),
    };
    const PREVIEW: FixtureRoute = { method: 'POST', path: '/admin/v1/eval/runs', reply: () => ({ body: pvOf() }) };
    const { calls, user } = at('#/evals', 'change', [SUITES, DATASETS, PREVIEW]);
    await user.click(await screen.findByRole('button', { name: 'Start a run' }));
    const dialog = await screen.findByRole('dialog', { name: 'Start a run' });
    const pick = async (name: string) => {
      const box = within(dialog).getByRole('combobox', { name: 'Suite' });
      await user.click(box);
      await user.clear(box);
      await user.type(box, name);
      await user.keyboard('{Enter}');
    };
    const from = () => within(dialog).getByLabelText<HTMLSelectElement>('Cases from');

    await pick('support-quality');
    await within(dialog).findByRole('option', { name: 'from-prod' });
    await user.selectOptions(from(), 'from-prod');
    await pick('support-fresh');
    await within(dialog).findByRole('option', { name: "The suite's dataset (from-prod)" });
    expect(from().value).toBe('');
    expect([...from().options].map((o) => o.textContent)).toEqual(["The suite's dataset (from-prod)", 'support-gold', 'scratch']);
    await user.selectOptions(within(dialog).getByLabelText('Variant'), 'default');
    await user.click(button(dialog, 'Preview'));
    await waitFor(() => expect(starts(calls)).toHaveLength(1));
    expect(JSON.parse(starts(calls)[0].body!)).not.toHaveProperty('dataset');
  });
});
