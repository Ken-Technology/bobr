// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// An operation's Overview on the demo's own fixtures: the order of its cards, and the names on it that are links.
import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import type { ApiObject } from '../../api/types';
import { thinkingFixtures } from '../../fixtures/thinking';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled } from '../../test/render';
import { fixtures as capacity } from '../capacity/fixtures';
import { fixtures as catalog } from '../catalog/fixtures';
import { fixtures as spend } from '../spend/fixtures';
import { fixtures as registry } from './fixtures';
import { OverrideRow } from './OverridesCard';

const all = [...registry, ...capacity, ...catalog, ...spend, ...thinkingFixtures()];
// running answers the operation page's read of its running experiments: reply-thinking runs on support.reply.
const running: FixtureRoute = {
  method: 'GET', path: '/admin/v1/experiments',
  reply: (req) => ({
    body: {
      experiments: req.query.get('operation') === 'support.reply' && req.query.get('state') === 'running'
        ? [{ name: 'reply-thinking', spec: { operation: 'support.reply', state: 'running' } }] : [],
    },
  }),
};
const prop = (label: string) => within(document.querySelector('.props') as HTMLElement).getByText(label, { selector: 'dt' }).nextElementSibling as HTMLElement;
const card = (title: string) => screen.getByRole('heading', { level: 2, name: title }).closest('.card') as HTMLElement;

describe("an operation's overview", () => {
  it('puts the Model and Thinking cards first, then the A/B test', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const titles = [...document.querySelectorAll('.card-h h2')].map((h) => h.textContent);
    expect(titles.slice(0, 3)).toEqual(['Model', 'Thinking', 'A/B test']);
  });

  it('names its experiment as Experiment and a mono link', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect(link.textContent).toBe('reply-thinking');
    expect(link.className).toBe('ent mono');
    expect(link.getAttribute('href')).toBe('#/experiments/reply-thinking');
    expect(link.parentElement?.textContent).toBe('Experiment reply-thinking');
  });

  it('links its group in the facts strip', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(within(prop('Group')).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
  });

  it("links each override's tenant", async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const overrides = card('Overrides');
    expect(within(overrides).getByRole('link', { name: 'tenant-7' }).getAttribute('href')).toBe('#/tenants/tenant-7');
    expect(within(overrides).getByRole('link', { name: 'tenant-ap' }).getAttribute('href')).toBe('#/tenants/tenant-ap');
  });

  it("links an override's group", () => {
    const o = { kind: 'override', name: 'tenant-9.support', spec: { tenant: 'tenant-9', group: 'support', settings: { thinking: 'low' } } } as unknown as ApiObject;
    render(<OverrideRow o={o} />);
    expect(screen.getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(screen.getByRole('link', { name: 'tenant-9' }).closest('span')?.textContent).toBe('Tenant tenant-9 for group support');
  });

  it('says Sensitive in words in the facts strip', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(prop('Sensitive').textContent).toBe('No');
    window.location.hash = '#/operations/agents.plan';
    expect(await screen.findByText('Yes, never stored')).toBeTruthy();
    expect(document.querySelector('.props svg')).toBeNull();
  });

  it('says under the thinking scale whose levels it draws', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const takes = within(card('Thinking')).getByText(/^The levels/);
    expect(takes.textContent).toBe('The levels large-1 takes.');
    expect(within(takes).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
  });
});
