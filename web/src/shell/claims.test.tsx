// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { AGENT_TABS } from '../screens/agents/agent';
import { renderWithApp } from '../test/render';
import { claimed, DEEP } from './claims';
import { parseHash } from './route';
import { addScreens, allScreens, findScreen } from './screens';

// reads says whether the page of an address reads all of it.
const reads = (hash: string): boolean => {
  const r = parseHash(hash);
  return claimed(findScreen(r.path)!, r.rest);
};

describe('what of an address a page reads', () => {
  it('every page reads its own address', () => {
    for (const s of allScreens) expect(reads(`#/${s.path}`), s.path).toBe(true);
  });

  // The pages that read more than their first word, on purpose, each with the deepest addresses it has. Every
  // other page reads nothing after its own word.
  const DEEPER: Record<string, string[]> = {
    // An object's page, or its peek beside the list: the object's name.
    alerts: ['#/alerts/error-rate'],
    batch: ['#/batch/019ab7c4-1f00-7a3c-9d41-6e2b8c0f5a17'],
    budget: ['#/budget/team-month'],
    cache: ['#/cache/support.reply'],
    calls: ['#/calls/0193a1b2-0000-7000-8000-00000000000a'],
    dashboards: ['#/dashboards/support-costs'],
    datasets: ['#/datasets/refunds'],
    families: ['#/families/swift'],
    judges: ['#/judges/tone'],
    labels: ['#/labels/helpful'],
    models: ['#/models/large-1', '#/models/acme%2Fswift-4'],
    'prompt-edit': ['#/prompt-edit/reply'],
    prompts: ['#/prompts/reply'],
    'prompt-variables': ['#/prompt-variables/customer_name'],
    tenants: ['#/tenants/tenant-a'],
    vendors: ['#/vendors/fake-a'],
    // An object's page with tabs: the name, then the tab's word.
    agents: ['#/agents/support-bot', ...AGENT_TABS.map((t) => `#/agents/support-bot/${t}`)],
    operations: ['#/operations/support.reply', '#/operations/support.reply/route', '#/operations/support.reply/changes'],
    experiments: ['#/experiments/reply-tone', '#/experiments/reply-tone/history'],
    // A section's own tabs.
    observability: ['#/observability/exporters', '#/observability/ingest'],
    // Lists and pages of several kinds under one word.
    traces: ['#/traces/t/7f3a', '#/traces/sessions', '#/traces/sessions/sess-42', '#/traces/users', '#/traces/users/user-7'],
    evals: ['#/evals/runs/run-1'],
    // A row named by three words: the operation, its variant and the vendor.
    'prompt-cache': ['#/prompt-cache/support.reply', '#/prompt-cache/support.reply/default', '#/prompt-cache/support.reply/default/fake-a'],
    // An id that holds slashes: a catalog model is its lab and its model, and a model's id may hold more.
    catalog: ['#/catalog/acme/swift-4', '#/catalog/acme/swift-4/2026-01-01/preview'],
  };

  it('lists every page that reads deeper, and no other', () => {
    expect(Object.keys(DEEP).sort()).toEqual(Object.keys(DEEPER).sort());
    // Each is a page of the app: no rule outlives its page.
    for (const path of Object.keys(DEEP)) expect(allScreens.some((s) => s.path === path), path).toBe(true);
  });

  it.each(Object.entries(DEEPER))('%s keeps the addresses it reads', (_path, addresses) => {
    for (const a of addresses) expect(reads(a), a).toBe(true);
    // With a query too: a filter, a peek or a sheet the address asks for is no part of the path.
    expect(reads(`${addresses[0]}?peek=x&new`)).toBe(true);
  });

  it('a page reads no segment past the ones it has', () => {
    for (const s of allScreens) {
      if (s.path === 'catalog') continue;
      expect(reads(`#/${s.path}/a/b/c/d`), s.path).toBe(false);
    }
    // One word after a page that has no object and no tab.
    for (const path of ['settings', 'access', 'spend', 'budgets', 'inbox', 'history', 'home', 'keys', 'people', 'channels', 'upstream', 'review', 'export', 'suites', 'playground']) {
      expect(reads(`#/${path}/x`), path).toBe(false);
    }
    for (const a of [
      '#/agents/support-bot/traces/x', '#/agents/support-bot/nope', '#/settings/general/extra', '#/operations/support.reply/nope',
      '#/operations/support.reply/route/x', '#/experiments/reply-tone/nope', '#/observability/nope', '#/observability/exporters/x',
      '#/traces/t', '#/traces/t/7f3a/x', '#/traces/nope', '#/traces/sessions/sess-42/x', '#/evals/runs', '#/evals/nope', '#/evals/runs/run-1/x',
      '#/models/large-1/x', '#/calls/a/b', '#/dashboards/support-costs/x', '#/prompt-cache/support.reply/default/fake-a/x',
    ]) expect(reads(a), a).toBe(false);
  });

  it('holds a screen added at run time to no rule: the demo\'s kit page reads what it likes', () => {
    addScreens([{ path: 'claims-probe', render: () => 'probe' }]);
    expect(reads('#/claims-probe/a/b/c')).toBe(true);
  });
});

describe('an address with segments no page reads', () => {
  it.each(['#/agents/support-bot/traces/x', '#/settings/general/extra', '#/spend/x', '#/operations/support.reply/nope', '#/traces/nope?peek=x'])(
    'shows "Nothing here" at %s, the shell\'s page for an unknown address', async (hash) => {
      renderWithApp({ hash });
      const empty = (await screen.findByText('Nothing here')).closest('.empty') as HTMLElement;
      expect(within(empty).getByText('No page has this address. The link may be old, or mistyped.')).toBeTruthy();
      expect(within(empty).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['Go to Home', '#/home', 'btn pri']]);
      expect(screen.getByRole('heading', { level: 1, name: 'Not found' })).toBeTruthy();
      // Nothing of the page it is under: no list, no sheet, and one filled button.
      expect(screen.queryByRole('table')).toBeNull();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(document.querySelectorAll('.view .btn.pri')).toHaveLength(1);
      // It is no page to come back to: the state says the address holds nothing, as a deleted object's page does.
      expect(empty.hasAttribute('data-gone')).toBe(true);
    });

  it('draws the page at an address it reads: a tab of an agent, and a session', async () => {
    renderWithApp({ hash: '#/traces/sessions' });
    await waitFor(() => expect(screen.getByRole('toolbar', { name: 'Sessions' })).toBeTruthy());
    expect(screen.queryByText('Nothing here')).toBeNull();
  });
});
