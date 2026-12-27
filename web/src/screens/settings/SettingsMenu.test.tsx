// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SETTINGS } from '../../shell/sections';
import { backHref, menuGroups, rememberBack, SettingsMenu, SettingsPicker } from './SettingsMenu';

const names = (el: HTMLElement) => within(el).getAllByRole('link').map((a) => a.textContent);

describe('menuGroups', () => {
  it('puts the tabs under their headings, in order', () => {
    expect(menuGroups(SETTINGS.tabs).map((g) => [g.label, g.tabs.map((t) => t.path)])).toEqual([
      ['Project', ['settings', 'upstream', 'export', 'history']],
      ['Access', ['access']],
      ['Notifications', ['channels']],
      ['Integrations', ['observability']],
    ]);
  });

  it('starts a group where the heading changes, and gives a tab with none a group with no heading', () => {
    const tabs = [{ path: 'a', label: 'A', group: 'One' }, { path: 'b', label: 'B' }, { path: 'c', label: 'C', group: 'One' }];
    expect(menuGroups(tabs).map((g) => [g.label, g.tabs.map((t) => t.path)])).toEqual([['One', ['a']], ['', ['b']], ['One', ['c']]]);
    expect(menuGroups([])).toEqual([]);
  });
});

describe('SettingsMenu', () => {
  it('draws Back to app, then each heading over its pages, with the open page lit', () => {
    render(<SettingsMenu tabs={SETTINGS.tabs} current="channels" back="#/vendors?state=failing" />);
    const side = screen.getByRole('complementary');
    const back = within(side).getByRole('link', { name: 'Back to app' });
    expect(back.getAttribute('href')).toBe('#/vendors?state=failing');
    expect(side.firstElementChild).toBe(back);
    const menu = within(side).getByRole('navigation', { name: 'Settings' });
    const groups = within(menu).getAllByRole('group');
    expect(groups.map((g) => [g.getAttribute('aria-label'), g.firstElementChild!.textContent, names(g)])).toEqual([
      ['Project', 'Project', ['General', 'Upstream changes', 'Export', 'History']],
      ['Access', 'Access', ['Members and roles']],
      ['Notifications', 'Notifications', ['Channels']],
      ['Integrations', 'Integrations', ['Observability']],
    ]);
    // The heading is for the eye; the group's name says it to a screen reader.
    expect(groups[0].firstElementChild!.getAttribute('aria-hidden')).toBe('true');
    expect(within(menu).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual([
      '#/settings', '#/upstream', '#/export', '#/history', '#/access', '#/channels', '#/observability',
    ]);
    const lit = within(menu).getAllByRole('link').filter((a) => a.getAttribute('aria-current') === 'page');
    expect(lit.map((a) => [a.textContent, a.className])).toEqual([['Channels', 'nv on']]);
  });

  it('lists only the tabs it is given, and no heading for a group with none', () => {
    render(<SettingsMenu tabs={SETTINGS.tabs.filter((t) => t.group !== 'Access')} current="settings" back="#/" />);
    const menu = screen.getByRole('navigation', { name: 'Settings' });
    expect(within(menu).getAllByRole('group').map((g) => g.getAttribute('aria-label'))).toEqual(['Project', 'Notifications', 'Integrations']);
    expect(within(menu).queryByText('Access')).toBeNull();
  });
});

describe('SettingsPicker', () => {
  afterEach(() => history.replaceState(null, '', '/'));

  it('offers the same pages under the same headings, and opens the picked one', async () => {
    const user = userEvent.setup();
    render(<SettingsPicker tabs={SETTINGS.tabs} current="observability" back="#/traces" />);
    const pick = screen.getByRole('combobox', { name: 'Settings section' }) as HTMLSelectElement;
    expect(pick.value).toBe('observability');
    expect([...pick.querySelectorAll('optgroup')].map((g) => [g.label, [...g.querySelectorAll('option')].map((o) => o.textContent)])).toEqual([
      ['Project', ['General', 'Upstream changes', 'Export', 'History']],
      ['Access', ['Members and roles']],
      ['Notifications', ['Channels']],
      ['Integrations', ['Observability']],
    ]);
    const back = within(pick.parentElement!).getByRole('link', { name: 'Back to app' });
    expect(back.getAttribute('href')).toBe('#/traces');
    expect(back.className).toBe('btn out');
    await user.selectOptions(pick, 'history');
    await waitFor(() => expect(location.hash).toBe('#/history'));
  });
});

describe('the address Back to app opens', () => {
  afterEach(() => vi.restoreAllMocks());

  it('is the last one kept for this person, with its query', () => {
    rememberBack('demo/ana@example.com', '#/vendors?state=failing');
    expect(backHref('demo/ana@example.com')).toBe('#/vendors?state=failing');
    expect(JSON.parse(sessionStorage.getItem('bobr-back')!)).toEqual({ who: 'demo/ana@example.com', to: '#/vendors?state=failing' });
    rememberBack('demo/ana@example.com', '#/traces/t/abc');
    expect(backHref('demo/ana@example.com')).toBe('#/traces/t/abc');
  });

  it('is the landing page for an empty address, for another person, and with nothing kept', () => {
    expect(backHref('demo/ana@example.com')).toBe('#/');
    rememberBack('demo/ana@example.com', '');
    expect(backHref('demo/ana@example.com')).toBe('#/');
    rememberBack('demo/ana@example.com', '#/models/large-1');
    expect(backHref('demo/bo@example.com')).toBe('#/');
    expect(backHref('other/ana@example.com')).toBe('#/');
  });

  it('is the landing page when the store holds something this file did not write', () => {
    for (const junk of ['not json', '7', '{"who":"demo/ana@example.com"}', '{"who":"demo/ana@example.com","to":"https://example.com/"}', '{"who":"demo/ana@example.com","to":7}']) {
      sessionStorage.setItem('bobr-back', junk);
      expect(backHref('demo/ana@example.com'), junk).toBe('#/');
    }
  });

  it('does not throw where the browser blocks storage', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    expect(() => rememberBack('demo/ana@example.com', '#/spend')).not.toThrow();
    expect(backHref('demo/ana@example.com')).toBe('#/');
  });
});
