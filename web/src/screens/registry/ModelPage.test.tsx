// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog, identityAnswer } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';

const all = [...registry, ...capacity, ...catalog, ...spend];
const card = (title: string) => screen.getByRole('heading', { name: title }).closest('.card') as HTMLElement;
// props is the page's props line; the Catalog facts card has a Released of its own.
const props = () => within(document.querySelector('.props') as HTMLElement);
const prop = (label: string) => props().getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;

describe('model page', () => {
  it('shows the catalog facts and a week of use in its props', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    expect(prop('Context')).toBe('200,000');
    expect(prop('Released')).toBe('2026-11-20');
    expect(prop('Calls, 7 days')).toMatch(/^\d[\d,]*$/);
    expect(prop('Spend, 7 days')).toMatch(/^\$/);
  });

  it('says once that the week of use cannot be read when the spend report fails', async () => {
    const broken = { method: 'GET', path: '/admin/v1/spend', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) };
    await renderSettled({ routes: [broken, ...all], hash: '#/models/large-1' });
    expect(prop('Calls and spend, 7 days')).toBe('Could not be read');
    expect(props().queryByText('Calls, 7 days', { selector: 'dt' })).toBeNull();
  });

  it('lists each thinking level with the operations that use it', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const rows = within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
    // support.reply asks for medium and agents.plan for high; no operation that runs large-1 leaves it unset.
    expect(rows).toHaveLength(3);
    expect(rows[0]).toMatch(/^Low.*None$/);
    expect(rows[1]).toMatch(/^Medium.*1 operation$/);
    expect(rows[2]).toMatch(/^High.*1 operation$/);
    const thinking = within(card('Thinking'));
    expect(thinking.getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['#/operations?model=large-1', '#/operations?model=large-1']);
    expect(thinking.queryByRole('link', { name: 'None' })).toBeNull();
  });

  it('says how many operations leave the level unset when no level above them sets one', async () => {
    // With no project settings, search.rerank asks for no level at all.
    const bare = { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [] }) };
    await renderSettled({ routes: [bare, ...all], hash: '#/models/small-2' });
    const rows = within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
    expect(rows).toEqual(['NoneNone', 'LowNone', '1 operation leaves it unset']);
  });

  it('says so for a model with no thinking control and no catalog link', async () => {
    await renderSettled({ routes: all, hash: '#/models/small-1' });
    expect(within(card('Thinking')).getByText('No thinking control')).toBeTruthy();
    expect(within(card('Catalog facts')).getByText('Not linked to the catalog.')).toBeTruthy();
    expect(props().queryByText('Context', { selector: 'dt' })).toBeNull();
    expect(props().queryByText('Released', { selector: 'dt' })).toBeNull();
  });

  it('counts the operations that inherit their level under the level they run at', async () => {
    // search.rerank runs small-2 with no thinking of its own: the project's default, low, is what it runs.
    await renderSettled({ routes: all, hash: '#/models/small-2' });
    const rows = within(card('Thinking')).getAllByRole('listitem').map((li) => li.textContent);
    expect(rows[0]).toMatch(/^None.*None$/);
    expect(rows[1]).toMatch(/^Low.*1 operation$/);
  });

  it('shows the catalog facts with a link to the catalog page', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    const facts = card('Catalog facts');
    expect(within(facts).getByText('Knowledge cutoff')).toBeTruthy();
    expect(within(facts).getByRole('link', { name: 'Open in the catalog' }).getAttribute('href')).toBe('#/catalog/acme/swift-3');
  });

  it('says when the catalog lacks the identity', async () => {
    const gone = { method: 'GET', path: /^\/admin\/v1\/catalog\/models\/acme\/swift-3$/, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'no such model' } } }) };
    await renderSettled({ routes: [gone, ...all], hash: '#/models/large-1' });
    // The identity is in mono, so the sentence spans two elements: read the paragraph's whole text.
    expect(within(card('Catalog facts')).getByText((_, el) => el?.tagName === 'P' && el.textContent === 'The catalog has no acme/swift-3.')).toBeTruthy();
    expect(props().queryByText('Context', { selector: 'dt' })).toBeNull();
  });

  it('offers to try again when the catalog cannot be read', async () => {
    let fail = true;
    const flaky = {
      method: 'GET', path: /^\/admin\/v1\/catalog\/models\/acme\/swift-3$/,
      reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'down' } } } : { body: identityAnswer('acme/swift-3') }),
    };
    const { user } = await renderSettled({ routes: [flaky, ...all], hash: '#/models/large-1' });
    const facts = card('Catalog facts');
    expect(within(facts).getByRole('alert').textContent).toContain('Could not read the catalog.');
    fail = false;
    await user.click(within(facts).getByRole('button', { name: 'Try again' }));
    expect(await within(card('Catalog facts')).findByRole('link', { name: 'Open in the catalog' })).toBeTruthy();
  });

  it('keeps Used by and calls the changes History', async () => {
    await renderSettled({ routes: all, hash: '#/models/large-1' });
    expect(within(card('Used by')).getByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'History' })).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Changes' })).toBeNull();
    expect(within(card('Capabilities')).queryByText('Thinking levels')).toBeNull();
  });
});
