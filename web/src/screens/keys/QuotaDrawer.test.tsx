// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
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
const table = () => screen.getByRole('table', { name: 'Keys and agents' });
const row = (name: string) => within(table()).getAllByRole('rowheader').find((h) => h.querySelector('.mono')?.textContent === name)!.closest('tr')!;
const value = (name: string, header: string) => {
  const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
  const cell = row(name).children[headers.indexOf(header)] as HTMLElement;
  return cell.querySelector('.dtbl-v')?.textContent ?? cell.textContent;
};
const tick = (user: UserEvent, name: string) => user.click(within(row(name)).getByRole('checkbox'));
const bar = () => screen.getByRole('group', { name: 'Selected keys and agents' });

describe('quotas on keys and agents', () => {
  // The demo spend has rows only for hours gone this month: a fixed clock gives every run the same numbers.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(new Date('2026-12-15T12:00:00Z'));
  });
  afterEach(() => vi.useRealTimers());

  it('shows each row its quota, after its spend', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys' });
    const headers = within(table()).getAllByRole('columnheader').map((h) => h.textContent);
    expect(headers.indexOf('Quota')).toBe(headers.indexOf('Spend this month') + 1);
    expect(value('checkout-web', 'Quota')).toMatch(/^\$[\d,.]+ of \$8,000\.00 a month$/);
    expect(value('support-bot', 'Quota')).toMatch(/^\$[\d,.]+ of \$3,000\.00 a month$/);
    // A person far past a small quota: red, and what that does to the calls.
    expect(value('ana@example.com', 'Quota')).toMatch(/^\$[\d,.]+ of \$5\.00 a monthBlocked by quota\.caller\.ana-example-com\.[0-9a-f]{8}$/);
    expect(row('ana@example.com').querySelector('.qt.over .qt-over')?.textContent).toBe(`Blocked by ${quotaBudgetName('caller', 'ana@example.com')}`);
    expect(value('ci-deploy', 'Quota')).toBe('No quota');
  });

  it('sets one quota on three callers in one set, and each row shows its new bar', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'checkout-web');
    await tick(user, 'support-bot');
    await tick(user, 'ana@example.com');
    expect([...bar().querySelectorAll('button')].map((b) => b.textContent)).toEqual(['Set quota', 'Remove quota', 'Change role', 'Rename', 'Revoke', 'Clear']);
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));

    const dialog = screen.getByRole('dialog', { name: 'Set quota · 3 callers' });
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

    expect((await screen.findByRole('status')).textContent).toContain('Set a quota of $500.00 a month on 3 callers. One entry in history.');
    await waitFor(() => expect(value('ana@example.com', 'Quota')).toMatch(/ of \$500\.00 a monthBlocked by quota\.caller\.ana-example-com\.[0-9a-f]{8}$/));
    expect(value('checkout-web', 'Quota')).toMatch(/ of \$500\.00 a monthBlocked by quota\.caller\.checkout-web$/);
    const put = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/quotas');
    expect(put.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    expect(JSON.parse(put[1].body!)).toEqual({
      callers: ['checkout-web', 'support-bot', 'ana@example.com'], limit_usd: 500, window: 'month', alert_at: 0.8, at_limit: 'block',
    });
  });

  it("warns that a quota that blocks below one call's hold refuses calls until bobr has seen 5 similar ones", async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ci-deploy');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 1 caller' });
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
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'support-bot');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 1 caller' });
    expect((within(dialog).getByLabelText('Quota') as HTMLInputElement).value).toBe('3000');
    expect(within(dialog).getByRole('button', { name: 'Switch to a cheaper model' }).getAttribute('aria-pressed')).toBe('true');
    expect((within(dialog).getByRole('combobox', { name: 'Switch to' }) as HTMLInputElement).value).toContain('small-1');
  });

  it('switches to a cheaper model only once one is picked, until the day starts over', async () => {
    const { calls, user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    await tick(user, 'ana@example.com');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 1 caller' });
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
    const { user } = await renderSettled({ routes: [...changeSetFixtures, ...routes()], hash: '#/keys' });
    await tick(user, 'checkout-web');
    await tick(user, 'support-bot');
    await tick(user, 'ana@example.com');
    await user.click(within(bar()).getByRole('button', { name: 'Set quota' }));
    const dialog = screen.getByRole('dialog', { name: 'Set quota · 3 callers' });
    await user.type(within(dialog).getByLabelText('Quota'), '500');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 3 changes' }));
    await waitFor(() => expect(value('ana@example.com', 'Quota')).toMatch(/ of \$500\.00 a monthBlocked by quota\.caller\.ana-example-com\.[0-9a-f]{8}$/));

    await user.click(screen.getByRole('button', { name: 'Undo all 3' }));
    const undo = await screen.findByRole('dialog', { name: 'Undo · Set quota for 3 callers' });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 3 changes' }));
    await waitFor(() => expect(value('ana@example.com', 'Quota')).toMatch(/ of \$5\.00 a monthBlocked by quota\.caller\.ana-example-com\.[0-9a-f]{8}$/));
    expect(value('checkout-web', 'Quota')).toMatch(/ of \$8,000\.00 a month$/);
    expect(value('support-bot', 'Quota')).toMatch(/ of \$3,000\.00 a month$/);
  });

  it('removes the quota of each ticked caller that has one, and asks a person on no one\'s behalf', async () => {
    const { calls, user } = await renderSettled({ routes: [...changeSetFixtures, ...routes()], hash: '#/keys' });
    await tick(user, 'support-bot');
    await tick(user, 'ci-deploy');
    await user.click(within(bar()).getByRole('button', { name: 'Remove quota' }));
    // ci-deploy has no quota: only support-bot's goes.
    const dialog = screen.getByRole('dialog', { name: 'Remove quota · 1 caller' });
    expect(within(dialog).queryByLabelText('On behalf of')).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const changes = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(changes).getByText('support-bot').closest('li')!.textContent).toContain('Quota: $3,000.00 a month → none.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove 1 quota' }));
    await waitFor(() => expect(value('support-bot', 'Quota')).toBe('No quota'));
    expect(value('checkout-web', 'Quota')).toMatch(/ of \$8,000\.00 a month$/);
    const posts = calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/change-sets');
    expect(posts.map((c) => c.query.get('dry_run'))).toEqual(['true', null]);
    // A person acts for themselves: neither the dry run nor the write says on whose behalf.
    expect(posts.map((c) => c.headers['X-Bobr-On-Behalf-Of'])).toEqual([undefined, undefined]);
    expect(JSON.parse(posts[1].body!)).toEqual({
      title: 'Remove the quota of 1 caller', writes: [{ kind: 'budget', name: 'quota.caller.support-bot', delete: true }],
    });
  });

  it('shows someone who is not an admin each caller its quota, with nothing to tick', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    const { calls } = await renderSettled({ routes: [reader, ...routes()], hash: '#/keys' });
    expect(value('checkout-web', 'Quota')).toMatch(/^\$[\d,.]+ of \$8,000\.00 a month$/);
    expect(value('ana@example.com', 'Quota')).toMatch(/ of \$5\.00 a monthBlocked by quota\.caller\.ana-example-com\.[0-9a-f]{8}$/);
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
    expect(value('checkout-web', 'Quota')).toBe(NONE);
    expect(screen.getByText(/Could not read the quotas\./)).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(value('checkout-web', 'Quota')).toBe('No quota'));
    expect(screen.queryByText(/Could not read the quotas\./)).toBeNull();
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
