// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { calibrateWords } from './Calibrate';
import { fixtures, overviews } from './fixtures';
import { toneRun } from './fixtures.calibrate';

const OVERVIEW = (name: string) => `/admin/v1/eval/judges/${name}`;
const CALIBRATE = (name: string) => `/admin/v1/eval/judges/${name}/calibrate`;
const RUN = '/admin/v1/eval/runs/run-cal-t5';

const overviewRoute = (name: string, body: unknown): FixtureRoute => ({ method: 'GET', path: OVERVIEW(name), reply: () => ({ body }) });
const readKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'read' } }),
};

const reads = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
const posts = (calls: ApiRequest[], name: string) => calls.filter((c) => c.method === 'POST' && c.path === CALIBRATE(name));

// trust is the card the page leads with: the line about a calibration run is drawn in it.
const trust = () => screen.findByRole('region', { name: 'Whether its scores count' });
// steps are the header's actions: Calibrate and the link to the label queue sit there, after Edit judge.
const steps = () => document.querySelector('header.hdr .acts') as HTMLElement;

// start opens the confirm from the header's Calibrate and confirms it.
async function start(user: ReturnType<typeof renderWithApp>['user'], dialogName: string): Promise<HTMLElement> {
  await trust();
  await user.click(await within(steps()).findByRole('button', { name: 'Calibrate' }));
  const dialog = await screen.findByRole('dialog', { name: dialogName });
  await user.click(within(dialog).getByRole('button', { name: 'Calibrate' }));
  return dialog;
}

const tick = () => act(async () => {
  vi.advanceTimersByTime(3000);
});

// said is the toast with this text, if one is on screen.
const said = (text: string) => [...document.querySelectorAll('.toast-m')].find((m) => m.textContent === text) ?? null;

// never is helpful before its first calibration, with labelled answers to calibrate on.
const never = {
  ...overviews.helpful,
  trust: { ...overviews.helpful.trust, status: 'uncalibrated', labels: 0, agreed: 0, kappa: null, kappa_estimate: null, to_go: 30, calibrated_at: undefined, run: undefined },
  calibration: { ...overviews.helpful.calibration, status: 'uncalibrated', calibration: null, history: [] },
};

describe('calibrate a judge from its page', () => {
  afterEach(() => vi.useRealTimers());

  it('says in a toast that a longer calibration started, with its run one press away, then that it ended', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    await within(card).findByText(/^Calibrating in run/);
    const started = said('Started calibrating the judge tone.');
    expect(started).toBeTruthy();
    expect(within(started!.closest('.toast') as HTMLElement).getByRole('button', { name: 'Open the run' })).toBeTruthy();
    await tick();
    await tick();
    await waitFor(() => expect(said('Calibrated the judge tone.')).toBeTruthy());
    expect(said('Started calibrating the judge tone.')).toBeNull();
  });

  it('opens the run from the toast', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    await start(user, 'Calibrate tone v1?');
    await user.click(await screen.findByRole('button', { name: 'Open the run' }));
    expect(window.location.hash).toBe('#/evals/runs/run-cal-t5');
    expect(said('Started calibrating the judge tone.')).toBeNull();
  });

  it('takes the started toast away when the judge\'s page is left', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    await start(user, 'Calibrate tone v1?');
    await waitFor(() => expect(said('Started calibrating the judge tone.')).toBeTruthy());
    // The list is the same screen, so only the page that started it takes the toast with it.
    window.location.hash = '#/judges';
    await screen.findByRole('table', { name: 'Judges' });
    expect(said('Started calibrating the judge tone.')).toBeNull();
  });

  it('says in a toast that a calibration finished while it waited, with no run to open', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    await start(user, 'Calibrate helpful v2?');
    await waitFor(() => expect(said('Calibrated the judge helpful.')).toBeTruthy());
    expect(screen.queryByRole('button', { name: 'Open the run' })).toBeNull();
  });

  it('takes the started toast away when the run ends without a calibration, and leaves the reason to the card', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const failed = { ...toneRun('failed'), stop_reason: 'the judge model is not reachable' };
    const { user } = renderWithApp({ routes: [{ method: 'GET', path: RUN, reply: () => ({ body: failed }) }, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    await within(card).findByText(/^Calibrating in run/);
    expect(said('Started calibrating the judge tone.')).toBeTruthy();
    await tick();
    await within(card).findByText(/^The calibration run/);
    expect(document.querySelector('.toast-m')).toBeNull();
  });

  it('asks first, saying how many labelled answers and judge calls it takes', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    await trust();
  await user.click(await within(steps()).findByRole('button', { name: 'Calibrate' }));
    const dialog = await screen.findByRole('dialog', { name: 'Calibrate tone v1?' });
    expect(within(dialog).getByText(/^This runs the judge/).textContent).toBe('This runs the judge on 22 labelled answers: about 22 judge calls.');
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(posts(calls, 'tone')).toHaveLength(0);
  });

  it('reads the page again when the calibration finishes while it waits', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    await trust();
    const before = reads(calls, OVERVIEW('helpful'));
    await start(user, 'Calibrate helpful v2?');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(reads(calls, OVERVIEW('helpful'))).toBe(before + 1));
    expect(posts(calls, 'helpful')).toHaveLength(1);
    expect(posts(calls, 'helpful')[0].body).toBeUndefined();
    expect(screen.queryByText(/^Calibrating in run/)).toBeNull();
  });

  it('follows a longer calibration: says its run, reads it every 3 seconds until it ends, then reads the page again', async () => {
    // Only the poll's interval is faked: the fixtures and user-event keep their real timers.
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    const line = await within(card).findByText(/^Calibrating in run/);
    expect(line.textContent).toBe('Calibrating in run run-cal-t5. This page updates when it ends.');
    expect(line.closest('[role="status"]')).toBeTruthy();
    expect(within(line).getByRole('link', { name: 'run-cal-t5' }).getAttribute('href')).toBe('#/evals/runs/run-cal-t5');
    // No second calibration while this one runs; the button stays focusable and says why.
    const button = within(steps()).getByRole('button', { name: 'Calibrate' });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.getAttribute('title')).toBe('A calibration is running.');
    await user.click(button);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(reads(calls, RUN)).toBe(0);
    const before = reads(calls, OVERVIEW('tone'));

    await tick();
    await waitFor(() => expect(reads(calls, RUN)).toBe(1));
    expect(within(card).getByText(/^Calibrating in run/)).toBeTruthy();

    await tick();
    await waitFor(() => expect(within(card).queryByText(/^Calibrating in run/)).toBeNull());
    expect(reads(calls, RUN)).toBe(2);
    await waitFor(() => expect(reads(calls, OVERVIEW('tone'))).toBe(before + 1));
    expect(within(steps()).getByRole('button', { name: 'Calibrate' }).hasAttribute('aria-disabled')).toBe(false);
    expect(posts(calls, 'tone')).toHaveLength(1);

    // Once it ended, the page stops asking.
    await act(async () => {
      vi.advanceTimersByTime(9000);
    });
    expect(reads(calls, RUN)).toBe(2);
  });

  it('says when the run ended without a calibration', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const failed = { ...toneRun('failed'), stop_reason: 'the judge model is not reachable' };
    const { user, calls } = renderWithApp({ routes: [{ method: 'GET', path: RUN, reply: () => ({ body: failed }) }, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    await within(card).findByText(/^Calibrating in run/);
    const before = reads(calls, OVERVIEW('tone'));
    await tick();
    const line = await within(card).findByText(/^The calibration run/);
    expect(line.textContent).toBe('The calibration run run-cal-t5 failed: the judge model is not reachable.');
    await waitFor(() => expect(reads(calls, OVERVIEW('tone'))).toBe(before + 1));
    expect(within(steps()).getByRole('button', { name: 'Calibrate' }).hasAttribute('aria-disabled')).toBe(false);
  });

  it("shows the server's refusal in the dialog and keeps it open", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: CALIBRATE('tone'),
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'no labels for rubric tone yet: label outputs in the app first' } } }),
    };
    const { user } = renderWithApp({ routes: [refuse, ...fixtures], hash: '#/judges/tone' });
    const dialog = await start(user, 'Calibrate tone v1?');
    expect((await within(dialog).findByRole('alert')).textContent).toBe('no labels for rubric tone yet: label outputs in the app first');
    expect(screen.getByRole('dialog', { name: 'Calibrate tone v1?' })).toBe(dialog);
  });

  it('holds the confirm while the server works', async () => {
    let release!: () => void;
    const slow: FixtureRoute = {
      method: 'POST', path: CALIBRATE('helpful'),
      reply: () => new Promise((resolve) => {
        release = () => resolve({ status: 201, body: overviews.helpful.calibration });
      }),
    };
    const { user } = renderWithApp({ routes: [slow, ...fixtures], hash: '#/judges/helpful' });
    const dialog = await start(user, 'Calibrate helpful v2?');
    const go = await within(dialog).findByRole('button', { name: 'Calibrating...' });
    expect(go.getAttribute('aria-disabled')).toBe('true');
    release();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('draws no Calibrate for a key that may only read, and names who calibrates instead', async () => {
    renderWithApp({ routes: [readKey, overviewRoute('helpful', never), ...fixtures], hash: '#/judges/helpful' });
    const empty = (await screen.findByText('Not calibrated yet')).closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('Label outputs in Label queues, then a person with the change role calibrates it with Calibrate at the top of the page.');
    expect(empty.textContent).not.toContain('bobr judge');
    expect(screen.queryByRole('button', { name: 'Calibrate' })).toBeNull();
  });

  it('offers a judge never calibrated the same Calibrate where its numbers will be, an outline button', async () => {
    const { user } = renderWithApp({ routes: [overviewRoute('helpful', never), ...fixtures], hash: '#/judges/helpful' });
    const empty = (await screen.findByText('Not calibrated yet')).closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('then calibrate it against them.');
    expect(within(empty).queryByText(/bobr judge calibrate/)).toBeNull();
    // The header's button and this one start one calibration, and the filled button stays the header's.
    expect(screen.getAllByRole('button', { name: 'Calibrate' })).toHaveLength(2);
    const here = within(empty).getByRole('button', { name: 'Calibrate' });
    expect(here.className).toBe('btn out');
    await user.click(here);
    expect(await screen.findAllByRole('dialog', { name: 'Calibrate helpful v2?' })).toHaveLength(1);
  });

  it('draws no Calibrate for a pairwise judge', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful-pair' });
    await trust();
    await screen.findByRole('heading', { name: 'The numbers' });
    expect(screen.queryByRole('button', { name: 'Calibrate' })).toBeNull();
    // The server calibrates no such judge, so its empty numbers link the docs in place of a button that would fail.
    const none = screen.getByText('No numbers').closest('.empty') as HTMLElement;
    expect(within(none).getByRole('link', { name: 'How calibration works' }).getAttribute('href')).toMatch(/docs\/evals\.md#calibrate$/);
  });

  it('draws no Calibrate while nothing is labelled, and offers to label', async () => {
    const unlabelled = { ...never, trust: { ...never.trust, labels_now: 0 } };
    renderWithApp({ routes: [overviewRoute('helpful', unlabelled), ...fixtures], hash: '#/judges/helpful' });
    await trust();
    const empty = (await screen.findByText('Not calibrated yet')).closest('.empty') as HTMLElement;
    expect(within(empty).getByRole('link', { name: 'Label answers' }).getAttribute('href')).toBe('#/labels/helpful');
    expect(screen.queryByRole('button', { name: 'Calibrate' })).toBeNull();
  });
});

describe('calibrate: the edges', () => {
  afterEach(() => vi.useRealTimers());

  it("counts a panel judge's calls as each of its models on every labelled answer", async () => {
    const panel = { ...overviews.tone, what: { ...overviews.tone.what, model: undefined, panel: ['small-1', 'large-1', 'judge-2'] } };
    const { user } = renderWithApp({ routes: [overviewRoute('tone', panel), ...fixtures], hash: '#/judges/tone' });
    await trust();
  await user.click(await within(steps()).findByRole('button', { name: 'Calibrate' }));
    const dialog = await screen.findByRole('dialog', { name: 'Calibrate tone v1?' });
    expect(within(dialog).getByText(/^This runs the judge/).textContent).toBe('This runs the judge on 22 labelled answers: about 66 judge calls.');
  });

  it('says a run the server answered as already ended, reads the page again and never reads the run', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const failed = { ...toneRun('failed'), stop_reason: 'the judge model is not reachable' };
    const ended: FixtureRoute = { method: 'POST', path: CALIBRATE('tone'), reply: () => ({ status: 202, body: failed }) };
    const { user, calls } = renderWithApp({ routes: [ended, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    const before = reads(calls, OVERVIEW('tone'));
    await start(user, 'Calibrate tone v1?');
    const line = await within(card).findByText(/^The calibration run/);
    expect(line.textContent).toBe('The calibration run run-cal-t5 failed: the judge model is not reachable.');
    await waitFor(() => expect(reads(calls, OVERVIEW('tone'))).toBe(before + 1));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(within(steps()).getByRole('button', { name: 'Calibrate' }).hasAttribute('aria-disabled')).toBe(false);
    await tick();
    await tick();
    expect(reads(calls, RUN)).toBe(0);
    // The page read again keeps the line: it says why there is no new calibration.
    expect(within(card).getByText(/^The calibration run/).textContent).toBe(line.textContent);
  });

  it.each([
    ['stopped', undefined, 'The calibration run run-cal-t5 was stopped.'],
    ['paused', 'the run reached its cap', 'The calibration run run-cal-t5 is paused: the run reached its cap.'],
  ] as const)('says a run that ended %s', async (status, reason, words) => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const run = { ...toneRun(status), stop_reason: reason };
    const { user } = renderWithApp({ routes: [{ method: 'GET', path: RUN, reply: () => ({ body: run }) }, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    await within(card).findByText(/^Calibrating in run/);
    await tick();
    expect((await within(card).findByText(/^The calibration run/)).textContent).toBe(words);
  });

  it('reads the run again on the next tick when a read fails', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    let n = 0;
    const flaky: FixtureRoute = {
      method: 'GET', path: RUN,
      reply: () => (++n === 1 ? { status: 503, body: { error: { code: 'unavailable', message: 'try again' } } } : { body: toneRun('done') }),
    };
    const { user, calls } = renderWithApp({ routes: [flaky, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    await start(user, 'Calibrate tone v1?');
    await within(card).findByText(/^Calibrating in run/);
    const before = reads(calls, OVERVIEW('tone'));
    await tick();
    await waitFor(() => expect(reads(calls, RUN)).toBe(1));
    expect(within(card).getByText(/^Calibrating in run/)).toBeTruthy();
    expect(reads(calls, OVERVIEW('tone'))).toBe(before);
    await tick();
    await waitFor(() => expect(within(card).queryByText(/^Calibrating in run/)).toBeNull());
    expect(reads(calls, RUN)).toBe(2);
    await waitFor(() => expect(reads(calls, OVERVIEW('tone'))).toBe(before + 1));
  });

  it('holds Calibrate while a calibration whose dialog was closed starts, then follows its run', async () => {
    let release!: () => void;
    const slow: FixtureRoute = {
      method: 'POST', path: CALIBRATE('tone'),
      reply: () => new Promise((resolve) => {
        release = () => resolve({ status: 202, body: toneRun('running') });
      }),
    };
    const { user, calls } = renderWithApp({ routes: [slow, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    const dialog = await start(user, 'Calibrate tone v1?');
    await within(dialog).findByRole('button', { name: 'Calibrating...' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    const button = within(steps()).getByRole('button', { name: 'Calibrate' });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.getAttribute('title')).toBe('A calibration is starting.');
    await user.click(button);
    expect(screen.queryByRole('dialog')).toBeNull();
    release();
    await within(card).findByText(/^Calibrating in run/);
    expect(posts(calls, 'tone')).toHaveLength(1);
  });

  it('draws Calibrate for a key with the change role, the role the route asks for', async () => {
    const changeKey: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'change' } }),
    };
    renderWithApp({ routes: [changeKey, overviewRoute('helpful', never), ...fixtures], hash: '#/judges/helpful' });
    expect(await within((await trust(), steps())).findByRole('button', { name: 'Calibrate' })).toBeTruthy();
    const empty = (await screen.findByText('Not calibrated yet')).closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('then calibrate it against them.');
    expect(within(empty).getByRole('button', { name: 'Calibrate' })).toBeTruthy();
  });

  it('leaves a key that may only read the rest of the trust card: its label link, and no Calibrate', async () => {
    renderWithApp({ routes: [readKey, ...fixtures], hash: '#/judges/tone' });
    const card = await trust();
    expect((await within(steps()).findByRole('link', { name: 'Label 18 more' })).getAttribute('href')).toBe('#/labels/tone');
    expect(within(steps()).queryByRole('button', { name: 'Calibrate' })).toBeNull();
    expect(within(card).queryByRole('status')).toBeNull();
  });

  it('draws no Calibrate for a runner judge, whose card still says it is not run', async () => {
    const runner = { ...never, what: { ...never.what, model: undefined, runner: 'acme/agent' } };
    renderWithApp({ routes: [overviewRoute('helpful', runner), ...fixtures], hash: '#/judges/helpful' });
    await trust();
    const none = (await screen.findByText('Not run')).closest('.empty') as HTMLElement;
    expect(within(none).getByRole('button', { name: 'Edit judge' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Calibrate' })).toBeNull();
    expect(screen.queryByText(/calibrate it with Calibrate/)).toBeNull();
  });
});

describe('the confirm', () => {
  it('says the labelled answers and about how many judge calls, a panel calling each model', () => {
    expect(calibrateWords(22, 1)).toBe('This runs the judge on 22 labelled answers: about 22 judge calls.');
    expect(calibrateWords(1, 1)).toBe('This runs the judge on 1 labelled answer: about 1 judge call.');
    expect(calibrateWords(1200, 3)).toBe('This runs the judge on 1,200 labelled answers: about 3,600 judge calls.');
  });
});
