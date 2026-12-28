// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { expectFormFirst } from '../../test/formFirst';
import { SessionProvider } from '../../session/session';
import { renderWithApp } from '../../test/render';
import { ICONS } from '../../ui/icons';
import { budgetDetailFixtures } from '../budget/fixtures';
import { fixtures as registry } from '../registry/fixtures';
import { type BudgetSpec, dayKeyIn } from './budgets';
import { BudgetEditor } from './BudgetForm';
import { BUDGET_TEMPLATES } from './budgetTemplates';
import { budgetFixtures, budgetObject, channelSettings, storedBudgets } from './fixtures';

const NOW = new Date();

// routes answers the budgets, then the registry objects the pickers list.
// routes answers the list and, for the page a stored budget is edited from, its detail, over one store of budgets.
const routes = (extra: FixtureRoute[] = []): FixtureRoute[] => {
  const list = budgetFixtures(NOW);
  return [...extra, ...budgetDetailFixtures(NOW, list), ...list, channelSettings(), ...registry];
};

const drawerOf = (name: string) => screen.findByRole('dialog', { name });
const footerOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const specOf = (calls: ApiRequest[]) => bodyOf(puts(calls).at(-1)!).spec;
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const group = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('group', { name });
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Record<string, unknown>; expected_version: number };
const radio = (drawer: HTMLElement, name: string) => within(within(drawer).getByRole('radiogroup', { name: 'When it is spent' })).getByRole('radio', { name });
const cheaper = (drawer: HTMLElement) => within(drawer).getByRole('switch', { name: 'Run calls on a cheaper model' }) as HTMLButtonElement;
const failGroup = (drawer: HTMLElement) => group(drawer, "If bobr can't read this budget");
const exemptions = (drawer: HTMLElement) => group(drawer, 'Exemptions');
const inWordsOf = (drawer: HTMLElement) => within(drawer).getByRole('region', { name: 'In words' });
// dayFrom is the UTC day days after now, as YYYY-MM-DD: the clock the form reads, not NOW, so a run across midnight agrees with it.
const dayFrom = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString().slice(0, 10);
// nextMonth is the 15th of next month, as YYYY-MM-DD.
const nextMonth = new Date(Date.UTC(NOW.getUTCFullYear(), NOW.getUTCMonth() + 1, 15)).toISOString().slice(0, 10);
// scopeOf is what the list's Scope cell of budget name says it counts (the window is on its own line under
// it): the cell whose label (the phone card's) is Scope.
const scopeOf = (name: string) => [...screen.getByRole('link', { name }).closest('tr')!.querySelectorAll('td')]
  .find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Scope')!.querySelector('.bud-scope-l')!.textContent;
// linesOf is the review's lines as the drawer shows them.
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
// wordsFor is what the review says for a change from before (null for a new budget) to after: the shared
// sentences, with the backticks the drawer draws as code gone.
const wordsFor = (before: unknown, after: unknown) => asReview(describeChange('budget', before, after)).map((l) => l.replaceAll('`', ''));
const storedSpec = (name: string) => storedBudgets(NOW)[name].spec;

// openNew opens New budget on the empty form. New budget opens on its templates: this presses the scratch card when
// it is there.
async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click((await screen.findAllByRole('button', { name: 'New budget' }))[0]);
  const scratch = within(await drawerOf('New budget')).queryByRole('button', { name: 'Empty budget' });
  if (scratch) await user.click(scratch);
  return drawerOf('New budget');
}

// openEdit opens the drawer on a stored budget and waits for its form: the drawer reads the budget first. A stored
// budget is edited from its page, which its row in the list opens: the list has no Edit of its own.
async function openEdit(user: UserEvent, name: string): Promise<HTMLElement> {
  await user.click(await screen.findByRole('link', { name }));
  await waitFor(() => expect(location.hash).toBe(`#/budget/${name}`));
  await user.click(await screen.findByRole('button', { name: 'Edit' }));
  await screen.findByRole('spinbutton', { name: 'Limit' });
  return drawerOf(`budget ${name}`);
}

async function setNumber(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  await user.type(input, text);
}

// review runs Review changes and waits for the review step.
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
}

// save types the change's note, when given (it is optional), and saves.
async function save(user: UserEvent, drawer: HTMLElement, note?: string, verb = 'Save budget') {
  if (note) await user.type(within(drawer).getByLabelText('Note (optional)'), note);
  await user.click(button(drawer, verb));
}

describe('budget form', () => {
  it('opens New budget on the form', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    // The help beside Name is one line under its label, short enough for the label's column; the rest of what
    // there is to say of a name stands under the field, where a line is as wide as the field. The field is
    // described by both.
    const name = within(drawer).getByLabelText('Name');
    const said = (name.getAttribute('aria-describedby') ?? '').split(' ').map((id) => document.getElementById(id)?.textContent);
    expect(said).toEqual(["It can't change later.", 'Lowercase letters, digits, dots, dashes and underscores. The CLI, the API and alerts use it.']);
    expect(drawer.querySelector('.oe-name .field-t .field-hint')?.textContent).toBe("It can't change later.");
    expect(within(drawer).getByText('No condition: every call counts.')).toBeTruthy();
    expect(within(drawer).getByRole('heading', { name: 'What it counts' })).toBeTruthy();
  });

  it('creates a budget by form', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-daily');
    const counts = group(drawer, 'Count calls where');
    await user.click(button(counts, 'Add a condition'));
    const ops = within(counts).getByRole('combobox', { name: 'Operation values, line 1' });
    expect(document.activeElement).toBe(ops);
    expect(ops.getAttribute('aria-expanded')).toBe('true'); // the list is open, so the next step shows
    await user.type(ops, 'support.reply');
    await user.keyboard('{Enter}');
    const limit = within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement;
    expect(limit.value).toBe(''); // empty, not 0: typing 5 gives 5, not 05
    await user.type(limit, '5');
    await user.click(button(group(drawer, 'Starts over'), 'Every day'));
    expect(within(drawer).getByText('USD a day')).toBeTruthy();
    await review(user, drawer);

    // Alerts at 80% is the default, so a new budget does not write it.
    const spec = { match: { operation: ['support.reply'] }, limit: 5, window: 'day' };
    const [dry] = puts(calls);
    expect(dry.path).toBe('/admin/v1/objects/budget/reply-daily');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(bodyOf(dry)).toEqual({ spec, expected_version: 0 });
    expect(linesOf(drawer)).toEqual(wordsFor(null, spec));
    expect(within(drawer).getByText(/A new budget first counts today so far from the calls bobr logged/)).toBeTruthy();

    await save(user, drawer, 'Cap support replies', 'Create budget');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBe('Cap support replies');
    expect(bodyOf(real)).toEqual({ spec, expected_version: 0 });
    await waitFor(() => expect(scopeOf('reply-daily')).toBe('operation support.reply'));
  });

  it('starts the limit empty and marks 0 invalid, and shows its problem in the footer, on the field', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-daily');
    const limit = within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement;
    await user.type(limit, '0');
    expect(limit.getAttribute('aria-invalid')).toBe('true');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Enter a limit above 0.');
    expect(document.activeElement).toBe(limit);
    expect(puts(calls)).toHaveLength(0);
  });

  it('edits only the limit and keeps every other field', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const limit = within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement;
    expect(limit.value).toBe('5');
    await setNumber(user, limit, '10');
    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    expect(within(drawer).queryByText(/Saving starts a recount/)).toBeNull();
    await save(user, drawer);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget fake-a-monthly' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(bodyOf(real)).toEqual({ spec: { ...storedBudgets(NOW)['fake-a-monthly'].spec, limit: 10 }, expected_version: 3 });
  });

  it('says a window change starts a recount', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    await user.click(button(group(drawer, 'Starts over'), 'Every week'));
    expect(within(drawer).getByText('Starts over at 00:00 every Monday.')).toBeTruthy();
    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    expect(within(drawer).getByText(/Saving starts a recount/).closest('p')!.textContent)
      .toBe('Saving starts a recount. The window changed, so bobr counts this week so far again from the calls it logged. '
        + 'The budget reads Catching up for a few seconds. Calls keep going meanwhile.');
  });

  it('shows the version it edits', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    expect(within(drawer).getByText(/^Version 3, changed \w+ \d+ by ana@example\.com$/)).toBeTruthy();
  });

  it('edits own limits as rows', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'tenant-cap');
    const own = group(drawer, 'Own limits for some tenants');
    expect(within(drawer).getByText('Every other tenant uses the limit above. Up to 1,000.')).toBeTruthy();
    await user.click(button(own, 'Add an own limit'));
    const tenant = within(own).getByRole('combobox', { name: 'Tenant 1' });
    expect(document.activeElement).toBe(tenant);
    await user.type(tenant, 't-big');
    await user.keyboard('{Enter}');
    const amount = within(own).getByRole('spinbutton', { name: 'Own limit 1' }) as HTMLInputElement;
    expect(amount.value).toBe('3'); // the budget's limit, to start
    await setNumber(user, amount, '2');

    // A second row may not name t-big again.
    await user.click(button(own, 'Add an own limit'));
    await user.type(within(own).getByRole('combobox', { name: 'Tenant 2' }), 't-big');
    await user.keyboard('{Enter}');
    expect(within(own).getByText('t-big has its own limit already.')).toBeTruthy();
    await user.click(within(own).getByRole('button', { name: 'Remove row 2' }));

    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec.bucket_limits).toEqual({ 't-big': 2 });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('tenant-cap'), specOf(calls)));
  });

  it('keeps own limits that no longer fit and says why', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'tenant-cap');
    const own = group(drawer, 'Own limits for some tenants');
    await user.click(button(own, 'Add an own limit'));
    await user.type(within(own).getByRole('combobox', { name: 'Tenant 1' }), 't-big');
    await user.keyboard('{Enter}');

    const split = group(drawer, 'Count separately for each');
    await user.click(button(split, 'model'));
    expect(button(split, 'model').getAttribute('aria-pressed')).toBe('true');
    // Two are on: a third is off, and says why.
    expect(button(split, 'vendor').disabled).toBe(true);
    expect(button(split, 'vendor').title).toBe('At most 2');
    expect(within(drawer).getByText(/Own limits need the budget to count separately for exactly one thing\. Remove them/)).toBeTruthy();
    expect(within(drawer).getByText('t-big')).toBeTruthy();

    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Own limits need the budget to count separately for exactly one thing.');
    expect(puts(calls)).toHaveLength(0);

    // Back to one: the row is still there, with its picker.
    await user.click(button(split, 'model'));
    expect((within(drawer).getByRole('combobox', { name: 'Tenant 1' }) as HTMLInputElement).value).toBe('t-big');
  });

  it('holds own limits made for another split back, until they are removed', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'tenant-cap');
    const own = () => group(drawer, /^Own limits/);
    await user.click(button(own(), 'Add an own limit'));
    await user.type(within(own()).getByRole('combobox', { name: 'Tenant 1' }), 't-big');
    await user.keyboard('{Enter}');

    const split = group(drawer, 'Count separately for each');
    await user.click(button(split, 'tenant'));
    await user.click(button(split, 'operation'));
    const why = 'These own limits are for tenants, but the budget now counts separately for each operation. '
      + 'Remove them, or count separately for each tenant again.';
    expect(within(drawer).getByText(why).closest('[data-field="bucket_limits"]')).not.toBeNull();
    // t-big is no operation: it shows as it is, in no operation picker, and no row can be added.
    expect(within(own()).queryByRole('combobox')).toBeNull();
    expect(within(own()).getByText('t-big')).toBeTruthy();
    expect(button(own(), 'Add an own limit').disabled).toBe(true);

    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe(why);
    expect(puts(calls)).toHaveLength(0);

    await user.click(within(own()).getByRole('button', { name: 'Remove row 1' }));
    expect(within(drawer).queryByText(why)).toBeNull();
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ split_by: ['operation'] });
    expect('bucket_limits' in specOf(calls)).toBe(false);
  });

  it('adds and removes alerts', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    expect(within(drawer).getByText('$4.00')).toBeTruthy(); // 80% of $5.00
    await user.click(button(drawer, 'Add an alert'));
    const share = within(drawer).getByRole('spinbutton', { name: 'New alert at' });
    expect(document.activeElement).toBe(share);
    await user.type(share, '90');
    await user.click(button(drawer, 'Add'));
    expect(button(drawer, 'Remove the alert at 90%')).toBeTruthy();

    await user.click(button(drawer, 'Add an alert'));
    await user.type(within(drawer).getByRole('spinbutton', { name: 'New alert at' }), '90{Enter}');
    expect(within(drawer).getByText('There is an alert at 90% already.')).toBeTruthy();
    await user.click(within(drawer.querySelector('.bud-addalert') as HTMLElement).getByRole('button', { name: 'Cancel' }));

    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec.alert_at).toEqual([0.8, 0.9]);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    await user.click(button(drawer, 'Back'));

    await user.click(button(drawer, 'Remove the alert at 80%'));
    const last = button(drawer, 'Remove the alert at 90%');
    expect(last.disabled).toBe(true);
    expect(last.title).toBe('Keep at least one: with none, bobr alerts at 80%');
  });

  it('writes the alerts low to high, as the server wants them', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fc');
    await user.click(button(drawer, 'Add an alert'));
    await user.type(within(drawer).getByRole('spinbutton', { name: 'New alert at' }), '80{Enter}');
    await review(user, drawer);
    expect(specOf(calls).alert_at).toEqual([0.7, 0.8, 0.9]);
  });

  it('writes no alert_at when the alerts come back to the default', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'new-one');
    await user.click(button(drawer, 'Add an alert'));
    await user.type(within(drawer).getByRole('spinbutton', { name: 'New alert at' }), '50{Enter}');
    await user.click(button(drawer, 'Remove the alert at 50%'));
    // The draft is the stored spec again: there is nothing to review.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(puts(calls)).toHaveLength(0);
  });

  it('holds the review back while a new alert is typed but not added', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    await user.click(button(drawer, 'Add an alert'));
    const share = within(drawer).getByRole('spinbutton', { name: 'New alert at' });
    await user.type(share, '50');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Finish the new alert at 50%, or cancel it.');
    expect(document.activeElement).toBe(share);
    expect(puts(calls)).toHaveLength(0);
    await user.keyboard('{Enter}');
    await review(user, drawer);
    expect(specOf(calls).alert_at).toEqual([0.5, 0.8]);
  });

  it('shows an alert error under the whole add row, tied to the field', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    await user.click(button(drawer, 'Add an alert'));
    const share = within(drawer).getByRole('spinbutton', { name: 'New alert at' });
    await user.type(share, '80{Enter}');
    const err = within(drawer).getByText('There is an alert at 80% already.');
    expect(err.parentElement!.classList.contains('bud-addalert')).toBe(false);
    expect(share.getAttribute('aria-invalid')).toBe('true');
    expect(share.getAttribute('aria-describedby')!.split(' ')).toContain(err.id);
  });

  it('keeps the scope fields it does not know when a line is removed', async () => {
    // new-one as a newer server or the CLI could have stored it, with a scope field the form does not know.
    const stored = storedBudgets(NOW)['new-one'];
    const odd: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/budget/new-one',
      reply: () => ({ body: budgetObject('new-one', { ...stored.spec, match: { ...stored.spec.match, region: ['eu'] } } as unknown as BudgetSpec, stored.version) }),
    };
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes([odd]) });
    const drawer = await openEdit(user, 'new-one');
    await user.click(within(group(drawer, 'Count calls where')).getByRole('button', { name: 'Remove this condition' }));
    await review(user, drawer);
    expect(specOf(calls).match).toEqual({ region: ['eu'] });
  });

  it('names who paid in words', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    const counts = group(drawer, 'Count calls where');
    await user.click(button(counts, 'Add a condition'));
    await user.selectOptions(within(counts).getByRole('combobox', { name: 'Field 1' }), 'payer');
    expect(within(counts).getByRole('option', { name: 'Paid with' })).toBeTruthy();
    await user.click(within(counts).getByRole('combobox', { name: 'Paid with values, line 1' }));
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(expect.arrayContaining(['Your own vendor keys', "A tenant's own key"]));
    expect(screen.queryByRole('option', { name: 'operator' })).toBeNull();
  });

  it('counts the calls of a caller, any key or email typed', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'ci-bot-cap');
    const counts = group(drawer, 'Count calls where');
    await user.click(button(counts, 'Add a condition'));
    await user.selectOptions(within(counts).getByRole('combobox', { name: 'Field 1' }), 'caller');
    await user.type(within(counts).getByRole('combobox', { name: 'Caller values, line 1' }), 'ci-bot');
    await user.keyboard('{Enter}');
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Limit' }), '50');
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ match: { caller: ['ci-bot'] }, limit: 50 });
    expect(linesOf(drawer)).toEqual(wordsFor(null, specOf(calls)));
  });

  it('explains the words it uses, and labels the note once', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    // A section whose fields start a recount says so in its hint, a plain sentence: no word with a dotted underline.
    const hints = [...drawer.querySelectorAll('.fsec-d')].map((h) => h.textContent ?? '');
    expect(hints.filter((h) => h.endsWith(' A change here recounts the window.'))).toHaveLength(3);
    expect(within(drawer).queryByText('Recounts when changed')).toBeNull();
    expect(drawer.querySelector('.term')).toBeNull();
    expect(within(drawer).getByRole('textbox', { name: 'Note' })).toBeTruthy();
    expect([...drawer.querySelectorAll('label')].filter((l) => l.textContent === 'Note')).toHaveLength(0);
    // Every section is a field now: no hint sends the person to JSON.
    expect(within(drawer).queryByText(/Not in the form yet/)).toBeNull();
    expect(within(drawer).queryByText(/as JSON (above|tab)/)).toBeNull();
    // A link in a hint looks like one (form.test reads the rule that underlines it).
    // Channels are named where they are set now: under Settings > Notifications > Channels.
    const channels = within(drawer).getByRole('link', { name: 'Channels' });
    expect(channels.closest('.field-hint')!.textContent).toBe('With none, alerts show only in bobr. Channels (Slack or a webhook) are set under Settings > Notifications > Channels.');
    expect(channels.getAttribute('href')).toBe('#/channels');
    expect(within(drawer).queryByText(/Observability/)).toBeNull();
  });

  it('leaving Never removes starts_at', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fc');
    expect(within(drawer).getByLabelText('Counts from')).toBeTruthy();
    await user.click(button(group(drawer, 'Starts over'), 'Every month'));
    expect(within(drawer).queryByLabelText('Counts from')).toBeNull();
    await review(user, drawer);
    const spec = bodyOf(puts(calls)[0]).spec;
    expect(spec.window).toBe('month');
    expect('starts_at' in spec).toBe(false);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fc'), specOf(calls)));
  });

  it('writes the day it starts counting from', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    await user.click(button(group(drawer, 'Starts over'), 'Never'));
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Pick the day it starts counting from.');
    expect(document.activeElement).toBe(within(drawer).getByLabelText('Counts from'));
    fireEvent.change(within(drawer).getByLabelText('Counts from'), { target: { value: '2026-11-01' } });
    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec).toMatchObject({ window: 'total', starts_at: '2026-11-01T00:00:00Z' });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
  });

  it('counts from 00:00 of the day in the budget\'s time zone, and reads it back there', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fc');
    const stored = storedBudgets(NOW).fc.spec;
    const date = within(drawer).getByLabelText('Counts from') as HTMLInputElement;
    // fc counts from 00:00 in Berlin, which is the day before in UTC: the field shows Berlin's day.
    expect(date.value).toBe(dayKeyIn(stored.starts_at!, 'Europe/Berlin'));
    expect(date.value).not.toBe(stored.starts_at!.slice(0, 10));
    fireEvent.change(date, { target: { value: '2026-11-01' } });
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ timezone: 'Europe/Berlin', starts_at: '2026-10-31T23:00:00Z' });
    expect(within(drawer).getByText(/everything since Nov 1 again/)).toBeTruthy();
    await user.click(button(drawer, 'Back'));

    // Another zone moves the start to 00:00 of the same day there.
    const zone = within(drawer).getByRole('combobox', { name: 'Time zone' }) as HTMLInputElement;
    await user.click(zone);
    await user.type(zone, 'UTC');
    await user.keyboard('{Enter}');
    expect(zone.value).toBe('UTC');
    expect((within(drawer).getByLabelText('Counts from') as HTMLInputElement).value).toBe('2026-11-01');
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ timezone: 'UTC', starts_at: '2026-11-01T00:00:00Z' });
  });

  it('writes no default it did not hold', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const window = group(drawer, 'Starts over');
    await user.click(button(window, 'Every week'));
    await user.click(button(window, 'Every month'));
    const metric = group(drawer, 'Count in');
    await user.click(button(metric, 'Tokens'));
    expect(within(drawer).getByText('Changing this recounts the window.')).toBeTruthy();
    await user.click(button(metric, 'Dollars'));
    expect(within(drawer).queryByText('Changing this recounts the window.')).toBeNull();
    // Nothing changed: the draft is the stored spec again, so there is nothing to review.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);

    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '6');
    await review(user, drawer);
    const spec = bodyOf(puts(calls).at(-1)!).spec;
    expect('window' in spec).toBe(false);
    expect('metric' in spec).toBe(false);
  });

  it('shows the preview in the review, and saves when it fails', async () => {
    const first = renderWithApp({ hash: '#/budgets', routes: routes() });
    let drawer = await openEdit(first.user, 'fake-a-monthly');
    await setNumber(first.user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(first.user, drawer);
    expect(await within(drawer).findByText('This month so far')).toBeTruthy();
    expect(within(drawer).getByText('What it would have done')).toBeTruthy();
    // Each bucket the change moves sits beside the budget as it is.
    const tables = await within(drawer).findAllByRole('table', { name: 'As it is and after the change' });
    expect(within(tables[0]).getByRole('columnheader', { name: 'As it is, $5.00' })).toBeTruthy();
    expect(within(tables[0]).getByRole('columnheader', { name: 'After, $10.00' })).toBeTruthy();
    // The review asks for the draft's preview beside the stored budget's: the one with the new limit is the draft's.
    const previews = first.calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/budget-preview').map((c) => JSON.parse(c.body!) as BudgetSpec);
    expect(previews.find((p) => p.limit === 10)).toEqual({ ...storedBudgets(NOW)['fake-a-monthly'].spec, limit: 10 });
    cleanup();

    const failed: FixtureRoute = {
      method: 'POST', path: '/admin/v1/budget-preview',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the ledger did not answer' } } }),
    };
    const second = renderWithApp({ hash: '#/budgets', routes: routes([failed]) });
    drawer = await openEdit(second.user, 'fake-a-monthly');
    await setNumber(second.user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(second.user, drawer);
    expect(await within(drawer).findByText('Preview: the ledger did not answer')).toBeTruthy();
    await save(second.user, drawer);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget fake-a-monthly' })).toBeNull());
    expect(puts(second.calls).filter((c) => !c.query.has('dry_run'))).toHaveLength(1);
  });

  it('refuses a channel that is not set up, as the alert form does', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const send = within(drawer).getByRole('combobox', { name: 'Send alerts to' });
    await user.type(send, 'slak-ops');
    await user.keyboard('{Enter}');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    const message = 'No channel named slak-ops. Add it under Settings > Notifications > Channels first.';
    expect(within(footerOf(drawer)).getByText(message)).toBeTruthy();
    const field = drawer.querySelector('[data-field="notify"]') as HTMLElement;
    expect(within(field).getByText(message)).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
    // ops-hook is set up: without the typo, the stored name passes and the review goes on.
    await user.click(within(field).getByRole('button', { name: 'Remove slak-ops' }));
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(user, drawer);
    expect(bodyOf(puts(calls)[0]).spec.notify).toEqual(['ops-hook']);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
  });

  it('deletes a budget from the More menu, with an optional note', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'tenant-cap');
    await user.click(button(drawer, 'More'));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete budget' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete budget tenant-cap?' });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Not used any more');
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget tenant-cap' })).toBeNull());
    const del = calls.find((c) => c.method === 'DELETE')!;
    expect(del.path).toBe('/admin/v1/objects/budget/tenant-cap');
    expect(del.headers['X-Bobr-Reason']).toBe('Not used any more');
    expect(del.query.get('expected_version')).toBe('2');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'tenant-cap' })).toBeNull());
    expect(screen.getByRole('link', { name: 'fake-a-monthly' })).toBeTruthy();
  });

  it('Block writes hard and keeps every other field', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    expect(radio(drawer, 'Reroute').getAttribute('aria-checked')).toBe('true');
    await user.click(radio(drawer, 'Block'));
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
    expect(radio(drawer, 'Reroute').getAttribute('aria-checked')).toBe('false');
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ ...storedBudgets(NOW)['fake-a-monthly'].spec, hard: true });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    expect(within(drawer).queryByText(/Saving starts a recount/)).toBeNull();
  });

  it('moves between the choices with the arrow keys', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    // Tab reaches the checked choice only.
    expect(radio(drawer, 'Reroute').tabIndex).toBe(0);
    expect(radio(drawer, 'Block').tabIndex).toBe(-1);
    radio(drawer, 'Reroute').focus();
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(radio(drawer, 'Block'));
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(radio(drawer, 'Watch only'));
    await user.keyboard('{ArrowLeft}');
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
    // An arrow with a modifier is left to the browser.
    await user.keyboard('{Alt>}{ArrowRight}{/Alt}');
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
  });

  it('Watch only removes hard and switch_to', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'tenant-cap');
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
    expect(cheaper(drawer).getAttribute('aria-checked')).toBe('true');
    expect((within(drawer).getByRole('combobox', { name: 'Cheaper model' }) as HTMLInputElement).value).toBe('small-1');
    await user.click(radio(drawer, 'Watch only'));
    // The cheaper model is off, and says why; If bobr can't read it is gone.
    expect(cheaper(drawer).getAttribute('aria-checked')).toBe('false');
    expect(cheaper(drawer).disabled).toBe(true);
    expect(within(drawer).getByText('Not with Watch only: it never changes a call.')).toBeTruthy();
    expect(within(drawer).queryByRole('group', { name: "If bobr can't read this budget" })).toBeNull();
    await review(user, drawer);
    const { hard: _h, switch_to: _s, ...rest } = storedBudgets(NOW)['tenant-cap'].spec;
    expect(specOf(calls)).toEqual({ ...rest, mode: 'observe' });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('tenant-cap'), specOf(calls)));
  });

  it('the cheaper model is off with a reason on a vendor budget', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const sw = cheaper(drawer);
    expect(sw.disabled).toBe(true);
    expect(sw.getAttribute('aria-checked')).toBe('false');
    const why = within(drawer).getByText('Not when the budget counts by vendor or payer: the cheaper model could run on any vendor.');
    expect(sw.getAttribute('aria-describedby')!.split(' ')).toContain(why.id);
    expect(within(drawer).queryByRole('combobox', { name: 'Cheaper model' })).toBeNull();
  });

  it('turns the cheaper model on, asks for its model, and off again', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'metered-op');
    expect(within(drawer).getByText('Once spent and no vendor is left, calls run on this model instead.')).toBeTruthy();
    await user.click(cheaper(drawer));
    expect(cheaper(drawer).getAttribute('aria-checked')).toBe('true');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Pick the model calls run on.');
    const model = within(drawer).getByRole('combobox', { name: 'Cheaper model' });
    expect(document.activeElement).toBe(model);
    expect(puts(calls)).toHaveLength(0);
    await user.type(model, 'small-1');
    await user.keyboard('{Enter}');
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ ...storedBudgets(NOW)['metered-op'].spec, switch_to: 'small-1' });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('metered-op'), specOf(calls)));
    await user.click(button(drawer, 'Back'));

    // A vendor line makes it refused: it stays on, to be turned off, and holds the review back.
    const counts = group(drawer, 'Count calls where');
    await user.click(button(counts, 'Add a condition'));
    await user.selectOptions(within(counts).getByRole('combobox', { name: 'Field 2' }), 'vendor');
    await user.type(within(counts).getByRole('combobox', { name: 'Vendor values, line 2' }), 'fake-a');
    await user.keyboard('{Enter}');
    expect(cheaper(drawer).disabled).toBe(false);
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent)
      .toBe("A budget that counts by vendor or payer can't run calls on a cheaper model. Turn it off under When it is spent.");
    // Turned off, it keeps focus until focus leaves it, then it is disabled.
    await user.click(cheaper(drawer));
    expect(cheaper(drawer).getAttribute('aria-checked')).toBe('false');
    expect(document.activeElement).toBe(cheaper(drawer));
    expect(cheaper(drawer).disabled).toBe(false);
    await user.tab();
    expect(cheaper(drawer).disabled).toBe(true);
    await review(user, drawer);
    expect('switch_to' in specOf(calls)).toBe(false);
  });

  it("If bobr can't read it writes the value picked", async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const fail = failGroup(drawer);
    // Reroute lets calls through by default.
    expect(button(fail, 'Let calls through (default)').getAttribute('aria-pressed')).toBe('true');
    expect(within(drawer).getByText(/Only while bobr's database is out of reach/)).toBeTruthy();
    await user.click(button(fail, 'Refuse calls'));
    expect(button(fail, 'Refuse calls').getAttribute('aria-pressed')).toBe('true');
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ ...storedBudgets(NOW)['fake-a-monthly'].spec, fail: 'closed' });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    await user.click(button(drawer, 'Back'));

    // Back to the default it did not hold: nothing to write. Block makes Refuse calls the default.
    await user.click(button(failGroup(drawer), 'Let calls through (default)'));
    // The draft is the stored spec again: there is nothing to review.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(radio(drawer, 'Block'));
    expect(button(failGroup(drawer), 'Refuse calls (default)').getAttribute('aria-pressed')).toBe('true');
    await user.click(button(failGroup(drawer), 'Let calls through'));
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ hard: true, fail: 'open' });
  });

  it('adds an exemption with models and a day', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const ex = exemptions(drawer);
    expect(within(drawer).getByText(/Calls on these models go through and count nothing here until the date/)).toBeTruthy();
    await user.click(button(ex, 'Add an exemption'));
    const models = within(ex).getByRole('combobox', { name: 'Models 3' });
    expect(document.activeElement).toBe(models);
    await user.type(models, 'large-1');
    await user.keyboard('{Enter}');
    const until = within(ex).getByLabelText('Until 3') as HTMLInputElement;
    // A new row cannot pick a day that has begun.
    expect(until.min).toBe(dayFrom(1));
    fireEvent.change(until, { target: { value: nextMonth } });
    expect(within(ex).getAllByText('Active')).toHaveLength(2);
    await review(user, drawer);
    const stored = storedBudgets(NOW)['fake-a-monthly'].spec;
    expect(specOf(calls)).toEqual({ ...stored, exempt: [...stored.exempt!, { models: ['large-1'], until: `${nextMonth}T00:00:00Z` }] });
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
    expect(within(drawer).getByText(/Saving starts a recount/).closest('p')!.textContent).toMatch(/^Saving starts a recount\. The exemptions changed, so/);
  });

  it('removes every exemption, says each one in the review, and keeps the key the stored budget holds', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const ex = exemptions(drawer);
    await user.click(button(ex, 'Remove row 2'));
    await user.click(button(ex, 'Remove row 1'));
    expect(within(ex).queryByLabelText(/^Until/)).toBeNull();
    await review(user, drawer);
    expect(specOf(calls).exempt).toEqual([]);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fake-a-monthly'), specOf(calls)));
  });

  it('sends an ended exemption back unchanged', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const ex = exemptions(drawer);
    // promo-1 ended in 2020; promo-2 and promo-3 run until 2099.
    expect((within(ex).getByLabelText('Until 1') as HTMLInputElement).value).toBe('2020-01-01');
    expect((within(ex).getByLabelText('Until 1') as HTMLInputElement).min).toBe('');
    // Each row's state is the kit's chip: the green of running while it is active, plain once it ended.
    expect(within(ex).getByText('Ended').className).toBe('chip sm');
    expect(within(ex).getByText('Active').className).toBe('chip run sm');
    expect(ex.querySelector('.pill')).toBeNull();
    // The ended row's day moved, then put back as it was: the stored entry again, so it may keep a day that has begun.
    const until1 = within(ex).getByLabelText('Until 1') as HTMLInputElement;
    fireEvent.change(until1, { target: { value: nextMonth } });
    expect(until1.min).toBe(dayFrom(1));
    fireEvent.change(until1, { target: { value: '2020-01-01' } });
    expect(until1.min).toBe('');
    // The draft is the stored spec again: there is nothing to review.
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(user, drawer);
    await save(user, drawer);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget fake-a-monthly' })).toBeNull());
    expect(bodyOf(puts(calls).at(-1)!).spec.exempt).toEqual(storedBudgets(NOW)['fake-a-monthly'].spec.exempt);
  });

  it('puts a stored exemption back at its own moment, in a zone where it is not 00:00', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const zone = within(drawer).getByRole('combobox', { name: 'Time zone' }) as HTMLInputElement;
    await user.click(zone);
    await user.type(zone, 'Europe/Berlin');
    await user.keyboard('{Enter}');
    // 2020-01-01T00:00:00Z is 01:00 that day in Berlin: moved away and back, the entry is the stored one, not Berlin's 00:00.
    const until1 = within(exemptions(drawer)).getByLabelText('Until 1') as HTMLInputElement;
    expect(until1.value).toBe('2020-01-01');
    fireEvent.change(until1, { target: { value: nextMonth } });
    fireEvent.change(until1, { target: { value: '2020-01-01' } });
    await review(user, drawer);
    const stored = storedBudgets(NOW)['fake-a-monthly'].spec;
    expect(specOf(calls)).toEqual({ ...stored, timezone: 'Europe/Berlin' });
  });

  it('focuses the exemption the problem is about', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const ex = exemptions(drawer);
    await user.click(button(ex, 'Add an exemption'));
    await user.type(within(ex).getByRole('combobox', { name: 'Models 3' }), 'large-1');
    await user.keyboard('{Enter}');
    fireEvent.change(within(ex).getByLabelText('Until 3'), { target: { value: dayFrom(0) } });
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe("An exemption's date must be after today.");
    const until3 = within(ex).getByLabelText('Until 3');
    expect(document.activeElement).toBe(until3);
    expect(until3.getAttribute('aria-invalid')).toBe('true');
    expect(within(ex).getByLabelText('Until 1').getAttribute('aria-invalid')).toBeNull();
    const err = within(drawer).getByText("An exemption's date must be after today.", { selector: '.field-err' });
    expect(until3.getAttribute('aria-describedby')!.split(' ')).toContain(err.id);
    expect(puts(calls)).toHaveLength(0);
  });

  it('refuses an exemption with no model, and one dated today', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'metered-op');
    const ex = exemptions(drawer);
    await user.click(button(ex, 'Add an exemption'));
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Each exemption needs at least one model and a date.');
    expect(document.activeElement).toBe(within(ex).getByRole('combobox', { name: 'Models 1' }));
    expect(puts(calls)).toHaveLength(0);

    await user.type(within(ex).getByRole('combobox', { name: 'Models 1' }), 'large-1');
    await user.keyboard('{Enter}');
    fireEvent.change(within(ex).getByLabelText('Until 1'), { target: { value: dayFrom(0) } });
    expect(within(ex).getByText('Ended')).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe("An exemption's date must be after today.");
    expect(puts(calls)).toHaveLength(0);

    fireEvent.change(within(ex).getByLabelText('Until 1'), { target: { value: dayFrom(2) } });
    await review(user, drawer);
    expect(specOf(calls).exempt).toEqual([{ models: ['large-1'], until: `${dayFrom(2)}T00:00:00Z` }]);
  });

  it('writes an exemption day at 00:00 in the budget\'s time zone', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fc');
    const ex = exemptions(drawer);
    await user.click(button(ex, 'Add an exemption'));
    await user.type(within(ex).getByRole('combobox', { name: 'Models 1' }), 'small-1');
    await user.keyboard('{Enter}');
    fireEvent.change(within(ex).getByLabelText('Until 1'), { target: { value: '2099-03-01' } });
    await review(user, drawer);
    expect(specOf(calls).exempt).toEqual([{ models: ['small-1'], until: '2099-02-28T23:00:00Z' }]);
    expect(linesOf(drawer)).toEqual(wordsFor(storedSpec('fc'), specOf(calls)));
  });

  it('keeps the day of a new exemption when the time zone changes, and leaves a stored one as it is', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const ex = exemptions(drawer);
    await user.click(button(ex, 'Add an exemption'));
    await user.type(within(ex).getByRole('combobox', { name: 'Models 3' }), 'large-1');
    await user.keyboard('{Enter}');
    fireEvent.change(within(ex).getByLabelText('Until 3'), { target: { value: '2099-03-01' } });
    const zone = within(drawer).getByRole('combobox', { name: 'Time zone' }) as HTMLInputElement;
    await user.click(zone);
    await user.type(zone, 'Europe/Berlin');
    await user.keyboard('{Enter}');
    expect((within(ex).getByLabelText('Until 3') as HTMLInputElement).value).toBe('2099-03-01');
    await review(user, drawer);
    const stored = storedBudgets(NOW)['fake-a-monthly'].spec;
    expect(specOf(calls).exempt).toEqual([...stored.exempt!, { models: ['large-1'], until: '2099-02-28T23:00:00Z' }]);
  });

  it('the In words box follows the draft', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const box = inWordsOf(drawer);
    // It sits above the form's fields; the version line is beside the title.
    expect(within(drawer).getByText(/^Version 3,/)).toBeTruthy();
    expect(box.compareDocumentPosition(within(drawer).getByRole('spinbutton', { name: 'Limit' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(box).getByText(/^Caps/).textContent).toBe('Caps spend on vendor fake-a at $5.00 a month. Alerts at 80%, on ops-hook. '
      + "When spent, moves calls to another vendor, or lets them through with an alert. promo-2 and promo-3 don't count until Jan 1, 2099.");
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await user.click(radio(drawer, 'Block'));
    expect(within(box).getByText(/^Caps/).textContent).toBe('Caps spend on vendor fake-a at $10.00 a month. Alerts at 80%, on ops-hook. '
      + "Blocks calls when spent. promo-2 and promo-3 don't count until Jan 1, 2099.");
  });

  it('reads a budget by name before drawing its form, saves with no note, and closes', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    await openEdit(user, 'metered-op');
    expect(calls.some((c) => c.method === 'GET' && c.path === '/admin/v1/objects/budget/metered-op')).toBe(true);
    const drawer = await drawerOf('budget metered-op');
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '8');
    await review(user, drawer);
    await save(user, drawer);
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'budget metered-op' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBeUndefined();
    expect(bodyOf(real)).toEqual({ spec: { ...storedSpec('metered-op'), limit: 8 }, expected_version: 1 });
  });

  it('shows no JSON anywhere in the drawer', async () => {
    const { user } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    expectFormFirst(drawer);
    expect(within(drawer).queryByRole('tab', { name: /JSON/ })).toBeNull();
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(user, drawer);
    for (const l of linesOf(drawer)) expect(l).not.toMatch(/[{}[\]"]/);
  });

  it('writes back a top-level field the form does not show, as it was', async () => {
    // fake-a-monthly as a newer server or the CLI could have stored it, with a field the form has no section for.
    const stored = storedBudgets(NOW)['fake-a-monthly'];
    const odd: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/budget/fake-a-monthly',
      reply: () => ({ body: budgetObject('fake-a-monthly', { ...stored.spec, later_knob: { level: 2 } } as unknown as BudgetSpec, stored.version) }),
    };
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes([odd]) });
    const drawer = await openEdit(user, 'fake-a-monthly');
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ ...stored.spec, later_knob: { level: 2 }, limit: 10 });
  });

  // renamed is fake-a-monthly as a rename leaves it: with the former names it counts across.
  const renamed = (): FixtureRoute => {
    const stored = storedBudgets(NOW)['fake-a-monthly'];
    const spec = { ...stored.spec, former_names: { model: { 'small-0': 'small-1' }, caller: { 'old-key': 'ci-bot' } } };
    return { method: 'GET', path: '/admin/v1/objects/budget/fake-a-monthly', reply: () => ({ body: budgetObject('fake-a-monthly', spec, stored.version) }) };
  };

  it('shows the former names a rename left, keeps them, and edits them', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes([renamed()]) });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const former = group(drawer, 'Former names');
    expect((within(former).getByRole('combobox', { name: 'Renamed field 1' }) as HTMLSelectElement).value).toBe('model');
    expect((within(former).getByRole('textbox', { name: 'Former name 1' }) as HTMLInputElement).value).toBe('small-0');
    expect((within(former).getByRole('textbox', { name: 'Counts as 1' }) as HTMLInputElement).value).toBe('small-1');
    expect((within(former).getByRole('textbox', { name: 'Former name 2' }) as HTMLInputElement).value).toBe('old-key');

    // A change elsewhere sends them as they are.
    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '10');
    await review(user, drawer);
    expect(specOf(calls).former_names).toEqual({ model: { 'small-0': 'small-1' }, caller: { 'old-key': 'ci-bot' } });
    await user.click(button(drawer, 'Back'));

    await user.click(within(former).getByRole('button', { name: 'Remove row 2' }));
    await user.click(button(former, 'Add a former name'));
    await user.selectOptions(within(former).getByRole('combobox', { name: 'Renamed field 2' }), 'vendor');
    await user.type(within(former).getByRole('textbox', { name: 'Former name 2' }), 'fake-z');
    await user.type(within(former).getByRole('textbox', { name: 'Counts as 2' }), 'fake-a');
    await review(user, drawer);
    expect(specOf(calls).former_names).toEqual({ model: { 'small-0': 'small-1' }, vendor: { 'fake-z': 'fake-a' } });
    expect(within(drawer).getByText(/Saving starts a recount\./).closest('p')!.textContent).toMatch(/former names changed/);
    expect(linesOf(drawer)).toEqual(wordsFor({ ...storedSpec('fake-a-monthly'), former_names: { model: { 'small-0': 'small-1' }, caller: { 'old-key': 'ci-bot' } } }, specOf(calls)));
  });

  it('holds the review on a former name with one name only, or given twice', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openEdit(user, 'fake-a-monthly');
    const former = group(drawer, 'Former names');
    await user.click(button(former, 'Add a former name'));
    await user.type(within(former).getByRole('textbox', { name: 'Former name 1' }), 'small-0');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(await within(footerOf(drawer)).findByText(/Row 1 needs both names/)).toBeTruthy();
    expect(document.activeElement).toBe(within(former).getByRole('textbox', { name: 'Counts as 1' }));
    expect(puts(calls)).toHaveLength(0);

    await user.type(within(former).getByRole('textbox', { name: 'Counts as 1' }), 'small-1');
    await user.click(button(former, 'Add a former name'));
    await user.type(within(former).getByRole('textbox', { name: 'Former name 2' }), 'small-0');
    await user.type(within(former).getByRole('textbox', { name: 'Counts as 2' }), 'large-1');
    expect(within(former).getByText('Row 1 has the former model name small-0 already. Remove row 2, or change it.')).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(await within(footerOf(drawer)).findByText(/Row 1 has the former model name small-0 already/)).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);

    await user.click(within(former).getByRole('button', { name: 'Remove row 2' }));
    await review(user, drawer);
    expect(specOf(calls).former_names).toEqual({ model: { 'small-0': 'small-1' } });
  });
});

describe('budget editor', () => {
  // mount draws BudgetEditor on its own, signed in as the base fixtures' admin, with the budgets' routes.
  async function mount(props: { object?: ApiObject; name?: string; onDeleted?(): void }) {
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport([...routes(), ...baseFixtures()]);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const order: string[] = [];
    const onSaved = vi.fn((saved: ApiObject) => order.push(`saved v${saved.version}`));
    const onClose = vi.fn(() => order.push('closed'));
    const user = userEvent.setup();
    render(<SessionProvider><BudgetEditor {...props} onSaved={onSaved} onClose={onClose} /></SessionProvider>);
    return { calls, user, order, onSaved, onClose };
  }

  it('draws the budget it is given at once, with no read though it has a name, and no Delete with no onDeleted', async () => {
    const stored = storedBudgets(NOW)['fake-a-monthly'];
    const { calls, user, order } = await mount({ object: budgetObject('fake-a-monthly', stored.spec, stored.version), name: 'fake-a-monthly' });
    const drawer = await drawerOf('budget fake-a-monthly');
    expect((within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement).value).toBe('5');
    expect(within(drawer).queryByText('Loading the budget')).toBeNull();
    await user.click(button(drawer, 'More'));
    expect(await screen.findByRole('menuitem', { name: 'Copy as JSON' })).toBeTruthy();
    expect(screen.queryByRole('menuitem', { name: 'Delete budget' })).toBeNull();
    await user.keyboard('{Escape}');

    await setNumber(user, within(drawer).getByRole('spinbutton', { name: 'Limit' }), '6');
    await review(user, drawer);
    await save(user, drawer);
    await waitFor(() => expect(order).toEqual(['saved v4', 'closed']));
    expect(calls.some((c) => c.method === 'GET' && c.path.startsWith('/admin/v1/objects/budget/'))).toBe(false);
  });

  it('says a budget it cannot read, and reads it again on Retry', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/budget/watch',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is out of reach' } } } : { body: budgetObject('watch', storedBudgets(NOW).watch.spec, storedBudgets(NOW).watch.version) }),
    };
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport([flaky, ...routes(), ...baseFixtures()]);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const user = userEvent.setup();
    render(<SessionProvider><BudgetEditor name="watch" onSaved={() => undefined} onClose={() => undefined} /></SessionProvider>);
    const drawer = await drawerOf('budget watch');
    expect(await within(drawer).findByText(/the store is out of reach/)).toBeTruthy();
    expect(within(drawer).queryByRole('spinbutton', { name: 'Limit' })).toBeNull();
    fail = false;
    await user.click(within(drawer).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('spinbutton', { name: 'Limit' })).toBeTruthy();
  });

  it("holds a budget's place in the editor's own sheet: the same title, width and class before and after it is read", async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/budget/watch',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is out of reach' } } } : { body: budgetObject('watch', storedBudgets(NOW).watch.spec, storedBudgets(NOW).watch.version) }),
    };
    setTransport(fixtureTransport([flaky, ...routes(), ...baseFixtures()]));
    const user = userEvent.setup();
    render(<SessionProvider><BudgetEditor name="watch" onSaved={() => undefined} onClose={() => undefined} /></SessionProvider>);
    // shape is what a person sees of the sheet's frame: its title as drawn (ids aside), and its class.
    const shape = (d: HTMLElement) => ({ title: d.querySelector('h2.sht-t')?.innerHTML.replace(/ id="[^"]*"/g, ''), className: d.className });
    const waiting = await drawerOf('budget watch');
    await within(waiting).findByText(/the store is out of reach/);
    const before = shape(waiting);
    expect(before.title).toContain('<span class="oe-kind">budget</span> <span class="oe-name">watch</span>');
    expect(before.className.split(' ')).toEqual(expect.arrayContaining(['sht', 'wide', 'oe', 'oe-sheet']));
    // The bar says Close, as a sheet that changes nothing does.
    expect(within(waiting).getAllByRole('button', { name: 'Close' }).length).toBeGreaterThan(0);
    fail = false;
    await user.click(within(waiting).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('spinbutton', { name: 'Limit' });
    expect(shape(await drawerOf('budget watch'))).toEqual(before);
  });
});

describe('new budget: start from a template', () => {
  // openGrid opens New budget and returns the sheet it opens on.
  async function openGrid() {
    const app = renderWithApp({ hash: '#/budgets', routes: routes() });
    await app.user.click((await screen.findAllByRole('button', { name: 'New budget' }))[0]);
    return { ...app, grid: await drawerOf('New budget') };
  }
  // form is the New budget dialog once it holds the editor's form: the step has the same name and no form.
  const form = () => waitFor(() => {
    const drawer = screen.getByRole('dialog', { name: 'New budget' });
    if (!drawer.querySelector('fieldset.oe-fields')) throw new Error('New budget has not drawn its form yet.');
    return drawer;
  });

  it('opens on the template step: the question, four templates and the scratch card, and no form yet', async () => {
    const { grid } = await openGrid();
    expect(grid.querySelector('fieldset.oe-fields')).toBeNull();
    expect(within(grid).getByRole('heading', { level: 3, name: 'What should it limit?' })).toBeTruthy();
    // The question stands beside the icon of a budget, in the square a card's icon has, as New operation's does.
    expect(grid.querySelector('.stf-intro > .tcard-kind svg')!.innerHTML.replace(/><\/\w+>/g, '/>')).toBe(ICONS.budget);
    expect(within(grid).getByText(/^A template fills the limit, the window and what happens when it is spent\./)).toBeTruthy();
    const templates = group(grid, 'Start from a template');
    expect(within(templates).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(BUDGET_TEMPLATES.map((t) => t.title));
    expect(within(group(grid, 'Start from scratch')).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(['Empty budget']);
    expect(grid.querySelector('.btn.pri')).toBeNull();
  });

  it('fills the limit, the alerts and Watch only from Project cap, can be reviewed at once, and creates it as it stands', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(button(grid, 'Project cap, watch only'));
    const drawer = await form();
    expectFormFirst(drawer);
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('project-monthly');
    expect(drawer.querySelector('.oe-sub')?.textContent).toBe('From the template Project cap, watch only');
    expect((within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement).value).toBe('500');
    expect(radio(drawer, 'Watch only').getAttribute('aria-checked')).toBe('true');
    // The template set the limit, the one required field, so the filled button is live before anything is typed.
    expect(button(drawer, 'Review and create').disabled).toBe(false);
    await user.click(button(drawer, 'Review and create'));
    await waitFor(() => expect(puts(calls)).toHaveLength(1));
    expect(puts(calls)[0].path).toBe('/admin/v1/objects/budget/project-monthly');
    expect(puts(calls)[0].query.get('dry_run')).toBe('true');
    expect(specOf(calls)).toEqual({ limit: 500, mode: 'observe', alert_at: [0.5, 0.8, 1] });
    await user.click(await within(drawer).findByRole('button', { name: 'Create budget' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    const said = [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent ?? '');
    expect(said.some((t) => /^Created (the )?budget project-monthly\.$/.test(t))).toBe(true);
  });

  it('gives each tenant a limit that blocks, from Monthly limit per tenant', async () => {
    const { user, grid } = await openGrid();
    await user.click(button(grid, 'Monthly limit per tenant, block'));
    const drawer = await form();
    expect((within(drawer).getByLabelText('Name') as HTMLInputElement).value).toBe('tenant-monthly');
    expect((within(drawer).getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement).value).toBe('100');
    expect(radio(drawer, 'Block').getAttribute('aria-checked')).toBe('true');
  });

  it('waits for a limit on the empty form', async () => {
    const { user, calls } = renderWithApp({ hash: '#/budgets', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-cap');
    expect(drawer.querySelector('.oe-sub')).toBeNull();
    expect(button(drawer, 'Review and create').disabled).toBe(true);
    expect(button(drawer, 'Review and create').title).toBe('Fill in the required fields first.');
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Limit' }), '5');
    expect(button(drawer, 'Review and create').disabled).toBe(false);
    expect(puts(calls)).toHaveLength(0);
  });

  it('closes an untouched template on Cancel without asking', async () => {
    const { user, calls, grid } = await openGrid();
    await user.click(button(grid, 'Daily cap per operation, reroute'));
    const drawer = await form();
    await user.click(button(drawer, 'Cancel'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New budget' })).toBeNull());
    expect(screen.queryByText('Discard your changes?')).toBeNull();
    expect(puts(calls)).toHaveLength(0);
  });
});
