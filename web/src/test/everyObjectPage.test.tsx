// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The empty-state guard over the pages of one object, as everyEmptyList.test.tsx is over the lists the tabs open. It
// draws the whole app on the demo's fixtures with ?fixture=empty, where an object still answers by its address and
// every list beside it is empty, opens a page of each kind and each tab of that page (OBJECTS), and reads every empty
// state on it: a title, a sentence, and the next step, a button or a quiet link. One that only time fills has no step
// a person can take: it has a line in TIME_FILLED that says why, and its sentence says when a line will show.
//
// A plain sentence does not stand in for one: a card, a section or a chart whose whole body is one sentence that
// starts "No ", "None " or "Nothing " ("No overrides.") fails. A value beside its label ("No limits") and a line among a
// card's other facts are not lists, and neither is a line of FACT_LINES, which says why.
//
// A new kind of page adds its address to OBJECTS. A tab of such a page that is missing there fails a test of its own.
import { describe, expect, it } from 'vitest';
import type { FixtureRoute } from '../fixtures/transport';
import { renderSettled } from './render';

// The demo's fixtures, in the order `pnpm demo` loads them (src/fixtures/install.ts).
const DEMO: FixtureRoute[] = Object.values(import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true }))
  .flatMap((m) => m.fixtures ?? []);

export const OBJECTS = [
  '#/operations/support.reply', '#/operations/support.reply/route', '#/operations/support.reply/changes',
  '#/models/large-1', '#/vendors/fake-a', '#/families/swift', '#/catalog/acme/swift-4',
  '#/agents/support-bot', '#/agents/support-bot/traces', '#/agents/support-bot/access', '#/tenants/tenant-7',
  '#/budget/quota.caller.pr-reviewer', '#/budget/tenant-cap', '#/budget/fake-a-monthly',
  '#/alerts/support-errors', '#/alerts/nightly-traffic',
  '#/prompts/support%2Freply-system', '#/prompts/support%2Freply-system?tab=diff', '#/prompts/support%2Freply-system?tab=labels', '#/prompts/support%2Freply-system?tab=bindings',
  '#/prompts/support%2Ftone', '#/prompts/support%2Ftone?tab=diff', '#/prompts/support%2Ftone?tab=labels', '#/prompts/support%2Ftone?tab=bindings',
  '#/prompt-variables/customer_name', '#/prompt-variables/not_there',
  '#/datasets/support-gold', '#/evals/runs/run-q3', '#/evals/runs/run-q3?case=c99', '#/labels/helpful',
  '#/judges/helpful', '#/judges/helpful-pair',
  '#/experiments/reply-thinking', '#/experiments/reply-thinking/history', '#/experiments/classify-small', '#/experiments/classify-small/history',
  '#/batch/019ab7c4-1f00-7a3c-9d41-6e2b8c0f5a17',
  '#/cache/support.reply', '#/prompt-cache/support.reply/a/fake-a',
  '#/traces/sessions/sess-42', '#/traces/users/user-7',
];

// TIME_FILLED is title -> why its empty state has no next step.
export const TIME_FILLED: Record<string, string> = {
  'No state changes yet': "an alert's log: bobr writes a line when the alert starts or stops firing, and nothing a person presses does",
  'No buckets yet': "a budget's buckets: a call the budget counts makes one, and no button of the page makes a call",
  'No calls in the last 30 days': "a tenant's spend: a call that names the tenant makes it, and no button of the page makes a call",
  'No candidates': "an eval run's sides: the run was started without one, and a run is not edited once it is started",
  'No checks': "an eval run's checks: a run with no suite stays as it is, and nothing a person presses on the run adds a check",
  'No results yet': "an eval run's cases: the run scores them, and no button of the page scores one",
  'No metrics in this report': "an experiment's metrics: bobr computes them from the phase's calls, and no button of the page makes a call",
  'No chunks yet': "a batch job's timeline: the job makes a chunk as it sends rows, and no button of the page sends one",
  'No plan yet': "a cached operation's plan history: bobr's planner writes a plan, and nothing a person presses does",
};

// FACT_LINES is a sentence that fills a card or a section alone -> why it is no empty list.
export const FACT_LINES: [line: RegExp, why: string][] = [
  [/^Nothing uses this [a-z ]+\.$/, "Used by: the answer to which objects name this one, and nothing on this object's page adds one"],
  [/^No fit yet: replicas count as 1$/, "a cached operation's vendor fit: the value bobr counts with until it has measured one"],
  [/^No misses in its last 100 calls$/, "a cached operation's misses: a check's answer, and the good one"],
  [/^No call bypassed the cache in this range\.$/, "a cached operation's bypass reasons: a count's answer, and the good one"],
];

// One sentence that starts as a bare empty line does: "No overrides.", "No results yet.", "Nothing here",
// "None of this project's models is this identity.".
const BARE_LINE = /^(No|None|Nothing)\s[^.]*\.?$/;
// What heads a card, a section or a chart, beside its body.
const HEADING = 'h1, h2, h3, h4, h5, h6, .card-h, .cc-h, .fsec-h';

const text = (el: Element | null | undefined): string => (el?.textContent ?? '').trim();

// bareLines are the sentences that stand alone where a list or a card's body would be. The page's header holds no
// list (a status word there is the object's). facts collects the FACT_LINES it met.
function bareLines(facts: Set<RegExp>): string[] {
  const found: string[] = [];
  for (const el of document.querySelectorAll('main *, [role="dialog"] *')) {
    const line = text(el);
    if (!BARE_LINE.test(line) || el.closest('.empty, header') || [...el.children].some((c) => text(c) === line)) continue;
    // The box the sentence fills alone, and what stands beside that box under the same heading.
    let box = el;
    while (box.parentElement && text(box.parentElement) === line) box = box.parentElement;
    if ([...(box.parentElement?.children ?? [])].some((c) => c !== box && !c.matches(HEADING) && text(c))) continue;
    const fact = FACT_LINES.find(([re]) => re.test(line));
    if (fact) facts.add(fact[0]);
    else found.push(`a plain line says "${line}"`);
  }
  return found;
}

// problems is what the page's empty lists do wrong, one line each. seen collects the TIME_FILLED it met, facts the
// FACT_LINES.
function problems(seen: Set<string>, facts: Set<RegExp>): string[] {
  const main = document.querySelector('main');
  if (!main) return ['the page drew no main'];
  const found = bareLines(facts);
  for (const empty of document.querySelectorAll('main .empty, [role="dialog"] .empty')) {
    const title = text(empty.querySelector('.empty-t'));
    const name = `the empty state "${title}"`;
    if (!text(empty.querySelector('.empty-b'))) found.push(`${name} has no sentence`);
    if (title in TIME_FILLED) seen.add(title);
    else if (!empty.querySelector('.empty-a a[href], .empty-a button')) found.push(`${name} has no next step`);
  }
  return found;
}

// The object's own tabs: links to its own page (#/kind/name), not the section's tabs above it.
const pageOf = (address: string) => address.split('?')[0].split('/').slice(0, 3).join('/');
const tabLinks = (address: string): string[] => [...document.querySelectorAll('main .tabs a[href^="#/"]')]
  .map((a) => a.getAttribute('href')!).filter((to) => pageOf(to) === pageOf(address));

// answered is the demo with the answer of one read changed: a page the emptied demo has no address for (a list empties
// the object with it), drawn with the one list on it empty.
function answered(path: string, change: (body: Record<string, unknown>) => Record<string, unknown>): FixtureRoute[] {
  const route = DEMO.find((r) => r.method === 'GET' && (typeof r.path === 'string' ? r.path === path : r.path.test(path)))!;
  return [{ method: 'GET', path, reply: async (req) => ({ body: change((await route.reply(req, typeof route.path === 'string' ? null : path.match(route.path))).body as Record<string, unknown>) }) }, ...DEMO];
}

// LOGS are those pages: address -> the read that answers with no line.
const LOGS: [address: string, routes: () => FixtureRoute[]][] = [
  ['#/operations/support.reply', () => [{ method: 'GET', path: '/admin/v1/objects/override', reply: () => ({ body: [] }) }, ...DEMO]],
  ['#/alerts/support-errors', () => answered('/admin/v1/alerts/support-errors/events', () => ({ events: [] }))],
  ['#/budget/tenant-cap', () => answered('/admin/v1/budgets/tenant-cap', (b) => ({ ...b, buckets: [], bucket_counts: {}, next_cursor: undefined }))],
  ['#/budget/fake-a-monthly', () => answered('/admin/v1/budget-alerts', () => ({ alerts: [], next_before: 0 }))],
];

describe('every empty list inside the page of an object', () => {
  const seen = new Set<string>();
  const facts = new Set<RegExp>();
  const tabs = new Set<string>();

  it.each(OBJECTS)('%s says what is missing and offers the next step', async (address) => {
    await renderSettled({ routes: DEMO, hash: address, search: '?fixture=empty' });
    for (const to of tabLinks(address)) tabs.add(to);
    expect(problems(seen, facts), `${address}, emptied (?fixture=empty${address})`).toEqual([]);
  });

  it.each(LOGS)('%s says so of a list that is empty on a page that is not', async (address, routes) => {
    await renderSettled({ routes: routes(), hash: address });
    expect(problems(seen, facts), address).toEqual([]);
    expect(document.querySelector('main .empty, [role="dialog"] .empty'), `${address} draws an empty state`).toBeTruthy();
  });

  it('opens every tab of the pages it opens', () => {
    expect([...tabs].filter((to) => !OBJECTS.includes(to)), 'Add these addresses to OBJECTS.').toEqual([]);
  });

  it('exempts only the logs it met', () => {
    expect(Object.keys(TIME_FILLED).filter((title) => !seen.has(title)), 'No page draws these any more: remove them from TIME_FILLED.').toEqual([]);
    expect(FACT_LINES.filter(([line]) => !facts.has(line)).map(([line]) => String(line)), 'No page says these lines any more: remove them from FACT_LINES.').toEqual([]);
  });
});
