// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { redirectFor } from './redirects';
import { parseHash } from './route';
import { allScreens, findScreen } from './screens';
import { ALL_SECTIONS, SECTIONS, SETTINGS, sectionOf } from './sections';

// OLD is every address the app had before the sections, one of each shape.
const OLD = [
  '#/spend', '#/budgets', '#/budget/support', '#/keys', '#/agents', '#/tenants', '#/tenants/tenant-a',
  '#/operations', '#/operations/support.reply', '#/operations/support.reply/route', '#/prompts', '#/prompts/support/reply',
  '#/prompt-edit', '#/playground', '#/experiments', '#/experiments/reply-tone',
  '#/models', '#/models/large-1', '#/vendors', '#/catalog', '#/catalog/acme/swift-3', '#/families', '#/families/acme-swift', '#/review', '#/capacity',
  '#/evals', '#/evals/runs/r1', '#/drift', '#/judges', '#/labels', '#/datasets',
  '#/calls', '#/calls/c1', '#/traces', '#/traces/t/abc', '#/traces/sessions', '#/traces/users/u1', '#/analytics',
  '#/batch', '#/batch/job-1', '#/batch-targets', '#/cache', '#/cache/support.reply', '#/prompt-cache',
  '#/settings', '#/alerts', '#/alerts/spend-high', '#/observability', '#/observability/exporters', '#/observability/ingest', '#/observability/channels',
];

const tabPaths = ALL_SECTIONS.flatMap((s) => s.tabs.map((t) => t.path));

describe('sections', () => {
  it('are Inbox, Spend, Operations, Models, Evals and Calls, with Settings at the foot', () => {
    expect(SECTIONS.map((s) => s.label)).toEqual(['Inbox', 'Spend', 'Operations', 'Models', 'Evals', 'Calls']);
    expect(SETTINGS.label).toBe('Settings');
  });

  it('hold their tabs in order', () => {
    expect(ALL_SECTIONS.map((s) => [s.label, s.tabs.map((t) => t.label)])).toEqual([
      ['Inbox', ['Inbox']],
      ['Spend', ['Overview', 'Budgets', 'Keys and agents', 'Tenants']],
      ['Operations', ['Operations', 'Prompts', 'Experiments']],
      ['Models', ['Models', 'Vendors', 'Catalog', 'Capacity']],
      ['Evals', ['Runs', 'Suites', 'Judges', 'Labels', 'Datasets']],
      ['Calls', ['Calls', 'Traces', 'Analytics', 'Batch', 'Cache']],
      ['Settings', ['Project', 'Access', 'Upstream changes', 'Notifications', 'Integrations', 'Export']],
    ]);
  });

  it('give each tab its own path, and each tab a screen', () => {
    expect(tabPaths.filter((p, i) => tabPaths.indexOf(p) !== i)).toEqual([]);
    expect(tabPaths.filter((p) => !findScreen(p))).toEqual([]);
  });

  it('reach every screen: a screen is a tab, or names one in nav', () => {
    expect(allScreens.filter((s) => !sectionOf(s.nav ?? s.path)).map((s) => `#/${s.path} is in no section`)).toEqual([]);
  });

  it('put Spend, Operations, Models and Calls on the phone bar', () => {
    expect(SECTIONS.filter((s) => s.bar).map((s) => s.label)).toEqual(['Spend', 'Operations', 'Models', 'Calls']);
  });

  it('open every address the app had', () => {
    const lost = OLD.filter((old) => {
      const r = parseHash(old);
      const to = redirectFor(r);
      const s = findScreen(to ? parseHash(to).path : r.path);
      return !s || !sectionOf(s.nav ?? s.path);
    });
    expect(lost).toEqual([]);
  });
});
