// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DashTabs } from './DashTabs';

const TABS = [
  { name: 'overview', label: 'Overview', href: '#/dashboards' },
  { name: 'errors', label: 'Errors', href: '#/dashboards/errors' },
  { name: 'support-costs', label: 'Support costs', href: '#/dashboards/support-costs', own: true },
];

// lay gives the strip a width, a scroll width and a place for each link, which jsdom does not work out.
function lay(clientWidth: number, scrollWidth: number, lefts: Record<string, number>) {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) { return this.tagName === 'NAV' ? clientWidth : 0; });
  vi.spyOn(HTMLElement.prototype, 'scrollWidth', 'get').mockImplementation(function (this: HTMLElement) { return this.tagName === 'NAV' ? scrollWidth : 0; });
  vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
    const left = this.tagName === 'NAV' ? 0 : (lefts[this.textContent ?? ''] ?? 0);
    const width = this.tagName === 'NAV' ? clientWidth : 100;
    return { left, right: left + width, top: 0, bottom: 28, width, height: 28, x: left, y: 0, toJSON: () => ({}) };
  });
}

describe('the dashboards strip', () => {
  afterEach(() => vi.restoreAllMocks());

  it('lists the presets, then the project\'s own after a rule, then what the page puts last', () => {
    render(<DashTabs current="errors" tabs={TABS} end={<button type="button">New dashboard</button>} />);
    const nav = screen.getByRole('navigation', { name: 'Dashboards' });
    expect([...nav.children].map((c) => (c.classList.contains('dash-sep') ? '|' : c.textContent))).toEqual(['Overview', 'Errors', '|', 'Support costs', 'New dashboard']);
    expect(screen.getByRole('link', { name: 'Errors' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('link', { name: 'Overview' }).hasAttribute('aria-current')).toBe(false);
    // A row that shows all of itself fades at no end.
    expect(nav.hasAttribute('data-more')).toBe(false);
  });

  it('scrolls as the kit\'s tabs do: the open one comes into view, and the end with more past it fades', () => {
    // A 300px strip of 520px, with the open dashboard past its right edge.
    lay(300, 520, { Overview: 0, Errors: 110, 'Support costs': 400 });
    render(<DashTabs current="support-costs" tabs={TABS} />);
    const nav = screen.getByRole('navigation', { name: 'Dashboards' });
    // 500 (its right edge) - 300 (the strip's) + 32 (the fade it stops short of).
    expect(nav.scrollLeft).toBe(232);
    // The kit's own mark for a row with more past an end (styles/kit.css fades it): here its start.
    expect(nav.getAttribute('data-more')).toBe('start');
  });
});
