// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { Session } from '../session/session';
import { redirectFor } from './redirects';
import { parseHash } from './route';
import { allScreens, findScreen, navOf } from './screens';
import { ALL_SECTIONS, phoneBar, SECTIONS, SETTINGS, sectionOf, visibleTabs } from './sections';

// OLD is every address the app had before the sections, one of each shape.
const OLD = [
  '#/spend', '#/budgets', '#/budget/support', '#/keys', '#/keys/connect', '#/inbox', '#/agents', '#/tenants', '#/tenants/tenant-a',
  '#/operations', '#/operations/support.reply', '#/operations/support.reply/route', '#/prompts', '#/prompts/support/reply',
  '#/prompt-edit', '#/playground', '#/experiments', '#/experiments/reply-tone',
  '#/models', '#/models/large-1', '#/vendors', '#/catalog', '#/catalog/acme/swift-3', '#/families', '#/families/acme-swift', '#/review', '#/capacity',
  '#/evals', '#/evals/runs/r1', '#/drift', '#/judges', '#/labels', '#/datasets',
  '#/calls', '#/calls/c1', '#/traces', '#/traces/t/abc', '#/traces/sessions', '#/traces/users/u1', '#/analytics',
  '#/batch', '#/batch/job-1', '#/batch-targets', '#/cache', '#/cache/support.reply', '#/prompt-cache',
  '#/settings', '#/alerts', '#/alerts/spend-high', '#/observability', '#/observability/exporters', '#/observability/ingest', '#/observability/channels',
];

const tabPaths = ALL_SECTIONS.flatMap((s) => s.tabs.map((t) => t.path));

// PINS is each section and its tabs, one section per line: a task that adds a section or a tab changes its own line.
const PINS: [string, string[]][] = [
  ['Home', ['Home']],
  ['Inbox', ['Inbox']],
  ['Agents', ['Agents', 'API keys', 'People']],
  ['Operations', ['Operations', 'Prompts', 'Experiments']],
  ['Models', ['Models', 'Vendors', 'Catalog', 'Families', 'Review']],
  ['Calls', ['Calls', 'Traces', 'Batch', 'Cache']],
  ['Monitoring', ['Dashboards', 'Alerts']],
  ['Evals', ['Runs', 'Suites', 'Judges', 'Label queues', 'Datasets']],
  ['Spend', ['Overview', 'Budgets', 'Tenants']],
  ['Settings', ['General', 'Upstream changes', 'Export', 'History', 'Members and roles', 'Channels', 'Observability']],
];

// GROUPS is the sidebar group of each section, one per line; a divider is drawn where it changes.
const GROUPS: [string, number][] = [
  ['Home', 1],
  ['Inbox', 1],
  ['Agents', 2],
  ['Operations', 2],
  ['Models', 2],
  ['Calls', 3],
  ['Monitoring', 3],
  ['Evals', 3],
  ['Spend', 3],
];

// RANKS is each section's rank on the phone bar, one per line; the four lowest are on the bar.
const RANKS: [string, number][] = [
  ['Home', 1],
  ['Inbox', 2],
  ['Calls', 3],
  ['Agents', 4],
  ['Operations', 5],
];

describe('sections', () => {
  it('are the sidebar entries in order, with Settings at the foot', () => {
    expect(SECTIONS.map((s) => s.label)).toEqual(PINS.slice(0, -1).map(([label]) => label));
    expect(SETTINGS.label).toBe('Settings');
  });

  it('hold their tabs in order', () => {
    expect(ALL_SECTIONS.map((s) => [s.label, s.tabs.map((t) => t.label)])).toEqual(PINS);
  });

  it('shows API keys and People to an admin only', () => {
    const tabs = (role: 'read' | 'admin') => visibleTabs(sectionOf('agents')!, { status: 'signed-in', mode: 'oidc', principal: { project: 'demo', name: 'a', kind: 'user', role } } as Session).map((t) => t.path);
    expect(tabs('admin')).toEqual(['agents', 'keys', 'people']);
    expect(tabs('read')).toEqual(['agents']);
  });

  it("draw Inbox with the inbox icon, and give a tab an icon of its own where the palette shows one", () => {
    expect(SECTIONS.find((x) => x.key === 'inbox')!.icon).toBe('inbox');
    const tab = (path: string) => ALL_SECTIONS.flatMap((x) => x.tabs).find((t) => t.path === path)!;
    expect([tab('keys').icon, tab('alerts').icon, tab('calls').icon]).toEqual(['key', 'bell', undefined]);
  });

  it("draw Spend with the dollar sign, as the mock's sidebar, and Traces with the trace where it is listed apart from Calls", () => {
    expect(SECTIONS.find((x) => x.key === 'spend')!.icon).toBe('dollar');
    expect(SECTIONS.find((x) => x.key === 'calls')!.tabs.find((t) => t.path === 'traces')!.icon).toBe('trace');
  });

  it('sit in three groups', () => {
    expect(SECTIONS.map((s) => [s.label, s.group])).toEqual(GROUPS);
  });

  it('keep the paths of the tabs that moved', () => {
    expect(sectionOf('keys')?.key).toBe('agents');
    expect(sectionOf('dashboards')?.key).toBe('monitoring');
    expect(sectionOf('alerts')?.key).toBe('monitoring');
    expect(sectionOf('channels')?.key).toBe('settings');
  });

  it("name the group of each of Settings' tabs, a group's tabs together", () => {
    expect(SETTINGS.tabs.map((t) => [t.path, t.group])).toEqual([
      ['settings', 'Project'],
      ['upstream', 'Project'],
      ['export', 'Project'],
      ['history', 'Project'],
      ['access', 'Access'],
      ['channels', 'Notifications'],
      ['observability', 'Integrations'],
    ]);
    // The menu draws a heading where the group changes: no group comes back after another.
    const groups = SETTINGS.tabs.map((t) => t.group);
    expect(groups.filter((g, i) => g !== groups[i - 1])).toEqual(['Project', 'Access', 'Notifications', 'Integrations']);
  });

  it('give each tab its own path, and each tab a screen', () => {
    expect(tabPaths.filter((p, i) => tabPaths.indexOf(p) !== i)).toEqual([]);
    expect(tabPaths.filter((p) => !findScreen(p))).toEqual([]);
  });

  it('reach every screen: a screen is a tab, or names one in nav', () => {
    expect(allScreens.filter((s) => !sectionOf(navOf(s, parseHash(`#/${s.path}`)))).map((s) => `#/${s.path} is in no section`)).toEqual([]);
  });

  it('rank the phone bar, which holds the four lowest ranks in rank order', () => {
    expect(SECTIONS.filter((s) => s.bar !== undefined).map((s) => [s.label, s.bar]).sort((a, b) => (a[1] as number) - (b[1] as number))).toEqual(RANKS);
    expect(phoneBar(SECTIONS).map((s) => s.label)).toEqual(['Home', 'Inbox', 'Calls', 'Agents']);
    // A lower rank pushes the highest one off the bar: no section changes when one is added.
    const first = { key: 'first', label: 'First', icon: 'bell' as const, bar: 0, tabs: [{ path: 'first', label: 'First' }] };
    expect(phoneBar([...SECTIONS, first]).map((s) => s.label)).toEqual(['First', 'Home', 'Inbox', 'Calls']);
  });

  // The addresses that mail, chat and notices still hold, and the section each opens in now.
  it.each([
    ['#/keys', 'agents'],
    ['#/keys/connect', 'agents'],
    ['#/keys/connect?from=mail', 'agents'],
    ['#/analytics', 'monitoring'],
    ['#/analytics?measure=calls', 'monitoring'],
    ['#/alerts', 'monitoring'],
    ['#/alerts/spend-high', 'monitoring'],
    ['#/inbox', 'inbox'],
    ['#/inbox?state=dismissed', 'inbox'],
  ])('opens %s in its new place', (old, section) => {
    const r = parseHash(old);
    const to = redirectFor(r);
    const at = to ? parseHash(to) : r;
    // Where it lands has moved no further, and a screen draws it under the section's tabs.
    expect(redirectFor(at)).toBeUndefined();
    const s = findScreen(at.path);
    expect(s).toBeTruthy();
    expect(sectionOf(navOf(s, at))?.key).toBe(section);
    // The connect panel is the connect flow now, with what its address held.
    if (r.rest[0] === 'connect') expect([at.path, at.rest, at.query.has('connect'), at.query.get('from')]).toEqual(['agents', [], true, r.query.get('from')]);
  });

  it('open every address the app had', () => {
    const lost = OLD.filter((old) => {
      const r = parseHash(old);
      const to = redirectFor(r);
      const s = findScreen(to ? parseHash(to).path : r.path);
      return !s || !sectionOf(navOf(s, to ? parseHash(to) : r));
    });
    expect(lost).toEqual([]);
  });
});
