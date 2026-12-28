// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { expectFormFirst } from '../../test/formFirst';
import { renderSettled } from '../../test/render';
import { fixtures as registry } from '../registry/fixtures';
import { EditExperiment, ExperimentForm } from './ExperimentForm';
import { formFixtures } from './fixtures.form';
import { listFixtures } from './fixtures.list';
import { pageFixtures } from './fixtures.page';

type S = components['schemas'];
type Spec = S['ExperimentSpec'];

// routes answers the form's reads and writes, the list and the pages, then the registry's operations.
const routes = (extra: FixtureRoute[] = []): FixtureRoute[] => [...extra, ...formFixtures, ...listFixtures, ...pageFixtures, ...registry];

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const bodyOf = (req: ApiRequest) => JSON.parse(req.body!) as { spec: Spec; expected_version: number };
const specOf = (calls: ApiRequest[]) => bodyOf(puts(calls).at(-1)!).spec;
const plans = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path.endsWith('/plan'));
const footerOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const SLOW = { timeout: 3000 };

// The form asks the planner 500 ms after the last change, on a timer (plan.ts, WAIT). A test that lets that timer
// run by the clock depends on the machine: on a busy one the half second is over between two keystrokes, so the
// planner hears 1 before 10, or the answer comes after the test stopped waiting for it. holdPlanner puts that one
// timer in the test's hands. The form sets and clears it as it does, it never runs by the clock, and due() runs the
// one that is set, as the clock would once the person stopped typing, and draws the planner's answer. waiting() is
// how many questions wait. Every other timer is the real one.
function holdPlanner(): { waiting(): number; due(): Promise<void> } {
  const set = globalThis.setTimeout;
  const clear = globalThis.clearTimeout;
  const held = new Map<unknown, () => void>();
  let last = 0;
  const hold = (run: () => void, ms?: number, ...rest: unknown[]): unknown => {
    // The planner's own wait is told by its length and by who sets it.
    if (ms !== 500 || !/experiments\/plan\.ts/.test(new Error().stack ?? '')) return (set as (...a: unknown[]) => unknown)(run, ms, ...rest);
    const id = { planner: ++last };
    held.set(id, run);
    return id;
  };
  vi.spyOn(globalThis, 'setTimeout').mockImplementation(hold as unknown as typeof setTimeout);
  vi.spyOn(globalThis, 'clearTimeout').mockImplementation(((id?: unknown) => {
    if (!held.delete(id)) clear(id as Parameters<typeof clearTimeout>[0]);
  }) as typeof clearTimeout);
  return {
    waiting: () => held.size,
    due: async () => {
      const runs = [...held.values()];
      held.clear();
      // act draws the answer too: the fixtures answer with no timer.
      await act(async () => {
        for (const run of runs) run();
      });
    },
  };
}

async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click((await screen.findAllByRole('button', { name: 'New experiment' }))[0]);
  return screen.findByRole('dialog', { name: 'New experiment' });
}

// pick types text into the combobox named name and takes the first match.
async function pick(user: UserEvent, in_: HTMLElement, name: string, text: string) {
  const box = within(in_).getByRole('combobox', { name });
  await user.click(box);
  await user.type(box, text);
  await user.keyboard('{Enter}');
}

// The fixtures keep what a test saves, so each new experiment gets a name of its own.
let seq = 0;

// newOn opens New experiment from the list and names it on operation.
async function newOn(user: UserEvent, op: string, name = `reply-${++seq}`): Promise<HTMLElement> {
  const drawer = await openNew(user);
  await user.type(within(drawer).getByLabelText('Name'), name);
  await pick(user, drawer, 'Operation', op);
  await within(drawer).findByRole('radiogroup', { name: 'Control' });
  return drawer;
}

// reviewName is the review button's exact name: a new experiment's form creates, a stored one's reviews its changes.
const reviewName = (drawer: HTMLElement) => (drawer === screen.queryByRole('dialog', { name: 'New experiment' }) ? 'Review and create' : 'Review changes');

async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: reviewName(drawer) }));
  await within(drawer).findByText(/dry run/);
}

async function back(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'Back'));
}

// addGuard adds a guardrail row: its measure, its number and its unit.
async function addGuard(user: UserEvent, drawer: HTMLElement, n: number, measure: string, amount: string, unit?: string) {
  await user.click(button(drawer, 'Add a guardrail'));
  await pick(user, drawer, `Guardrail ${n} measure`, measure);
  const num = within(drawer).getByRole('spinbutton', { name: `Guardrail ${n}: worse by at most` });
  await user.clear(num);
  await user.type(num, amount);
  if (unit) await user.selectOptions(within(drawer).getByRole('combobox', { name: `Guardrail ${n} unit` }), unit);
}

// echo answers a PUT of an experiment as the server does for a stored one: the object as it would be, and the change.
const echo = (object: ApiObject): FixtureRoute => ({
  method: 'PUT', path: `/admin/v1/objects/experiment/${object.name}`,
  reply: (req) => {
    const body = JSON.parse(req.body!) as { spec: Spec; expected_version: number };
    const dry = req.query.get('dry_run') === 'true';
    return { body: { object: { ...object, spec: body.spec as never, version: object.version + 1 }, change: { id: dry ? 0 : 41, before: object.spec, after: body.spec } } };
  },
});

// standalone renders the form on a stored experiment, outside any page.
async function standalone(object: ApiObject) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([echo(object), ...routes(), ...baseFixtures()]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  const onSaved = vi.fn();
  const user = userEvent.setup();
  // act draws every answer and sends what it starts, until nothing is left to read: the session has said who is
  // signed in and the operations are read when it returns, however busy the machine is.
  await act(async () => {
    render(<SessionProvider><ExperimentForm object={object} onClose={() => undefined} onSaved={onSaved} /></SessionProvider>);
  });
  const drawer = screen.getByRole('dialog', { name: `experiment ${object.name}` });
  within(drawer).getByRole('button', { name: 'Review changes' });
  within(drawer).getByRole('radiogroup', { name: 'Control' });
  return { calls, user, onSaved, drawer };
}

const stored = (name: string, spec: Spec, version = 3): ApiObject => ({
  project: 'demo', kind: 'experiment', name, version, spec: spec as never, updated_at: '2026-11-22T10:00:00Z', updated_by: 'ana@example.com',
});

describe('experiment form', () => {
  let planner: ReturnType<typeof holdPlanner>;
  beforeEach(() => {
    planner = holdPlanner();
  });
  afterEach(() => vi.restoreAllMocks());

  it('opens on the form', async () => {
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    for (const title of ['What it tests', 'Variants to compare', 'What decides it', 'Who gets which variant', 'The plan', 'Stopping']) {
      expect(within(drawer).getByRole('heading', { name: title }), title).toBeTruthy();
    }
    expect(within(drawer).getByText('Lowercase letters, digits, dots, dashes and underscores. It cannot change later.')).toBeTruthy();
    await waitFor(() => expect((within(drawer).getByRole('combobox', { name: 'Primary measure' }) as HTMLInputElement).value).toBe('Cost per call'));
    expect((within(drawer).getByRole('spinbutton', { name: 'Smallest change worth seeing' }) as HTMLInputElement).value).toBe('5');
    expect((within(drawer).getByRole('radio', { name: 'By unit' }) as HTMLInputElement).checked).toBe(true);
    expect(within(drawer).getByRole('switch', { name: 'Stop when a guardrail breaks' }).getAttribute('aria-checked')).toBe('true');
  });

  it('a new experiment writes operation, primary and mde, and leaves untouched fields absent', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply', 'reply-cheaper');
    await review(user, drawer);
    const [dry] = puts(calls);
    expect(dry.path).toBe('/admin/v1/objects/experiment/reply-cheaper');
    expect(dry.query.get('dry_run')).toBe('true');
    expect(bodyOf(dry)).toEqual({ spec: { operation: 'support.reply', primary: { metric: 'cost_per_call' }, mde: 0.05 }, expected_version: 0 });

    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Try the low thinking level');
    await user.click(button(drawer, 'Create experiment'));
    // The page of the new draft opens, with Edit in its header.
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    expect(location.hash).toBe('#/experiments/reply-cheaper');
    expect(screen.getByRole('button', { name: 'Edit' })).toBeTruthy();
    const real = puts(calls).at(-1)!;
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.headers['X-Bobr-Reason']).toBe('Try the low thinking level');
    expect(bodyOf(real)).toEqual(bodyOf(dry));
  });

  it("the control radios list the operation's variants with today's share", async () => {
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    const group = within(drawer).getByRole('radiogroup', { name: 'Control' });
    const radios = within(group).getAllByRole('radio') as HTMLInputElement[];
    expect(radios.map((r) => r.getAttribute('aria-label'))).toEqual(['default', 'low-thinking']);
    expect(radios.map((r) => r.checked)).toEqual([true, false]);
    const words = (r: HTMLElement) => document.getElementById(r.getAttribute('aria-describedby')!)!.textContent;
    expect(words(radios[0])).toBe("the operation's settings · 80% of calls today");
    expect(words(radios[1])).toBe('thinking low · 20% of calls today');
    expect(within(drawer).getByText('The control is what every other variant is measured against: usually what runs today.')).toBeTruthy();

    // An operation with no variants has one, default, with every call.
    await pick(user, drawer, 'Operation', 'agents.plan');
    const one = within(drawer).getAllByRole('radio').filter((r) => r.closest('[aria-label="Control"]'));
    expect(one.map((r) => r.getAttribute('aria-label'))).toEqual(['default']);
    expect(words(one[0])).toBe("the operation's settings · 100% of calls today");
    // The operation's page is where a second variant is added.
    expect(drawer.querySelector('.exf-one')!.textContent).toBe("agents.plan has one variant. Add another on the operation's page to compare it with.");
    expect(within(drawer.querySelector('.exf-one') as HTMLElement).getByRole('link', { name: "operation's page" }).getAttribute('href')).toBe('#/operations/agents.plan');
  });

  it('writes a pinned prompt as Bind and the include syntax do', async () => {
    const variants = [
      { name: 'default', weight: 50, settings: { prompt: { name: 'support/reply', version: 3 } } },
      { name: 'b', weight: 50, settings: { prompt: { name: 'support/reply', label: 'staging' } } },
      { name: 'c', weight: 0, settings: { prompt: { name: 'support/reply' } } },
    ];
    const pinned: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/operation',
      reply: () => ({ body: [{ ...stored('support.pinned', {} as Spec, 1), kind: 'operation', spec: { type: 'chat', variants } as never }] }),
    };
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes([pinned]) });
    const drawer = await newOn(user, 'support.pinned');
    const radios = within(within(drawer).getByRole('radiogroup', { name: 'Control' })).getAllByRole('radio');
    const words = (r: HTMLElement) => document.getElementById(r.getAttribute('aria-describedby')!.split(' ')[0])!.textContent;
    expect(radios.map(words)).toEqual([
      'prompt support/reply@v3 · 50% of calls today',
      'prompt support/reply@staging · 50% of calls today',
      'prompt support/reply@production · 0% of calls today',
    ]);
  });

  it('picking default as control writes no control', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await user.click(within(drawer).getByRole('radio', { name: 'low-thinking' }));
    await review(user, drawer);
    expect(specOf(calls).control).toBe('low-thinking');
    expect(linesOf(drawer)[1]).toBe('Compares default against low-thinking, split by unit.');
    await back(user, drawer);
    await user.click(within(drawer).getByRole('radio', { name: 'default' }));
    await review(user, drawer);
    expect(Object.hasOwn(specOf(calls), 'control')).toBe(false);
  });

  it('a guardrail in percent writes relative and max_worse 0.1 for 10', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await addGuard(user, drawer, 1, 'Latency', '10', 'rel');
    expect(within(drawer).getByRole('combobox', { name: 'Guardrail 1 unit' }).querySelector('option[value="abs"]')!.textContent).toBe('ms');
    await review(user, drawer);
    expect(specOf(calls).guardrails).toEqual([{ metric: 'latency_ms', max_worse: 0.1, relative: true }]);
  });

  it('an error_rate guardrail of 0.5 points writes 0.005', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await addGuard(user, drawer, 1, 'Error rate', '0.5');
    expect((within(drawer).getByRole('combobox', { name: 'Guardrail 1 unit' }) as HTMLSelectElement).selectedOptions[0].textContent).toBe('points');
    await review(user, drawer);
    expect(specOf(calls).guardrails).toEqual([{ metric: 'error_rate', max_worse: 0.005 }]);
  });

  it('says in words what Review and create waits for, and stops once nothing is missing', async () => {
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await openNew(user);
    const waits = () => drawer.querySelector('.exf > .field-hint[role="status"]')?.textContent;
    expect(waits()).toBe('Review and create waits for a name and an operation.');
    expect(button(drawer, 'Review and create').disabled).toBe(true);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-waits');
    expect(waits()).toBe('Review and create waits for an operation.');
    await pick(user, drawer, 'Operation', 'support.reply');
    await within(drawer).findByRole('radiogroup', { name: 'Control' });
    expect(waits()).toBeUndefined();
    expect(button(drawer, 'Review and create').disabled).toBe(false);
  });

  it('says nothing of the kind in the form of a stored experiment', async () => {
    const { user } = await renderSettled({ hash: '#/experiments/reply-thinking', routes: routes() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'experiment reply-thinking' });
    await within(drawer).findByRole('radiogroup', { name: 'Control' });
    expect(drawer.querySelector('.exf > .field-hint[role="status"]')).toBeNull();
  });

  it('says every problem at once and marks each field', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'reply-problems');
    await waitFor(() => expect((within(drawer).getByRole('combobox', { name: 'Primary measure' }) as HTMLInputElement).value).toBe('Cost per call'));
    // Review and create waits for the operation, so "Pick an operation." is never the first problem said. What
    // it waits for is said in words in the form, not only on the held button's tooltip.
    expect(button(drawer, 'Review and create').disabled).toBe(true);
    expect(drawer.querySelector('.exf > .field-hint[role="status"]')!.textContent).toBe('Review and create waits for an operation.');
    await pick(user, drawer, 'Operation', 'support.reply');
    await within(drawer).findByRole('radiogroup', { name: 'Control' });
    await pick(user, drawer, 'Primary measure', 'nope');
    await user.click(within(drawer).getByRole('button', { name: 'Once, at a set size' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toMatch(/^nope is not a measure: .* 1 more problem to fix\.$/);
    // The primary measure's problem sits under its own field, which carries its full path.
    const primary = drawer.querySelector('[data-field="primary.metric"]') as HTMLElement;
    expect(within(primary).getByText('nope is not a measure: pick one from the list, or type outcome:, outcome_value: or score: and a name.')).toBeTruthy();
    const units = drawer.querySelector('[data-field="planned_units"]') as HTMLElement;
    expect(within(units).getByText('Once at a set size needs the units per variant.')).toBeTruthy();
    expect(drawer.querySelector('[data-field="primary.better"]')).toBeTruthy();
    // The focus goes to the first one.
    expect(document.activeElement).toBe(within(drawer).getByRole('combobox', { name: 'Primary measure' }));
    expect(puts(calls)).toHaveLength(0);
  });

  it('a guardrail with no limit holds the review and names its row', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await user.click(button(drawer, 'Add a guardrail'));
    // A new row's limit starts empty.
    expect((within(drawer).getByRole('spinbutton', { name: 'Guardrail 1: worse by at most' }) as HTMLInputElement).value).toBe('');
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Guardrail 1: pick a measure and how much worse it may get.');
    expect(puts(calls)).toHaveLength(0);
  });

  it("the plan line shows the route's units and days", async () => {
    const since = '2026-11-27T10:00:00Z';
    const plan: FixtureRoute = {
      method: 'GET', path: '/admin/v1/operations/support.reply/plan',
      reply: () => ({
        body: {
          operation: 'support.reply', metric: 'cost_per_call', mde: 0.05, alpha: 0.05, power: 0.8, share: 1, since, units: 13300, baseline: 0.0042,
          unit_variance: 0.00002, units_per_day: 950, units_per_arm: { fixed: 3100, sequential: 4200 }, days: 9, days_fixed: 7,
        } satisfies S['Plan'],
      }),
    };
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes([plan]) });
    const drawer = await newOn(user, 'support.reply');
    await planner.due();
    const big = within(drawer).getByText(/^About/, { selector: '.exf-plan-big' });
    expect(big.textContent).toBe("About 4,200 units per variant, about 9 days at today's traffic.");
    expect(drawer.querySelector('.exf-plan-src')!.textContent).toBe('From 13,300 units since Nov 27, about 950 new a day.');
    expect(Object.fromEntries(plans(calls).at(-1)!.query)).toEqual({ metric: 'cost_per_call', mde: '0.05', alpha: '0.05', unit: 'unit' });
    // Fixed mode reads the fixed numbers, and offers them as the units per variant.
    await user.click(within(drawer).getByRole('button', { name: 'Once, at a set size' }));
    expect(drawer.querySelector('.exf-plan-big')!.textContent).toBe("About 3,100 units per variant, about 7 days at today's traffic.");
    expect(button(drawer, "Use the plan's 3,100")).toBeTruthy();
  });

  it('too few calls to plan is a quiet sentence with the date in words, not an error', async () => {
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.classify');
    await planner.due();
    const line = within(drawer).getByText(/^No calls since /);
    expect(line.textContent).toBe('No calls since Nov 28 to plan from. The plan shows once support.classify has calls.');
    expect(line.className).toBe('exf-quiet');
    expect(drawer.querySelector('.exf-plan-no')).toBeNull();
    cleanup();

    // One unit, and a measure no call gives yet: each in words, neither an error.
    const answers: Record<string, string> = {
      cost_per_call: 'not enough data: 1 units since 2026-11-28T10:00:00Z; the planner needs at least 2',
      ttft_ms: 'not enough data: metric ttft_ms has nothing to divide by since 2026-11-28T10:00:00Z',
      error_rate: 'the baseline is 0: there is no relative change to find',
    };
    const few: FixtureRoute = {
      method: 'GET', path: '/admin/v1/operations/support.reply/plan',
      reply: (req) => ({ status: 400, body: { error: { code: 'invalid', message: answers[req.query.get('metric')!] } } }),
    };
    const second = await renderSettled({ hash: '#/experiments', routes: routes([few]) });
    const d2 = await newOn(second.user, 'support.reply');
    const plan = () => d2.querySelector('.exf-plan')!.textContent;
    await planner.due();
    expect(plan()).toBe('Not enough calls to plan from yet: 1 unit since Nov 28. The plan needs at least 2.');
    await pick(second.user, d2, 'Primary measure', 'Time to first token');
    await planner.due();
    expect(plan()).toBe("None of support.reply's calls since Nov 28 gives a time to first token yet, so there is nothing to plan from.");
    await pick(second.user, d2, 'Primary measure', 'Error rate');
    await planner.due();
    expect(plan()).toBe("Error rate is 0 on support.reply's recent calls, so there is no change to plan for.");
    expect(d2.querySelector('.exf-plan-no')).toBeNull();
  });

  it('a real plan failure shows as an error, in words', async () => {
    const slow: FixtureRoute = {
      method: 'GET', path: '/admin/v1/operations/support.reply/plan',
      reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the plan query ran past its 60-second limit; try again later' } } }),
    };
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes([slow]) });
    const drawer = await newOn(user, 'support.reply');
    await planner.due();
    const line = within(drawer).getByText(/^bobr cannot plan this/);
    expect(line.textContent).toBe('bobr cannot plan this: the plan query ran past its 60-second limit; try again later');
    expect(line.className).toBe('exf-plan-no');
  });

  it('asks the planner only what it takes', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await planner.due();
    expect(plans(calls)).toHaveLength(1);
    // A smallest change of 150% is a problem of the form, not a question for the planner: none waits to be asked.
    const mde = within(drawer).getByRole('spinbutton', { name: 'Smallest change worth seeing' });
    await user.clear(mde);
    await user.type(mde, '150');
    expect(drawer.querySelector('.exf-plan')!.textContent).toBe('Set the smallest change worth seeing to a percent from 1 to 99, and bobr says how long the test takes.');
    expect(planner.waiting()).toBe(0);
    await user.clear(mde);
    await user.type(mde, '5');
    // A measure that never decides (a percentile, read from a sample of units) is the form's problem too.
    await pick(user, drawer, 'Primary measure', 'latency_p95');
    expect(drawer.querySelector('.exf-plan')!.textContent).toBe('Pick the measure that decides, and bobr says how long the test takes.');
    expect(planner.waiting()).toBe(0);
    await planner.due();
    expect(plans(calls).filter((c) => c.query.get('mde') === '1.5' || c.query.get('metric') === 'latency_p95')).toEqual([]);
  });

  it('an outcome primary shows that it cannot be planned and the outcome window', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    expect(within(drawer).queryByLabelText('Count outcomes for')).toBeNull();
    await pick(user, drawer, 'Primary measure', 'outcome:reply');
    expect((within(drawer).getByRole('combobox', { name: 'Primary measure' }) as HTMLInputElement).value).toBe('Outcome rate of reply');
    expect(within(drawer).getByText(/^bobr can plan only on call measures such as cost, errors or latency/)).toBeTruthy();
    // Higher is better for an outcome rate.
    expect(within(drawer).getByRole('button', { name: 'Higher' }).getAttribute('aria-pressed')).toBe('true');
    const window = within(drawer).getByLabelText('Count outcomes for') as HTMLSelectElement;
    expect(window.value).toBe('604800');
    expect(window.selectedOptions[0].textContent).toBe('7 days, the default');
    await user.click(within(drawer).getByRole('radio', { name: 'Per call' }));
    expect(within(drawer).getByText('Per call, outcomes cannot count: pick another split to use outcome measures.')).toBeTruthy();
    await user.selectOptions(window, '86400');
    await user.click(within(drawer).getByRole('radio', { name: 'By unit' }));
    await review(user, drawer);
    expect(specOf(calls)).toEqual({ operation: 'support.reply', primary: { metric: 'outcome:reply' }, mde: 0.05, outcome_window_seconds: 86400 });
    // Nothing waits to be asked, and nothing was: an outcome is no question for the planner.
    expect(planner.waiting()).toBe(0);
    expect(plans(calls).some((c) => c.query.get('metric') === 'outcome:reply')).toBe(false);
  });

  it('fixed mode needs units per variant', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await user.click(within(drawer).getByRole('button', { name: 'Once, at a set size' }));
    const units = within(drawer).getByRole('spinbutton', { name: 'Units per variant' });
    expect(within(drawer).getByText('units', { selector: '.numf-u' })).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    expect(within(footerOf(drawer)).getByRole('alert').textContent).toBe('Once at a set size needs the units per variant.');
    expect(document.activeElement).toBe(units);
    expect(puts(calls)).toHaveLength(0);
    await planner.due();
    await user.click(within(drawer).getByRole('button', { name: "Use the plan's 3,100" }));
    expect((units as HTMLInputElement).value).toBe('3100');
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ mode: 'fixed', planned_units: 3100 });
    expect(linesOf(drawer)).toContain('Reads the result once, at 3,100 units per variant.');
  });

  it('a stored experiment keeps fields the form does not show', async () => {
    const spec = {
      operation: 'support.reply', control: 'default', unit: 'unit', primary: { metric: 'cost_per_call', better: 'lower' },
      guardrails: [{ metric: 'error_rate', max_worse: 0.02 }], planned_units: 900, alpha: 0.03, outcome_window_seconds: 7200,
      state: 'stopped', started_at: '2026-11-22T10:00:00Z', ended_at: '2026-11-24T10:00:00Z', end_reason: 'stopped by bo@example.com',
    } satisfies Spec;
    const { user, calls, onSaved, drawer } = await standalone(stored('reply-long', spec));
    expectFormFirst(drawer);
    // A stored value the lists lack shows as it is.
    expect(within(drawer).getByRole('button', { name: '97%' }).getAttribute('aria-pressed')).toBe('true');
    expect(within(drawer).getByText('At 97%, 3 tests in 100 find a change that is not there.')).toBeTruthy();
    await user.clear(within(drawer).getByRole('spinbutton', { name: 'Smallest change worth seeing' }));
    await user.type(within(drawer).getByRole('spinbutton', { name: 'Smallest change worth seeing' }), '10');
    await review(user, drawer);
    expect(bodyOf(puts(calls).at(-1)!)).toEqual({ spec: { ...spec, mde: 0.1 }, expected_version: 3 });
    expect(linesOf(drawer)).toEqual(['Smallest change worth seeing: not set to 10%']);
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Plan for 10%');
    await user.click(button(drawer, 'Save experiment'));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
  });

  it('a running experiment shows operation, control and split read only, and the notice', async () => {
    const spec = {
      operation: 'support.reply', control: 'default', unit: 'unit', primary: { metric: 'latency_ms' },
      guardrails: [{ metric: 'error_rate', max_worse: 0.25, relative: true }], mde: 0.1, mode: 'sequential', state: 'running',
      started_at: '2026-11-22T10:00:00Z',
    } satisfies Spec;
    const { user, calls, drawer } = await standalone(stored('reply-thinking', spec, 2));
    expect((within(drawer).getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).disabled).toBe(true);
    for (const r of within(drawer).getAllByRole('radio') as HTMLInputElement[]) expect(r.disabled, r.getAttribute('aria-label')!).toBe(true);
    expect(within(drawer).getAllByText(/It cannot change once the experiment runs\./).length).toBeGreaterThanOrEqual(3);
    // The rest still changes: a guardrail of 25% shows as 25 %.
    const num = within(drawer).getByRole('spinbutton', { name: 'Guardrail 1: worse by at most' }) as HTMLInputElement;
    expect(num.value).toBe('25');
    await user.clear(num);
    await user.type(num, '20');
    await review(user, drawer);
    expect(within(drawer).getByText(/^It keeps running while you save: no phase starts and no unit changes variant\./)).toBeTruthy();
    expect(specOf(calls)).toEqual({ ...spec, guardrails: [{ metric: 'error_rate', max_worse: 0.2, relative: true }] });
    expect(linesOf(drawer)).toEqual(['Guardrails: error rate no more than 25% worse to error rate no more than 20% worse']);
  });

  it('the review of a new experiment says it in words', async () => {
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply', 'reply-words');
    await addGuard(user, drawer, 1, 'Error rate', '0.5');
    await addGuard(user, drawer, 2, 'Latency', '10', 'rel');
    await review(user, drawer);
    expect(within(drawer).getByRole('heading', { name: 'What it creates' })).toBeTruthy();
    expect(linesOf(drawer)).toEqual([
      'Creates the experiment reply-words on support.reply, as a draft. Nothing changes for users until it starts.',
      'Compares low-thinking against default, split by unit.',
      'Decides on cost per call: lower is better. Plans for a 5% change at 95% confidence.',
      'Guardrails: error rate no more than 0.5 points worse; latency no more than 10% worse.',
      'Reads the result as it goes.',
      "If a guardrail breaks, bobr sets that variant's share to 0 and stops the test.",
    ]);
  });

  it('the review says what stops it in the words Start uses', async () => {
    // No guardrail: nothing stops it, also with Stop when a guardrail breaks on (the default).
    const { user } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply', 'reply-unguarded');
    await review(user, drawer);
    expect(linesOf(drawer).at(-1)).toBe('It has no guardrails, so nothing stops it by itself.');
    expect(linesOf(drawer).some((l) => /stops by itself/i.test(l ?? ''))).toBe(false);
    // A guardrail with stopping off: the report says so and the test goes on.
    await back(user, drawer);
    await addGuard(user, drawer, 1, 'Error rate', '0.5');
    await user.click(within(drawer).getByRole('switch', { name: 'Stop when a guardrail breaks' }));
    await review(user, drawer);
    expect(linesOf(drawer).at(-1)).toBe('If a guardrail breaks, the report says so, and the test goes on: stopping by itself is off.');
  });

  it('takes a typed score: or outcome_value: name, and higher is better for it', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    await pick(user, drawer, 'Primary measure', 'score:tone');
    expect(within(drawer).getByRole('button', { name: 'Higher' }).getAttribute('aria-pressed')).toBe('true');
    await pick(user, drawer, 'Also show', 'outcome_value:revenue');
    await user.keyboard('{Escape}');
    await review(user, drawer);
    expect(specOf(calls)).toMatchObject({ primary: { metric: 'score:tone' }, metrics: ['outcome_value:revenue'] });
  });

  it('asks the planner once, 500 ms after the last change', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes() });
    const drawer = await newOn(user, 'support.reply');
    // The form's first question waits its 500 ms: nothing is asked before them.
    expect([planner.waiting(), plans(calls).length]).toEqual([1, 0]);
    await planner.due();
    const before = plans(calls).length;
    expect(before).toBe(1);
    const mde = within(drawer).getByRole('spinbutton', { name: 'Smallest change worth seeing' });
    await user.clear(mde);
    // 1 then 10: each keystroke starts the wait again, so one question waits, and the planner hears 10 only.
    await user.type(mde, '10');
    expect([planner.waiting(), plans(calls).length]).toEqual([1, before]);
    await planner.due();
    expect(plans(calls).slice(before).map((c) => c.query.get('mde'))).toEqual(['0.1']);
    expect(planner.waiting()).toBe(0);
  });

  it('offers the metrics and saves when the outcomes cannot be read', async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/outcomes', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the outcomes are down.' } } }),
    };
    const { user, calls } = await renderSettled({ hash: '#/experiments', routes: routes([down]) });
    const drawer = await newOn(user, 'support.reply');
    await pick(user, drawer, 'Primary measure', 'Latency');
    expect((within(drawer).getByRole('combobox', { name: 'Primary measure' }) as HTMLInputElement).value).toBe('Latency');
    await review(user, drawer);
    expect(specOf(calls).primary).toEqual({ metric: 'latency_ms' });
  });

  it('Edit changes a guardrail and saves version 2', async () => {
    const { user, calls } = await renderSettled({ hash: '#/experiments/classify-small', routes: routes() });
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'experiment classify-small' });
    await within(drawer).findByRole('heading', { name: 'What decides it' });
    expect(within(drawer).getByText('Version 1', { exact: false })).toBeTruthy();
    await addGuard(user, drawer, 1, 'Latency', '200');
    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(['Guardrails: none to latency no more than 200 ms worse']);
    await user.type(within(drawer).getByLabelText('Note (optional)'), 'Guard latency');
    await user.click(button(drawer, 'Save experiment'));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'experiment classify-small' })).toBeNull());
    const real = puts(calls).at(-1)!;
    expect(bodyOf(real)).toEqual({
      spec: { operation: 'support.classify', control: 'default', primary: { metric: 'error_rate' }, metrics: ['latency_ms'], guardrails: [{ metric: 'latency_ms', max_worse: 200 }] },
      expected_version: 1,
    });
    // The page reads the experiment again, now at version 2.
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/experiments/classify-small').length).toBe(2));
    await user.click(screen.getByRole('button', { name: 'Edit' }));
    expect(await screen.findByText('Version 2', { exact: false })).toBeTruthy();
  });

  it("the demo's list keeps an edited experiment's phase and report, and filters by its new spec", async () => {
    const answer = fixtureTransport(routes());
    const ask = async (method: string, path: string, query = '', body?: unknown) => {
      const out = await answer({ method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) });
      return JSON.parse(out.body) as unknown;
    };
    const rowOf = async (name: string, query = '') =>
      ((await ask('GET', '/admin/v1/experiments', query)) as S['ExperimentList']).experiments.find((e) => e.name === name);
    const before = (await rowOf('reply-thinking'))!;
    expect(before.phase).toBeTruthy();
    const stored = (await ask('GET', '/admin/v1/objects/experiment/reply-thinking')) as ApiObject;
    const spec = { ...(stored.spec as unknown as Spec), mde: 0.2 };
    await ask('PUT', '/admin/v1/objects/experiment/reply-thinking', '', { spec, expected_version: stored.version });
    const after = (await rowOf('reply-thinking'))!;
    expect(after).toEqual({ ...before, version: stored.version + 1, spec });
    expect(await rowOf('reply-thinking', 'state=running')).toBeTruthy();
    expect(await rowOf('reply-thinking', 'state=draft')).toBeUndefined();
  });
});

describe("an experiment's place while it is read", () => {
  it("is the editor's own sheet: the same title, width and class before and after the experiment is read", async () => {
    let fail = true;
    const stored = { kind: 'experiment', name: 'tone-test', version: 3, spec: { operation: 'support.reply', primary: { metric: 'cost_per_call' }, mde: 0.05 } };
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/experiment/tone-test',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is out of reach' } } } : { body: stored }),
    };
    setTransport(fixtureTransport([flaky, ...routes(), ...baseFixtures()]));
    const user = userEvent.setup();
    render(<SessionProvider><EditExperiment name="tone-test" onClose={() => undefined} onSaved={() => undefined} /></SessionProvider>);
    // shape is what a person sees of the sheet's frame: its title as drawn (ids aside), and its class.
    const shape = (d: HTMLElement) => ({ title: d.querySelector('h2.sht-t')?.innerHTML.replace(/ id="[^"]*"/g, ''), className: d.className });
    const waiting = await screen.findByRole('dialog', { name: 'experiment tone-test' });
    await within(waiting).findByText(/the store is out of reach/);
    const before = shape(waiting);
    expect(waiting.querySelector("h2.sht-t")?.textContent).toBe("experiment tone-test");
    expect(before.className.split(' ')).toEqual(expect.arrayContaining(['sht', 'wide', 'oe', 'oe-sheet']));
    fail = false;
    await user.click(within(waiting).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('combobox', { name: 'Operation' }, SLOW);
    expect(shape(await screen.findByRole('dialog', { name: 'experiment tone-test' }))).toEqual(before);
    cleanup();
  });
});
