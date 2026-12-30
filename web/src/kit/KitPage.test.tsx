// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { kitGroups, KitPage } from './KitPage';

describe('the kit page', () => {
  it('finds each ui/<slug>.kit.tsx as a group named by its slug, in slug order', () => {
    const slugs = kitGroups.map((g) => g.slug);
    expect(slugs).toContain('rows');
    expect(slugs).toEqual([...slugs].sort((a, b) => a.localeCompare(b)));
    expect(kitGroups.find((g) => g.slug === 'rows')!.entries.map((e) => e.title)).toEqual([
      'PageHeader', 'IdChip', 'EmptyState', 'StatusIcon', 'Chip', 'Linked names', 'A link in a sentence, and hidden text', 'Tabs with counts', 'Icons',
    ]);
  });

  it('shows one group under #/kit/<slug>: a section per entry, and a link to every group', () => {
    const { container } = render(<KitPage slug="rows" />);
    expect(screen.getByRole('heading', { level: 1, name: 'Kit' })).toBeTruthy();
    expect([...container.querySelectorAll('section.kit-sec')].map((s) => [s.getAttribute('data-kit'), s.querySelector('h2')!.textContent])).toEqual([
      ['rows', 'PageHeader'], ['rows', 'IdChip'], ['rows', 'EmptyState'], ['rows', 'StatusIcon'], ['rows', 'Chip'], ['rows', 'Linked names'],
      ['rows', 'A link in a sentence, and hidden text'], ['rows', 'Tabs with counts'], ['rows', 'Icons'],
    ]);
    const nav = screen.getByRole('navigation', { name: 'Kit groups' });
    expect([...nav.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toEqual(['#/kit', ...kitGroups.map((g) => `#/kit/${g.slug}`)]);
    expect(nav.querySelector('[aria-current="page"]')!.getAttribute('href')).toBe('#/kit/rows');
  });

  it('says so when no group has the slug', () => {
    render(<KitPage slug="nope" />);
    expect(screen.getByText('No kit group named nope')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Show every group' }).getAttribute('href')).toBe('#/kit');
  });

  it('lets the document grow while it is shown, so a full-page screenshot holds every entry', () => {
    const { unmount } = render(<KitPage slug="rows" />);
    expect(document.documentElement.classList.contains('kit-tall')).toBe(true);
    unmount();
    expect(document.documentElement.classList.contains('kit-tall')).toBe(false);
  });
});
