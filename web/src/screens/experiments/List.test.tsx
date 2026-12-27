// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { fixtures } from './fixtures';
import { listFixtures } from './fixtures.list';

type S = components['schemas'];

const PATH = '/admin/v1/experiments';

// answer is a route that answers the list with body, whatever the filters.
const answer = (body: unknown, status = 200): FixtureRoute => ({ method: 'GET', path: PATH, reply: () => ({ status, body }) });

// summary is a running experiment on support.reply with a fresh report; over and cmp replace its fields.
function summary(over: Partial<S['ExperimentSummary']> = {}, cmp: Partial<S['Comparison']> = {}): S['ExperimentSummary'] {
  return {
    name: 'reply-short',
    version: 1,
    spec: { operation: 'support.reply', primary: { metric: 'latency_ms' }, state: 'running', started_at: '2026-11-24T08:00:00Z' },
    phase: {
      number: 1, start: '2026-11-24T08:00:00Z', change_id: 7, weights: { default: 50, short: 50 }, arms: ['default', 'short'],
      variants: [{ name: 'default', weight: 50 }, { name: 'short', weight: 50 }],
    },
    report_phase: 1,
    computed_at: '2026-11-24T10:00:00Z',
    split: 'ok',
    verdict: { status: 'undecided', decided: false },
    primary: {
      metric: 'latency_ms', better: 'lower', role: 'decides',
      arms: [{ variant: 'default', value: 2500, n: 400 }, { variant: 'short', value: 2400, n: 400 }],
      comparisons: [{ variant: 'short', change: -100, relative: -0.04, verdict: 'undecided', alpha: 0.05, ...cmp }],
    },
    ...over,
  };
}

// rowOf is the list row of the experiment named name.
const rowOf = (name: string) => screen.getByRole('link', { name }).closest('.exl-tr') as HTMLElement;

// weightsOf is the current phase's weights in an experiment's row.
const weightsOf = (name: string) => rowOf(name).querySelector('.exl-w')?.textContent;

// names are the experiments' names in the order the list shows them.
const names = () => [...document.querySelectorAll('.exl-tr:not(.th) .exl-link')].map((a) => a.textContent);

const listCalls = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === PATH);

describe('experiment list', () => {
  it('lists each experiment with its phase, weights, days and chips', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });

    const concluded = within(rowOf('draft-concise'));
    expect(weightsOf('draft-concise')).toBe('default 50 / concise 50');
    // The same newest report as the experiment's page shows: phase 3, cost_per_call -90.3%.
    for (const text of ['support.draft', 'concluded', 'Phase 3', '10 days', 'ok', 'cost_per_call', '\u221290.3%', '[\u221294.2%, \u221286.4%]', 'guardrail']) {
      expect(concluded.getByText(text), text).toBeTruthy();
    }
    expect(concluded.getByText('concluded').className.split(' ')).toContain('ol');
    expect(concluded.getByText('ok').className).toContain('gr');
    // The experiment's verdict replaces the metric's.
    expect(concluded.getByText('guardrail').className).toContain('exl-red');
    expect(concluded.queryByText('better')).toBeNull();

    const running = within(rowOf('reply-thinking'));
    expect(running.getByText('running').className).toContain('gr');
    expect(weightsOf('reply-thinking')).toBe('default 80 / low-thinking 20');
    // latency_ms -60 ms on the page, -2.7% of the control's 2.2 s.
    expect(running.getByText('\u22122.7%')).toBeTruthy();
    expect(running.getByText('[\u22128.1%, +2.7%]')).toBeTruthy();
    expect(running.getByText('undecided').className).toContain('nt');

    const draft = within(rowOf('classify-small'));
    expect(draft.getByText('draft').className).toContain('nt');
    expect(draft.getByText('Not started')).toBeTruthy();
    expect(draft.getAllByText('No report yet')).toHaveLength(2);
    expect(draft.queryByText(/day/)).toBeNull();
  });

  it('orders running before drafts, newest first', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    expect(names()).toEqual(['reply-thinking', 'draft-concise', 'classify-small']);
  });

  it('links each row to its page', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    expect((await screen.findByRole('link', { name: 'draft-concise' })).getAttribute('href')).toBe('#/experiments/draft-concise');
  });

  it('sends the filters', async () => {
    const filtered = renderWithApp({ routes: listFixtures, hash: '#/experiments?state=running&operation=support.reply' });
    await screen.findByRole('link', { name: 'reply-thinking' });
    const sent = listCalls(filtered.calls).find((c) => c.query.has('state'));
    expect(sent?.query.get('state')).toBe('running');
    expect(sent?.query.get('operation')).toBe('support.reply');
    expect(names()).toEqual(['reply-thinking']);
    cleanup();

    const plain = renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    expect(listCalls(plain.calls).length).toBeGreaterThan(0);
    for (const c of listCalls(plain.calls)) {
      expect(c.query.has('state')).toBe(false);
      expect(c.query.has('operation')).toBe(false);
    }
  });

  it('keeps the filters typed in the bar in the hash, offering the listed operations', async () => {
    const { user } = renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    await screen.findByRole('link', { name: 'draft-concise' });
    const field = screen.getByLabelText('Filter experiments');
    await user.type(field, 'operation:support.nope{Enter}');
    expect(await screen.findByText('"support.nope" is not a operation. Try: support.classify, support.draft, support.reply.')).toBeTruthy();
    await user.clear(field);
    await user.type(field, 'state:draft operation:support.classify{Enter}');
    await waitFor(() => expect(names()).toEqual(['classify-small']));
    expect(window.location.hash).toBe('#/experiments?state=draft&operation=support.classify');
    // Free text is an operation's name.
    await user.clear(field);
    await user.type(field, 'support.draft{Enter}');
    await waitFor(() => expect(names()).toEqual(['draft-concise']));
    expect(window.location.hash).toBe('#/experiments?operation=support.draft');
  });

  it('says when filters match nothing', async () => {
    const { user } = renderWithApp({ routes: listFixtures, hash: '#/experiments?state=stopped' });
    expect(await screen.findByText('No experiments match these filters.')).toBeTruthy();
    const clear = screen.getByRole('link', { name: 'Clear the filters' });
    expect(clear.getAttribute('href')).toBe('#/experiments');
    await user.click(clear);
    expect(await screen.findByRole('link', { name: 'draft-concise' })).toBeTruthy();
  });

  it('shows a state the API does not know as matching nothing, without asking for it', async () => {
    // As the server does, this one refuses a state that is not one of the four.
    const strict: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: (req, match) => {
        const state = req.query.get('state');
        if (state && !['draft', 'running', 'stopped', 'concluded'].includes(state)) {
          return { status: 400, body: { error: { code: 'invalid', message: 'state must be draft, running, stopped or concluded' } } };
        }
        return listFixtures[0].reply(req, match);
      },
    };
    const { calls } = renderWithApp({ routes: [strict], hash: '#/experiments?state=bogus' });
    expect(await screen.findByText('No experiments match these filters.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Clear the filters' }).getAttribute('href')).toBe('#/experiments');
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(listCalls(calls).filter((c) => c.query.has('state'))).toEqual([]);
  });

  it('shows the empty state, with New experiment for the change role and no CLI line', async () => {
    renderWithApp({ routes: [answer({ experiments: [] })], hash: '#/experiments' });
    expect(await screen.findByText('An experiment compares the variants of one operation on live calls. Create one with New experiment.')).toBeTruthy();
    expect(screen.getByText('No experiments yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'New experiment' })).toBeTruthy();
    expect(screen.queryByText(/bobr |json/i)).toBeNull();
  });

  it('tells a reader who may create an experiment', async () => {
    renderWithApp({
      routes: [
        answer({ experiments: [] }),
        { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) },
      ],
      hash: '#/experiments',
    });
    expect(await screen.findByText('An experiment compares the variants of one operation on live calls. Someone with the change role creates one here.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'New experiment' })).toBeNull();
  });

  it('starts a new experiment on the operation the list is filtered by', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...registryFixtures], hash: '#/experiments?operation=support.reply' });
    await user.click(await screen.findByRole('button', { name: 'New experiment' }));
    const drawer = await screen.findByRole('dialog', { name: 'New experiment' });
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.reply');
    expect(await within(drawer).findByRole('radiogroup', { name: 'Control' })).toBeTruthy();
  });

  it('shows a failed request with a retry', async () => {
    let fail = true;
    const route: FixtureRoute = {
      method: 'GET', path: PATH,
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The database is down.' } } } : { body: { experiments: [summary()] } }),
    };
    const { user } = renderWithApp({ routes: [route], hash: '#/experiments' });
    expect(await screen.findByText('The database is down.')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('link', { name: 'reply-short' })).toBeTruthy();
  });

  it('shows a split mismatch in red words', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary({ split: 'mismatch', verdict: { status: 'untrustworthy', decided: false } })] })], hash: '#/experiments' });
    const chip = await screen.findByText('split mismatch');
    expect(chip.className).toContain('exl-red');
    const row = within(rowOf('reply-short'));
    expect(row.getByText('untrustworthy').className).toContain('exl-red');
    expect(row.queryByText('undecided')).toBeNull();
  });

  it('shows too few units in neutral words and a split leak in red words', async () => {
    const leak = summary({ name: 'reply-leak', split: 'leak', verdict: { status: 'untrustworthy', decided: false } });
    renderWithApp({ routes: [answer({ experiments: [summary({ split: 'too_few' }), leak] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const few = within(rowOf('reply-short')).getByText('too few');
    expect(few.className).toContain('nt');
    expect(few.getAttribute('title')).toBe('Too few units to check the split yet');
    const leaked = within(rowOf('reply-leak')).getByText('split leak');
    expect(leaked.className).toContain('exl-red');
    expect(leaked.getAttribute('title')).toBe('Some units reached more than one arm');
  });

  it('shows an equivalent arm in grey, as the experiment page does', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary({}, { verdict: 'equivalent' })] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    expect(within(rowOf('reply-short')).getByText('equivalent').className.split(' ')).toContain('nt');
  });

  it('shows no interval when the report gives none', async () => {
    renderWithApp({ routes: [answer({ experiments: [summary()] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const row = within(rowOf('reply-short'));
    expect(row.getByText('\u22124.0%')).toBeTruthy();
    expect(row.getByText('no interval')).toBeTruthy();
  });

  it('names the phase of a report older than the current phase', async () => {
    const older = summary({ report_phase: 1 });
    older.phase = { ...older.phase!, number: 2 };
    renderWithApp({ routes: [answer({ experiments: [older, summary({ name: 'reply-fresh' })] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    expect(within(rowOf('reply-short')).getByText('Report of phase 1')).toBeTruthy();
    expect(within(rowOf('reply-fresh')).queryByText(/Report of phase/)).toBeNull();
  });

  it('shows the absolute change and interval when the report gives no relative interval', async () => {
    const cmp = { change: -0.00123456, low: -0.002, high: -0.0004567891, relative: undefined };
    renderWithApp({ routes: [answer({ experiments: [summary({}, cmp)] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const row = within(rowOf('reply-short'));
    expect(row.getByText('-0.001235')).toBeTruthy();
    expect(row.getByText('[-0.002, -0.0004568]')).toBeTruthy();
  });

  it('shows one line per treatment arm, each named, with its verdict', async () => {
    const two = summary();
    two.primary!.comparisons = [
      { variant: 'short', change: -100, relative: -0.04, relative_low: -0.06, relative_high: -0.02, verdict: 'better', alpha: 0.025 },
      { variant: 'long', change: 300, relative: 0.12, relative_low: 0.08, relative_high: 0.16, verdict: 'worse', alpha: 0.025 },
    ];
    renderWithApp({ routes: [answer({ experiments: [two] })], hash: '#/experiments' });
    await screen.findByRole('link', { name: 'reply-short' });
    const row = within(rowOf('reply-short'));
    const short = row.getByText('short').closest('.exl-line') as HTMLElement;
    const long = row.getByText('long').closest('.exl-line') as HTMLElement;
    expect(short.textContent).toBe('short\u22124.0%[\u22126.0%, \u22122.0%]better');
    expect(long.textContent).toBe('long+12.0%[+8.0%, +16.0%]worse');
    expect(within(short).getByText('better').className).toContain('gr');
    expect(within(long).getByText('worse').className).toContain('exl-red');
  });

  it('counts whole days running', async () => {
    const at = (name: string, started_at: string, ended_at: string) =>
      summary({ name, spec: { operation: 'support.reply', primary: { metric: 'latency_ms' }, state: 'stopped', started_at, ended_at } });
    renderWithApp({
      routes: [answer({ experiments: [
        at('short-run', '2026-11-24T08:00:00Z', '2026-11-24T20:00:00Z'),
        at('day-run', '2026-11-20T08:00:00Z', '2026-11-21T20:00:00Z'),
      ] })],
      hash: '#/experiments',
    });
    await screen.findByRole('link', { name: 'short-run' });
    expect(within(rowOf('short-run')).getByText('under a day')).toBeTruthy();
    expect(within(rowOf('day-run')).getByText('1 day')).toBeTruthy();
    expect(within(rowOf('day-run')).getByText('stopped').className).toContain('am');
  });

  it('counts the days of a running experiment to now', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-04T09:00:00Z'));
    try {
      // Started 2026-11-24T08:00:00Z, with no end.
      renderWithApp({ routes: [answer({ experiments: [summary()] })], hash: '#/experiments' });
      await screen.findByRole('link', { name: 'reply-short' });
      expect(within(rowOf('reply-short')).getByText('10 days')).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });

  it('is a tab of Operations', async () => {
    renderWithApp({ routes: listFixtures, hash: '#/experiments' });
    const nav = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
    expect(within(screen.getByRole('navigation', { name: 'Operations' })).getByRole('link', { name: 'Experiments' }).getAttribute('aria-current')).toBe('page');
    cleanup();

    renderWithApp({ routes: listFixtures, hash: '#/experiments/draft-concise' });
    const again = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(again).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
  });
});

describe('operation page: running experiments', () => {
  // settled waits until the page asked for its running experiments and had time to show the answer.
  async function settled(calls: ApiRequest[]) {
    await screen.findByText('A/B test');
    await waitFor(() => expect(listCalls(calls).length).toBeGreaterThan(0));
    await new Promise((r) => setTimeout(r, 50));
  }

  const running = summary({ name: 'reply-thinking' });

  it('links running experiments from the operation page', async () => {
    const { calls } = renderWithApp({ routes: [answer({ experiments: [running] }), ...registryFixtures], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect(link.getAttribute('href')).toBe('#/experiments/reply-thinking');
    // support.reply has two variants, so the link sits in the A/B test card.
    expect(link.closest('.card')?.querySelector('h2')?.textContent).toBe('A/B test');
    const sent = listCalls(calls);
    expect(sent.map((c) => [c.query.get('operation'), c.query.get('state')])).toEqual([['support.reply', 'running']]);
  });

  it('puts the link on a line of its own when the operation runs no A/B test', async () => {
    // agents.plan has no variants (support.classify has small, waiting at weight 0 for a start).
    renderWithApp({ routes: [answer({ experiments: [summary({ name: 'plan-tiny' })] }), ...registryFixtures], hash: '#/operations/agents.plan' });
    const link = await screen.findByRole('link', { name: 'Experiment plan-tiny' });
    expect(link.closest('.card')).toBeNull();
    expect(screen.queryByText('A/B test')).toBeNull();
  });

  it('shows nothing with no running experiment', async () => {
    const { calls } = renderWithApp({ routes: [answer({ experiments: [] }), ...registryFixtures], hash: '#/operations/support.reply' });
    await settled(calls);
    expect(screen.queryByRole('link', { name: /^Experiment / })).toBeNull();
  });

  it('shows no error when the request fails', async () => {
    const failed = answer({ error: { code: 'internal', message: 'The experiments are down.' } }, 500);
    const { calls } = renderWithApp({ routes: [failed, ...registryFixtures], hash: '#/operations/support.reply' });
    await settled(calls);
    expect(screen.queryByRole('link', { name: /^Experiment / })).toBeNull();
    expect(screen.queryByText('The experiments are down.')).toBeNull();
  });
});
