// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's own dashboards. One is a saved view of page "dashboard": its name, who owns it (the
// project, or one person) and its charts. bobr's seven presets are not stored, and their names are reserved.
// A dashboard is named as every saved view is: ui/ViewPicker's viewSlug keeps it, viewWords shows it.
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { type SaveHow, ViewRefused, viewWords } from '../../ui/ViewPicker';
import type { SavedView, ViewList } from '../analytics/analytics';
import { type Dashboard, type DashboardChart, keyed, PRESET_NAMES } from './presets';

// The most charts a dashboard holds: the server refuses a 25th.
export const MAX_CHARTS = 24;

// Stored is a dashboard as it is kept. shared is the project's: everyone sees it, and who may change the
// project may change it. One that is not shared is the person's own. updatedAt is the updated_at it was read
// with, as the server wrote it: a save or a delete that names it is refused when the dashboard was stored again
// since. One that was never read (a new one, a deleted one put back) has none: createDashboard stores it, and only
// when no dashboard of the name is there.
export interface Stored { name: string; shared: boolean; charts: DashboardChart[]; updatedAt?: string }

// stored is a view of page dashboard as the page holds it. A dashboard saved with no chart comes back with no
// charts key.
const stored = (v: SavedView): Stored => ({ name: v.name, shared: v.owner === '', charts: v.charts ?? [], updatedAt: v.updated_at });

// storedOf are the dashboards a person sees, in the list's order: the project's and their own. Their own of
// a name stands in for the project's of that name. A view that took a preset's name is not shown.
export function storedOf(views: SavedView[], me: string): Stored[] {
  const seen = views.filter((v) => v.page === 'dashboard' && (v.owner === '' || v.owner === me) && !PRESET_NAMES.includes(v.name));
  const mine = new Set(seen.filter((v) => v.owner === me).map((v) => v.name));
  return seen.filter((v) => v.owner === me || !mine.has(v.name)).map(stored);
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

// saveDashboard stores the dashboard with these charts, replacing what it held, and answers the view as stored.
// A dashboard has no query. With updatedAt the server replaces only the dashboard that was read, and answers 409
// when it was stored or deleted since.
export function saveDashboard(s: Stored): Promise<SavedView> {
  return api.send<SavedView>('PUT', pathOf(s), {
    page: 'dashboard', query: {}, charts: s.charts, ...(s.updatedAt ? { expected_updated_at: s.updatedAt } : {}),
  });
}

// Taken is a dashboard that was not made because its name was taken since the page read the list: the message
// says what has the name now.
export class Taken extends Error {}

// createDashboard stores a dashboard that is not there yet: a new one, or a deleted one put back. The server
// stores it only when no view of that name and owner exists (expected_absent), so a dashboard someone else made
// under the name since this page read the list keeps its charts: a view has no history to bring them back from.
// Refused (409), the list is read again to say what has the name, with a Taken.
export async function createDashboard(s: Pick<Stored, 'name' | 'shared' | 'charts'>): Promise<SavedView> {
  try {
    return await api.send<SavedView>('PUT', pathOf(s), { page: 'dashboard', query: {}, charts: s.charts, expected_absent: true });
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 409) throw e;
  }
  const label = viewWords(s.name);
  const { views } = await api.get<ViewList>('/admin/v1/views');
  // The list holds the project's views and the person's own, so a view with an owner is theirs.
  const now = views.find((v) => v.name === s.name && (v.owner === '') === s.shared);
  if (now && now.page !== 'dashboard') {
    throw new Taken(`${label} is ${now.page === 'analytics' ? 'a saved chart view' : `a view of the ${now.page} page`} now. Pick another name.`);
  }
  throw new Taken(`A dashboard named ${label} exists now.`);
}

// A Change is one change to a dashboard's charts: the list after it, from the list the dashboard holds now. It
// throws the sentence for the person when it cannot be made on that list.
export type Change = (now: DashboardChart[]) => DashboardChart[];

// Outdated is a change that was not made because someone else stored the dashboard first: what the page shows
// is no longer what is stored, and the message says what stood in the way.
export class Outdated extends Error {}

// ordered is a value with the keys of every object in it sorted, so two charts that hold the same compare equal
// whatever order their keys came in.
function ordered(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(ordered);
  if (typeof v !== 'object' || v === null) return v;
  return Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1)).map(([k, x]) => [k, ordered(x)]));
}
const like = (a: DashboardChart, b: DashboardChart): boolean => JSON.stringify(ordered(a)) === JSON.stringify(ordered(b));

// placeOf is where chart is in charts: at the place it was when it is still there, else the first place that
// holds a chart like it, else -1. A chart has no id, so it is found by what it is.
export function placeOf(charts: DashboardChart[], chart: DashboardChart, was: number): number {
  return charts[was] && like(charts[was], chart) ? was : charts.findIndex((c) => like(c, chart));
}

function found(now: DashboardChart[], chart: DashboardChart, was: number): number {
  const i = placeOf(now, chart, was);
  if (i < 0) throw new Error(`The chart ${chart.title} is no longer on the dashboard: it was changed or removed since this page read it.`);
  return i;
}
function room(now: DashboardChart[]): void {
  if (now.length >= MAX_CHARTS) throw new Error(`The dashboard holds ${MAX_CHARTS} charts now, the most it can.`);
}

// The changes a page makes, each to one chart: chart is the chart as the page showed it and was its place then.
// added puts a new chart last.
export const added = (chart: DashboardChart): Change => (now) => {
  room(now);
  return [...now, chart];
};
// replaced puts next where chart is.
export const replaced = (chart: DashboardChart, was: number, next: DashboardChart): Change => (now) => {
  const i = found(now, chart, was);
  return now.map((c, j) => (j === i ? next : c));
};
// removed takes chart away.
export const removed = (chart: DashboardChart, was: number): Change => (now) => {
  const i = found(now, chart, was);
  return now.filter((_, j) => j !== i);
};
// shifted moves chart one place: by -1 earlier, by 1 later.
export const shifted = (chart: DashboardChart, was: number, by: -1 | 1): Change => (now) => {
  const i = found(now, chart, was);
  if (i + by < 0 || i + by >= now.length) throw new Error(`The chart ${chart.title} is the ${by < 0 ? 'first' : 'last'} chart now.`);
  return moved(now, i, i + by);
};
// putBack puts a removed chart back at its place, or at the end of a list that has grown shorter since.
export const putBack = (chart: DashboardChart, at: number): Change => (now) => {
  room(now);
  return [...now.slice(0, at), chart, ...now.slice(at)];
};

// changeDashboard makes one change to the dashboard s, as the page read it, and answers it as stored. The save
// names the updated_at that was read, so when someone else stored the dashboard first the server refuses it
// (409) instead of dropping their charts. The dashboard is then read again, the same change made on what it
// holds now, and saved once more. Only when that cannot be done is the person told, with an Outdated: the
// dashboard is gone, the change has nothing to be made on, or it was stored yet again in between. Any other
// refusal is thrown as it came.
export async function changeDashboard(s: Stored, change: Change): Promise<Stored> {
  try {
    return stored(await saveDashboard({ ...s, charts: change(s.charts) }));
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 409) throw e;
  }
  const label = viewWords(s.name);
  const { views } = await api.get<ViewList>('/admin/v1/views');
  // The list holds the project's views and the person's own, so a view with an owner is theirs.
  const now = views.find((v) => v.page === 'dashboard' && v.name === s.name && (v.owner === '') === s.shared);
  if (!now) throw new Outdated(`The dashboard ${label} was deleted since this page read it.`);
  let charts: DashboardChart[];
  try {
    charts = change(now.charts ?? []);
  } catch (e) {
    throw new Outdated(e instanceof Error ? e.message : `The dashboard ${label} was changed by someone else.`);
  }
  try {
    return stored(await saveDashboard({ ...stored(now), charts }));
  } catch (e) {
    if (e instanceof ApiError && e.status === 409) throw new Outdated(`Someone else changed the dashboard ${label} at the same moment. Try again.`);
    throw e;
  }
}

// Deleted is what a delete answers: the view as it was stored when it went, which is what an Undo puts back.
export type Deleted = components['schemas']['ViewDeleted'];

// Gone is a delete that found nothing to delete: the dashboard was deleted since the page read it, which is what
// the person asked for. The message says so, and that the project's dashboard of the name stays when it has one.
export class Gone extends Error {}

// goneWords is that message, for the dashboard s that views, the list as it is read now, holds no more. It is also
// what a page says when a sheet open over s has to close. The person's own that is gone while the project has one
// of its name is said as that: the project's dashboard is another one.
export function goneWords(s: Pick<Stored, 'name' | 'shared'>, views: SavedView[]): string {
  const label = viewWords(s.name);
  if (s.shared) return `The dashboard ${label} was already deleted.`;
  const projects = views.some((v) => v.page === 'dashboard' && v.name === s.name && v.owner === '');
  return `Your dashboard ${label} was already deleted.${projects ? " The project's dashboard of that name is still there." : ''}`;
}

// deleteDashboard deletes the dashboard and answers it as it was stored. With updatedAt the server deletes only the
// dashboard that was read: when someone stored it again since, it stays (409) and the person is told, with an
// Outdated, so a delete never takes a chart with it that the page did not show.
// A delete the server refuses (409) or has nothing for (404) reads the list again, and what the list holds decides,
// not the server's sentence. When the person has no dashboard of the name any more, the delete is done, with a
// Gone. That holds for the person's own dashboard that is gone while the project has one of its name too, which a
// server answers 409, with a sentence that names shared=true, or 404: the project's dashboard is another one, and
// nothing here asks for it.
export async function deleteDashboard(s: Pick<Stored, 'name' | 'shared'> & { updatedAt?: string }): Promise<Deleted> {
  let status: number;
  try {
    return await api.send<Deleted>('DELETE', pathOf({ name: s.name, shared: false }), undefined, {
      query: { shared: s.shared ? 'true' : undefined, expected_updated_at: s.updatedAt },
    });
  } catch (e) {
    if (!(e instanceof ApiError) || (e.status !== 409 && e.status !== 404)) throw e;
    status = e.status;
  }
  const label = viewWords(s.name);
  const { views } = await api.get<ViewList>('/admin/v1/views');
  // The list holds the project's views and the person's own, so a view with an owner is theirs.
  const named = views.filter((v) => v.page === 'dashboard' && v.name === s.name);
  if (status === 409 && named.some((v) => (v.owner === '') === s.shared)) {
    throw new Outdated(`Someone changed the dashboard ${label} since this page read it. Look at what it holds now, then delete it again.`);
  }
  throw new Gone(goneWords(s, views));
}

// The saved views of a list or of a chart open large (pages calls, traces and analytics) are written as a
// dashboard is: each write says what it expects to find stored, so a view someone stored since the page read the
// list is never replaced or deleted unseen. A view has no history to bring it back from.
type ViewPage = Exclude<SavedView['page'], 'dashboard'>;
// listed is the view of a name and group in a list of views. The list holds the project's views and the person's
// own, so a view with an owner is theirs.
const listed = (views: SavedView[], v: { name: string; shared: boolean }): SavedView | undefined =>
  views.find((x) => x.name === v.name && (x.owner === '') === v.shared);

// ViewGone is the refusal of Save changes over a view that was deleted since the page read it. The picker says
// its sentence as any other ViewRefused; a page that names the view in its address lets go of the name.
export class ViewGone extends ViewRefused {}

// saveView stores a page's view the way ViewPicker says the person asked, and answers it as stored. read is the
// page's own views as it last read them.
//   new      no view of the name was in the list: it is stored only when none is stored still (expected_absent).
//   replace  the person agreed to replace the one in the list: it is stored over whatever is there.
//   changes  Save changes over the open view: it is stored only over the view that was read (expected_updated_at).
//            A view of that name and group the list read does not hold was never read: nothing is sent, and the
//            refusal is the one of a view deleted since (ViewGone).
// A save that does not say how is one of the two that ask the server first: changes over a view the list holds,
// else new. When the server refuses one of those two (409) the list is read again, and a ViewRefused says what
// stood in the way. One refusal is thrown as it came, for the picker to say and to ask about: a new view under a
// name a view of this page was saved under since.
export async function saveView(
  v: { name: string; shared: boolean; page: ViewPage; query: SavedView['query'] }, how: SaveHow | undefined, read: SavedView[],
): Promise<SavedView> {
  const was = listed(read, v);
  const kind = how ?? (was ? 'changes' : 'new');
  const label = viewWords(v.name);
  const gone = () => new ViewGone(`The view ${label} was deleted since this page read it. Save this page as a new view to keep it.`);
  if (kind === 'changes' && !was) throw gone();
  const expects = kind === 'new' ? { expected_absent: true } : kind === 'changes' && was?.updated_at ? { expected_updated_at: was.updated_at } : {};
  let refusal: ApiError;
  try {
    return await api.send<SavedView>('PUT', pathOf(v), { page: v.page, query: v.query, ...expects });
  } catch (e) {
    if (kind === 'replace' || !(e instanceof ApiError) || e.status !== 409) throw e;
    refusal = e;
  }
  const { views } = await api.get<ViewList>('/admin/v1/views');
  const now = listed(views, v);
  if (kind === 'new') {
    // A dashboard or another page's view took the name: there is nothing here to replace.
    if (now && now.page !== v.page) {
      throw new ViewRefused(`${label} is ${now.page === 'dashboard' ? 'a dashboard' : now.page === 'analytics' ? 'a saved chart view' : `a view of the ${now.page} page`} now. Pick another name.`);
    }
    throw refusal;
  }
  if (now?.page !== v.page) throw gone();
  throw new ViewRefused(`Someone changed the view ${label} since this page read it. Save changes again to replace what it holds now, or save this page as a new view.`);
}

// deleteView deletes a page's view as the page read it, and answers whether it did: false says the view was
// deleted already, which is what the person asked for. With the updated_at that was read the server deletes only
// that view: stored again since, it stays (409) and a ViewRefused says so. As in deleteDashboard, a view the server
// has none of (404) is gone, and a refusal reads the list again, where what the list holds decides: the person's
// own view that is gone while the project has one of its name is gone, and nothing here asks for the project's.
// A view of that name and group the list read does not hold, of this page, was never read, as in saveView: there is
// no updated_at to name, and a delete by name alone would take a view nobody here has seen, or another page's.
// Nothing is sent. The list is read again and decides the same way: a view it holds now stays, with a ViewRefused,
// and one it does not hold is gone.
export async function deleteView(v: { name: string; shared: boolean; page: ViewPage }, read: SavedView[]): Promise<boolean> {
  const was = listed(read.filter((x) => x.page === v.page), v);
  if (was) {
    try {
      await api.send<Deleted>('DELETE', pathOf({ name: v.name, shared: false }), undefined, {
        query: { shared: v.shared ? 'true' : undefined, expected_updated_at: was.updated_at },
      });
      return true;
    } catch (e) {
      if (!(e instanceof ApiError) || (e.status !== 409 && e.status !== 404)) throw e;
      if (e.status === 404) return false;
    }
  }
  const { views } = await api.get<ViewList>('/admin/v1/views');
  if (!listed(views.filter((x) => x.page === v.page), v)) return false;
  const label = viewWords(v.name);
  throw new ViewRefused(was
    ? `Someone changed the view ${label} since this page read it. Look at what it holds now, then delete it again.`
    : `The view ${label} was saved since this page read its views. Look at what it holds now, then delete it again.`);
}

// moved is the list with the item at from put at to; a place outside the list leaves it as it is.
export function moved<T>(list: T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length) return list;
  const out = [...list];
  out.splice(to, 0, ...out.splice(from, 1));
  return out;
}
