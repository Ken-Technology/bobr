// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The form-first guard over every create and edit path in the app. Each row of PATHS is one path: the
// screen folder it lives in, its route on the demo fixtures, and how to open it. The test draws the
// whole app on every screen's fixtures (what `pnpm demo` serves), opens the path, and calls
// expectFormFirst on what opened: the JSON editor, or a text area or code editor holding a JSON object
// or array, fails it (a labelled code field is skipped). A path that does not open (a button renamed or
// gone) fails too, since each open waits for the button and for what it opens.
//
// A new editor adds its row here: everyEditorCoverage.test.ts fails when a screen folder draws an
// ObjectEditor or a modal Panel and no row names it.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { FixtureRoute } from '../fixtures/transport';
import { PHONE } from '../lib/usePhone';
import { expectFormFirst } from './formFirst';
import { renderSettled } from './render';

// Path is one create or edit path. open presses what a person presses and returns what opened. phone draws the app at
// a phone's width, for a sheet only a phone has.
type Path = { screen: string; name: string; route: string; phone?: true; open: (user: UserEvent) => Promise<HTMLElement> };

// The demo's fixtures, in the order `pnpm demo` loads them (src/fixtures/install.ts).
const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true }))
  .flatMap((m) => m.fixtures ?? []);

const dialog = (name: string | RegExp) => screen.findByRole('dialog', { name });
// aside is a panel beside the page (a Panel without modal), which is not a dialog.
const aside = (name: string | RegExp) => screen.findByRole('complementary', { name });

// press clicks the first button of that name (some sit both in a header and in an empty list), in
// scope when given.
async function press(user: UserEvent, name: string | RegExp, scope?: HTMLElement): Promise<void> {
  const found = await (scope ? within(scope) : screen).findAllByRole('button', { name });
  await user.click(found[0]);
}

// pressThen presses a button and returns the dialog it opens.
async function pressThen(user: UserEvent, name: string | RegExp, opens: string | RegExp, scope?: HTMLElement): Promise<HTMLElement> {
  await press(user, name, scope);
  return dialog(opens);
}

// drawn returns the object editor named opens once its form is drawn: a stored object can show a loading panel
// of the same name first.
function drawn(opens: string | RegExp): Promise<HTMLElement> {
  return waitFor(() => {
    const drawer = screen.getByRole('dialog', { name: opens });
    if (!drawer.querySelector('fieldset.oe-fields')) throw new Error(`The editor ${String(opens)} has not drawn its form yet.`);
    return drawer;
  });
}

// editor presses a button and returns the object editor it opens, once its form is drawn.
async function editor(user: UserEvent, name: string | RegExp, opens: string | RegExp, scope?: HTMLElement): Promise<HTMLElement> {
  await press(user, name, scope);
  return drawn(opens);
}

// start presses a New button, then a card of the template step it opens on, and returns the object editor once its
// form is drawn.
async function start(user: UserEvent, name: string, card: string, opens: RegExp): Promise<HTMLElement> {
  await press(user, name);
  await user.click(await within(await dialog(opens)).findByRole('button', { name: card }));
  return drawn(opens);
}

// filled checks that a template's form opened under the name it suggests, and returns the editor.
function filled(drawer: HTMLElement, name: string): HTMLElement {
  expect(drawer.querySelector<HTMLInputElement>('.oe-name input')?.value).toBe(name);
  return drawer;
}

// fromMenu opens a More menu (a list row's or a card's), chooses one of its rows, and returns the object editor it
// opens, once its form is drawn.
async function fromMenu(user: UserEvent, menu: string | RegExp, item: string, opens: string | RegExp): Promise<HTMLElement> {
  await press(user, menu);
  await user.click(await screen.findByRole('menuitem', { name: item }));
  return drawn(opens);
}

const OP = /^operation support\.reply/;

const PATHS: Path[] = [
  // Operations, groups, overrides, models, routes, vendors and the project settings: web/src/screens/registry.
  { screen: 'registry', name: 'new operation', route: '#/operations', open: (u) => start(u, 'New operation', 'Empty operation', /^New operation/) },
  { screen: 'registry', name: 'new operation, from a template', route: '#/operations',
    open: async (u) => filled(await start(u, 'New operation', 'Classifier', /^New operation/), 'tickets.classify') },
  { screen: 'registry', name: 'new group', route: '#/operations', open: (u) => editor(u, 'New group', /^New group/) },
  { screen: 'registry', name: 'edit a group, from its line on the list', route: '#/operations?group=support',
    open: (u) => editor(u, 'Edit group', /group /) },
  { screen: 'registry', name: 'edit an operation', route: '#/operations/support.reply', open: (u) => editor(u, 'Edit', OP) },
  { screen: 'registry', name: "change an operation's model", route: '#/operations/support.reply', open: (u) => editor(u, 'Change model', OP) },
  { screen: 'registry', name: "change an operation's thinking", route: '#/operations/support.reply', open: (u) => editor(u, 'Change thinking', OP) },
  { screen: 'registry', name: "edit an operation's settings", route: '#/operations/support.reply',
    open: (u) => editor(u, 'Change settings', OP) },
  { screen: 'registry', name: "an operation's privacy and picks", route: '#/operations/support.reply',
    open: (u) => editor(u, 'Change privacy and picks', /support\.reply/) },
  { screen: 'registry', name: 'delete an operation, from its More menu', route: '#/operations/support.reply',
    open: async (u) => {
      const drawer = await editor(u, 'Edit', OP);
      await press(u, 'More', drawer);
      await u.click(await screen.findByRole('menuitem', { name: 'Delete operation' }));
      return dialog('Delete operation support.reply?');
    } },
  { screen: 'registry', name: 'new override', route: '#/operations/support.reply', open: (u) => editor(u, 'New override', /^New override/) },
  { screen: 'registry', name: 'edit an override', route: '#/operations/support.reply',
    open: (u) => editor(u, 'Edit override tenant-7.support.reply', /^override tenant-7\.support\.reply/) },
  { screen: 'registry', name: "revert an operation's change", route: '#/operations/support.reply/changes',
    open: async (u) => {
      await press(u, 'Revert');
      const note = await screen.findByLabelText('Note (optional)');
      return note.closest<HTMLElement>('form, [role="dialog"]') ?? screen.getByRole('main');
    } },
  { screen: 'registry', name: 'the route, from an operation', route: '#/operations/support.reply/route',
    open: (u) => editor(u, 'Edit route', /large-1/) },
  { screen: 'registry', name: 'edit a model', route: '#/models/large-1', open: (u) => editor(u, 'Edit', /^model large-1/) },
  { screen: 'registry', name: "a model's route", route: '#/models/large-1', open: (u) => editor(u, 'Edit route', /large-1/) },
  { screen: 'registry', name: 'duplicate a model', route: '#/models/large-1',
    open: async (u) => {
      await press(u, 'More for model large-1');
      await u.click(await screen.findByRole('menuitem', { name: 'Duplicate' }));
      return dialog(/^Duplicate large-1/);
    } },
  { screen: 'registry', name: 'new vendor', route: '#/vendors',
    open: async (u) => {
      // New vendor opens the presets first; "Empty vendor" is the plain form.
      await press(u, 'New vendor');
      await press(u, 'Empty vendor', await dialog('New vendor'));
      return drawn(/^New vendor/);
    } },
  { screen: 'registry', name: 'edit a vendor, from its row menu', route: '#/vendors',
    open: (u) => fromMenu(u, 'More for vendor fake-a', 'Edit', /^vendor fake-a/) },
  { screen: 'registry', name: "a vendor's privacy, from its row menu", route: '#/vendors',
    open: (u) => fromMenu(u, 'More for vendor fake-a', 'Privacy', /^vendor fake-a/) },
  { screen: 'registry', name: "store a vendor's key from its form", route: '#/vendors',
    open: async (u) => pressThen(u, 'Store a new one', 'Store a new secret', await fromMenu(u, 'More for vendor fake-a', 'Edit', /^vendor fake-a/)) },
  { screen: 'registry', name: "a mapped vendor's mapping, from its row menu", route: '#/vendors',
    open: (u) => fromMenu(u, 'More for vendor fake-j', 'Mapping', /fake-j/) },
  { screen: 'registry', name: 'add a vendor from a preset', route: '#/vendors',
    open: async (u) => {
      await press(u, 'New vendor');
      const panel = await dialog('New vendor');
      await within(panel).findByRole('group', { name: 'Start from a preset' });
      return panel;
    } },
  { screen: 'registry', name: 'continue from a preset into the vendor form', route: '#/vendors',
    open: async (u) => {
      await press(u, 'New vendor');
      const panel = await dialog('New vendor');
      // The sheet opens on the presets as cards: a press on one shows its fields.
      await press(u, 'groq', panel);
      await u.type(await within(panel).findByLabelText('Name'), 'fake-new');
      return editor(u, 'Continue', /^New vendor fake-new/, panel);
    } },
  { screen: 'registry', name: 'edit a vendor, from its page', route: '#/vendors/fake-a', open: (u) => editor(u, 'Edit vendor fake-a', /^vendor fake-a/) },
  { screen: 'registry', name: "a vendor's privacy, from its page", route: '#/vendors/fake-a',
    open: (u) => fromMenu(u, 'More for vendor fake-a', 'Privacy', /^vendor fake-a/) },
  { screen: 'registry', name: "a mapped vendor's mapping, from its page", route: '#/vendors/fake-j', open: (u) => fromMenu(u, 'More for vendor fake-j', 'Mapping', /fake-j/) },
  { screen: 'registry', name: "a vendor's price rule, from its page", route: '#/vendors/fake-a',
    open: (u) => pressThen(u, 'Change', /^Price changes at fake-a/) },
  { screen: 'registry', name: "rotate a vendor's key, from its page", route: '#/vendors/fake-a',
    open: async (u) => {
      await press(u, 'More for vendor fake-a');
      await u.click(await screen.findByRole('menuitem', { name: 'Rotate key' }));
      return dialog(/^Rotate key/);
    } },
  // Settings > General is the project settings as a form on the page: what opens is the form itself.
  { screen: 'settings', name: 'the project settings', route: '#/settings', open: () => screen.findByRole('group', { name: 'Project settings' }) },
  { screen: 'registry', name: 'who signs in, from Access', route: '#/access', open: (u) => editor(u, 'Edit', /settings/i) },

  // Families: web/src/screens/families (FamilyEditor). Register: the operation form, opened from Settings > Integrations > Ingest.
  { screen: 'families', name: 'new family', route: '#/families', open: (u) => editor(u, 'New family', /^New family/) },
  { screen: 'catalog', name: 'add a catalog model to the project', route: '#/catalog/acme/swift-4',
    open: (u) => pressThen(u, 'Add to project', 'Add acme/swift-4 to the project') },
  { screen: 'observability', name: 'register an operation ingest saw', route: '#/observability/ingest',
    open: (u) => editor(u, 'Register shop-api.chat', /^New operation shop-api\.chat/) },
  { screen: 'observability', name: 'new channel', route: '#/channels', open: (u) => pressThen(u, 'New channel', 'New channel') },
  { screen: 'observability', name: 'new exporter', route: '#/observability', open: (u) => pressThen(u, 'New exporter', 'New exporter') },
  { screen: 'observability', name: 'ingest settings', route: '#/observability/ingest', open: (u) => pressThen(u, 'Edit', 'Ingest settings') },

  // Budgets: web/src/screens/budgets and web/src/screens/budget.
  { screen: 'budgets', name: 'new budget', route: '#/budgets', open: (u) => start(u, 'New budget', 'Empty budget', /^New budget/) },
  { screen: 'budgets', name: 'new budget, from a template', route: '#/budgets',
    open: async (u) => filled(await start(u, 'New budget', 'Project cap, watch only', /^New budget/), 'project-monthly') },
  // A row of the list opens the budget's page, and Edit is on the page.
  { screen: 'budgets', name: 'edit a budget, from its row', route: '#/budgets',
    open: async (u) => {
      await u.click(await screen.findByRole('link', { name: 'fake-a-monthly' }));
      return editor(u, 'Edit', /^budget fake-a-monthly/);
    } },
  { screen: 'budget', name: 'edit a budget, from its page', route: '#/budget/fake-a-monthly', open: (u) => editor(u, 'Edit', /^budget fake-a-monthly/) },

  // The project's own dashboards: web/src/screens/dashboards. The chart sheet is a bare Sheet, the new dashboard a Dialog.
  { screen: 'dashboards', name: 'add a chart', route: '#/dashboards/support-costs', open: (u) => pressThen(u, 'Add chart', 'Add a chart to Support costs') },
  { screen: 'dashboards', name: 'edit a chart, from its card menu', route: '#/dashboards/support-costs',
    open: async (u) => {
      await press(u, 'More for Error rate');
      await u.click(await screen.findByRole('menuitem', { name: 'Edit chart' }));
      return dialog('Edit chart');
    } },
  { screen: 'dashboards', name: 'new dashboard', route: '#/dashboards', open: (u) => pressThen(u, 'New dashboard', 'New dashboard') },

  // Alerts: web/src/screens/alerts.
  { screen: 'alerts', name: 'new alert, a custom rule', route: '#/alerts?new=custom', open: () => drawn(/^New alert/) },
  { screen: 'alerts', name: 'new alert, from a template', route: '#/alerts?new', open: (u) => editor(u, 'Cost per hour over an amount', /^New alert/) },
  { screen: 'alerts', name: 'edit an alert', route: '#/alerts/support-errors',
    open: async (u) => editor(u, 'Edit', /^alert support-errors/, await aside('support-errors')) },

  // Rubrics: web/src/screens/judges (RubricEditor), opened from Labels and from a judge's page.
  { screen: 'judges', name: 'new rubric, from Labels', route: '#/labels', open: (u) => editor(u, 'New rubric', /^New rubric/) },
  { screen: 'judges', name: 'edit a rubric, from its label queue', route: '#/labels/tone', open: (u) => editor(u, 'Edit rubric', /^rubric tone/) },
  { screen: 'judges', name: "edit a judge's rubric, from the judge's page", route: '#/judges/tone',
    open: (u) => editor(u, 'Edit rubric', /^rubric tone/) },

  // Eval suites: web/src/screens/evals.
  { screen: 'evals', name: 'new suite', route: '#/suites', open: (u) => start(u, 'New suite', 'Empty suite', /^New suite/) },
  { screen: 'evals', name: 'new suite, from a template', route: '#/suites',
    open: async (u) => filled(await start(u, 'New suite', 'Exact answers', /^New suite/), 'classify-exact') },
  { screen: 'evals', name: 'edit a suite', route: '#/suites', open: (u) => fromMenu(u, 'More for suite support-quality', 'Edit', /^suite support-quality/) },
  { screen: 'evals', name: 'start a run', route: '#/evals', open: (u) => pressThen(u, 'Start a run', 'Start a run') },

  // Datasets: web/src/screens/datasets (NewDataset, and AddFile on a dataset's page).
  { screen: 'datasets', name: 'new dataset', route: '#/datasets', open: (u) => pressThen(u, 'New dataset', 'New dataset') },
  { screen: 'datasets', name: 'add cases from a file', route: '#/datasets/support-gold', open: (u) => pressThen(u, 'Add from a file', 'Add cases from a file') },

  // Judges: web/src/screens/judges (JudgeEditor).
  { screen: 'judges', name: 'new judge', route: '#/judges', open: (u) => editor(u, 'New judge', /^New judge/) },
  { screen: 'judges', name: 'edit a judge, from its page', route: '#/judges/tone', open: (u) => editor(u, 'Edit judge', /^judge tone/) },

  // Experiments: web/src/screens/experiments (ExperimentForm).
  { screen: 'experiments', name: 'new experiment', route: '#/experiments', open: (u) => editor(u, 'New experiment', /^New experiment/) },
  { screen: 'experiments', name: 'edit an experiment, from its page', route: '#/experiments/classify-small', open: (u) => editor(u, 'Edit', /^experiment classify-small/) },
  { screen: 'experiments', name: 'start a draft', route: '#/experiments/classify-small', open: (u) => pressThen(u, 'Start', /^Start classify-small/) },
  { screen: 'experiments', name: 'replay a phase', route: '#/experiments/reply-thinking', open: (u) => pressThen(u, 'Replay', /^Replay phase \d+ of reply-thinking/) },

  // The Inbox: web/src/screens/inbox (InboxBar). Its one bare Sheet is a phone's Filters.
  { screen: 'inbox', name: 'the filters, on a phone', route: '#/inbox', phone: true, open: (u) => pressThen(u, /^Filters/, 'Filters') },

  // Settings > History: web/src/screens/history (RevertChangeDialog), once its dry run has drawn the review.
  { screen: 'history', name: 'revert a change made alone', route: '#/history',
    open: async (u) => {
      const drawer = await pressThen(u, 'Revert', /^Revert · /);
      await within(drawer).findByLabelText('Note (optional)');
      return drawer;
    } },

  // The quickstart: web/src/screens/quickstart (QuickstartSheet), which its own address opens over Calls.
  // The demo project has calls, so the sheet is titled as the button that opens it: "Send a call".
  { screen: 'quickstart', name: 'send a call', route: '#/quickstart', open: () => dialog('Send a call') },

  // New key: web/src/screens/keys.
  { screen: 'keys', name: 'new key', route: '#/keys', open: (u) => pressThen(u, 'New key', 'New key') },

  // Connect an agent, a client's sheet over the grid: web/src/screens/agents.
  { screen: 'agents', name: 'connect an agent', route: '#/agents?connect=claude-code', open: () => dialog('Connect Claude Code') },
  // The prompt screens: web/src/screens/prompts, prompt-editor and playground.
  { screen: 'prompts', name: "move a prompt's label", route: '#/prompts/support%2Freply-system?tab=labels',
    open: (u) => pressThen(u, 'Move a label', 'Move a label of support/reply-system') },
  { screen: 'prompt-editor', name: 'new prompt', route: '#/prompt-edit', open: () => dialog('New prompt') },
  { screen: 'playground', name: 'load the variables from a call', route: '#/playground?prompt=support%2Freply-system&version=1&op=support.reply',
    open: (u) => pressThen(u, 'Load from call', 'Load from a call of support.reply') },
];

describe('every create and edit path opens on a form', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('keeps every path in the table', () => {
    expect(PATHS.length).toBeGreaterThanOrEqual(37);
  });

  it.each(PATHS.map((p) => [`${p.screen}: ${p.name}`, p] as const))('%s', async (_label, p) => {
    if (p.phone) vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
    const { user } = await renderSettled({ routes: DEMO, hash: p.route });
    const opened = await p.open(user);
    expect(opened.isConnected).toBe(true);
    expectFormFirst(opened);
  });
});
