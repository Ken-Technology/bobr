// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures, runs } from './fixtures';
import { runTested } from './fixtures.tested';
import { runVerdicts } from './fixtures.verdicts';
import { canRescore, rescoreLines } from './RunActions';
import type { EvalRunPreview } from './StartRun';

const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const at = (hash: string, role: Role4Key = 'change', routes: FixtureRoute[] = []) =>
  renderWithApp({ hash, routes: [asKey(role), ...routes, ...fixtures] });

// The demo keeps a stop, as a server does: each test starts on the run still running.
const RUNNING = { run: runs['run-q3'], verdicts: runVerdicts['run-q3'] };
afterEach(() => {
  runs['run-q3'] = RUNNING.run;
  runVerdicts['run-q3'] = RUNNING.verdicts;
});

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
    expect(await screen.findByText('Stopped the run run-q3.')).toBeTruthy();
  });

  it('shows the run stopped once it is: the header, the reason under it and the result, and no Stop', async () => {
    const { user } = at('#/evals/runs/run-q3');
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Stop run run-q3?' })).getByRole('button', { name: 'Stop run' }));
    // The page reads the run again, and the demo answers what a server does after a stop.
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull());
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByText('Stopped')).toBeTruthy();
    expect(within(header).queryByText(/^Running/)).toBeNull();
    // Why it stopped is under the bar, whole, as text.
    expect(within(header).getByText('Stopped: requested')).toBeTruthy();
    expect(within(await screen.findByRole('region', { name: 'Result' })).getByRole('heading', { level: 2 }).textContent)
      .toBe('variant:concise is undecided: the run was stopped (requested).');
    expect(await screen.findByRole('button', { name: 'Run again' })).toBeTruthy();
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
    expect(screen.queryByText(/^Stopped the run /)).toBeNull();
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

describe('a run: rescore', () => {
  const posts = (calls: { method: string; path: string; query: URLSearchParams; body?: string }[]) =>
    calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/runs/run-q2/rescore');

  it('previews the rescore, then starts what it previewed and opens the new run', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    const start = () => within(dialog).getByRole<HTMLButtonElement>('button', { name: 'Rescore' });
    expect(start().disabled).toBe(true);

    await user.type(within(dialog).getByLabelText('Spend cap'), '2');
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    await within(dialog).findByText('What will be scored');
    expect(within(dialog).getByText('Scores up to 68 kept answers of 34 cases again. No candidate is called.')).toBeTruthy();
    expect(within(dialog).getByText('It stops when it has spent $2.00.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(1);
    expect(posts(calls)[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(posts(calls)[0].body ?? '{}')).toEqual({ cap_usd: 2 });
    expect(start().disabled).toBe(false);

    await user.click(start());
    await waitFor(() => expect(location.hash).toBe('#/evals/runs/run-q0'));
    expect(posts(calls)).toHaveLength(2);
    expect(posts(calls)[1].query.get('dry_run')).toBeNull();
    expect(JSON.parse(posts(calls)[1].body ?? '{}')).toEqual({ cap_usd: 2 });
    expect(await screen.findByText('Started the run run-q0, a rescore of run-q2.')).toBeTruthy();
  });

  it('clears the preview on a change, and says when every judge is asked again', async () => {
    const { user } = at('#/evals/runs/run-q2');
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    await within(dialog).findByText('What will be scored');
    await user.click(within(dialog).getByRole('switch', { name: 'Ask every judge again' }));
    expect(within(dialog).queryByText('What will be scored')).toBeNull();
    expect(within(dialog).getByRole<HTMLButtonElement>('button', { name: 'Rescore' }).disabled).toBe(true);
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    expect(await within(dialog).findByText('Every judge is asked again: no earlier verdict is reused.')).toBeTruthy();
  });

  it('refuses a cap of 0 and sends nothing', async () => {
    const { calls, user } = at('#/evals/runs/run-q2');
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    await user.type(within(dialog).getByLabelText('Spend cap'), '0');
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('Enter a spend cap above $0.');
    expect(posts(calls)).toHaveLength(0);
  });

  it("shows the server's refusal in the dialog", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs/run-q2/rescore',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'run run-q2 has no kept outputs to re-score' } } }),
    };
    const { user } = at('#/evals/runs/run-q2', 'change', [refuse]);
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('run run-q2 has no kept outputs to re-score');
    expect(screen.queryByText(/^Started the run /)).toBeNull();
  });

  it('draws Rescore on a finished run only, for the role change', async () => {
    at('#/evals/runs/run-q3');
    await screen.findByRole('button', { name: 'Stop' });
    expect(screen.queryByRole('button', { name: 'Rescore' })).toBeNull();
  });

  it('draws no Rescore on an imported run', async () => {
    at('#/evals/runs/run-imp-1');
    await screen.findAllByText('run-imp-1');
    expect(screen.queryByRole('button', { name: 'Rescore' })).toBeNull();
  });

  it('draws no Rescore for the role read', async () => {
    at('#/evals/runs/run-q2', 'read');
    await screen.findAllByText('run-q2');
    expect(screen.queryByRole('button', { name: 'Rescore' })).toBeNull();
  });
});

describe('rescoreLines', () => {
  const pv = (items: number, cases: number, over: Partial<EvalRunPreview['run']> = {}): EvalRunPreview => ({
    run: { ...runs['run-q2'], id: '', kind: 'rescore', cap_usd: 1.5, status: 'running', ...over },
    tested: { ...runTested['run-q2'], cases },
    items,
  });
  it('counts the kept answers, says when judges are asked again, then the cap', () => {
    expect(rescoreLines(pv(68, 34), false)).toEqual(['Scores up to 68 kept answers of 34 cases again. No candidate is called.', 'It stops when it has spent $1.50.']);
    expect(rescoreLines(pv(1, 1), true)).toEqual([
      'Scores up to 1 kept answer of 1 case again. No candidate is called.',
      'Every judge is asked again: no earlier verdict is reused.',
      'It stops when it has spent $1.50.',
    ]);
    expect(rescoreLines(pv(0, 0), false)[0]).toBe("Nothing to score: the run's dataset has no case on its split.");
  });
});

describe('canRescore', () => {
  it('takes a done or stopped run or rescore of a suite, and nothing else', () => {
    const run = (status: string, kind: string, suite = 'support-quality') => ({ status, kind, suite }) as Parameters<typeof canRescore>[0];
    expect(canRescore(run('done', 'run'))).toBe(true);
    expect(canRescore(run('stopped', 'run'))).toBe(true);
    expect(canRescore(run('done', 'rescore'))).toBe(true);
    for (const status of ['running', 'paused', 'failed']) expect(canRescore(run(status, 'run'))).toBe(false);
    for (const kind of ['import', 'calibration', 'backfill', 'online']) expect(canRescore(run('done', kind))).toBe(false);
    expect(canRescore(run('done', 'run', ''))).toBe(false);
  });
});

describe('a run: rescore, edge cases', () => {
  const dryRuns = (calls: { method: string; path: string; query: URLSearchParams }[]) =>
    calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/runs/run-q2/rescore' && c.query.get('dry_run') === 'true');

  it('keeps Rescore off when the preview has nothing to score', async () => {
    const empty: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs/run-q2/rescore',
      reply: () => ({
        body: {
          run: { ...runs['run-q2'], id: '', kind: 'rescore', parent_run: 'run-q2', cap_usd: 1, status: 'running' },
          tested: { ...runTested['run-q2'], cases: 0 }, items: 0,
        },
      }),
    };
    const { user } = at('#/evals/runs/run-q2', 'change', [empty]);
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    expect(await within(dialog).findByText("Nothing to score: the run's dataset has no case on its split.")).toBeTruthy();
    expect(within(dialog).getByRole<HTMLButtonElement>('button', { name: 'Rescore' }).disabled).toBe(true);
  });

  it('drops a preview that answers after a change', async () => {
    let release = () => {};
    const held = new Promise<void>((r) => {
      release = r;
    });
    let first = true;
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/runs/run-q2/rescore',
      reply: async () => {
        if (!first) return { status: 404, body: { error: { code: 'not_found', message: 'unused' } } };
        first = false;
        await held;
        return {
          body: {
            run: { ...runs['run-q2'], id: '', kind: 'rescore', parent_run: 'run-q2', cap_usd: 1, status: 'running', fresh: false },
            tested: { ...runTested['run-q2'], cases: 34 }, items: 68,
          },
        };
      },
    };
    const { calls, user } = at('#/evals/runs/run-q2', 'change', [slow]);
    await user.click(await screen.findByRole('button', { name: 'Rescore' }));
    const dialog = await screen.findByRole('dialog', { name: 'Rescore run-q2' });
    await user.click(within(dialog).getByRole('button', { name: 'Preview' }));
    await waitFor(() => expect(dryRuns(calls)).toHaveLength(1));
    await user.click(within(dialog).getByRole('switch', { name: 'Ask every judge again' }));
    release();
    await waitFor(() => expect(within(dialog).getByRole('button', { name: 'Preview' }).getAttribute('aria-disabled')).not.toBe('true'));
    expect(within(dialog).queryByText('What will be scored')).toBeNull();
    expect(within(dialog).getByRole<HTMLButtonElement>('button', { name: 'Rescore' }).disabled).toBe(true);
  });
});
