// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { useState } from 'react';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent, { type UserEvent } from '@testing-library/user-event';
import { setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import type { SuiteSpec } from './evals';
import { GateSection, GuardSection, LiveSection, PassingSection } from './SuiteBar';
import { gateWords, guardWords, liveWords, passingWords } from './suiteBar';

const SETTINGS = '/admin/v1/objects/settings/project';
const prompt = (name: string) => ({ project: 'demo', kind: 'prompt', name, version: 1, spec: { type: 'text', text: 'Hello.' } });
const PROMPTS: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/prompt', reply: () => ({ body: [prompt('support/reply-system'), prompt('support/tone')] }),
};
const BASE: SuiteSpec = { operation: 'support.reply', dataset: 'support-gold', scorers: [{ name: 'format', type: 'regex', pattern: '^GOOD' }] };

function Sections({ initial, onSet }: { initial: SuiteSpec; onSet(s: SuiteSpec): void }) {
  const [spec, setSpec] = useState(initial);
  const set = (s: SuiteSpec) => {
    onSet(s);
    setSpec(s);
  };
  return (
    <>
      <PassingSection spec={spec} set={set} stored={initial} />
      <GateSection spec={spec} set={set} stored={initial} />
      <GuardSection spec={spec} set={set} stored={initial} />
      <LiveSection spec={spec} set={set} stored={initial} />
    </>
  );
}

// show draws the three sections on a stored suite, with the project's settings spec (absent: no settings
// route), and keeps the spec they last wrote.
function show(over: Partial<SuiteSpec> = {}, settings?: object) {
  const routes: FixtureRoute[] = settings === undefined ? [] : [{
    method: 'GET', path: SETTINGS, reply: () => ({ body: { project: 'demo', kind: 'settings', name: 'project', version: 2, spec: settings } }),
  }];
  setTransport(fixtureTransport([...routes, PROMPTS]));
  let last: SuiteSpec = { ...BASE, ...over };
  render(<Sections initial={last} onSet={(s) => (last = s)} />);
  return { user: userEvent.setup(), spec: () => last };
}

const section = (name: string) => screen.getByRole('heading', { name }).closest('section') as HTMLElement;
const num = (in_: HTMLElement, label: string | RegExp) => within(in_).getByRole('spinbutton', { name: label }) as HTMLInputElement;
const bar = (s: HTMLElement) => [...s.querySelectorAll('.sb-bar p')].map((p) => p.textContent);

async function retype(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  if (text) await user.type(input, text);
}

describe('Passing', () => {
  it('writes each field and removes it when emptied', async () => {
    const { user, spec } = show({}, {});
    const s = section('Passing');
    expect(within(s).getByText("A case's score is the weighted average of the checks that ran. This is where it counts as passed.")).toBeTruthy();
    await retype(user, num(s, 'A case passes at a score of'), '0.7');
    await retype(user, num(s, 'Spend cap for one run'), '25');
    expect(spec()).toEqual({ ...BASE, item_pass: 0.7, cap_usd: 25 });

    await retype(user, num(s, 'A case passes at a score of'), '');
    await retype(user, num(s, 'Spend cap for one run'), '');
    expect(spec()).toEqual(BASE);
  });

  it('shows the defaults as placeholders and hints', () => {
    show({}, {});
    const s = section('Passing');
    expect(num(s, 'A case passes at a score of').placeholder).toBe('0.5');
    expect(within(s).getByText('0.5 when left alone.')).toBeTruthy();
  });

  it("says the project's run cap, and $5 when it sets none", async () => {
    show({}, { tests: { run_cap_usd: 25 } });
    const s = section('Passing');
    expect(await within(s).findByText("A run stops when it has spent this. Empty: the project's $25.00.")).toBeTruthy();
    expect(num(s, 'Spend cap for one run').placeholder).toBe('25');
  });

  it.each([{}, { tests: {} }, { tests: { run_cap_usd: 0 } }, { tests: { run_cap_usd: -1 } }])('reads the cap as $5 from %j', async (settings) => {
    show({}, settings);
    const s = section('Passing');
    expect(await within(s).findByText("A run stops when it has spent this. Empty: the project's $5.00.")).toBeTruthy();
    expect(num(s, 'Spend cap for one run').placeholder).toBe('5');
  });

  it('marks a value outside its range', async () => {
    const { user } = show({}, {});
    const s = section('Passing');
    await retype(user, num(s, 'A case passes at a score of'), '2');
    expect(num(s, 'A case passes at a score of').getAttribute('aria-invalid')).toBe('true');
    // bobr reads a 0 as the default, so 0 is marked: empty is how to ask for the default.
    await retype(user, num(s, 'A case passes at a score of'), '0');
    expect(num(s, 'A case passes at a score of').getAttribute('aria-invalid')).toBe('true');
    await retype(user, num(s, 'Spend cap for one run'), '0');
    expect(num(s, 'Spend cap for one run').getAttribute('aria-invalid')).toBe('true');
    const g = section('Gate');
    for (const label of ['Fewest scored cases', 'Cost per case', 'Latency']) {
      await retype(user, num(g, label), '0');
      expect(num(g, label).getAttribute('aria-invalid')).toBe('true');
    }
    // A 0 here is a real limit: no drop, no failed call.
    for (const label of ['Largest drop allowed', 'Lowest score', 'Failed calls']) {
      await retype(user, num(g, label), '0');
      expect(num(g, label).getAttribute('aria-invalid')).toBeNull();
    }
  });
});

describe('Gate', () => {
  it('writes each limit, and an empty field removes it', async () => {
    const { user, spec } = show();
    const g = section('Gate');
    await retype(user, num(g, 'Largest drop allowed'), '0.02');
    await retype(user, num(g, 'Lowest score'), '0.8');
    await retype(user, num(g, 'Fewest scored cases'), '30');
    await retype(user, num(g, 'Cost per case'), '0.012');
    await retype(user, num(g, 'Latency'), '2500');
    expect(spec().gate).toEqual({ max_drop: 0.02, min: 0.8, min_n: 30, max_cost_usd: 0.012, max_latency_ms: 2500 });
    expect(num(g, 'Lowest score').placeholder).toBe('None');
    expect(num(g, 'Fewest scored cases').placeholder).toBe('20');
    expect(num(g, 'Cost per case').placeholder).toBe('No limit');
    expect(num(g, 'Latency').placeholder).toBe('No limit');
    expect(within(g).getByText("Fails when the candidate's slowest 5% of answers (p95) take longer than this.")).toBeTruthy();

    await retype(user, num(g, 'Lowest score'), '');
    await retype(user, num(g, 'Latency'), '');
    expect(spec().gate).toEqual({ max_drop: 0.02, min_n: 30, max_cost_usd: 0.012 });
  });

  it('turns the error shares into percent and back', async () => {
    const { user, spec } = show({ gate: { max_errors: 0.05, max_grader_errors: 0.2 } });
    const g = section('Gate');
    expect(num(g, 'Failed calls').value).toBe('5');
    expect(num(g, 'Checks that could not score').value).toBe('20');
    expect(num(g, 'Failed calls').placeholder).toBe('10');
    expect(num(g, 'Checks that could not score').placeholder).toBe('10');
    await retype(user, num(g, 'Failed calls'), '10');
    await retype(user, num(g, 'Checks that could not score'), '7');
    expect(spec().gate).toEqual({ max_errors: 0.1, max_grader_errors: 0.07 });
    expect(num(g, 'Checks that could not score').value).toBe('7');
  });

  it('removes the gate when its last field empties, and keeps the fields of What it tests', async () => {
    const { user, spec } = show({ gate: { split: 'dev', max_drop: 0.02 } });
    const g = section('Gate');
    await retype(user, num(g, 'Largest drop allowed'), '');
    expect(spec().gate).toEqual({ split: 'dev' });

    const kept = show({ gate: { max_drop: 0.02, sample: 50, seed: 7 } });
    const g2 = screen.getAllByRole('heading', { name: 'Gate' })[1].closest('section') as HTMLElement;
    await retype(kept.user, num(g2, 'Largest drop allowed'), '0.05');
    expect(kept.spec().gate).toEqual({ max_drop: 0.05, sample: 50, seed: 7 });
    await retype(kept.user, num(g2, 'Largest drop allowed'), '');
    expect(kept.spec().gate).toEqual({ sample: 50, seed: 7 });
  });

  it('drops an empty gate', async () => {
    const { user, spec } = show({ gate: { min_n: 30 } });
    await retype(user, num(section('Gate'), 'Fewest scored cases'), '');
    expect(spec()).toEqual(BASE);
    expect('gate' in spec()).toBe(false);
  });
});

describe('What it guards', () => {
  it('marks the main suite, and writes false only when the stored suite said so', async () => {
    const { user, spec } = show();
    const s = section('What it guards');
    const main = within(s).getByRole('switch', { name: 'Main suite of the operation' });
    expect(main.getAttribute('aria-checked')).toBe('false');
    expect(within(s).getByText('Where bobr uses this suite by itself, besides the runs you start.')).toBeTruthy();
    // An A/B raise needs the main suite to pass only where the operation's eval gate is required, so the hint says so.
    expect(within(s).getByText(
      "bobr runs it after the catalog moves the operation to a new model, and reports. Before a variant gets more traffic, it must pass when the operation's eval gate is required.",
    )).toBeTruthy();
    await user.click(main);
    expect(spec()).toEqual({ ...BASE, default: true });
    await user.click(main);
    expect(spec()).toEqual(BASE);

    const stored = show({ default: false });
    const main2 = within(screen.getAllByRole('heading', { name: 'What it guards' })[1].closest('section') as HTMLElement)
      .getByRole('switch', { name: 'Main suite of the operation' });
    await stored.user.click(main2);
    await stored.user.click(main2);
    expect(stored.spec()).toEqual({ ...BASE, default: false });
  });

  it('picks the prompts it guards from the prompts', async () => {
    const { user, spec } = show({ promotes: ['support/reply-system'] });
    const s = section('What it guards');
    expect(within(s).getByText(
      /A protected label of these prompts, such as production, moves to a new version only when this suite's newest run on that version passed its gate/,
    )).toBeTruthy();
    const box = within(s).getByRole('combobox', { name: 'Prompts it guards' });
    await user.click(box);
    expect(await screen.findByRole('option', { name: /support\/tone/ })).toBeTruthy();
    await user.type(box, 'support/tone');
    await user.keyboard('{Enter}');
    expect(spec().promotes).toEqual(['support/reply-system', 'support/tone']);
    await user.click(within(s).getByRole('button', { name: 'Remove support/reply-system' }));
    await user.click(within(s).getByRole('button', { name: 'Remove support/tone' }));
    expect(spec()).toEqual(BASE);
  });

  it('writes the quality floor on the 0 to 1 score, and empty for none', async () => {
    const { user, spec } = show();
    const s = section('What it guards');
    const floor = num(s, 'Quality floor');
    expect(floor.placeholder).toBe('None');
    expect(within(s).getByText('of 1')).toBeTruthy();
    expect(within(s).getByText(
      /A budget moves the operation's calls to a cheaper model only when that model's newest run of this suite is sure to score at least this/,
    )).toBeTruthy();
    await retype(user, floor, '0.8');
    expect(spec()).toEqual({ ...BASE, floor: 0.8 });
    // 0 is no floor to bobr: marked, and empty asks for none.
    await retype(user, floor, '0');
    expect(floor.getAttribute('aria-invalid')).toBe('true');
    await retype(user, floor, '1.5');
    expect(floor.getAttribute('aria-invalid')).toBe('true');
    await retype(user, floor, '');
    expect(spec()).toEqual(BASE);
  });
});

describe('Scoring live traffic', () => {
  it('adds online at 5% every hour, and removes it', async () => {
    const { user, spec } = show();
    const live = section('Scoring live traffic');
    const sw = within(live).getByRole('switch', { name: 'Score live traffic' });
    expect(sw.getAttribute('aria-checked')).toBe('false');
    expect(within(live).queryByRole('spinbutton', { name: 'Share of calls' })).toBeNull();
    await user.click(sw);
    expect(spec().online).toEqual({ share: 0.05, every: '1h' });
    expect(num(live, 'Share of calls').value).toBe('5');
    expect((within(live).getByRole('combobox', { name: 'How often' }) as HTMLSelectElement).value).toBe('1h');
    await user.click(sw);
    expect('online' in spec()).toBe(false);
  });

  it('writes the share, how often and labels a day', async () => {
    const { user, spec } = show({ online: { share: 0.05, every: '1h' } });
    const live = section('Scoring live traffic');
    expect(within(live).getByRole('switch', { name: 'Score live traffic' }).getAttribute('aria-checked')).toBe('true');
    await retype(user, num(live, 'Share of calls'), '10');
    await user.selectOptions(within(live).getByRole('combobox', { name: 'How often' }), 'Every 15 minutes');
    await retype(user, num(live, 'Send to people to label'), '20');
    expect(spec().online).toEqual({ share: 0.1, every: '15m', label_per_day: 20 });
    await retype(user, num(live, 'Send to people to label'), '');
    expect(spec().online).toEqual({ share: 0.1, every: '15m' });
    // A share of 0 is no share: marked.
    await retype(user, num(live, 'Share of calls'), '0');
    expect(num(live, 'Share of calls').getAttribute('aria-invalid')).toBe('true');
  });

  it('turned off and on again, keeps what it had', async () => {
    const { user, spec } = show({ online: { share: 0.2, every: '6h', label_per_day: 5 } });
    const sw = within(section('Scoring live traffic')).getByRole('switch', { name: 'Score live traffic' });
    await user.click(sw);
    expect(spec().online).toBeUndefined();
    await user.click(sw);
    expect(spec().online).toEqual({ share: 0.2, every: '6h', label_per_day: 5 });
  });

  it('shows a stored period that is not in the list in words', () => {
    show({ online: { share: 0.05, every: '90m' } });
    const every = within(section('Scoring live traffic')).getByRole('combobox', { name: 'How often' }) as HTMLSelectElement;
    expect(every.value).toBe('90m');
    expect(every.selectedOptions[0].textContent).toBe('Every 90m');
    expect([...every.options].map((o) => o.textContent)).toEqual([
      'Every 5 minutes', 'Every 15 minutes', 'Every hour', 'Every 6 hours', 'Every day', 'Every 90m',
    ]);
  });

  it('asks how long to wait for a trace only on a trace or session suite', async () => {
    show({ online: { share: 0.05, every: '1h' } });
    expect(within(section('Scoring live traffic')).queryByRole('combobox', { name: 'Wait for a trace to finish' })).toBeNull();

    const trace = show({ subject: 'trace', operation: undefined, dataset: undefined, online: { share: 0.05, every: '1h' } });
    const live = screen.getAllByRole('heading', { name: 'Scoring live traffic' })[1].closest('section') as HTMLElement;
    const settle = within(live).getByRole('combobox', { name: 'Wait for a trace to finish' }) as HTMLSelectElement;
    expect(settle.selectedOptions[0].textContent).toBe('Default (2 minutes for a trace, 10 for a session)');
    expect(within(live).getByText('A trace with no new step for this long counts as done.')).toBeTruthy();
    await trace.user.selectOptions(settle, '1 minute');
    expect(trace.spec().online).toEqual({ share: 0.05, every: '1h', settle: '1m' });
    await trace.user.selectOptions(settle, 'Default (2 minutes for a trace, 10 for a session)');
    expect(trace.spec().online).toEqual({ share: 0.05, every: '1h' });
  });

  it('shows no cost estimate', async () => {
    const { user } = show();
    const live = section('Scoring live traffic');
    await user.click(within(live).getByRole('switch', { name: 'Score live traffic' }));
    await waitFor(() => expect(within(live).getByText('A pass with no new calls starts no run.')).toBeTruthy());
    expect(live.textContent).not.toMatch(/\$|a day,|calls a day/);
  });
});

// suiteOf is BASE with over: a name of its own, as show() hands its tests a spec() of theirs.
const suiteOf = (over: Partial<SuiteSpec> = {}): SuiteSpec => ({ ...BASE, ...over });
const JUDGED: SuiteSpec['scorers'] = [...BASE.scorers, { name: 'helpful', type: 'judge', judge: 'helpful' }];
const FULL_GATE = { max_drop: 0.02, min: 0.6, min_n: 30, max_errors: 0.05, max_grader_errors: 0.2, max_cost_usd: 0.002, max_latency_ms: 3000 };

describe('the bar in words', () => {
  it('says where a case passes and what stops a run', () => {
    expect(passingWords(suiteOf(), 5)).toEqual([
      'A case passes when its score is at least 0.5.',
      'Each check passes at the same mark: a required check that fails ends the case at 0, and one that is enough by itself ends it at 1 when it passes.',
      "A run stops once it has spent the project's cap, $5.00, unless it is started with a cap of its own.",
    ]);
    const own = passingWords(suiteOf({ item_pass: 0.7, cap_usd: 12 }), 5);
    expect(own[0]).toBe('A case passes when its score is at least 0.7.');
    expect(own[2]).toBe('A run stops once it has spent $12.00, unless it is started with a cap of its own.');
    expect(passingWords(suiteOf())[2]).toBe("A run stops once it has spent the project's cap, unless it is started with a cap of its own.");
  });

  it('says the gate on the defaults', () => {
    expect(gateWords(suiteOf())).toEqual([
      "A candidate passes when bobr is sure its score is not below the baseline's, and fails when bobr is sure it is below. With no drop allowed, a candidate that scores the same as its baseline passes only when it scores the same on every case: set Largest drop allowed to a small number, such as 0.02, to let it pass.",
      "When bobr is not sure either way, the answer is undecided, and so it is when fewer than 20 cases are scored on both sides or more than 10% of either side's calls fail.",
      "More than 10% of either side's cases that a check could not score also makes it undecided.",
    ]);
  });

  it('says the gate from its numbers, and when a judge check counts', () => {
    expect(gateWords(suiteOf({ scorers: JUDGED, gate: FULL_GATE }))).toEqual([
      "A candidate passes when bobr is sure its score is at most 0.02 below the baseline's, and fails when bobr is sure it is more than 0.02 below.",
      'It also needs its own score: it fails when bobr is sure that is below 0.6, and passes only when bobr is sure it is at least 0.6.',
      "It fails when one answer of the candidate costs more than $0.002 to make (judges not counted), or when the candidate's slowest 5% of answers take longer than 3.0\u00a0s.",
      "When bobr is not sure either way, the answer is undecided, and so it is when fewer than 30 cases are scored on both sides or more than 5% of either side's calls fail.",
      "While each judge check's judge counts in the gate, more than 20% of either side's cases that a check could not score also makes it undecided. Until then the gate decides on the code checks alone.",
    ]);
    expect(gateWords(suiteOf({ gate: { max_latency_ms: 800 } }))[1]).toBe("It fails when the candidate's slowest 5% of answers take longer than 800\u00a0ms.");
  });

  it('says a cost limit per answer as it was set, not rounded to the cent', () => {
    expect(gateWords(suiteOf({ gate: { max_cost_usd: 0.012 } }))[1]).toBe('It fails when one answer of the candidate costs more than $0.012 to make (judges not counted).');
  });

  it('says where bobr uses the suite by itself', () => {
    expect(guardWords(suiteOf())).toEqual(['bobr uses this suite only in the runs you start.']);
    expect(guardWords(suiteOf({ default: true, promotes: ['support/reply-system', 'support/tone'], floor: 0.7 }))).toEqual([
      'After the catalog moves `support.reply` to a newer model of its family, bobr runs this suite on the old and the new model and reports what it found. It never blocks the move.',
      "Before a variant of `support.reply` gets more traffic, this suite's gate must pass when the operation's eval gate is required; when it is advisory, the answer only shows.",
      "A protected label of `support/reply-system` and `support/tone`, such as production, moves to a new version only when this suite's newest run on that version passed its gate. The eval gate of the operations that use them says whether a failure blocks the move or only shows.",
      "A budget moves calls of `support.reply` to a cheaper model only when that model's newest run of this suite, on the gate's cases, is sure to score at least 0.7.",
    ]);
    expect(guardWords(suiteOf({ promotes: ['support/tone'] }))[0]).toMatch(/that use it says whether/);
  });

  it('says what live scoring does, and where its labels go', () => {
    expect(liveWords(suiteOf())).toEqual(['Off: only the runs you start score this suite.']);
    expect(liveWords(suiteOf({ online: { share: 0.05, every: '1h' } }))).toEqual(['Scores 5% of live calls every hour.']);
    expect(liveWords(suiteOf({ scorers: JUDGED, online: { share: 0.05, every: '1h', label_per_day: 5 } }))).toEqual([
      'Scores 5% of live calls every hour.',
      'Sends up to 5 of them a day to people to label, for the rubric of each judge check.',
    ]);
    expect(liveWords(suiteOf({ online: { share: 0.05, every: '1h', label_per_day: 5 } }))[1])
      .toBe('Sends none to people to label: labels go to the rubric of a judge check, and this suite has no judge check.');
    expect(liveWords({ subject: 'trace', scorers: [], online: { share: 1, every: '90m' } })).toEqual(['Scores 100% of live agent traces every 90m.']);
  });
});

describe('the bar in each section', () => {
  it('comes first in each section and follows the numbers', async () => {
    const { user } = show({}, { tests: { run_cap_usd: 25 } });
    const p = section('Passing');
    expect(p.querySelector('.fsec-body')?.firstElementChild?.className).toBe('sb-bar');
    await waitFor(() => expect(bar(p)[2]).toBe("A run stops once it has spent the project's cap, $25.00, unless it is started with a cap of its own."));
    await retype(user, num(p, 'A case passes at a score of'), '0.7');
    expect(bar(p)[0]).toBe('A case passes when its score is at least 0.7.');

    const g = section('Gate');
    expect(bar(g)[0]).toBe("A candidate passes when bobr is sure its score is not below the baseline's, and fails when bobr is sure it is below. With no drop allowed, a candidate that scores the same as its baseline passes only when it scores the same on every case: set Largest drop allowed to a small number, such as 0.02, to let it pass.");
    await retype(user, num(g, 'Largest drop allowed'), '0.02');
    expect(bar(g)[0]).toBe("A candidate passes when bobr is sure its score is at most 0.02 below the baseline's, and fails when bobr is sure it is more than 0.02 below.");

    const guard = section('What it guards');
    expect(bar(guard)).toEqual(['bobr uses this suite only in the runs you start.']);
    await user.click(within(guard).getByRole('switch', { name: 'Main suite of the operation' }));
    // ChangeLine draws the name in mono, so the text has no backticks.
    expect(bar(guard)[0]).toMatch(/^After the catalog moves support\.reply to a newer model of its family/);
    expect([guard.querySelector('.sb-bar .nm')?.textContent, guard.querySelector('.sb-bar .mono')]).toEqual(['support.reply', null]);

    const live = section('Scoring live traffic');
    expect(bar(live)).toEqual(['Off: only the runs you start score this suite.']);
    await user.click(within(live).getByRole('switch', { name: 'Score live traffic' }));
    expect(bar(live)).toEqual(['Scores 5% of live calls every hour.']);
  });

  it("loads a stored gate into its fields and its sentences", () => {
    show({ gate: FULL_GATE });
    const g = section('Gate');
    expect(num(g, 'Largest drop allowed').value).toBe('0.02');
    expect(num(g, 'Lowest score').value).toBe('0.6');
    expect(num(g, 'Fewest scored cases').value).toBe('30');
    expect(num(g, 'Failed calls').value).toBe('5');
    expect(num(g, 'Checks that could not score').value).toBe('20');
    expect(num(g, 'Cost per case').value).toBe('0.002');
    expect(num(g, 'Latency').value).toBe('3000');
    expect(bar(g)).toEqual(gateWords(suiteOf({ gate: FULL_GATE })));
  });

  it('shows none of the fields What it tests holds', () => {
    show({}, {});
    for (const label of ['Runs each case', 'Only some cases', 'Seed']) expect(screen.queryByRole('spinbutton', { name: label })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Cases the gate counts' })).toBeNull();
  });
});

describe('the gate bar on a suite with no code check', () => {
  it('says a suite of judge checks alone answers undecided until its judges count', () => {
    const judgeOnly = suiteOf({ scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }] });
    expect(gateWords(judgeOnly).at(-1)).toBe(
      "While each judge check's judge counts in the gate, more than 10% of either side's cases that a check could not score also makes it undecided. Until then the gate answers undecided: this suite has no code check to decide on.",
    );
    // A pairwise check is no code check either.
    const withPairwise = suiteOf({ scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }, { name: 'prefer', type: 'pairwise', judge: 'helpful-pair' }] });
    expect(gateWords(withPairwise).at(-1)).toMatch(/Until then the gate answers undecided: this suite has no code check to decide on\.$/);
  });
});

describe('the bar follows each field', () => {
  it('follows the share, how often and the labels in the live bar', async () => {
    const { user } = show({ scorers: JUDGED, online: { share: 0.05, every: '1h' } });
    const live = section('Scoring live traffic');
    await retype(user, num(live, 'Share of calls'), '20');
    await user.selectOptions(within(live).getByRole('combobox', { name: 'How often' }), 'Every 15 minutes');
    expect(bar(live)).toEqual(['Scores 20% of live calls every 15 minutes.']);
    await retype(user, num(live, 'Send to people to label'), '3');
    expect(bar(live)).toEqual(['Scores 20% of live calls every 15 minutes.', 'Sends up to 3 of them a day to people to label, for the rubric of each judge check.']);
    await retype(user, num(live, 'Send to people to label'), '');
    expect(bar(live)).toEqual(['Scores 20% of live calls every 15 minutes.']);
  });

  it('removes an error share when its field empties, and the bar goes back to the default', async () => {
    const { user, spec } = show({ gate: { max_drop: 0.02, max_errors: 0.05, max_grader_errors: 0.2 } });
    const g = section('Gate');
    await retype(user, num(g, 'Failed calls'), '');
    await retype(user, num(g, 'Checks that could not score'), '');
    expect(spec().gate).toEqual({ max_drop: 0.02 });
    expect(bar(g).at(-2)).toMatch(/more than 10% of either side's calls fail\.$/);
    expect(bar(g).at(-1)).toBe("More than 10% of either side's cases that a check could not score also makes it undecided.");
  });
});

describe('What it guards beside live scoring', () => {
  it('does not say only the runs you start while live scoring is on', async () => {
    expect(guardWords(suiteOf({ online: { share: 0.05, every: '1h' } }))).toEqual(['Besides scoring live traffic, bobr uses this suite only in the runs you start.']);
    // Somewhere bobr guards with the suite is said as before, live scoring or not.
    expect(guardWords(suiteOf({ floor: 0.7, online: { share: 0.05, every: '1h' } }))).toEqual(guardWords(suiteOf({ floor: 0.7 })));

    const { user } = show();
    const guard = section('What it guards');
    await user.click(within(section('Scoring live traffic')).getByRole('switch', { name: 'Score live traffic' }));
    expect(bar(guard)).toEqual(['Besides scoring live traffic, bobr uses this suite only in the runs you start.']);
  });
});
