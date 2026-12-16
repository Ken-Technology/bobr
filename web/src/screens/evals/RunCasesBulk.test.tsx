// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Role4Key } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { calibrationRoute, fixtures, runs } from './fixtures';
import { addedText, queuedText, runCaseActions } from './RunCasesBulk';

const asKey = (role: Role4Key): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});
const answer = (method: string, path: string, body: unknown): FixtureRoute => ({ method, path, reply: () => ({ body }) });
const obj = (name: string, spec: unknown) => ({ project: 'demo', kind: 'rubric', name, version: 1, spec, updated_at: '2026-11-01T09:00:00Z', updated_by: 'ci' });
const RUBRICS = answer('GET', '/admin/v1/objects/rubric', [obj('helpful', { criteria: [] }), obj('flow', { subject: 'trace', criteria: [] })]);
const ENQUEUE = answer('POST', '/admin/v1/eval/labels/enqueue', { added: 3, duplicates: 1, skipped: 0 });
const ds = (name: string, more: object) => ({ name, kind: 'cases', created_at: '2026-11-01T09:00:00Z', cases: 10, dev: 8, holdout: 2, ...more });
const DATASETS = answer('GET', '/admin/v1/eval/datasets', { datasets: [
  ds('support-gold', { operation: 'support.reply' }), ds('from-prod', { operation: 'support.reply' }), ds('scratch', {}),
  ds('search-gold', { operation: 'search.rerank' }), ds('labels.helpful', { kind: 'labels', rubric: 'helpful' }),
] });
const ask = (text: string) => ({ messages: [{ role: 'user', content: [{ type: 'text', text }] }] });
const SOURCE = answer('GET', '/admin/v1/eval/datasets/support-gold/cases', { cases: [
  { id: 'c01', split: 'dev', input: ask('[q01] one'), valid_from: '2026-11-01T09:00:00Z' },
  { id: 'c02', split: 'dev', input: ask('[q02] two'), expected: 'Answer 02', valid_from: '2026-11-01T09:00:00Z' },
  { id: 'c03', split: 'dev', input: ask('[q03] three'), valid_from: '2026-11-01T09:00:00Z' },
] });
const PUT = answer('POST', '/admin/v1/eval/datasets/from-prod/cases', { added: 1, changed: 1, unchanged: 0 });
const at = (role: Role4Key, routes: FixtureRoute[] = []) =>
  renderWithApp({ hash: '#/evals/runs/run-q2', routes: [asKey(role), ...routes, ...fixtures, calibrationRoute] });
const tick = async (user: ReturnType<typeof at>['user'], ...ids: string[]) => {
  for (const id of ids) await user.click(await screen.findByRole('checkbox', { name: `Select case ${id}` }));
};

describe('a run: ticked cases', () => {
  it('asks people to label the ticked cases on a call rubric', async () => {
    const { calls, user } = at('change', [RUBRICS, ENQUEUE]);
    await tick(user, 'c01', 'c02');
    const bar = screen.getByRole('group', { name: 'Selected cases' });
    expect(bar.textContent).toContain('2 selected');
    await user.click(within(bar).getByRole('button', { name: 'Ask people to label' }));
    const panel = await screen.findByRole('dialog', { name: 'Ask people to label · 2 cases' });
    const rubric = await within(panel).findByLabelText<HTMLSelectElement>('Rubric');
    expect([...rubric.options].map((o) => o.value).filter(Boolean)).toEqual(['helpful']);
    await user.click(within(panel).getByRole('button', { name: 'Queue for labels' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const post = calls.find((c) => c.method === 'POST' && c.path === '/admin/v1/eval/labels/enqueue')!;
    expect(JSON.parse(post.body ?? '{}')).toEqual({ rubric: 'helpful', run: 'run-q2', cases: ['c01', 'c02'] });
    expect(await screen.findByText(/Queued 3 answers for/)).toBeTruthy();
    expect(document.body.textContent).toContain('Queued 3 answers for helpful; 1 already queued.');
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select case c01' }).checked).toBe(false);
  });

  it('says so when no rubric scores calls, and keeps Queue for labels off', async () => {
    const { user } = at('change', [answer('GET', '/admin/v1/objects/rubric', [obj('flow', { subject: 'trace', criteria: [] })])]);
    await tick(user, 'c01');
    await user.click(within(screen.getByRole('group', { name: 'Selected cases' })).getByRole('button', { name: 'Ask people to label' }));
    const panel = await screen.findByRole('dialog', { name: 'Ask people to label · 1 case' });
    expect(await within(panel).findByText('No rubric for calls yet.')).toBeTruthy();
    expect(within(panel).getByRole<HTMLButtonElement>('button', { name: 'Queue for labels' }).disabled).toBe(true);
  });

  it('shows the server\'s refusal in the panel', async () => {
    const refuse: FixtureRoute = {
      method: 'POST', path: '/admin/v1/eval/labels/enqueue',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'rubric helpful is a trace rubric' } } }),
    };
    const { user } = at('change', [RUBRICS, refuse]);
    await tick(user, 'c01');
    await user.click(within(screen.getByRole('group', { name: 'Selected cases' })).getByRole('button', { name: 'Ask people to label' }));
    const panel = await screen.findByRole('dialog', { name: 'Ask people to label · 1 case' });
    await within(panel).findByLabelText('Rubric');
    await user.click(within(panel).getByRole('button', { name: 'Queue for labels' }));
    expect((await within(panel).findByRole('alert')).textContent).toBe('rubric helpful is a trace rubric');
  });

  it('copies the ticked cases into another dataset of the operation, after its dry run', async () => {
    const { calls, user } = at('change', [DATASETS, SOURCE, PUT]);
    await tick(user, 'c01', 'c02');
    await user.click(within(screen.getByRole('group', { name: 'Selected cases' })).getByRole('button', { name: 'Add to a dataset' }));
    const panel = await screen.findByRole('dialog', { name: 'Add to a dataset · 2 cases' });
    const pick = await within(panel).findByLabelText<HTMLSelectElement>('Dataset');
    expect([...pick.options].map((o) => o.value).filter(Boolean)).toEqual(['from-prod', 'scratch']);
    await user.selectOptions(pick, 'from-prod');
    await user.click(within(panel).getByRole('button', { name: 'Review' }));
    expect(await within(panel).findByText('Adds 1 case to', { exact: false })).toBeTruthy();
    expect(panel.textContent).toContain('Replaces 1 case from-prod already holds under the same id.');

    const read = calls.find((c) => c.method === 'GET' && c.path === '/admin/v1/eval/datasets/support-gold/cases')!;
    expect(read.query.get('as_of')).toBe(runs['run-q2'].dataset_as_of);
    expect(read.query.get('include_holdout')).toBeNull(); // a change key does not see held-out cases
    const puts = () => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/eval/datasets/from-prod/cases');
    expect(puts()).toHaveLength(1);
    expect(puts()[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(puts()[0].body ?? '[]')).toEqual([
      { id: 'c01', split: 'dev', input: { messages: [{ role: 'user', content: [{ type: 'text', text: '[q01] one' }] }] } },
      { id: 'c02', split: 'dev', input: { messages: [{ role: 'user', content: [{ type: 'text', text: '[q02] two' }] }] }, expected: 'Answer 02' },
    ]);

    await user.type(within(panel).getByLabelText('Note (optional)'), 'keep these');
    await user.click(within(panel).getByRole('button', { name: 'Add 2 cases' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(puts()).toHaveLength(2);
    expect(puts()[1].query.get('dry_run')).toBeNull();
    expect(puts()[1].headers['X-Bobr-Reason']).toBe('keep these');
    expect(document.body.textContent).toContain('Added 1 case to from-prod, replaced 1.');
  });

  it('says which ticked cases the run\'s dataset does not hold, and that nothing is left to add', async () => {
    const { user } = at('change', [DATASETS, SOURCE, answer('POST', '/admin/v1/eval/datasets/from-prod/cases', { added: 0, changed: 0, unchanged: 1 })]);
    await tick(user, 'c03', 'c04', 'c05');
    await user.click(within(screen.getByRole('group', { name: 'Selected cases' })).getByRole('button', { name: 'Add to a dataset' }));
    const panel = await screen.findByRole('dialog', { name: 'Add to a dataset · 3 cases' });
    await user.selectOptions(await within(panel).findByLabelText('Dataset'), 'from-prod');
    await user.click(within(panel).getByRole('button', { name: 'Review' }));
    await within(panel).findByText('is already there as it is', { exact: false });
    expect(panel.textContent).toContain('1 case is already there as it is.');
    expect(panel.textContent).toContain('2 ticked cases were not found in support-gold as the run read it.');
    expect(within(panel).getByRole<HTMLButtonElement>('button', { name: 'Nothing to add' }).disabled).toBe(true);
  });

  it('ticks every case shown from the header, and a new filter clears the ticks', async () => {
    const { user } = at('change');
    await user.click(await screen.findByRole('checkbox', { name: 'Select every case shown' }));
    await waitFor(() => expect(screen.getByRole('group', { name: 'Selected cases' }).textContent).toContain('34 selected'));
    await user.click(within(screen.getByRole('group', { name: 'Show cases' })).getByRole('button', { name: /^Failed/ }));
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Selected cases' })).toBeNull());
  });

  it('marks the header box mixed when some cases are ticked, and draws a ticked row as selected', async () => {
    const { user } = at('change');
    await tick(user, 'c02');
    const all = screen.getByRole<HTMLInputElement>('checkbox', { name: 'Select every case shown' });
    expect(all.checked).toBe(false);
    expect(all.indeterminate).toBe(true);
    const row = screen.getByRole('checkbox', { name: 'Select case c02' }).closest('tr')!;
    expect(row.classList.contains('sel')).toBe(true);
  });

  it('opens no row when a checkbox is clicked', async () => {
    const { user } = at('change');
    await tick(user, 'c03');
    expect(screen.queryByRole('region', { name: 'Case c03' })).toBeNull();
  });

  it('draws no checkbox for the role read', async () => {
    at('read');
    await screen.findByRole('table', { name: 'Cases' });
    expect(screen.queryByRole('checkbox', { name: 'Select case c01' })).toBeNull();
  });

  it('draws no checkbox on the run of a suite of traces', async () => {
    const q2 = runs['run-q2'];
    const traced = answer('GET', '/admin/v1/eval/runs/run-q2', { ...q2, specs: { ...q2.specs, suite: { ...q2.specs.suite, subject: 'trace' } } });
    at('change', [traced]);
    await screen.findByRole('table', { name: 'Cases' });
    expect(screen.queryByRole('checkbox', { name: 'Select case c01' })).toBeNull();
  });

  it('keeps Add to a dataset off on a run that read no dataset', async () => {
    const { user } = renderWithApp({ hash: '#/evals/runs/run-imp-1', routes: [asKey('change'), ...fixtures, calibrationRoute] });
    const box = await screen.findAllByRole('checkbox', { name: /^Select case / });
    await user.click(box[0]);
    const add = within(screen.getByRole('group', { name: 'Selected cases' })).getByRole<HTMLButtonElement>('button', { name: 'Add to a dataset' });
    expect(add.disabled).toBe(true);
    expect(add.title).toBe('This run read no dataset');
  });
});

describe('ticked cases: a phone', () => {
  it('starts a card\'s text past the checkbox and the chevron, and keeps an open case\'s detail at the card\'s padding', async () => {
    // On a phone each row is a card with its first cell in the corner, 12 px in: the checkbox (15 px), the gap
    // (8 px) and the chevron (24 px) end at 59 px, so the card's text must start past that or the chevron covers
    // the case id. jsdom lays nothing out, so this reads the stylesheet's phone rules.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/run-cases.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.slice(css.indexOf('@media (max-width:767px){'));
    const px = (rule: RegExp) => Number(rule.exec(phone)?.[1]);
    expect(px(/\.ev-page \.cs-table\.pick \.dtbl-row\{padding-left:(\d+)px\}/)).toBeGreaterThanOrEqual(12 + 15 + 8 + 24 + 8);
    expect(px(/\.ev-page \.cs-table\.pick tr\.cs-x > td\{padding-left:(\d+)px\}/)).toBe(16);
  });
});

describe('ticked cases: the actions', () => {
  it('keeps Ask people to label off past 1,000 ticked cases', () => {
    const label = runCaseActions(runs['run-q2']).find((a) => a.key === 'labels')!;
    expect(label.why?.(Array.from({ length: 1000 }, (_, i) => `c${i}`))).toBeUndefined();
    expect(label.why?.(Array.from({ length: 1001 }, (_, i) => `c${i}`))).toBe('Tick at most 1,000 cases');
  });
});

describe('ticked cases: the banner', () => {
  it('says what was queued and added, each count only when above 0', () => {
    expect(queuedText({ added: 3, duplicates: 1, skipped: 2 }, 'helpful')).toBe('Queued 3 answers for `helpful`; 1 already queued; 2 with no stored answer left out.');
    expect(queuedText({ added: 1, duplicates: 0, skipped: 0 }, 'helpful')).toBe('Queued 1 answer for `helpful`.');
    expect(queuedText({ added: 0, duplicates: 2, skipped: 0 }, 'helpful')).toBe('Queued 0 answers for `helpful`; 2 already queued.');
    expect(queuedText({ added: 0, duplicates: 0, skipped: 0 }, 'helpful')).toBe('Queued 0 answers for `helpful`.');
    expect(queuedText({ added: 1200, duplicates: 0, skipped: 0 }, 'helpful')).toBe('Queued 1,200 answers for `helpful`.');
    expect(addedText({ added: 2, changed: 0, unchanged: 1 }, 'from-prod')).toBe('Added 2 cases to `from-prod`.');
    expect(addedText({ added: 1, changed: 1, unchanged: 0 }, 'from-prod')).toBe('Added 1 case to `from-prod`, replaced 1.');
  });
});
