// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiObject, Change } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderSettled } from '../../test/render';
import { fixtures as registryFixtures } from '../registry/fixtures';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { keyFixtures } from './fixtures';
import { quotaBudgetName } from './quotaFixtures';
import type { Quota } from './quota';
import { priceText } from '../registry/price';
import { describeQuota, holdWarning, removedResult, removeQuotaAction, switchOptions } from './QuotaDrawer';

const routes = () => [...keyFixtures(), ...spendFixtures, ...registryFixtures];
// A tab's table is named as the tab: Agents, API keys or People.
// headText is a column header's word. A header with help (Quota) holds its mark and its sentence too, after the
// sort button: the word is what a person reads in the header, the button's text.
const headText = (h: Element) => (h.querySelector('.dtbl-sort') ?? h).textContent;
const table = (tab = 'Agents') => screen.getByRole('table', { name: tab });
const row = (name: string, tab = 'Agents') => within(table(tab)).getAllByRole('rowheader').find((h) => h.querySelector('a.ent')?.textContent === name)!.closest('tr')!;
const cell = (name: string, header: string, tab = 'Agents') => {
  const headers = within(table(tab)).getAllByRole('columnheader').map(headText);
  return row(name, tab).children[headers.indexOf(header)] as HTMLElement;
};
const value = (name: string, header: string, tab = 'Agents') => cell(name, header, tab).querySelector('.dtbl-v')?.textContent ?? cell(name, header, tab).textContent;
const tick = (user: UserEvent, name: string, tab = 'Agents') => user.click(within(row(name, tab)).getByRole('checkbox'));
// The bar is named by the tab's noun: agents, keys, people.
const bar = (noun = 'agents') => screen.getByRole('group', { name: `Selected ${noun}` });
// toast is the toast that says what was applied. The list's footer is a status too, so the role alone finds two.
const toast = () => waitFor(() => {
  const t = document.querySelector<HTMLElement>('.toast[role="status"]');
  if (!t) throw new Error('No toast yet.');
  return t;
});
// NO_KEYS answers a project with no key: every caller is then a person, so People lists the demo's callers in one
// table and a set of quotas can span them. A tab lists one kind, and a person ticks rows of one tab.
const NO_KEYS: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [] }) };
const callers = () => [NO_KEYS, ...routes()];
// ANA is the budget of the demo's person past a small quota that blocks.
const ANA = quotaBudgetName('caller', 'ana@example.com');

describe('quotas on agents, API keys and people', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same numbers.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows each row its quota, after its spend', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents' });
    const headers = within(table()).getAllByRole('columnheader').map(headText);
    expect(headers.indexOf('Quota')).toBe(headers.indexOf('Spend this month') + 1);
    // One line under the bar: the share used of the limit, the whole cell a link to the quota's budget.
    expect(value('support-bot', 'Quota')).toMatch(/^[\d,.]+% of \$3,000\.00(, switched)?$/);
    expect(within(cell('support-bot', 'Quota')).getByRole('link').getAttribute('href')).toBe('#/budget/quota.caller.support-bot');
    expect(value('ci-deploy', 'Quota')).toBe(NONE);
    cleanup();
    await renderSettled({ routes: routes(), hash: '#/keys' });
    expect(value('checkout-web', 'Quota', 'API keys')).toMatch(/^[\d,.]+% of \$8,000\.00$/);
    cleanup();
    // A person far past a small quota: red, and what that does to the calls, with its budget as the cell's link.
    await renderSettled({ routes: routes(), hash: '#/people' });
    expect(value('ana@example.com', 'Quota', 'People')).toMatch(/^[\d,]+% of \$5\.00, blocked$/);
    expect(row('ana@example.com', 'People').querySelector('.qt.over')).not.toBeNull();
    expect(within(cell('ana@example.com', 'Quota', 'People')).getByRole('link').getAttribute('href')).toBe(`#/budget/${ANA}`);
    // A quota a day says its window.
    expect(value('evals', 'Quota', 'People')).toBe('0% of $50.00 a day');
  });

  it('sets one quota on three callers in one set, and each row shows its new bar', async () => {
    const { calls, user } = await renderSettled({ routes: callers(), hash: '#/people' });
    await tick(user, 'checkout-web', 'People');
    await tick(user, 'support-bot', 'People');
    await tick(user, 'ana@example.com', 'People');
    expect([...bar('people').querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke', 'Clear']);
    await user.click(within(bar('people')).getByRole('button', { name: 'Set quota' }));

    const dialog = screen.getByRole('dialog', { name: 'Set quota · 3 people' });
    expect(dialog.textContent).toContain('Each one gets its own quota, a budget limited to it.');
    expect(dialog.textContent).toContain('Remove quota takes it off again.');
    expect(within(dialog).getByText('Enter a quota above $0.')).toBeTruthy();
    expect(within(dialog).getByText('Calls get an error until the month starts over.')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Quota'), '500');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    const item = (name: string) => within(list).getByText(name).closest('li')!.textContent ?? '';
    expect(item('checkout-web')).toContain('Quota: $8,000.00 a month → $500.00 a month.');
    expect(item('checkout-web')).not.toContain('At the limit');
    // Both have spent past $500 this month: the review says their calls stop once it applies.
    const over = /Already spent \$[\d,.]+ this month, over the new quota of \$500\.00: once it applies, its calls are refused until the month starts over\./;
    expect(item('checkout-web')).toMatch(over);
    expect(item('support-bot')).toContain('At the limit: switch to small-1 → block calls.');
    expect(item('ana@example.com')).toContain('Quota: $5.00 a month → $500.00 a month.');
    expect(item('ana@example.com')).not.toContain('At the limit');
    expect(item('ana@example.com')).toMatch(over);
    await user.click(within(dialog).getByRole('button', { name: 'Apply 3 changes' }));

    expect((await toast()).textContent).toContain('Set a quota of $500.00 a month on 3 people. One entry in history.');
    await waitFor(() => expect(value('ana@example.com', 'Quota', 'People')).toMatch(/% of \$500\.00, blocked$/));
    expect(value('checkout-web', 'Quota', 'People')).toMatch(/% of \$500\.00, blocked$/);
    // Each blocked cell is the link to its own budget.
    expect(within(cell('ana@example.com', 'Quota', 'People')).getByRole('link').getAttribute('href')).toBe(`#/budget/${ANA}`);
    expect(within(cell('checkout-web', 'Quota', 'People')).getByRole('link').getAttribute('href')).toBe('#/budget/quota.caller.checkout-web');
    const put = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/quotas');
    expect(put.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    // The callers go in the list's order, not the order they were ticked in.
    expect(JSON.parse(put[1].body!)).toEqual({
      callers: ['ana@example.com', 'checkout-web', 'support-bot'], limit_usd: 500, window: 'month', alert_at: 0.8, at_limit: 'block',
    });
  });

  it("warns that a quota that blocks below one call's hold refuses calls until bobr has seen 5 similar ones", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'ci-deploy');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · ci-deploy' });
    await user.type(within(dialog).getByLabelText('Quota'), '0.0001');
    const hold = () => dialog.querySelector('.qt-hold');
    await waitFor(() => expect(hold()).not.toBeNull());
    expect(hold()!.textContent).toBe('A quota that blocks holds what a call could cost before it runs. Once bobr has seen 5 similar calls, that is ' +
      "the most 95 in 100 of them cost; until then, it is the call's input plus its max tokens of output, 4,096 tokens when nothing sets a " +
      'maximum. On every model with a price that output alone costs more than $0.00010, so every call is refused while bobr has seen fewer ' +
      'than 5 similar calls. A refused call does not count as one.');
    await user.click(within(dialog).getByRole('button', { name: 'Only alert' }));
    expect(hold()).toBeNull();
    // The warning holds nothing back.
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(false);
  });

  it('starts from the quota every row has, when they all have the same', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents' });
    await tick(user, 'support-bot');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · support-bot' });
    expect((within(dialog).getByLabelText('Quota') as HTMLInputElement).value).toBe('3000');
    expect(within(dialog).getByRole('button', { name: 'Switch to a cheaper model' }).getAttribute('aria-pressed')).toBe('true');
    expect((within(dialog).getByRole('combobox', { name: 'Switch to' }) as HTMLInputElement).value).toContain('small-1');
  });

  it('switches to a cheaper model only once one is picked, until the day starts over', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/people' });
    await tick(user, 'ana@example.com', 'People');
    await user.click(within(bar('people')).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · ana@example.com' });
    await user.clear(within(dialog).getByLabelText('Quota'));
    await user.type(within(dialog).getByLabelText('Quota'), '20');
    await user.click(within(dialog).getByRole('button', { name: 'Switch to a cheaper model' }));
    expect(within(dialog).getByText('Pick the model to switch to.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(within(dialog).getByRole('combobox', { name: 'Switch to' }));
    await user.click(await screen.findByRole('option', { name: /^small-1/ }));
    await user.click(within(dialog).getByRole('button', { name: 'Day' }));
    expect(within(dialog).getByText('Calls go on, on the model below, until the day starts over.')).toBeTruthy();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(list.textContent).toContain('Quota: $5.00 a month → $20.00 a day.');
    expect(list.textContent).toContain('At the limit: block calls → switch to small-1.');
    expect(list.textContent).toMatch(/Already spent \$[\d,.]+ today, over the new quota of \$20\.00: once it applies, its calls run on small-1 until the day starts over\./);
    const dry = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/quotas').at(-1)!;
    expect(JSON.parse(dry.body!)).toMatchObject({ callers: ['ana@example.com'], window: 'day', at_limit: 'switch', switch_to: 'small-1' });
  });

  it('undoes a set of quotas from the banner, and each row shows its quota from before', async () => {
    const { user } = await renderSettled({ routes: [...changeSetFixtures, ...callers()], hash: '#/people' });
    await tick(user, 'checkout-web', 'People');
    await tick(user, 'support-bot', 'People');
    await tick(user, 'ana@example.com', 'People');
    await user.click(within(bar('people')).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 3 people' });
    await user.type(within(dialog).getByLabelText('Quota'), '500');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 3 changes' }));
    await waitFor(() => expect(value('ana@example.com', 'Quota', 'People')).toMatch(/% of \$500\.00, blocked$/));

    await user.click(screen.getByRole('button', { name: 'Undo all 3' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Set quota for 3 callers' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 3 changes' }));
    await waitFor(() => expect(value('ana@example.com', 'Quota', 'People')).toMatch(/% of \$5\.00, blocked$/));
    expect(value('checkout-web', 'Quota', 'People')).toMatch(/% of \$8,000\.00$/);
    expect(value('support-bot', 'Quota', 'People')).toMatch(/% of \$3,000\.00(, switched)?$/);
  });

  it('removes the quota of each ticked caller that has one, and asks a person on no one\'s behalf', async () => {
    const { calls, user } = await renderSettled({ routes: [...changeSetFixtures, ...routes()], hash: '#/agents' });
    await tick(user, 'support-bot');
    await tick(user, 'ci-deploy');
    await user.click(within(bar()).getByRole('button', { name: 'Remove quota' }));
    // ci-deploy has no quota: only support-bot's goes.
    const dialog = screen.getByRole('dialog', { name: 'Remove quota · support-bot' });
    expect(within(dialog).queryByLabelText('On behalf of')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const changes = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(changes).getByText('support-bot').closest('li')!.textContent).toContain('Quota: $3,000.00 a month → none.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove 1 quota' }));
    await waitFor(() => expect(value('support-bot', 'Quota')).toBe(NONE));
    const posts = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    expect(posts.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    // A person acts for themselves: neither the dry run nor the write says on whose behalf.
    expect(posts.map((c) => c.headers['X-Bobr-On-Behalf-Of'])).toEqual([undefined, undefined]);
    expect(JSON.parse(posts[1].body!)).toEqual({
      title: 'Remove the quota of support-bot', writes: [{ kind: 'budget', name: 'quota.caller.support-bot', delete: true }],
    });
    // Another caller keeps its quota.
    await user.click(within(screen.getByRole('navigation', { name: 'Agents' })).getByRole('link', { name: /^API keys/ }));
    await waitFor(() => expect(value('checkout-web', 'Quota', 'API keys')).toMatch(/% of \$8,000\.00$/));
  });

  it('shows someone who is not an admin each caller its quota, with nothing to tick', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    const { calls } = await renderSettled({ routes: [reader, ...routes()], hash: '#/agents' });
    expect(value('checkout-web', 'Quota')).toMatch(/^[\d,.]+% of \$8,000\.00$/);
    expect(value('ana@example.com', 'Quota')).toMatch(/% of \$5\.00, blocked$/);
    expect(within(table()).queryAllByRole('checkbox')).toHaveLength(0);
    expect(calls.some((c) => c.method === 'PUT' && c.path === '/admin/v1/quotas')).toBe(false);
  });

  it('says when the quotas cannot be read, and tries again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: '/admin/v1/quotas',
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'no quotas' } } } : { body: { quotas: [] } }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...routes()], hash: '#/keys' });
    expect(value('checkout-web', 'Quota', 'API keys')).toBe(NONE);
    expect(screen.getByText(/Could not read the quotas\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    // The quotas answered, with none: the line goes, and the cell keeps its dash.
    await waitFor(() => expect(screen.queryByText(/Could not read the quotas\./)).toBeNull());
    expect(value('checkout-web', 'Quota', 'API keys')).toBe(NONE);
  });
});

describe('removing quotas', () => {
  const q = (over: Partial<Quota>): Quota => ({ budget: 'quota.caller.ci-bot', caller: 'ci-bot', limit_usd: 5, window: 'month', alert_at: 0.8,
    at_limit: 'block', spent_usd: 1, share: 0.2, ...over });
  it('names each caller or tenant whose quota goes, and greys the action on rows with none', () => {
    const res = removedResult({ change_set: null, changes: [{ id: 1, project: 'demo', kind: 'budget', name: 'quota.caller.ci-bot', version: 2,
      before: { match: { caller: ['ci-bot'] }, limit: 5, window: 'month', hard: true }, after: null } as unknown as Change] }, [q({})]);
    expect(res.changes[0].name).toBe('ci-bot');
    expect(describeQuota(res.changes[0])).toEqual(['Quota: $5.00 a month → none.']);
    const a = removeQuotaAction<{ name: string }>({ field: 'caller', nameOf: (r) => r.name, quotas: [q({})] });
    expect(a.why?.([{ name: 'ci-deploy' }])).toBe('It has no quota');
    expect(a.why?.([{ name: 'ci-deploy' }, { name: 'nightly-job' }])).toBe('None of these has a quota');
    expect(a.why?.([{ name: 'ci-deploy' }, { name: 'ci-bot' }])).toBeUndefined();
  });
});

describe('holdWarning', () => {
  const model = (name: string, spec: object): ApiObject => ({ project: 'demo', kind: 'model', name, version: 1,
    spec: { types: ['chat'], ...spec } as unknown as ApiObject['spec'], updated_at: '2026-12-01T00:00:00Z', updated_by: 'ci' } as ApiObject);
  const small = model('small-1', { price: { input: 0.15, output: 0.6 } }); // 4,096 output tokens: $0.0025
  const large = model('large-1', { price: { input: 3, output: 15 }, capabilities: { max_output_tokens: 128000 } }); // $1.92
  const free = model('local-1', {});
  const LEAD = 'A quota that blocks holds what a call could cost before it runs. Once bobr has seen 5 similar calls, that is the most ' +
    "95 in 100 of them cost; until then, it is the call's input plus its max tokens of output, 4,096 tokens when nothing sets a maximum.";
  const UNTIL = 'while bobr has seen fewer than 5 similar calls. A refused call does not count as one.';

  it('names the models whose output alone costs more than the limit', () => {
    expect(holdWarning([small, large, free], 1)).toBe(`${LEAD} On \`large-1\` that output alone costs more than $1.00, so its calls are refused ${UNTIL}`);
    expect(holdWarning([small, large, free], 0.0001)).toBe(
      `${LEAD} On every model with a price that output alone costs more than $0.00010, so every call is refused ${UNTIL}`);
    expect(holdWarning([small, large, free], 5)).toBeUndefined();
    expect(holdWarning([free], 0.0001)).toBeUndefined();
  });
});

describe('switchOptions', () => {
  const model = (name: string, spec: object): ApiObject => ({ project: 'demo', kind: 'model', name, version: 1,
    spec: spec as unknown as ApiObject['spec'], updated_at: '2026-12-01T00:00:00Z', updated_by: 'ci' } as ApiObject);
  it('offers the models that answer chat calls, cheapest output first, unpriced last', () => {
    const got = switchOptions([
      model('large-1', { types: ['chat'], price: { input: 3, output: 15 } }),
      model('embed-1', { types: ['embed'], price: { input: 0.02 } }),
      model('local-1', { types: ['chat'] }),
      model('small-1', { types: ['chat'], price: { input: 0.15, output: 0.6 } }),
    ]);
    expect(got.map((o) => o.value)).toEqual(['small-1', 'large-1', 'local-1']);
    expect(got[0].hint).toBe(priceText([{ input: 0.15, output: 0.6 }]));
  });
});
