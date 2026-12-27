// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's own dashboards. One is a saved view of page "dashboard": its name, who owns it (the
// project, or one person) and its charts. bobr's seven presets are not stored, and their names are reserved.
// A dashboard is named as every saved view is: ui/ViewPicker's viewSlug keeps it, viewWords shows it.
import { api } from '../../api/client';
import { viewWords } from '../../ui/ViewPicker';
import type { SavedView } from '../analytics/analytics';
import { type Dashboard, type DashboardChart, keyed, PRESET_NAMES } from './presets';

// The most charts a dashboard holds: the server refuses a 25th.
export const MAX_CHARTS = 24;

// Stored is a dashboard as it is kept. shared is the project's: everyone sees it, and who may change the
// project may change it. One that is not shared is the person's own.
export interface Stored { name: string; shared: boolean; charts: DashboardChart[] }

// storedOf are the dashboards a person sees, in the list's order: the project's and their own. Their own of
// a name stands in for the project's of that name. A view that took a preset's name is not shown.
export function storedOf(views: SavedView[], me: string): Stored[] {
  const seen = views.filter((v) => v.page === 'dashboard' && (v.owner === '' || v.owner === me) && !PRESET_NAMES.includes(v.name));
  const mine = new Set(seen.filter((v) => v.owner === me).map((v) => v.name));
  // A dashboard saved with no chart comes back with no charts key.
  return seen.filter((v) => v.owner === me || !mine.has(v.name)).map((v) => ({ name: v.name, shared: v.owner === '', charts: v.charts ?? [] }));
}

// dashboardOf is a stored dashboard as the page draws one: its name in words, each chart with its own
// grouping, the keys of every chart ranked by calls.
export function dashboardOf(s: Stored): Dashboard {
  return { name: s.name, label: viewWords(s.name), preset: false, lead: 'calls', tiles: [], charts: keyed(s.charts) };
}

// takenElsewhere says why a page cannot save a view under name: a view of another page has it, the project's
// or the person's own. A name is one view on every page, and one's own opens before a shared one, so the save
// would replace that view or open in its place. The sentence is the Traces list's, but for a chart's view. undefined when the name is free.
export function takenElsewhere(name: string, page: SavedView['page'], views: SavedView[], me: string): string | undefined {
  const other = views.find((v) => v.name === name && v.page !== page && (v.owner === '' || v.owner === me));
  if (!other) return undefined;
  // The analytics page is gone: its views are the saved views of a chart open large over a dashboard.
  const what = other.page === 'dashboard' ? 'a dashboard' : other.page === 'analytics' ? 'a saved chart view' : `a view of the ${other.page} page`;
  return `${viewWords(name)} is ${what}. Pick another name.`;
}

// nameProblem says why a new dashboard cannot take a name, or ''. name is the name the store keeps (viewSlug).
export function nameProblem(name: string, shared: boolean, views: SavedView[], me: string): string {
  if (!name) return 'Give the dashboard a name with a letter or a digit in it.';
  if (PRESET_NAMES.includes(name)) return `${viewWords(name)} is one of bobr's own dashboards. Pick another name.`;
  if (views.some((v) => v.page === 'dashboard' && v.name === name && v.owner === (shared ? '' : me))) return `A dashboard named ${viewWords(name)} exists already.`;
  return takenElsewhere(name, 'dashboard', views, me) ?? '';
}

const pathOf = (s: Pick<Stored, 'name' | 'shared'>): string => `/admin/v1/views/${encodeURIComponent(s.name)}${s.shared ? '?shared=true' : ''}`;

// saveDashboard stores the dashboard with these charts, replacing what it held. A dashboard has no query.
export function saveDashboard(s: Stored): Promise<unknown> {
  return api.send('PUT', pathOf(s), { page: 'dashboard', query: {}, charts: s.charts });
}

export function deleteDashboard(s: Pick<Stored, 'name' | 'shared'>): Promise<unknown> {
  return api.send('DELETE', pathOf(s));
}

// moved is the list with the item at from put at to; a place outside the list leaves it as it is.
export function moved<T>(list: T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length) return list;
  const out = [...list];
  out.splice(to, 0, ...out.splice(from, 1));
  return out;
}
