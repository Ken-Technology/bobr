// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { BudgetSpec, BudgetStatus } from './budgets';
import { budgetActions, editBudget, parseShares } from './BudgetsBulk';
import { budgetFixtures, budgetList, withDefaults } from './fixtures';

const MODELS: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/model',
  reply: () => ({ body: ['small-1', 'mid-1'].map((name) => ({ project: 'demo', kind: 'model', name, version: 1, spec: {}, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com' })) }),
};

// open renders the budgets list over a fresh fixture store, the change-set routes and a spy that keeps
// each change-set request. A route of first answers before the fixtures.
function open(...first: FixtureRoute[]) {
  const seen: ApiRequest[] = [];
  const post = changeSetFixtures.find((r) => r.method === 'POST')!;
  const spy: FixtureRoute = { method: 'POST', path: '/admin/v1/change-sets', reply: (req, m) => { seen.push(req); return post.reply(req, m); } };
  const app = renderWithApp({ hash: '#/budgets', routes: [...first, spy, ...changeSetFixtures, MODELS, ...budgetFixtures()] });
  return { ...app, seen };
}

// WITH_QUOTA is the list with a quota's budget added, as the server lists one.
const WITH_QUOTA: FixtureRoute = {
  method: 'GET', path: '/admin/v1/budgets',
  reply: () => {
    const list = budgetList();
    const quota: BudgetStatus = {
      ...list[0], name: 'quota.caller.ci-bot', spec: withDefaults({ match: { caller: ['ci-bot'] }, limit: 50, hard: true }),
      def_hash: 'h-quota', state: 'ok', spent: 12, limit: 50, used: 0.24, bucket_counts: { ok: 1 },
    };
    return { body: { budgets: [...list, quota] } };
  },
};

const tick = async (user: ReturnType<typeof open>['user'], ...names: string[]) => {
  for (const n of names) await user.click(await screen.findByRole('checkbox', { name: `Select ${n}` }));
};
const bar = () => screen.getByRole('group', { name: 'Selected budgets' });

describe('budgets bulk', () => {
  it('edits the limit and what happens when spent on two budgets, as one change set', async () => {
    const { user, seen } = open();
    await tick(user, 'fake-a-monthly', 'new-one');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 budgets' });
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(drawer).getByText('Change at least one field.')).toBeTruthy();

    await user.type(within(drawer).getByLabelText('Limit'), '50');
    await user.selectOptions(within(drawer).getByLabelText('When it is spent'), 'hard');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    expect(within(review).getByText('fake-a-monthly')).toBeTruthy();
    expect(within(review).getByText('new-one')).toBeTruthy();
    expect(seen[0].query.get('dry_run')).toBe('true');
    expect(JSON.parse(seen[0].body!)).toEqual({
      title: 'Edit 2 budgets',
      writes: [
        { kind: 'budget', name: 'fake-a-monthly', patch: { limit: 50, hard: true } },
        { kind: 'budget', name: 'new-one', patch: { limit: 50, hard: true } },
      ],
    });

    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    const done = await screen.findByText(/^Edited 2 budgets\./);
    expect(done.closest('[role="status"]')!.textContent).toContain('One entry in history.');
    await waitFor(() => expect(within(screen.getByRole('link', { name: 'fake-a-monthly' }).closest('tr')!).getByText('$4.10 of $50.00')).toBeTruthy());
    expect(screen.queryByRole('group', { name: 'Selected budgets' })).toBeNull();
  });

  it('holds the limit when the budgets count in different units, and refuses a cheaper model on a watch-only budget', async () => {
    const { user } = open();
    await tick(user, 'metered-op', 'watch');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 budgets' });
    expect((within(drawer).getByLabelText('Limit') as HTMLInputElement).disabled).toBe(true);
    expect(within(drawer).getByText('These budgets count in different units, so set their limits one at a time.')).toBeTruthy();
    await waitFor(() => expect(within(within(drawer).getByLabelText('Cheaper model')).getByRole('option', { name: 'small-1' })).toBeTruthy());
    await user.selectOptions(within(drawer).getByLabelText('Cheaper model'), 'small-1');
    expect(within(drawer).getByText('watch cannot run calls on a cheaper model. Not with Watch only: it never changes a call.')).toBeTruthy();
    await user.type(within(drawer).getByLabelText('Alert at'), '0, 50');
    expect(within(drawer).getByText('Enter whole percents from 1 to 100, such as 50, 80.')).toBeTruthy();
  });

  it('takes only a new limit for a quota, and says where to change the rest', async () => {
    const { user } = open(WITH_QUOTA);
    await tick(user, 'quota.caller.ci-bot', 'new-one');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 budgets' });
    const review = () => within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    const why = 'A quota takes only a new limit here. Change its window, alert or action on Keys or Tenants.';
    await user.selectOptions(within(drawer).getByLabelText('Starts over'), 'week');
    expect(review().disabled).toBe(true);
    expect(within(drawer).getByText(why)).toBeTruthy();
    // What the quota already has is no change: a month quota stays a month quota.
    await user.selectOptions(within(drawer).getByLabelText('Starts over'), 'month');
    expect(within(drawer).queryByText(why)).toBeNull();
    await user.selectOptions(within(drawer).getByLabelText('Starts over'), '');
    await user.type(within(drawer).getByLabelText('Limit'), '80');
    expect(review().disabled).toBe(false);
    expect(within(drawer).queryByText(why)).toBeNull();
    await user.selectOptions(within(drawer).getByLabelText('When it is spent'), 'observe');
    expect(review().disabled).toBe(true);
    expect(within(drawer).getByText(why)).toBeTruthy();
  });

  it('takes Rename for two budgets, and greys it when a quota is ticked', () => {
    const row = (name: string) => ({ name, spec: { limit: 1 } }) as BudgetStatus;
    const rename = budgetActions().find((a) => a.label === 'Rename')!;
    expect(rename.why!([row('fake-a-monthly'), row('new-one')])).toBeUndefined();
    expect(rename.why!([row('fake-a-monthly'), row('quota.caller.ci-bot')])).toBe('A quota keeps its name');
    expect(rename.why!([row('quota.caller.ci-bot')])).toBe('A quota keeps its name');
    expect(rename.why!([row('quota.tenant.tenant-7')])).toBe('A quota keeps its name');
    expect(rename.why!([row('fake-a-monthly')])).toBeUndefined();
  });

  it('renames one budget, and the list shows the new name', async () => {
    const { user } = open();
    await tick(user, 'new-one');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const drawer = await screen.findByRole('dialog');
    const box = within(drawer).getAllByRole('textbox')[0];
    await user.clear(box);
    await user.type(box, 'large-1-weekly');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByRole('link', { name: 'large-1-weekly' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'new-one' })).toBeNull();
  });

  it('deletes two budgets as one change set', async () => {
    const { user, seen } = open();
    await tick(user, 'watch', 'fc');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 2 budgets' });
    expect(within(drawer).getByText(/stops counting/)).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const apply = await within(drawer).findByRole('button', { name: 'Delete 2 budgets' });
    expect(apply.className).toContain('danger');
    expect(JSON.parse(seen[0].body!).writes).toEqual([
      { kind: 'budget', name: 'watch', delete: true },
      { kind: 'budget', name: 'fc', delete: true },
    ]);
    await user.click(apply);
    expect(await screen.findByText(/^Deleted 2 budgets\./)).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'watch' })).toBeNull());
    expect(screen.queryByRole('link', { name: 'fc' })).toBeNull();
    expect(screen.getByRole('link', { name: 'fake-a-monthly' })).toBeTruthy();
  });

  it('starts the selection over when the filter changes', async () => {
    const { user } = open();
    await tick(user, 'fake-a-monthly');
    expect(within(bar()).getByText('1 selected')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Over 3' }));
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Selected budgets' })).toBeNull());
  });

  it('ticks only the shown rows from the header, under a filter', async () => {
    const { user, seen } = open();
    await screen.findByRole('link', { name: 'fc' });
    await user.click(screen.getByRole('button', { name: 'Over 3' }));
    await user.click(await screen.findByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(bar()).getByText('3 selected')).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 3 budgets' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('button', { name: 'Delete 3 budgets' });
    expect(JSON.parse(seen[0].body!).writes.map((w: { name: string }) => w.name)).toEqual(['metered-op', 'tenant-cap', 'watch']);
  });

  it('sends only what changes: the rest stays as stored, and a budget already so is left as is', async () => {
    const { user, seen } = open();
    await tick(user, 'tenant-cap', 'fc');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 budgets' });
    await user.selectOptions(within(drawer).getByLabelText('When it is spent'), 'hard');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    expect(JSON.parse(seen[0].body!).writes).toEqual([
      { kind: 'budget', name: 'tenant-cap', patch: {} },
      { kind: 'budget', name: 'fc', patch: { hard: true } },
    ]);
    expect(within(review).getByText('fc')).toBeTruthy();
    expect(within(review).queryByText('tenant-cap')).toBeNull();
    expect(within(drawer).getByText(/^Already as asked, left as is:/).textContent).toContain('tenant-cap');
    await user.click(within(drawer).getByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByText(/^Edited 1 budget\./)).toBeTruthy();
    const fc = () => within(screen.getByRole('link', { name: 'fc' }).closest('tr')!);
    await waitFor(() => expect(fc().getByText('Hard')).toBeTruthy());
    // The window's cell says the total and since when; the time zone is in its tooltip and on a phone.
    expect(fc().getByText(/^Since /).closest('.bud-win')!.getAttribute('title')).toMatch(/^Total since .*, Europe\/Berlin$/);
  });

  it('undoes a bulk edit in one step from the banner', async () => {
    const { user } = open();
    await tick(user, 'fake-a-monthly', 'new-one');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 budgets' });
    await user.type(within(drawer).getByLabelText('Limit'), '50');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 2 changes' }));
    const used = (name: string) => within(screen.getByRole('link', { name }).closest('tr')!);
    await waitFor(() => expect(used('new-one').getByText('$12.00 of $50.00')).toBeTruthy());

    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Edit 2 budgets' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(used('fake-a-monthly').getByText('$4.10 of $5.00')).toBeTruthy());
    expect(used('new-one').getByText('$12.00 of $100.00')).toBeTruthy();
  });

  it("keeps a row the way to its own budget with rows ticked: its page, where Edit is the whole form", async () => {
    const { user } = open();
    await tick(user, 'fake-a-monthly', 'new-one');
    // The bar edits the ticked rows together; one budget's whole form is on its page, which the row still opens.
    const row = screen.getByRole('link', { name: 'watch' }).closest('tr') as HTMLElement;
    expect(within(row).queryByRole('button', { name: /^Edit/ })).toBeNull();
    expect(screen.getByRole('link', { name: 'watch' }).getAttribute('href')).toBe('#/budget/watch');
    await user.click(row.querySelector('.bud-amt') as HTMLElement);
    await waitFor(() => expect(location.hash).toBe('#/budget/watch'));
    expect(screen.queryByRole('dialog', { name: /^Edit settings · / })).toBeNull();
  });
});

const FILLED: BudgetSpec = {
  match: { vendor: ['fake-a'] }, metric: 'usd', limit: 5, window: 'month', timezone: 'UTC', hard: false, mode: 'enforce', fail: '', alert_at: [0.8],
};

describe('editBudget', () => {
  it('changes only the fields given, and nothing when they are already so', () => {
    expect(editBudget(FILLED, {})).toEqual(FILLED);
    expect(editBudget(FILLED, { window: 'month', alertAt: [0.8], whenSpent: 'soft' })).toEqual(FILLED);
    expect(editBudget(FILLED, { limit: 50, window: 'week', alertAt: [0.5, 0.9] })).toEqual({ ...FILLED, limit: 50, window: 'week', alert_at: [0.5, 0.9] });
  });

  it('drops the start day when a total window starts over', () => {
    expect(editBudget({ ...FILLED, window: 'total', starts_at: '2026-12-01T00:00:00Z' }, { window: 'week' })).toEqual({ ...FILLED, window: 'week' });
  });

  it('sets what happens when spent, and the cheaper model', () => {
    const op: BudgetSpec = { ...FILLED, match: { operation: ['support.reply'] }, switch_to: 'small-1' };
    expect(editBudget(op, { whenSpent: 'hard' })).toEqual({ ...op, hard: true });
    const watch = editBudget(op, { whenSpent: 'observe' });
    expect(watch.mode).toBe('observe');
    expect(watch.switch_to).toBeUndefined();
    expect(editBudget(op, { cheaper: null }).switch_to).toBeUndefined();
    expect(editBudget(FILLED, { cheaper: 'mid-1' }).switch_to).toBe('mid-1');
  });
});

describe('parseShares', () => {
  it('reads whole percents, sorted, none twice', () => {
    expect(parseShares('80, 50')).toEqual([0.5, 0.8]);
    expect(parseShares('50 80% 80')).toEqual([0.5, 0.8]);
    expect(parseShares('100')).toEqual([1]);
  });

  it('says what is wrong', () => {
    expect(parseShares('0')).toBe('Enter whole percents from 1 to 100, such as 50, 80.');
    expect(parseShares('12.5')).toBe('Enter whole percents from 1 to 100, such as 50, 80.');
    expect(parseShares('half')).toBe('Enter whole percents from 1 to 100, such as 50, 80.');
    expect(parseShares('10, 20, 30, 40, 50, 60')).toBe('At most 5 alerts.');
  });
});
