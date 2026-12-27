// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { Session } from '../session/session';
import { groupsOf, pageItems, type PaletteGroup, recentItems } from './palette';

const admin: Session = { status: 'signed-in', mode: 'oidc', principal: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };

describe('the palette pages', () => {
  it('list every section, opening its first tab', () => {
    expect(pageItems(admin).filter((i) => !i.hint).map((i) => [i.label, i.href])).toEqual([
      ['Home', '#/home'], ['Inbox', '#/inbox'], ['Agents', '#/agents'], ['Operations', '#/operations'], ['Models', '#/models'], ['Calls', '#/calls'],
      ['Monitoring', '#/dashboards'], ['Evals', '#/evals'], ['Spend', '#/spend'], ['Settings', '#/settings'],
    ]);
  });

  it('list each tab under its own name, with its section beside it', () => {
    const of = (section: string) => pageItems(admin).filter((i) => i.hint === section).map((i) => [i.label, i.href]);
    expect(of('Monitoring')).toEqual([['Dashboards', '#/dashboards'], ['Alerts', '#/alerts']]);
    expect(of('Operations')).toEqual([['Prompts', '#/prompts'], ['Experiments', '#/experiments']]);
    expect(of('Agents')).toEqual([['API keys', '#/keys'], ['People', '#/people']]);
    expect(of('Settings').map(([label]) => label)).toEqual(['General', 'Upstream changes', 'Export', 'History', 'Members and roles', 'Channels', 'Observability']);
    // A tab named as its section is the section's own line.
    expect(of('Calls').map(([label]) => label)).toEqual(['Traces', 'Batch', 'Cache']);
  });

  it("give every item its own key, and a tab its own icon where it has one, else its section's", () => {
    const items = pageItems(admin);
    expect(new Set(items.map((i) => i.key)).size).toBe(items.length);
    const icon = (label: string) => items.find((i) => i.label === label)?.icon;
    expect([icon('Inbox'), icon('API keys'), icon('Alerts'), icon('Dashboards'), icon('Vendors')]).toEqual(['inbox', 'key', 'bell', 'chart', 'model']);
  });
});

describe('the palette groups', () => {
  const pages = pageItems(admin);
  const group = (key: string, names: string[], loading = false): PaletteGroup => ({
    key, label: key, loading, items: names.map((n) => ({ key: `${key}:${n}`, label: n, href: `#/${key}/${n}` })),
  });

  it('stand in order: recently viewed, pages, operations, models, vendors, agents, prompts, budgets', () => {
    const found = {
      budget: group('budget', ['support']), agent: group('agent', ['support-bot']), prompt: group('prompt', ['support/reply']),
      vendor: group('vendor', ['fake-a']), model: group('model', ['large-1']), operation: group('operation', ['support.reply']),
    };
    const recent = recentItems([{ href: '#/vendors/fake-a', label: 'fake-a', at: 2 }]);
    expect(groupsOf(recent, pages, found).map((g) => g.key)).toEqual(['recent', 'pages', 'operation', 'model', 'vendor', 'agent', 'prompt', 'budget']);
    expect(groupsOf(recent, pages, found)[0].label).toBe('Recently viewed');
  });

  it('leave out recently viewed while nothing was, a list with no entry, and a list not read', () => {
    const found = { operation: group('operation', []), model: group('model', [], true), vendor: undefined };
    // A list still loading stays, so the palette can say it is loading.
    expect(groupsOf([], pages, found).map((g) => g.key)).toEqual(['pages', 'model']);
  });

  it('give a viewed object its kind as its hint and icon, and a viewed page the section it is in', () => {
    const items = recentItems([
      { href: '#/vendors/fake-a', label: 'fake-a', at: 2 },
      { href: '#/operations/support.reply', label: 'support.reply', at: 1 },
      // An agent's page says what it is by its address, as any object's; a line kept before it had a page
      // opened the agent's calls, and the pick said what it is.
      { href: '#/agents/support-bot', label: 'support-bot', at: 1 },
      { href: '#/calls?q=caller%3Asupport-bot', label: 'support-bot', at: 1, kind: 'Agent' },
      { href: '#/traces/t/abc', label: 'invoke_agent support-bot', at: 1 },
      { href: '#/alerts', label: 'Alerts', at: 1, kind: 'Monitoring' },
      { href: '#/nowhere/x', label: 'x', at: 0 },
      { href: '#/inbox', label: 'Inbox', at: 0 },
    ]);
    expect(items.map((i) => [i.label, i.hint, i.icon, i.href])).toEqual([
      ['fake-a', 'Vendor', 'vendor', '#/vendors/fake-a'],
      ['support.reply', 'Operation', 'ops', '#/operations/support.reply'],
      ['support-bot', 'Agent', 'bot', '#/agents/support-bot'],
      ['support-bot', 'Agent', 'bot', '#/calls?q=caller%3Asupport-bot'],
      ['invoke_agent support-bot', 'Trace', 'calls', '#/traces/t/abc'],
      ['Alerts', 'Monitoring', 'bell', '#/alerts'],
      ['x', undefined, undefined, '#/nowhere/x'],
      // A section picked by its own name says it once.
      ['Inbox', undefined, 'inbox', '#/inbox'],
    ]);
    expect(new Set(items.map((i) => i.key)).size).toBe(8);
  });
});
