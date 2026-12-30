// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import { renderWithApp } from '../test/render';
import { SectionHeader, SubTabs } from './SectionHeader';

const page = vi.hoisted(() => ({ tab: 'inbox', own: true, counts: undefined as Record<string, number | undefined> | undefined }));
vi.mock('./screens', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./screens')>()),
  findScreen: () => ({
    path: page.tab,
    render: () => (page.own
      ? <SectionHeader tab={page.tab} tabs={<nav aria-label="States"><a href="#/inbox?state=dismissed">Dismissed</a></nav>} />
      : <SectionHeader tab={page.tab} counts={page.counts} />
    ),
  }),
}));

describe('SectionHeader', () => {
  it("draws a page's own tabs in a one-tab section", async () => {
    page.tab = 'inbox';
    renderWithApp({ hash: '#/inbox' });
    const states = await screen.findByRole('navigation', { name: 'States' });
    expect(within(states).getByRole('link', { name: 'Dismissed' })).toBeTruthy();
    expect(screen.getByRole('heading', { level: 1, name: 'Inbox' })).toBeTruthy();
  });

  it("draws a page's own tabs in place of the section's", async () => {
    page.tab = 'vendors';
    renderWithApp({ hash: '#/vendors' });
    expect(await screen.findByRole('navigation', { name: 'States' })).toBeTruthy();
    expect(screen.queryByRole('navigation', { name: 'Models' })).toBeNull();
  });

  it("names a Settings page by its own label under the project and Settings crumbs, with no row of the section's tabs", async () => {
    page.tab = 'access';
    renderWithApp({ hash: '#/access' });
    expect(await screen.findByRole('heading', { level: 1, name: 'Members and roles' })).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    const crumbs = within(header).getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Settings']);
    expect(within(crumbs).getByRole('link', { name: 'Settings' }).getAttribute('href')).toBe('#/settings');
    expect(header.querySelector('.sec-tabs')).toBeNull();
    expect(within(header).queryByRole('link', { name: 'History' })).toBeNull();
    // A page's own tabs still draw.
    expect(within(header).getByRole('navigation', { name: 'States' })).toBeTruthy();
  });

  it("writes a count beside a section tab the page has one for, as a call's tabs do", async () => {
    Object.assign(page, { tab: 'vendors', own: false, counts: { models: 1204, vendors: 3, catalog: undefined } });
    renderWithApp({ hash: '#/vendors' });
    const tabs = await screen.findByRole('navigation', { name: 'Models' });
    // The count is part of the tab's name, written as every count is, and is the muted number after the label.
    const models = within(tabs).getByRole('link', { name: 'Models 1,204' });
    expect(models.querySelector('.n')!.textContent).toBe('1,204');
    const here = within(tabs).getByRole('link', { name: 'Vendors 3' });
    expect(here.getAttribute('aria-current')).toBe('page');
    // A tab with no count is its label alone.
    expect(within(tabs).getByRole('link', { name: 'Catalog' }).querySelector('.n')).toBeNull();
    // The crumb line names the tab without its count.
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getByText('Vendors').textContent).toBe('Vendors');
    Object.assign(page, { own: true, counts: undefined });
  });

  it('draws no number for a count of 0: an emptied list is its label alone', async () => {
    Object.assign(page, { tab: 'vendors', own: false, counts: { models: 0, vendors: 0, catalog: 2 } });
    renderWithApp({ hash: '#/vendors' });
    const tabs = await screen.findByRole('navigation', { name: 'Models' });
    expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Models', 'Vendors', 'Catalog 2', 'Families', 'Review']);
    expect(tabs.querySelectorAll('.n')).toHaveLength(1);
    Object.assign(page, { own: true, counts: undefined });
  });

  it('leaves the tabs as they were with no counts', async () => {
    Object.assign(page, { tab: 'vendors', own: false, counts: undefined });
    renderWithApp({ hash: '#/vendors' });
    const tabs = await screen.findByRole('navigation', { name: 'Models' });
    expect(within(tabs).getAllByRole('link').map((a) => a.textContent)).toEqual(['Models', 'Vendors', 'Catalog', 'Families', 'Review']);
    expect(tabs.querySelector('.n')).toBeNull();
    Object.assign(page, { own: true });
  });

  it('writes a count beside a tab of the row under the header, and none for 0', () => {
    render(<SubTabs label="Traces" value="traces" tabs={[
      { value: 'traces', label: 'Traces', href: '#/traces', count: 2927 },
      { value: 'sessions', label: 'Sessions', href: '#/traces/sessions', count: 0 },
      { value: 'users', label: 'Users', href: '#/traces/users' },
    ]} />);
    const row = screen.getByRole('navigation', { name: 'Traces' });
    expect(within(row).getAllByRole('link').map((a) => [a.textContent, a.querySelector('.n')?.textContent])).toEqual([
      ['Traces 2,927', '2,927'], ['Sessions', undefined], ['Users', undefined],
    ]);
  });

  it('draws the count as the tabs of a peek draw theirs: muted and lighter, in the tab\'s color on the tab that is on', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/shell.css`, 'utf8');
    expect(css).toContain(':is(.sec-tabs,.subnav) .tab{gap:6px}');
    expect(css).toContain(':is(.sec-tabs,.subnav) .tab .n{font-size:12.5px;font-weight:400;color:var(--faint);font-variant-numeric:tabular-nums}');
    expect(css).toContain(':is(.sec-tabs,.subnav) .tab.on .n{color:inherit;opacity:.75}');
    // The same three values as the peek's own rule.
    const calls = fs.readFileSync(`${dir}/../screens/calls/calls.css`, 'utf8');
    expect(calls).toContain('.sd-tabs .n{font-size:12.5px;font-weight:400;color:var(--faint)}');
    expect(calls).toContain('.sd-tabs .tab.on .n{color:inherit;opacity:.75}');
  });
});
