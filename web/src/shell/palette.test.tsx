// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { Session } from '../session/session';
import { pageItems } from './palette';

const admin: Session = { status: 'signed-in', mode: 'oidc', principal: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } };

describe('the palette pages', () => {
  it('list every section, opening its first tab', () => {
    expect(pageItems(admin).filter((i) => !i.hint).map((i) => [i.label, i.href])).toEqual([
      ['Inbox', '#/inbox'], ['Agents', '#/keys'], ['Operations', '#/operations'], ['Models', '#/models'], ['Calls', '#/calls'],
      ['Monitoring', '#/analytics'], ['Evals', '#/evals'], ['Spend', '#/spend'], ['Settings', '#/settings'],
    ]);
  });

  it('list each tab under its own name, with its section beside it', () => {
    const of = (section: string) => pageItems(admin).filter((i) => i.hint === section).map((i) => [i.label, i.href]);
    expect(of('Monitoring')).toEqual([['Dashboards', '#/analytics'], ['Alerts', '#/alerts']]);
    expect(of('Operations')).toEqual([['Prompts', '#/prompts'], ['Experiments', '#/experiments']]);
    expect(of('Agents')).toEqual([['API keys', '#/keys']]);
    expect(of('Settings').map(([label]) => label)).toEqual(['Project', 'Upstream changes', 'Access', 'Notifications', 'Integrations', 'Export', 'History']);
    // A tab named as its section is the section's own line.
    expect(of('Calls').map(([label]) => label)).toEqual(['Traces', 'Batch', 'Cache']);
  });

  it('give every item its own key and the icon of its section', () => {
    const items = pageItems(admin);
    expect(new Set(items.map((i) => i.key)).size).toBe(items.length);
    expect(items.find((i) => i.label === 'Alerts')?.icon).toBe('chart');
  });
});
