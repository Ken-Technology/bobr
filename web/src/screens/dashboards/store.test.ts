// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type ApiRequest, setTransport } from '../../api/client';
import type { SavedView } from '../analytics/analytics';
import { dashboardOf, deleteDashboard, moved, nameProblem, saveDashboard, storedOf, takenElsewhere } from './store';

const ME = 'ana@example.com';
const chart = { title: 'Calls', type: 'line' as const, span: 1 as const, query: { measures: ['calls'] } };
const view = (name: string, owner: string, page: SavedView['page'], charts?: SavedView['charts']): SavedView =>
  ({ project: 'demo', name, owner, page, query: page === 'dashboard' ? {} : { measures: ['calls'] }, ...(charts ? { charts } : {}), updated_at: '2026-11-24T00:00:00Z', updated_by: ME });

describe("the project's own dashboards", () => {
  const views = [
    view('cost-by-operation', '', 'analytics'), view('team', '', 'dashboard', [chart]), view('ops', '', 'dashboard'),
    view('team', ME, 'dashboard', [chart, chart]), view('theirs', 'bo@example.com', 'dashboard', [chart]), view('latency', '', 'dashboard', [chart]),
  ];

  it('are the dashboard views a person sees, their own in place of the project\'s of the same name', () => {
    expect(storedOf(views, ME)).toEqual([
      { name: 'ops', shared: true, charts: [] },
      { name: 'team', shared: false, charts: [chart, chart] },
    ]);
    expect(storedOf(views, 'rui@example.com').map((s) => [s.name, s.shared])).toEqual([['team', true], ['ops', true]]);
  });

  it('draw with their name in words, each chart keyed by its place and grouped as it was saved', () => {
    expect(dashboardOf({ name: 'support-team', shared: true, charts: [chart, chart] })).toEqual({
      name: 'support-team', label: 'Support team', preset: false, lead: 'calls', tiles: [], charts: [{ ...chart, key: 'c1' }, { ...chart, key: 'c2' }],
    });
  });

  it('refuse a name that is empty, a preset\'s, taken, or another page\'s view', () => {
    expect(nameProblem('', true, views, ME)).toBe('Give the dashboard a name with a letter or a digit in it.');
    expect(nameProblem('cost-and-tokens', true, views, ME)).toBe("Cost and tokens is one of bobr's own dashboards. Pick another name.");
    expect(nameProblem('ops', true, views, ME)).toBe('A dashboard named Ops exists already.');
    // A person's own dashboard may stand in for the project's of the same name.
    expect(nameProblem('ops', false, views, ME)).toBe('');
    // A name is one view on every page, and one's own opens before a shared one: another page's view blocks both groups.
    expect(nameProblem('cost-by-operation', true, views, ME)).toBe('Cost by operation is a view of the analytics page. Pick another name.');
    expect(nameProblem('cost-by-operation', false, views, ME)).toBe('Cost by operation is a view of the analytics page. Pick another name.');
    expect(nameProblem('new-one', true, views, ME)).toBe('');
  });

  it('tell another page why it cannot save a view under a dashboard\'s name', () => {
    expect(takenElsewhere('team', 'traces', views, ME)).toBe('Team is a dashboard. Pick another name.');
    expect(takenElsewhere('cost-by-operation', 'analytics', views, ME)).toBeUndefined();
    // Another person's own view is not in the way.
    expect(takenElsewhere('theirs', 'traces', views, ME)).toBeUndefined();
  });

  it('are saved whole and deleted by name, the project\'s with shared=true', async () => {
    const sent: ApiRequest[] = [];
    setTransport(async (req) => {
      sent.push(req);
      return { status: 200, body: '{}' };
    });
    await saveDashboard({ name: 'support team', shared: true, charts: [chart] });
    await saveDashboard({ name: 'mine', shared: false, charts: [] });
    await deleteDashboard({ name: 'mine', shared: false });
    expect(sent.map((r) => [r.method, r.path, r.query.toString(), r.body ? JSON.parse(r.body) : undefined])).toEqual([
      ['PUT', '/admin/v1/views/support%20team?shared=true', '', { page: 'dashboard', query: {}, charts: [chart] }],
      ['PUT', '/admin/v1/views/mine', '', { page: 'dashboard', query: {}, charts: [] }],
      ['DELETE', '/admin/v1/views/mine', '', undefined],
    ]);
  });

  it('move a chart to another place', () => {
    expect(moved(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c']);
    expect(moved(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b']);
    const list = ['a', 'b'];
    expect(moved(list, 0, 2)).toBe(list);
    expect(moved(list, -1, 0)).toBe(list);
  });
});
