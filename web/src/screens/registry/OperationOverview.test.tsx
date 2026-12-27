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

  it('names its experiment as Experiment and a plain link, and its model in the code font', async () => {
    await renderSettled({ routes: [running, ...all], hash: '#/operations/support.reply' });
    const link = await screen.findByRole('link', { name: 'Experiment reply-thinking' });
    expect(link.textContent).toBe('reply-thinking');
    // An experiment's name is a name, not an id: plain. A model id stays in the code font.
    expect(link.className).toBe('ent');
    expect(link.getAttribute('href')).toBe('#/experiments/reply-thinking');
    expect(link.parentElement?.textContent).toBe('Experiment reply-thinking');
    const model = document.querySelector('.model a[href="#/models/large-1"]');
    expect(model?.className).toBe('ent mono');
    expect(document.querySelector('.rg a.link, .rg button.link')).toBeNull();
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

describe("an operation's header", () => {
  const header = () => document.querySelector('header.hdr') as HTMLElement;
  // The header's links are the crumbs, the version chip and the tabs: a tab is looked for in the tab row.
  const tabRow = () => header().querySelector('.tabs') as HTMLElement;

  it('draws the crumb line from the project down, the name as plain text and the version as a chip that opens the changes', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const crumbs = within(header()).getByRole('navigation', { name: 'Breadcrumb' });
    // The shell's project, then the section, which is this page's own first crumb and so drawn once, then the name.
    expect([...crumbs.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['demo', 'Operations']);
    expect(crumbs.querySelector('a.crumb')?.getAttribute('href')).toBe('#/operations');
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('support.reply');
    const h1 = within(header()).getByRole('heading', { level: 1 });
    expect(h1.textContent).toBe('support.reply');
    expect(h1.querySelector('.mono')).toBeNull();
    const version = prop('Version').textContent ?? ''; // "v4" in the facts strip
    expect(version).toMatch(/^v\d+$/);
    const chip = within(header()).getByRole('link', { name: `Version ${version.slice(1)}, open its changes` });
    expect([chip.textContent, chip.className, chip.getAttribute('href')]).toEqual([version, 'chip mono', '#/operations/support.reply/changes']);
  });

  it('has one row of tabs, in the header, and Edit as the one filled button of the page, last', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply/route' });
    for (const name of ['Overview', 'Route', 'Changes']) expect(screen.getAllByRole('link', { name })).toHaveLength(1);
    expect(within(tabRow()).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.getAttribute('aria-current')])).toEqual([
      ['Overview', '#/operations/support.reply', null],
      ['Route', '#/operations/support.reply/route', 'page'],
      ['Changes', '#/operations/support.reply/changes', null],
    ]);
    expect(tabRow().classList.contains('hide-phone')).toBe(false);
    expect(document.querySelector('.subtabs')).toBeNull();
    const buttons = [...header().querySelectorAll('.acts button')];
    expect(buttons.map((b) => b.textContent)).toEqual(['Rename', 'Edit']);
    expect(buttons.map((b) => b.classList.contains('pri'))).toEqual([false, true]);
    expect([...document.querySelectorAll('.rg .btn.pri')].map((b) => b.textContent)).toEqual(['Edit']);
  });

  it('sits in the kit\'s detail column, with no class of its own on it', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(document.querySelector('.rg .scroll > .content')?.className).toBe('content');
  });

  it('names a family as a plain link', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    const families = [...document.querySelectorAll('.rg a[href^="#/families/"]')];
    expect(families.length).toBeGreaterThan(0);
    for (const a of families) expect(a.className).toBe('ent');
  });

  it('keeps no status line of its own: a save is said by the toast', async () => {
    await renderSettled({ routes: all, hash: '#/operations/support.reply' });
    expect(document.querySelector('.rg-done')).toBeNull();
  });

  it('says a name no operation has with an icon, one sentence and the way back', async () => {
    await renderSettled({ routes: all, hash: '#/operations/never.was' });
    const empty = (await screen.findByText('No operation named never.was.')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-b')?.textContent).toBe('It may have been deleted, or the address is mistyped.');
    const back = within(empty).getByRole('link', { name: 'All operations' });
    expect([back.getAttribute('href'), back.className]).toEqual(['#/operations', 'btn pri']);
    // No operation, so no version, no tabs and no actions in the header.
    expect(header().querySelector('.acts')).toBeNull();
    expect(header().querySelector('.tabs')).toBeNull();
    expect(within(header()).queryByRole('link', { name: /^Version / })).toBeNull();
  });
});
