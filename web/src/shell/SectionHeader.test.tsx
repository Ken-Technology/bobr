// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithApp } from '../test/render';
import { SectionHeader } from './SectionHeader';

const page = vi.hoisted(() => ({ tab: 'inbox' }));
vi.mock('./screens', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./screens')>()),
  findScreen: () => ({
    path: page.tab,
    render: () => (
      <SectionHeader tab={page.tab} tabs={<nav aria-label="States"><a href="#/inbox?state=dismissed">Dismissed</a></nav>} />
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
});
