// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The empty-state guard over the pages of one object, as everyEmptyList.test.tsx is over the lists the tabs open. It
// draws the whole app on the demo's fixtures with ?fixture=empty, where an object still answers by its address and
// every list beside it is empty, opens a page of each kind and each tab of that page (OBJECTS), and reads every empty
// state on it: a title, a sentence, and the next step, a button or a quiet link. One that only time fills has no step
// a person can take: it has a line in TIME_FILLED that says why, and its sentence says when a line will show.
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
};

const text = (el: Element | null | undefined): string => (el?.textContent ?? '').trim();

// problems is what the page's empty states do wrong, one line each. seen collects the TIME_FILLED it met.
function problems(seen: Set<string>): string[] {
  const main = document.querySelector('main');
  if (!main) return ['the page drew no main'];
  const found: string[] = [];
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
  ['#/alerts/support-errors', () => answered('/admin/v1/alerts/support-errors/events', () => ({ events: [] }))],
  ['#/budget/tenant-cap', () => answered('/admin/v1/budgets/tenant-cap', (b) => ({ ...b, buckets: [], bucket_counts: {}, next_cursor: undefined }))],
  ['#/budget/fake-a-monthly', () => answered('/admin/v1/budget-alerts', () => ({ alerts: [], next_before: 0 }))],
];

describe('every empty list inside the page of an object', () => {
  const seen = new Set<string>();
  const tabs = new Set<string>();

  it.each(OBJECTS)('%s says what is missing and offers the next step', async (address) => {
    await renderSettled({ routes: DEMO, hash: address, search: '?fixture=empty' });
    for (const to of tabLinks(address)) tabs.add(to);
    expect(problems(seen), `${address}, emptied (?fixture=empty${address})`).toEqual([]);
  });

  it.each(LOGS)('%s says so of a list that is empty on a page that is not', async (address, routes) => {
    await renderSettled({ routes: routes(), hash: address });
    expect(document.querySelector('main .empty, [role="dialog"] .empty'), `${address} draws an empty state`).toBeTruthy();
    expect(problems(seen), address).toEqual([]);
  });

  it('opens every tab of the pages it opens', () => {
    expect([...tabs].filter((to) => !OBJECTS.includes(to)), 'Add these addresses to OBJECTS.').toEqual([]);
  });

  it('exempts only the logs it met', () => {
    expect(Object.keys(TIME_FILLED).filter((title) => !seen.has(title)), 'No page draws these any more: remove them from TIME_FILLED.').toEqual([]);
  });
});
