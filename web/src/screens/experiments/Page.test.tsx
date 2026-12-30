// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { statusOf } from '../../ui/status';
import { renderWithApp } from '../../test/render';
import { runHref } from '../evals/RunState';
import { pageFixtures } from './fixtures.page';
import type { Replay } from './Page';

type S = components['schemas'];
type ReportBody = Omit<S['Report'], 'replay'> & { replay?: Replay };

// signedInAs answers /admin/v1/me with a person of role, before the base fixtures do.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

const reports = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path.endsWith('/report'));
const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path.startsWith('/admin/v1/experiments/'));
const reads = (calls: ApiRequest[], name: string) => calls.filter((c) => c.method === 'GET' && c.path === `/admin/v1/experiments/${name}`);

// card is the card under the heading title.
const card = async (title: string) => (await screen.findByRole('heading', { name: title })).closest('.card') as HTMLElement;

// metricRow is the metrics table's row of one metric.
async function metricRow(metric: string): Promise<HTMLElement> {
  const table = await card('Metrics');
  return within(table).getByText(metric).closest('tr') as HTMLElement;
}

// banner is the status banner that starts with text.
async function banner(text: RegExp): Promise<HTMLElement> {
  return (await screen.findByText(text)).closest('[role="status"]') as HTMLElement;
}

// patched answers method and path as the page fixtures do, with the body changed by edit.
function patched<T>(method: string, path: string, edit: (body: T) => T): FixtureRoute {
  return {
    method,
    path,
    reply: async (req) => {
      const f = pageFixtures.find((r) => r.method === method && (r.path as RegExp).test(req.path))!;
      const out = await f.reply(req, req.path.match(f.path as RegExp));
      return { ...out, body: edit(out.body as T) };
    },
  };
}

const open = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ routes: [...routes, ...pageFixtures], hash });

// panel is the open action dialog, or the replay sheet.
const panel = (title: string) => screen.getByRole('dialog', { name: title });

// suiteObject is a stored suite of operation.
const suiteObject = (name: string, operation: string) => ({
  project: 'demo', kind: 'suite', name, version: 1, spec: { operation, dataset: 'support-gold', scorers: [] }, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});
const suitesOf = (...list: ReturnType<typeof suiteObject>[]): FixtureRoute => ({ method: 'GET', path: '/admin/v1/objects/suite', reply: () => ({ body: list }) });
const replays = (calls: ApiRequest[]) => posts(calls).filter((c) => c.path.endsWith('/replay'));

// markOf is the tone of the status mark a word stands beside, and factsOf the header's facts as a person reads them.
const markOf = (word: HTMLElement) => word.closest('.si-w')?.getAttribute('data-tone');
const factsOf = () => [...document.querySelectorAll('.hdr-facts > *')].map((f) => f.textContent!);
// factChip finds a chip of the header's line of facts by all it says: its grey label and its value are two parts.
const factChip = (text: string) => (_: string, el: Element | null) => !!el?.matches('.hdr-facts .chip') && el.textContent === text;

describe('experiment page', () => {
  it('shows the header', async () => {
    open('#/experiments/draft-concise');
    const title = await screen.findByRole('heading', { level: 1, name: 'draft-concise' });
    const header = title.closest('header') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Experiments' }).getAttribute('href')).toBe('#/experiments');
    // The name is plain text, and the line starts at the project.
    expect(title.querySelector('.mono')).toBeNull();
    const crumbs = within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').map((a) => a.textContent);
    expect(crumbs.slice(-2)).toEqual(['Operations', 'Experiments']);
    // The operation is a tag in the header's line of facts, as it is on every record's page.
    const tag = await screen.findByRole('link', { name: 'support.draft' });
    expect(tag.getAttribute('href')).toBe('#/operations/support.draft');
    expect(tag.className.split(' ')).toContain('chip');
    expect(tag.closest('.hdr-facts')).toBeTruthy();
    expect(factsOf()).toEqual(expect.arrayContaining(['Control default', 'Split by unit', 'Shipped default']));
    // A fact is the tinted chip, what it is in grey before its value, as on an operation's page. Only the chip that
    // links to a record is ringed, with its icon.
    expect([...document.querySelectorAll('.hdr-facts .chip')].map((c) => [c.textContent, c.tagName, c.classList.contains('ol'), c.querySelector('.faint')?.textContent ?? null]))
      .toEqual([['support.draft', 'A', true, null], ['Control default', 'SPAN', false, 'Control'], ['Split by unit', 'SPAN', false, 'Split by'], ['Shipped default', 'SPAN', false, 'Shipped']]);
    // The state is said once, in the header, in a word beside its mark; no chip says it again.
    const said = within(header).getByText('Concluded').closest('.si-w') as HTMLElement;
    expect(said.getAttribute('data-tone')).toBe(statusOf('concluded').tone);
    expect(screen.queryByText('concluded')).toBeNull();
    expect(within(header).getByRole('link', { name: 'Results' })).toBeTruthy();
    expect(within(header).getByRole('link', { name: 'History' })).toBeTruthy();
    // bobr's guardrail stop ended it; the conclude after it keeps that end and its reason.
    expect(factsOf().some((f) => /^Ended .*, guardrail error_rate$/.test(f))).toBe(true);
  });

  it('does not repeat the state as the end reason', async () => {
    const concluded = patched<S['ExperimentDetail']>('GET', '/admin/v1/experiments/reply-thinking', (d) => ({
      ...d, spec: { ...d.spec, state: 'concluded', ended_at: '2026-11-24T10:00:00Z', end_reason: 'concluded', shipped: 'low-thinking' },
    }));
    open('#/experiments/reply-thinking', [concluded]);
    await waitFor(() => expect(factsOf()).toContain('Shipped low-thinking'));
    expect(factsOf().some((f) => /concluded/.test(f))).toBe(false);
    expect(factsOf().some((f) => /^Ended \w+ \d+$/.test(f))).toBe(true);
  });

  it('opens the draft the list links to', async () => {
    const { calls } = open('#/experiments/classify-small');
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    // The line under the header names the operation; the draft's body names it too, in what Start does.
    expect(within(document.querySelector('.hdr-facts') as HTMLElement).getByRole('link', { name: 'support.classify' })).toBeTruthy();
    // There it is a link in the sentence's own face, not a word in the code font.
    const said = within(document.querySelector('.empty') as HTMLElement).getByRole('link', { name: 'support.classify' });
    expect([said.getAttribute('href'), said.className]).toEqual(['#/operations/support.classify', 'ent']);
    expect(screen.getByText('Draft').closest('.si-w')).toBeTruthy();
    expect(screen.queryByText(/does not exist/)).toBeNull();
    expect(reports(calls)).toEqual([]);
  });

  it('reads the current phase by default', async () => {
    const { calls } = open('#/experiments/draft-concise');
    const phase3 = await screen.findByRole('button', { name: 'Phase 3' });
    expect(phase3.getAttribute('aria-pressed')).toBe('true');
    await waitFor(() => expect(reports(calls).length).toBe(1));
    expect(reports(calls)[0].query.has('phase')).toBe(false);
    // Which phase the page reads is a fact of the header: the switch, then its dates and when it was computed.
    const phase = document.querySelector('.hdr-facts .exp-phase') as HTMLElement;
    expect(phase.contains(phase3)).toBe(true);
    await waitFor(() => expect(phase.querySelector('.exp-ran')!.textContent).toMatch(/^\w+ \d+ to \w+ \d+, computed /));
  });

  it('names the one phase of an experiment as a fact, with no switch of one', async () => {
    open('#/experiments/reply-thinking');
    await waitFor(() => expect(factsOf().at(-1)).toMatch(/^Phase 1 \w+ \d+ to nowComputed /));
    const phase = document.querySelector('.hdr-facts .exp-phase > .chip')!;
    expect(phase.textContent).toMatch(/^Phase 1 \w+ \d+ to now$/);
    // It is a fact as the others of the line are: tinted, the phase in grey before when it ran.
    expect([phase.className, phase.querySelector('.faint')!.textContent]).toEqual(['chip', 'Phase 1']);
    expect(screen.queryByRole('group', { name: 'Phase' })).toBeNull();
    // Nothing floats between the cards.
    await screen.findByRole('heading', { name: 'Split check' });
    expect([...document.querySelectorAll('.exp-page .content > *')].every((e) => e.classList.contains('card'))).toBe(true);
  });

  it('reads the phase in the address and the one picked', async () => {
    const { calls, user } = open('#/experiments/draft-concise?phase=2');
    await waitFor(() => expect(reports(calls).length).toBe(1));
    expect(reports(calls)[0].query.get('phase')).toBe('2');
    expect((await screen.findByRole('button', { name: 'Phase 2' })).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Phase 1' }));
    await waitFor(() => expect(window.location.hash).toBe('#/experiments/draft-concise?phase=1'));
    await waitFor(() => expect(reports(calls).at(-1)!.query.get('phase')).toBe('1'));
    expect((await screen.findByRole('button', { name: 'Phase 1' })).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows the untrustworthy banner', async () => {
    open('#/experiments/draft-concise?phase=2');
    const b = await banner(/^Untrustworthy:/);
    expect(b.textContent).toContain('the arms did not get the shares of units their weights ask for');
    expect(b.textContent).toContain('Do not read the metrics until the cause is found.');
  });

  it('shows the guardrail banner on a report without a result', async () => {
    // A server older than the result sentence answers none: the banner says what broke.
    const older = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', ({ result: _result, ...r }) => r);
    open('#/experiments/draft-concise?phase=3', [older]);
    const b = await banner(/^Guardrail broken:/);
    // In the metric's unit, as the metrics table writes error_rate's change: +25.0%, not +0.25.
    expect(b.textContent).toBe('Guardrail broken: error_rate on concise, change +25.0%, between +13.0% and +37.0%, limit +2.0%.');
    expect(screen.queryByText(/^Untrustworthy:/)).toBeNull();
  });

  it("draws its numbers in the kit's table, a card each, and no table of its own", async () => {
    open('#/experiments/draft-concise?phase=2');
    await card('Split check');
    for (const [title, label] of [['Split check', 'Split check'], ['Metrics', 'Metrics'], ['Guardrails', 'Guardrails'], ['Replay', 'Replay, arm by arm']]) {
      const table = within(await card(title)).getByRole('table', { name: label });
      expect(table.classList.contains('dtbl')).toBe(true);
    }
    expect(document.querySelector('.exp-table, .exp-wrap, td[data-label]')).toBeNull();
    // A number sits at the right of its column, under its header.
    const split = within(await card('Split check')).getByRole('table', { name: 'Split check' });
    expect(within(split).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Arm', 'Units', 'Observed', 'Expected']);
    // An arm is a variant by its name: the text face, as the page's headline writes it.
    expect(split.querySelector('.mono')).toBeNull();
    expect(within(split).getByText('1,194').closest('td')!.classList.contains('r')).toBe(true);
    // The metric's row starts with its name, then what it is for.
    const cost = await metricRow('cost_per_call');
    expect(cost.querySelector('th.dtbl-title')!.textContent).toContain('cost_per_call');
  });

  it('has one dialog open at a time: the replay sheet, then an action', async () => {
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(within(await card('Replay')).getByRole('button', { name: 'Replay' }));
    expect(await screen.findAllByRole('dialog')).toHaveLength(1);
    expect(panel('Replay phase 1 of reply-thinking')).toBeTruthy();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Ramp' }));
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
    expect(panel('Ramp reply-thinking')).toBeTruthy();
  });

  it('shows the split check against expected shares', async () => {
    open('#/experiments/draft-concise?phase=2');
    const split = await card('Split check');
    const def = within(split).getByText('default').closest('tr') as HTMLElement;
    expect(within(def).getByText('1,194')).toBeTruthy();
    expect(within(def).getByText('54.7%')).toBeTruthy();
    expect(within(def).getByText('50%')).toBeTruthy();
    const con = within(split).getByText('concise').closest('tr') as HTMLElement;
    expect(within(con).getByText('990')).toBeTruthy();
    expect(within(con).getByText('45.3%')).toBeTruthy();
    expect(within(con).getByText('50%')).toBeTruthy();
    expect(within(split).getByText('Crossovers').nextElementSibling?.textContent).toBe('0');
    expect(within(split).getByText('Calls without a unit key').nextElementSibling?.textContent).toBe('4');
    const mark = within(split).getByText('Shares off plan');
    expect(markOf(mark)).toBe('fail');
    expect(mark.getAttribute('title')).toBe('Units per arm do not match the weights');
    expect(within(split).getByText('Evidence against the planned shares: 1,920. At 1,000 or more the shares count as off plan.')).toBeTruthy();
  });

  it('shows each metric with values, change, bar and verdict', async () => {
    open('#/experiments/draft-concise?phase=2');
    const row = await metricRow('cost_per_call');
    const rows = within(row.closest('table')!).getAllByRole('row');
    expect(rows[1]).toBe(row); // the first row under the column names
    // "primary" is a neutral chip: violet is for selection.
    expect(within(row).getByText('primary').className).toBe('chip ol');
    expect(document.querySelector('.exp-page .pill')).toBeNull();
    expect(within(row).getByText('$0.00422')).toBeTruthy();
    expect(within(row).getByText('$0.00036')).toBeTruthy();
    expect(within(row).getByText('n=1,194')).toBeTruthy();
    expect(within(row).getByText('\u2212$0.00386')).toBeTruthy();
    expect(within(row).getByText('\u221291.5%')).toBeTruthy();
    expect(within(row).getByRole('img').getAttribute('aria-label')).toBe('change \u2212$0.00386, interval \u2212$0.00396 to \u2212$0.00376');
    expect(markOf(within(row).getByText('Better'))).toBe('ok');
    expect(within(await metricRow('latency_ms')).queryByText('primary')).toBeNull();
  });

  it('formats each metric by its name', async () => {
    open('#/experiments/draft-concise?phase=2');
    const latency = await metricRow('latency_ms');
    expect(within(latency).getByText('1.8 s')).toBeTruthy();
    expect(within(latency).getByText('\u2212200 ms')).toBeTruthy();
    const reply = await metricRow('outcome:reply');
    expect(within(reply).getByText('20.3%')).toBeTruthy();
    expect(within(reply).getByText('34.0%')).toBeTruthy();
    expect(within(reply).getByText('n=1,010')).toBeTruthy();
    expect(within(reply).getByText('+13.7%')).toBeTruthy();
    expect(within(reply).getByRole('img').getAttribute('aria-label')).toBe('change +13.7%, interval +7.6% to +19.9%');
    expect(within(await metricRow('error_rate')).getAllByText('0.0%').length).toBe(3); // both arms and the change
    expect(within(await metricRow('score:helpful')).getByText('3.91')).toBeTruthy();
    expect(within(await metricRow('latency_p95')).getByText('4.1 s')).toBeTruthy();
  });

  it('formats tokens as counts and other numbers with the decimals of their row', async () => {
    open('#/experiments/reply-thinking');
    expect(within(await metricRow('output_tokens')).getByText('612')).toBeTruthy();
    expect(within(await metricRow('calls_per_unit')).getByText('2.10')).toBeTruthy();
    expect(within(await metricRow('calls_per_unit')).getByText('2.12')).toBeTruthy();
  });

  it("writes a row's values with the same decimals", async () => {
    open('#/experiments/draft-concise?phase=3');
    // The arms cost 0.0042301 and 0.0004102: the larger has three significant digits at five decimals.
    const cost = await metricRow('cost_per_call');
    expect(within(cost).getByText('$0.00423')).toBeTruthy();
    expect(within(cost).getByText('$0.00041')).toBeTruthy();
    expect(within(cost).getByRole('img').getAttribute('aria-label')).toBe('change \u2212$0.00382, interval \u2212$0.00399 to \u2212$0.00365');
  });

  it("writes a row's comparison with decimals of its own", async () => {
    open('#/experiments/draft-concise?phase=2');
    // A judge's scores near 3.9 have two decimals; their change, under 0.21, keeps three.
    const helpful = await metricRow('score:helpful');
    expect(within(helpful).getByText('3.87')).toBeTruthy();
    expect(within(helpful).getByText('\u22120.038')).toBeTruthy();
    expect(within(helpful).getByRole('img').getAttribute('aria-label')).toBe('change \u22120.038, interval \u22120.210 to +0.134');
  });

  it('writes a cost guardrail with the decimals of its row', async () => {
    const guarded = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', (r) => ({
      ...r,
      guardrails: [{ metric: 'cost_per_call', max_worse: 0.0005, variant: 'concise', change: -0.0038199, low: -0.003987, high: -0.003653, bound: -0.003653, broken: false }],
    }));
    open('#/experiments/draft-concise?phase=3', [guarded]);
    const row = within(await card('Guardrails')).getByText('cost_per_call').closest('tr') as HTMLElement;
    expect(within(row).getByText('+$0.00050')).toBeTruthy();
    expect(within(row).getByText('\u2212$0.00382')).toBeTruthy();
    expect(within(row).getByText('\u2212$0.00399 to \u2212$0.00365')).toBeTruthy();
  });

  it('marks advisory and descriptive rows', async () => {
    open('#/experiments/draft-concise?phase=2');
    const advisory = await metricRow('score:helpful');
    expect(within(advisory).getByText('advisory').className.split(' ')).toContain('ol');
    // Its verdict decides nothing, so its mark has no color.
    const mark = within(advisory).getByText('Undecided');
    expect(mark.getAttribute('title')).toBe('Shown only: a judge below gate does not decide');
    expect(markOf(mark)).toBe('none');
    const descriptive = await metricRow('latency_p95');
    expect(within(descriptive).getByText('descriptive')).toBeTruthy();
    expect(within(descriptive).queryByRole('img')).toBeNull();
    expect(within(descriptive).queryByText(/^(better|worse|equivalent|undecided)$/i)).toBeNull();
    expect(within(descriptive).queryByText('no interval')).toBeNull();
  });

  it('shows no interval instead of a zero-width bar', async () => {
    open('#/experiments/draft-concise?phase=2');
    const row = await metricRow('error_rate');
    expect(within(row).getByText('no interval')).toBeTruthy();
    expect(within(row).queryByRole('img')).toBeNull();
  });

  it('shows no interval when the report gives a zero-width one', async () => {
    const flat = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', (r) => ({
      ...r,
      metrics: r.metrics.map((m) => (m.metric === 'error_rate' ? { ...m, comparisons: m.comparisons!.map((c) => ({ ...c, change: 0, low: 0, high: 0 })) } : m)),
    }));
    open('#/experiments/draft-concise?phase=2', [flat]);
    const row = await metricRow('error_rate');
    expect(within(row).getByText('no interval')).toBeTruthy();
    expect(within(row).queryByRole('img')).toBeNull();
  });

  it('writes no sign on a change that rounds to zero', async () => {
    const tiny = patched<ReportBody>('GET', '/admin/v1/experiments/reply-thinking/report', (r) => ({
      ...r,
      metrics: r.metrics.map((m) => (m.metric === 'latency_ms' ? { ...m, comparisons: m.comparisons!.map((c) => ({ ...c, change: -0.12 })) } : m)),
    }));
    open('#/experiments/reply-thinking', [tiny]);
    const row = await metricRow('latency_ms');
    expect(within(row).getByText('0 ms')).toBeTruthy();
    expect(within(row).queryByText('-0 ms')).toBeNull();
    expect(within(row).getByRole('img').getAttribute('aria-label')).toBe('change 0\u00a0ms, interval \u2212180\u00a0ms to +60\u00a0ms');
  });

  it("draws one scale per row, and leaves the verdict's color to its mark", async () => {
    open('#/experiments/draft-concise?phase=3');
    const bar = within(await metricRow('error_rate')).getByRole('img');
    expect(bar.getAttribute('width')).toBe('120');
    expect(bar.getAttribute('height')).toBe('16');
    // The mark beside the bar is red; the bar says how large the change is, in grey.
    expect(bar.getAttribute('class')).toBe('exp-bar');
    expect(markOf(within(await metricRow('error_rate')).getByText('Worse'))).toBe('fail');
    // s = 0.37 * 1.1, so 0 sits at 60, the change at 60 + 60 * 0.25 / s and the bar from 0.13 to 0.37.
    const s = 0.37 * 1.1;
    const x = (v: number) => 60 + (60 * v) / s;
    expect(Number(bar.querySelector('circle')!.getAttribute('cx'))).toBeCloseTo(x(0.25), 3);
    const rect = bar.querySelector('rect')!;
    expect(Number(rect.getAttribute('x'))).toBeCloseTo(x(0.13), 3);
    expect(Number(rect.getAttribute('width'))).toBeCloseTo(x(0.37) - x(0.13), 3);
    expect(markOf(within(await metricRow('cost_per_call')).getByText('Better'))).toBe('ok');
  });

  it('says how many units an undecided metric needs', async () => {
    open('#/experiments/draft-concise?phase=2');
    expect(within(await metricRow('score:helpful')).getByText('about 2,400 units per arm to decide')).toBeTruthy();
    expect(within(await metricRow('cost_per_call')).queryByText(/units per arm/)).toBeNull();
  });

  it('says when an undecided metric needs more than 10x the units', async () => {
    open('#/experiments/draft-concise?phase=3');
    expect(within(await metricRow('outcome:reply')).getByText('more than 10x the current count')).toBeTruthy();
  });

  it('shows guardrails with their limits', async () => {
    open('#/experiments/draft-concise?phase=3');
    const guards = await card('Guardrails');
    const row = within(guards).getByText('error_rate').closest('tr') as HTMLElement;
    expect(within(row).getByText('concise')).toBeTruthy();
    expect(within(row).getByText('+2.0%')).toBeTruthy();
    expect(within(row).getByText('+25.0%')).toBeTruthy();
    expect(within(row).getByText('+13.0% to +37.0%')).toBeTruthy();
    // The same change as the metrics table's.
    expect(within(await metricRow('error_rate')).getByText('+25.0%')).toBeTruthy();
    // Whether it holds is a status mark with its word, as every status of the app is.
    expect(within(row).getByText('Broken').closest('.si-w')!.getAttribute('data-tone')).toBe('fail');
  });

  it('writes a relative guardrail in percent, holding', async () => {
    open('#/experiments/reply-thinking');
    const guards = await card('Guardrails');
    const row = within(guards).getByText('error_rate').closest('tr') as HTMLElement;
    expect(within(row).getByText('+25.0%')).toBeTruthy();
    expect(within(row).getByText('+4.0%')).toBeTruthy();
    expect(within(row).getByText('\u221230.0% to +38.0%')).toBeTruthy();
    expect(within(row).getByText('Holding').closest('.si-w')!.getAttribute('data-tone')).toBe('ok');
  });

  it('writes guardrail numbers in the metric\'s unit, or in percent when relative', async () => {
    const big = patched<ReportBody>('GET', '/admin/v1/experiments/reply-thinking/report', (r) => ({
      ...r,
      guardrails: [
        { metric: 'latency_ms', max_worse: 250, variant: 'low-thinking', change: 1234, low: 1180.6, high: 1287.5, bound: 1180.6, broken: true },
        { metric: 'error_rate', max_worse: 0.25, relative: true, variant: 'low-thinking', change: 12.345, low: 11.1, high: 13.6, bound: 11.1, broken: true },
      ],
    }));
    open('#/experiments/reply-thinking', [big]);
    const guards = await card('Guardrails');
    const abs = within(guards).getByText('latency_ms').closest('tr') as HTMLElement;
    expect(within(abs).getByText('+250 ms')).toBeTruthy();
    expect(within(abs).getByText('+1.2 s')).toBeTruthy();
    expect(within(abs).getByText('+1.2 s to +1.3 s')).toBeTruthy();
    const rel = within(guards).getByText('error_rate').closest('tr') as HTMLElement;
    expect(within(rel).getByText('+25.0%')).toBeTruthy();
    expect(within(rel).getByText('+1234.5%')).toBeTruthy();
    expect(within(rel).getByText('+1110.0% to +1360.0%')).toBeTruthy();
  });

  it('shows no zero-width interval on a guardrail', async () => {
    const flat = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', (r) => ({
      ...r, guardrails: r.guardrails!.map((g) => ({ ...g, change: 0, low: 0, high: 0, bound: 0, broken: false })),
    }));
    open('#/experiments/draft-concise?phase=2', [flat]);
    const guards = await card('Guardrails');
    const row = within(guards).getByText('error_rate').closest('tr') as HTMLElement;
    expect(within(row).getByText('0.0%')).toBeTruthy();
    expect(within(row).getByText('no interval')).toBeTruthy();
    expect(within(row).queryByText('0.0% to 0.0%')).toBeNull();
  });

  it('shows the newest replay', async () => {
    open('#/experiments/draft-concise?phase=2');
    const replay = await card('Replay');
    // The run is a link to its page, not only a name: the toast that said the replay started is long gone.
    const run = within(replay).getByRole('link', { name: 'run_7f3k2m9q' });
    expect(run.classList.contains('chip')).toBe(true);
    expect(run.getAttribute('href')).toBe('#/evals/runs/run_7f3k2m9q');
    // So is the dataset it made.
    expect(within(replay).getByRole('link', { name: 'support-draft-phase-2' }).getAttribute('href')).toBe('#/datasets/support-draft-phase-2');
    expect(markOf(within(replay).getByText('Done'))).toBe('ok');
    const diff = within(replay).getByText('\u22121.0').closest('tr') as HTMLElement;
    expect(within(diff).getByText('concise')).toBeTruthy();
    expect(within(diff).getByText('\u22121.4 to \u22120.60')).toBeTruthy();
    expect(markOf(within(replay).getByText('Got worse'))).toBe('fail');
    expect(within(replay).getByText('helpful: concise \u22121.0 [\u22121.4, \u22120.6] below default')).toBeTruthy();
    expect(within(replay).getByText("concise's settings changed since this phase; the replay ran its current settings.")).toBeTruthy();
  });

  it('reads a replay summary as the evals run writes it', async () => {
    const evals = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', (r) => ({
      ...r, replay: { ...r.replay!, summary: { diffs: [{ candidate: 'variant:concise', diff: -1.0, low: -1.4, high: -0.6, n: 120 }] } },
    }));
    open('#/experiments/draft-concise?phase=2', [evals]);
    const replay = await card('Replay');
    const diff = within(replay).getByText('\u22121.0').closest('tr') as HTMLElement;
    expect(within(diff).getByText('concise')).toBeTruthy();
    expect(within(replay).queryByText('variant:concise')).toBeNull();
    expect(within(replay).queryByText('Status')).toBeNull();
    expect(within(replay).getByText('Run')).toBeTruthy();
  });

  it('says when there is no replay, and offers Replay to the change role', async () => {
    open('#/experiments/draft-concise?phase=1');
    const replay = await card('Replay');
    expect(replay.textContent).toContain(
      'No replay of this phase yet. Replay runs a suite on calls captured in this phase, each arm as it is set up now, and compares the arms case by case.',
    );
    expect(within(replay).getByRole('button', { name: 'Replay' })).toBeTruthy();
    expect(replay.textContent).not.toContain('bobr ab replay');
    cleanup();
    open('#/experiments/draft-concise?phase=1', [signedInAs('read')]);
    const read = await card('Replay');
    expect(read.textContent).toContain('No replay of this phase yet. A person with the change role starts one with Replay.');
    expect(within(read).queryByRole('button', { name: 'Replay' })).toBeNull();
  });

  it('replays a phase on a suite of its operation: a dry run, then a run the evals pages show', async () => {
    const suites = suitesOf(suiteObject('support-quality', 'support.reply'), suiteObject('draft-smoke', 'support.draft'));
    const { user, calls } = open('#/experiments/reply-thinking', [signedInAs('change'), suites]);
    await user.click(within(await card('Replay')).getByRole('button', { name: 'Replay' }));
    const form = panel('Replay phase 1 of reply-thinking');
    const suite = within(form).getByLabelText('Suite') as HTMLSelectElement;
    await waitFor(() => expect([...suite.options].map((o) => o.value)).toEqual(['support-quality']));
    await user.clear(within(form).getByLabelText('Calls to replay'));
    await user.type(within(form).getByLabelText('Calls to replay'), '20');
    await user.click(within(form).getByRole('button', { name: 'Review' }));
    expect(await within(form).findByText('Takes calls captured in phase 1: up to 10 for default and 10 for low-thinking.')).toBeTruthy();
    expect(within(form).getByText('Runs support-quality on them, with default as the baseline. The run may spend up to $2.00.')).toBeTruthy();
    expect(replays(calls).map((c) => [c.query.get('dry_run'), JSON.parse(c.body!)])).toEqual([['true', { suite: 'support-quality', phase: 1, sample: 20 }]]);
    expect(replays(calls)[0].headers['X-Bobr-Reason']).toBeUndefined();
    const before = reports(calls).length;
    await user.type(within(form).getByLabelText('Note (optional)'), 'quality check');
    await user.click(within(form).getByRole('button', { name: 'Start replay' }));
    // The sheet closes, and a toast that stays says the run and is the way to it.
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Replay phase 1 of reply-thinking' })).toBeNull());
    const said = (await screen.findByText(/^Started the replay run run-new-\d+ on the dataset .+\. Its result shows on the Replay card when the run is done\.$/))
      .closest('[role="status"]') as HTMLElement;
    expect(said.closest('.toasts')).toBeTruthy();
    const id = /run (run-new-\d+) /.exec(said.textContent!)![1];
    expect(replays(calls)[1].query.get('dry_run')).toBeNull();
    expect(replays(calls)[1].headers['X-Bobr-Reason']).toBe('quality check');
    await waitFor(() => expect(reports(calls).length).toBeGreaterThan(before));
    // Last in the test: it leaves the page (the run's page has no fixture here and shows its own error).
    await user.click(within(said).getByRole('button', { name: 'Open run' }));
    expect(window.location.hash).toBe(runHref(id));
  });

  it('says when no suite tests the operation, and links to Suites', async () => {
    const { user } = open('#/experiments/draft-concise?phase=1', [suitesOf(suiteObject('reply-quality', 'support.reply'))]);
    await user.click(within(await card('Replay')).getByRole('button', { name: 'Replay' }));
    const form = panel('Replay phase 1 of draft-concise');
    const none = await within(form).findByText(/No suite tests/);
    expect(none.textContent).toBe('No suite tests support.draft yet. A suite says what good means for an operation; add one under Suites, then replay.');
    expect(within(form).getByRole('link', { name: 'Suites' }).getAttribute('href')).toBe('#/suites');
    expect(within(form).queryByRole('button', { name: 'Review' })).toBeNull();
  });

  it('reviews again when Replay opens for another phase: a plan is for the phase it was asked for', async () => {
    const { user, calls } = open('#/experiments/draft-concise?phase=1', [suitesOf(suiteObject('draft-quality', 'support.draft'))]);
    await user.click(within(await card('Replay')).getByRole('button', { name: 'Replay' }));
    const first = panel('Replay phase 1 of draft-concise');
    await waitFor(() => expect((within(first).getByLabelText('Suite') as HTMLSelectElement).value).toBe('draft-quality'));
    await user.click(within(first).getByRole('button', { name: 'Review' }));
    expect(await within(first).findByText(/^Takes calls captured in phase 1/)).toBeTruthy();
    // The page behind a sheet is not usable: the sheet closes first.
    await user.click(within(first).getByRole('button', { name: 'Cancel' }));
    await user.click(screen.getByRole('button', { name: 'Phase 2' }));
    await waitFor(() => expect(reports(calls).at(-1)!.query.get('phase')).toBe('2'));
    const replay = await card('Replay');
    await within(replay).findByText('Got worse');
    await user.click(within(replay).getByRole('button', { name: 'Replay' }));
    const second = panel('Replay phase 2 of draft-concise');
    expect(within(second).queryByText(/^Takes calls captured/)).toBeNull();
    expect(within(second).queryByRole('button', { name: 'Start replay' })).toBeNull();
    expect(within(second).getByRole('button', { name: 'Review' })).toBeTruthy();
    expect(replays(calls).filter((c) => c.query.get('dry_run') !== 'true')).toEqual([]);
  });

  it("says the server's sentence when a replay cannot start, and keeps the panel open", async () => {
    // A dry run answers as the page fixtures do; the replay itself finds no captured calls.
    const fixture = pageFixtures.find((r) => r.method === 'POST' && String(r.path).includes('replay'))!;
    const empty: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/experiments/reply-thinking/replay',
      reply: (req) => req.query.get('dry_run') === 'true'
        ? fixture.reply(req, req.path.match(fixture.path as RegExp))
        : { status: 400, body: { error: { code: 'invalid', message: 'phase 1 of experiment reply-thinking has no captured calls to replay' } } },
    };
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change'), empty, suitesOf(suiteObject('reply-quality', 'support.reply'))]);
    await user.click(within(await card('Replay')).getByRole('button', { name: 'Replay' }));
    const form = panel('Replay phase 1 of reply-thinking');
    await waitFor(() => expect((within(form).getByLabelText('Suite') as HTMLSelectElement).value).toBe('reply-quality'));
    await user.click(within(form).getByRole('button', { name: 'Review' }));
    await user.click(await within(form).findByRole('button', { name: 'Start replay' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('phase 1 of experiment reply-thinking has no captured calls to replay');
    expect(screen.getByRole('dialog', { name: 'Replay phase 1 of reply-thinking' })).toBe(form);
    expect(screen.queryByText(/^Started the replay run/)).toBeNull();
  });

  it('says a leaked split, too few units and a passed replay gate in words', async () => {
    const leaked = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', ({ result: _result, ...r }) => ({
      ...r,
      split_check: { ...r.split_check, status: 'leak' },
      replay: r.replay && { ...r.replay, gate: { answer: 'pass', reasons: [] } },
    }));
    open('#/experiments/draft-concise?phase=2', [leaked]);
    const b = await banner(/^Untrustworthy:/);
    expect(b.textContent).toBe('Untrustworthy: units reached an arm of weight 0, or more than one arm. Do not read the metrics until the cause is found.');
    const mark = within(await card('Split check')).getByText('Units leaked');
    expect(markOf(mark)).toBe('fail');
    expect(mark.getAttribute('title')).toBe('Units reached an arm of weight 0, or more than 1 in 100 units reached more than one arm');
    expect(markOf(within(await card('Replay')).getByText('Passed'))).toBe('ok');
    cleanup();
    const few = patched<ReportBody>('GET', '/admin/v1/experiments/draft-concise/report', (r) => ({
      ...r,
      split_check: { ...r.split_check, status: 'too_few', evidence: null as unknown as number },
    }));
    open('#/experiments/draft-concise?phase=2', [few]);
    const split = await card('Split check');
    expect(within(split).getByText('Too few units yet').getAttribute('title')).toBe('Under 100 units: too few to check the split');
    expect(within(split).getByText('Under 100 units: too few to check the split.')).toBeTruthy();
  });

  it('shows the report state lines', async () => {
    const odd = patched<S['Report']>('GET', '/admin/v1/experiments/reply-thinking/report', (r) => ({
      ...r, stale: true, no_control: true, not_in_force: true, arms: r.arms.map((a) => (a.control ? { ...a, weight: 0 } : a)),
    }));
    open('#/experiments/reply-thinking', [odd]);
    expect(await screen.findByText(/^Computed /)).toBeTruthy();
    expect(screen.getByText('This report is stale: the last two runs did not finish.')).toBeTruthy();
    expect(screen.getByText('No control: the control has weight 0 in this phase, so no arm is compared with it.')).toBeTruthy();
    expect(screen.getByText('Not in force: another experiment runs on this operation.')).toBeTruthy();
  });

  // Right after a start no call has come yet: the control has a weight and no units, which is no result yet, not a fault.
  it('says a phase whose control has had no units has no result yet, with no warning', async () => {
    const waiting = patched<S['Report']>('GET', '/admin/v1/experiments/reply-thinking/report', (r) => ({
      ...r, no_control: true, verdict: { status: 'no_control', decided: false }, result: undefined,
    }));
    open('#/experiments/reply-thinking', [waiting]);
    expect(await screen.findByText('No result yet: the control has had no units.')).toBeTruthy();
    expect(screen.queryByText(/Verdict: no_control/)).toBeNull();
    expect(screen.queryByText(/^No control:/)).toBeNull();
  });

  it('says what a report with no metric and no guardrail would show, and offers the editor only where the experiment is edited', async () => {
    const bare = (name: string) => patched<ReportBody>('GET', `/admin/v1/experiments/${name}/report`, (r) => ({ ...r, metrics: [], guardrails: [] }));
    // The kit's empty state of a card: its title, its sentence, then its buttons.
    const said = async (title: string) => {
      const box = (await card(title)).querySelector('.empty')!;
      return [...box.querySelectorAll('.empty-t, .empty-b, .empty-a button, .empty-a a')].map((el) => el.textContent);
    };
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change'), bare('reply-thinking')]);
    // Only the phase's calls fill the metrics: no button of the page makes one.
    expect(await said('Metrics')).toEqual([
      'No metrics in this report',
      "Each metric shows here with every arm's value and its change against the control, once the report has calls of this phase to read.",
    ]);
    expect(await said('Guardrails')).toEqual(['No guardrails', 'A guardrail is a limit a variant must not break, such as a higher error rate.', 'Edit the experiment']);
    await user.click(screen.getByRole('button', { name: 'Edit the experiment' }));
    // The experiment's editor, where its guardrails are set.
    expect(await screen.findByRole('dialog', { name: /reply-thinking/ })).toBeTruthy();
    cleanup();

    // A reader edits nothing, and a concluded experiment is not edited: the card only says what a guardrail is.
    open('#/experiments/reply-thinking', [signedInAs('read'), bare('reply-thinking')]);
    expect(await said('Guardrails')).toEqual(['No guardrails', 'A guardrail is a limit a variant must not break, such as a higher error rate.']);
    cleanup();
    open('#/experiments/draft-concise', [signedInAs('change'), bare('draft-concise')]);
    expect(await said('Guardrails')).toEqual(['No guardrails', 'A guardrail is a limit a variant must not break, such as a higher error rate.']);
  });

  it('hides actions below change', async () => {
    open('#/experiments/reply-thinking', [signedInAs('read')]);
    await screen.findByRole('heading', { name: 'Metrics' });
    // A running experiment's mark is the spinner, so its words say since when.
    const said = screen.getByText(/^Running since \w+ \d+$/).closest('.si-w') as HTMLElement;
    expect(said.getAttribute('data-tone')).toBe('run');
    for (const name of ['Ramp', 'Stop', 'Conclude']) expect(screen.queryByRole('button', { name })).toBeNull();
  });

  it('offers Edit on a draft and a running experiment, to the change role only', async () => {
    open('#/experiments/reply-thinking', [signedInAs('change')]);
    const header = (await screen.findByRole('heading', { level: 1, name: 'reply-thinking' })).closest('header') as HTMLElement;
    await within(header).findByRole('button', { name: 'Edit' });
    expect(within(header).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit', 'Ramp', 'Stop', 'Conclude']);
    // One filled button, the last: the move that ends the test.
    expect([...header.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Conclude']);
    cleanup();

    open('#/experiments/classify-small', [signedInAs('change')]);
    expect(await screen.findByRole('button', { name: 'Edit' })).toBeTruthy();
    cleanup();

    // A concluded experiment is not edited.
    open('#/experiments/draft-concise', [signedInAs('change')]);
    expect(await screen.findByText(factChip('Shipped default'))).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('offers no Edit to a reader', async () => {
    open('#/experiments/classify-small', [signedInAs('read')]);
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
  });

  it('offers only conclude on a stopped experiment, and nothing on a concluded one', async () => {
    const stopped = patched<S['ExperimentDetail']>('GET', '/admin/v1/experiments/reply-thinking', (d) => ({
      ...d, spec: { ...d.spec, state: 'stopped', ended_at: '2026-11-24T10:00:00Z', end_reason: 'stopped by bo@example.com' },
    }));
    open('#/experiments/reply-thinking', [signedInAs('change'), stopped]);
    expect(await screen.findByRole('button', { name: 'Conclude' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Ramp' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull();
    // A stopped experiment is not edited: Conclude is all its header offers.
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.getByText('Stopped').closest('.si-w')!.getAttribute('data-tone')).toBe('warn');
  });

  it('leaves no empty actions box on a concluded experiment', async () => {
    open('#/experiments/draft-concise', [signedInAs('change')]);
    const header = (await screen.findByRole('heading', { level: 1, name: 'draft-concise' })).closest('header') as HTMLElement;
    await screen.findByText(factChip('Shipped default'));
    expect(header.querySelector('.acts')).toBeNull();
  });

  it('stops with an empty note, sent as no header', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const form = panel('Stop reply-thinking');
    expect(within(form).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    const before = reads(calls, 'reply-thinking').length;
    await user.click(within(form).getByRole('button', { name: 'Stop' }));
    await waitFor(() => expect(posts(calls).length).toBe(1));
    const sent = posts(calls)[0];
    expect(sent.path).toBe('/admin/v1/experiments/reply-thinking/stop');
    expect(sent.headers).not.toHaveProperty('X-Bobr-Reason');
    expect(sent.body).toBeUndefined();
    await waitFor(() => expect(reads(calls, 'reply-thinking').length).toBe(before + 1));
    expect(screen.queryByRole('dialog', { name: 'Stop reply-thinking' })).toBeNull();
    expect(await screen.findByText('Stopped the experiment reply-thinking.')).toBeTruthy();
  });

  it('refuses a reason a header cannot carry', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const form = panel('Stop reply-thinking');
    await user.type(within(form).getByLabelText('Note (optional)'), 'bad\u0007');
    await user.click(within(form).getByRole('button', { name: 'Stop' }));
    expect(within(form).getByRole('alert').textContent).toContain('A request header cannot carry');
    expect(posts(calls)).toEqual([]);
    expect(screen.queryByText(/^(Ramped|Stopped|Concluded) the experiment/)).toBeNull();
  });

  it('ramps with the weights given', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Ramp' }));
    const form = panel('Ramp reply-thinking');
    const def = within(form).getByLabelText('default') as HTMLInputElement;
    const low = within(form).getByLabelText('low-thinking') as HTMLInputElement;
    expect(def.value).toBe('80');
    expect(low.value).toBe('20');
    await user.type(within(form).getByLabelText('Note (optional)'), 'ramp');

    // The current weights would start no phase: the server writes nothing for them.
    await user.click(within(form).getByRole('button', { name: 'Ramp' }));
    expect(within(form).getByRole('alert').textContent).toBe('These are the current weights. Change one to start a new phase.');
    expect(posts(calls)).toEqual([]);

    await user.clear(def);
    await user.type(def, '0');
    await user.clear(low);
    await user.type(low, '0');
    await user.click(within(form).getByRole('button', { name: 'Ramp' }));
    expect(within(form).getByRole('alert').textContent).toBe('At least one weight must be above 0.');

    await user.clear(low);
    await user.type(low, '1.5');
    await user.click(within(form).getByRole('button', { name: 'Ramp' }));
    expect(within(form).getByRole('alert').textContent).toBe('Weights are whole numbers of 0 or more.');
    expect(posts(calls)).toEqual([]);

    await user.clear(def);
    await user.type(def, '50');
    await user.clear(low);
    await user.type(low, '50');
    await user.click(within(form).getByRole('button', { name: 'Ramp' }));
    await waitFor(() => expect(posts(calls).length).toBe(1));
    const sent = posts(calls)[0];
    expect(sent.path).toBe('/admin/v1/experiments/reply-thinking/ramp');
    expect(JSON.parse(sent.body!)).toEqual({ weights: { default: 50, 'low-thinking': 50 } });
    expect(sent.headers['X-Bobr-Reason']).toBe('ramp');
    expect(await screen.findByText('Ramped the experiment reply-thinking.')).toBeTruthy();
  });

  // warned answers a ramp of reply-thinking as an advisory eval gate does: applied, with one failed check.
  const gateMessage = 'variant low-thinking of support.reply: suite smoke has no finished server run of low-thinking since its settings changed';
  const warned: FixtureRoute = {
    method: 'POST', path: '/admin/v1/experiments/reply-thinking/ramp',
    reply: () => ({
      body: { objects: [], changes: [], warnings: [{ name: 'eval_gate', ok: false, advisory: true, message: gateMessage }] } satisfies S['ABWriteResult'],
    }),
  };

  // rampTo50 opens the ramp form of reply-thinking and sends 50/50 with a reason.
  async function rampTo50(user: ReturnType<typeof open>['user']) {
    await user.click(await screen.findByRole('button', { name: 'Ramp' }));
    const form = panel('Ramp reply-thinking');
    await user.clear(within(form).getByLabelText('default'));
    await user.type(within(form).getByLabelText('default'), '50');
    await user.clear(within(form).getByLabelText('low-thinking'));
    await user.type(within(form).getByLabelText('low-thinking'), '50');
    await user.type(within(form).getByLabelText('Note (optional)'), 'ramp');
    await user.click(within(form).getByRole('button', { name: 'Ramp' }));
    return form;
  }

  it('shows an advisory gate warning after a ramp and closes on Done', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change'), warned]);
    const form = await rampTo50(user);
    const line = await within(form).findByRole('status');
    expect(line.textContent).toBe(`Warning: ${gateMessage}`);
    expect(within(form).queryByLabelText('Note (optional)')).toBeNull();
    // The write was applied: the toast says so while the warnings stay until Done.
    expect(screen.getByText('Ramped the experiment reply-thinking.')).toBeTruthy();
    const before = reads(calls, 'reply-thinking').length;
    await user.click(within(form).getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog', { name: 'Ramp reply-thinking' })).toBeNull();
    await waitFor(() => expect(reads(calls, 'reply-thinking').length).toBe(before + 1));
  });

  it('stays open while a ramp is sent, so the warnings of one closed early are not lost', async () => {
    // The ramp waits for release, so the test sees the dialog while the request runs.
    let release = () => {};
    const slow: FixtureRoute = { ...warned, reply: (req, m) => new Promise((ok) => { release = () => ok(warned.reply(req, m)); }) };
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change'), slow]);
    const form = await rampTo50(user);
    const cancel = within(form).getByRole('button', { name: 'Cancel' });
    await waitFor(() => expect(cancel.getAttribute('aria-disabled')).toBe('true'));
    expect(form.getAttribute('aria-busy')).toBe('true');
    // Neither Cancel, the close button nor Escape closes it: the server may apply the write, and its answer
    // is said here.
    await user.click(cancel);
    await user.click(within(form).getByRole('button', { name: 'Close' }));
    await user.keyboard('{Escape}');
    expect(screen.getByRole('dialog', { name: 'Ramp reply-thinking' })).toBe(form);
    release();
    expect((await within(form).findByRole('status')).textContent).toBe(`Warning: ${gateMessage}`);
    const before = reads(calls, 'reply-thinking').length;
    await user.click(within(form).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(reads(calls, 'reply-thinking').length).toBe(before + 1));
  });

  it('reads the experiment again when a warned ramp is closed', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change'), warned]);
    const form = await rampTo50(user);
    await within(form).findByRole('status');
    const before = reads(calls, 'reply-thinking').length;
    await user.click(within(form).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog', { name: 'Ramp reply-thinking' })).toBeNull();
    await waitFor(() => expect(reads(calls, 'reply-thinking').length).toBe(before + 1));
  });

  it('closes a form with Cancel, sending nothing', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Ramp' }));
    const form = panel('Ramp reply-thinking');
    await user.type(within(form).getByLabelText('Note (optional)'), 'ramp');
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Ramp reply-thinking' })).toBeNull();
    expect(posts(calls)).toEqual([]);
  });

  it('lists the ramp weights in the phase order, control first', async () => {
    const three = patched<S['ExperimentDetail']>('GET', '/admin/v1/experiments/reply-thinking', (d) => ({
      ...d,
      phases: d.phases.map((p) => ({
        ...p,
        weights: { 'a-low': 10, 'low-thinking': 20, default: 70 },
        arms: ['a-low', 'default', 'low-thinking'],
        variants: [{ name: 'low-thinking', weight: 20 }, { name: 'default', weight: 70 }, { name: 'a-low', weight: 10 }],
      })),
    }));
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change'), three]);
    await user.click(await screen.findByRole('button', { name: 'Ramp' }));
    const form = panel('Ramp reply-thinking');
    const labels = Array.from(form.querySelectorAll('.field > label')).map((l) => l.textContent);
    expect(labels).toEqual(['default', 'low-thinking', 'a-low', 'Note (optional)']);
  });

  it('concludes with the variant chosen', async () => {
    const { calls, user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Conclude' }));
    const form = panel('Conclude reply-thinking');
    await user.type(within(form).getByLabelText('Note (optional)'), 'done');
    await user.click(within(form).getByRole('button', { name: 'Conclude' }));
    expect(within(form).getByRole('alert').textContent).toBe('Pick the variant to ship.');
    expect(posts(calls)).toEqual([]);
    await user.selectOptions(within(form).getByLabelText('Ship'), 'default');
    await user.click(within(form).getByRole('button', { name: 'Conclude' }));
    await waitFor(() => expect(posts(calls).length).toBe(1));
    const sent = posts(calls)[0];
    expect(sent.path).toBe('/admin/v1/experiments/reply-thinking/conclude');
    expect(JSON.parse(sent.body!)).toEqual({ ship: 'default' });
    expect(sent.headers['X-Bobr-Reason']).toBe('done');
    expect(await screen.findByText('Concluded the experiment reply-thinking.')).toBeTruthy();
  });

  it("shows the server's refusal", async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/experiments/reply-thinking/stop',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'concluded: experiment reply-thinking is concluded' } } }),
    };
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change'), refuse]);
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const form = panel('Stop reply-thinking');
    await user.type(within(form).getByLabelText('Note (optional)'), 'enough data');
    await user.click(within(form).getByRole('button', { name: 'Stop' }));
    await waitFor(() => expect(within(form).getByRole('alert').textContent).toBe('concluded: experiment reply-thinking is concluded'));
    expect(panel('Stop reply-thinking')).toBe(form);
    expect(screen.queryByText(/^(Ramped|Stopped|Concluded) the experiment/)).toBeNull();
  });

  it('asks Stop in a small dialog and Ramp in a larger one, over a page that is not usable meanwhile', async () => {
    const { user } = open('#/experiments/reply-thinking', [signedInAs('change')]);
    await user.click(await screen.findByRole('button', { name: 'Stop' }));
    const stop = panel('Stop reply-thinking');
    expect(stop.getAttribute('aria-modal')).toBe('true');
    expect(stop.classList.contains('dlg-sm')).toBe(true);
    expect(within(stop).getAllByRole('button').map((b) => b.textContent)).toEqual(['', 'Cancel', 'Stop']);
    await user.click(within(stop).getByRole('button', { name: 'Cancel' }));
    await user.click(screen.getByRole('button', { name: 'Ramp' }));
    expect(panel('Ramp reply-thinking').classList.contains('dlg-sm')).toBe(false);
  });

  it('switches to the History tab', async () => {
    const { user } = open('#/experiments/draft-concise?phase=2');
    await card('Split check');
    const results = screen.getByRole('link', { name: 'Results' });
    expect(results.getAttribute('href')).toBe('#/experiments/draft-concise?phase=2');
    await user.click(screen.getByRole('link', { name: 'History' }));
    await waitFor(() => expect(window.location.hash).toBe('#/experiments/draft-concise/history?phase=2'));
    await waitFor(() => expect(screen.getByRole('link', { name: 'History' }).getAttribute('aria-current')).toBe('page'));
    expect(screen.getByRole('link', { name: 'Results' }).getAttribute('aria-current')).toBeNull();
    expect(screen.queryByRole('heading', { name: 'Split check' })).toBeNull();
    expect((screen.getByRole('button', { name: 'Phase 2' })).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows a draft as not started', async () => {
    const draft: FixtureRoute = {
      method: 'GET', path: '/admin/v1/experiments/reply-long',
      reply: () => ({
        body: {
          name: 'reply-long', version: 1, phases: [], events: [],
          // The server leaves state out for a draft.
          spec: { operation: 'support.reply', control: 'default', unit: 'tenant', primary: { metric: 'outcome:reply' } },
        } satisfies S['ExperimentDetail'],
      }),
    };
    const { calls } = open('#/experiments/reply-long', [signedInAs('admin'), draft]);
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    expect(screen.getByText(factChip('Split by tenant'))).toBeTruthy();
    expect(screen.getByText('Draft').closest('.si-w')).toBeTruthy();
    expect(document.body.textContent).toContain("Start sends support.reply's live calls to its variants at the shares you pick.");
    expect(screen.queryByText(/bobr ab start/)).toBeNull();
    expect(screen.queryByRole('group', { name: 'Phase' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'History' })).toBeNull();
    for (const name of ['Ramp', 'Stop', 'Conclude']) expect(screen.queryByRole('button', { name })).toBeNull();
    expect(reports(calls)).toEqual([]);
  });

  it('offers Start in a draft\'s empty state to the change role, and to a reader no button', async () => {
    const { user } = open('#/experiments/classify-small', [signedInAs('change')]);
    const box = (await screen.findByText('Not started yet')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    // One Start on the page: the empty state's, the page's one filled button. The header keeps Edit.
    const header = screen.getByRole('heading', { level: 1, name: 'classify-small' }).closest('header') as HTMLElement;
    expect(within(header).queryByRole('button', { name: 'Start' })).toBeNull();
    expect(within(header).getByRole('button', { name: 'Edit' })).toBeTruthy();
    expect(screen.getAllByRole('button', { name: 'Start' })).toHaveLength(1);
    expect(within(box).getByRole('button', { name: 'Start' }).classList.contains('pri')).toBe(true);
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Start']);
    await user.click(within(box).getByRole('button', { name: 'Start' }));
    expect(await screen.findByRole('dialog', { name: /^Start / })).toBeTruthy();
    cleanup();

    open('#/experiments/classify-small', [signedInAs('read')]);
    const read = (await screen.findByText('Not started yet')).closest('.empty') as HTMLElement;
    expect(within(read).queryByRole('button')).toBeNull();
  });

  it('says when no experiment has the name', async () => {
    const { calls } = open('#/experiments/nothing-here');
    expect(await screen.findByText('experiment nothing-here does not exist')).toBeTruthy();
    expect(reports(calls)).toEqual([]);
  });
});
