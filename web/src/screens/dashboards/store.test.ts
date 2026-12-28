// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type ApiRequest, setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import type { SavedView } from '../analytics/analytics';
import { viewFixtures } from '../analytics/fixtures';
import type { DashboardChart } from './presets';
import { ApiError } from '../../api/client';
import { ViewRefused } from '../../ui/ViewPicker';
import {
  added, changeDashboard, createDashboard, dashboardOf, deleteDashboard, deleteView, Gone, goneWords, MAX_CHARTS, moved, nameProblem, Outdated, placeOf, putBack, removed,
  replaced, saveDashboard, saveView, shifted, type Stored, storedOf, Taken, takenElsewhere, ViewGone,
} from './store';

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
    // Each with the updated_at it was read with, which a save names.
    expect(storedOf(views, ME)).toEqual([
      { name: 'ops', shared: true, charts: [], updatedAt: '2026-11-24T00:00:00Z' },
      { name: 'team', shared: false, charts: [chart, chart], updatedAt: '2026-11-24T00:00:00Z' },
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
    expect(nameProblem('cost-by-operation', true, views, ME)).toBe('Cost by operation is a saved chart view. Pick another name.');
    expect(nameProblem('cost-by-operation', false, views, ME)).toBe('Cost by operation is a saved chart view. Pick another name.');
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
    // One that was read names the updated_at it was read with, as it came: the server refuses the save when it moved.
    await saveDashboard({ name: 'mine', shared: false, charts: [chart], updatedAt: '2026-11-24T00:00:00.123456Z' });
    // A new one says so: the server stores it only when no dashboard of the name is there.
    await createDashboard({ name: 'support team', shared: true, charts: [] });
    // A delete names the updated_at that was read too, in the address, beside shared for the project's.
    await deleteDashboard({ name: 'support team', shared: true, updatedAt: '2026-11-24T00:00:00.123456+01:00' });
    expect(sent.map((r) => [r.method, r.path, r.query.toString(), r.body ? JSON.parse(r.body) : undefined])).toEqual([
      ['PUT', '/admin/v1/views/support%20team?shared=true', '', { page: 'dashboard', query: {}, charts: [chart] }],
      ['PUT', '/admin/v1/views/mine', '', { page: 'dashboard', query: {}, charts: [] }],
      ['DELETE', '/admin/v1/views/mine', '', undefined],
      ['PUT', '/admin/v1/views/mine', '', { page: 'dashboard', query: {}, charts: [chart], expected_updated_at: '2026-11-24T00:00:00.123456Z' }],
      ['PUT', '/admin/v1/views/support%20team?shared=true', '', { page: 'dashboard', query: {}, charts: [], expected_absent: true }],
      ['DELETE', '/admin/v1/views/support%20team', 'shared=true&expected_updated_at=2026-11-24T00%3A00%3A00.123456%2B01%3A00', undefined],
    ]);
  });

  it('are made only under a name no one took since the list was read, and say what has it now', async () => {
    // The list this page read had no Team; someone else stored the project's dashboard Team, with a chart, since.
    const stored = [view('team', '', 'dashboard', [chart]), view('errs', ME, 'traces')];
    setTransport(fixtureTransport(viewFixtures(stored)));
    const refused = await createDashboard({ name: 'team', shared: true, charts: [] }).catch((e: unknown) => e);
    expect(refused).toBeInstanceOf(Taken);
    expect((refused as Error).message).toBe('A dashboard named Team exists now.');
    // Their chart is still there: nothing was stored over it.
    expect(stored[0].charts).toEqual([chart]);
    // A view of another page that took the name is named as what it is.
    const other = await createDashboard({ name: 'errs', shared: false, charts: [] }).catch((e: unknown) => e);
    expect(other).toBeInstanceOf(Taken);
    expect((other as Error).message).toBe('Errs is a view of the traces page now. Pick another name.');
    // A free name is stored, and one's own beside the project's of the same name.
    expect((await createDashboard({ name: 'new-one', shared: true, charts: [] })).owner).toBe('');
    expect((await createDashboard({ name: 'team', shared: false, charts: [chart] })).owner).toBe(ME);
  });

  it('are deleted only as they were read, and the delete answers what was stored', async () => {
    const stored = [view('team', '', 'dashboard', [chart])];
    setTransport(fixtureTransport(viewFixtures(stored)));
    const mine = storedOf(stored, ME)[0];
    // Someone else adds a chart: the delete that names what this page read is refused, and both charts stay.
    stored[0] = { ...stored[0], charts: [chart, { ...chart, title: 'Errors' }], updated_at: '2026-11-24T00:05:00Z', updated_by: 'bo@example.com' };
    const refused = await deleteDashboard(mine).catch((e: unknown) => e);
    expect(refused).toBeInstanceOf(Outdated);
    expect((refused as Error).message).toBe('Someone changed the dashboard Team since this page read it. Look at what it holds now, then delete it again.');
    expect(stored[0].charts).toHaveLength(2);
    // Read again, it is deleted, and the answer holds both charts: what an Undo puts back.
    const gone = await deleteDashboard(storedOf(stored, ME)[0]);
    expect(gone.view?.charts?.map((c) => c.title)).toEqual(['Calls', 'Errors']);
    expect(stored).toEqual([]);
  });

  // The person's own Team is gone while the project has a Team. A server answers that delete 409 with a sentence
  // that names shared=true, or 404: either way the delete is done, and nothing sends the person on to the project's.
  const answers: [string, FixtureRoute[]][] = [
    ['as the demo answers', []],
    ['409', [{ method: 'DELETE', path: '/admin/v1/views/team', reply: () => ({ status: 409, body: { error: { code: 'conflict', message: "view team is the project's shared view, not your own: send the delete with shared=true" } } }) }]],
    ['404', [{ method: 'DELETE', path: '/admin/v1/views/team', reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'view team not found' } } }) }]],
  ];
  it.each(answers)("say the person's own dashboard was already deleted when it is gone and the project has one of its name: %s", async (_, routes) => {
    const stored = [view('team', '', 'dashboard', [chart])];
    const sent: ApiRequest[] = [];
    const send = fixtureTransport([...routes, ...viewFixtures(stored)]);
    setTransport((req) => {
      sent.push(req);
      return send(req);
    });
    const refused = await deleteDashboard({ name: 'team', shared: false, updatedAt: '2026-11-23T00:00:00Z' }).catch((e: unknown) => e);
    // A Gone, not an Outdated: there is nothing to look at and delete again.
    expect(refused).toBeInstanceOf(Gone);
    expect((refused as Error).message).toBe("Your dashboard Team was already deleted. The project's dashboard of that name is still there.");
    // The list was read again to know it, and the project's dashboard was never asked for.
    expect(sent.map((r) => [r.method, r.path, r.query.get('shared')])).toEqual([['DELETE', '/admin/v1/views/team', null], ['GET', '/admin/v1/views', null]]);
    expect(stored).toHaveLength(1);
  });

  it('say a dashboard was already deleted when the server has none of the name (404), the project\'s or the person\'s own', async () => {
    const stored = [view('mine', ME, 'traces')];
    setTransport(fixtureTransport(viewFixtures(stored)));
    const projects = await deleteDashboard({ name: 'team', shared: true, updatedAt: '2026-11-24T00:00:00Z' }).catch((e: unknown) => e);
    expect(projects).toBeInstanceOf(Gone);
    expect((projects as Error).message).toBe('The dashboard Team was already deleted.');
    const own = await deleteDashboard({ name: 'ops', shared: false, updatedAt: '2026-11-24T00:00:00Z' }).catch((e: unknown) => e);
    expect(own).toBeInstanceOf(Gone);
    expect((own as Error).message).toBe('Your dashboard Ops was already deleted.');
    // A view of another page that took the name since is no dashboard: the server refuses the delete (409), and
    // the dashboard is gone all the same. Their view stays.
    const other = await deleteDashboard({ name: 'mine', shared: false, updatedAt: '2026-11-23T00:00:00Z' }).catch((e: unknown) => e);
    expect(other).toBeInstanceOf(Gone);
    expect(stored).toHaveLength(1);
  });

  it("say a dashboard is gone in the delete's words, for a page that had it open: whose it was, and that the project's of the name stays", () => {
    // views holds the project's Team and Ops, and the person's own Team.
    expect(goneWords({ name: 'ops', shared: true }, views.filter((v) => v.name !== 'ops'))).toBe('The dashboard Ops was already deleted.');
    expect(goneWords({ name: 'team', shared: false }, views.filter((v) => v.owner !== ME))).toBe("Your dashboard Team was already deleted. The project's dashboard of that name is still there.");
    expect(goneWords({ name: 'solo', shared: false }, views)).toBe('Your dashboard Solo was already deleted.');
    // Another page's view of the name is no dashboard of the project's.
    expect(goneWords({ name: 'cost-by-operation', shared: false }, views)).toBe('Your dashboard Cost by operation was already deleted.');
  });

  it('move a chart to another place', () => {
    expect(moved(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c']);
    expect(moved(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b']);
    const list = ['a', 'b'];
    expect(moved(list, 0, 2)).toBe(list);
    expect(moved(list, -1, 0)).toBe(list);
  });
});

describe("a page's saved views, written as a dashboard is", () => {
  const query = { measures: ['calls'], where: 'status:error' };
  // The views as a page read them, and the list the demo keeps: what the test changes there was stored since.
  const open = (...views: SavedView[]) => {
    const stored = [...views];
    const sent: ApiRequest[] = [];
    const send = fixtureTransport(viewFixtures(stored));
    setTransport((req) => {
      sent.push(req);
      return send(req);
    });
    const writes = () => sent.filter((r) => r.method !== 'GET').map((r) => [r.method, r.path, r.query.toString(), r.body ? JSON.parse(r.body) : undefined]);
    return { read: [...views], stored, sent, writes };
  };

  it('store a new view only when none has the name, a change only over the view that was read, and a replace over whatever is there', async () => {
    const { read, stored, writes } = open(view('errs', ME, 'calls'));
    await saveView({ name: 'fresh', shared: true, page: 'calls', query }, 'new', read);
    await saveView({ name: 'errs', shared: false, page: 'calls', query }, 'changes', read);
    await saveView({ name: 'errs', shared: false, page: 'calls', query }, 'replace', read);
    // A save that does not say how asks the server first, by what the list holds: a change over a view in it, else a new one.
    await saveView({ name: 'other', shared: false, page: 'calls', query }, undefined, read);
    const errs = stored.find((v) => v.name === 'errs')!;
    await saveView({ name: 'errs', shared: false, page: 'calls', query }, undefined, [errs]);
    expect(writes()).toEqual([
      ['PUT', '/admin/v1/views/fresh?shared=true', '', { page: 'calls', query, expected_absent: true }],
      ['PUT', '/admin/v1/views/errs', '', { page: 'calls', query, expected_updated_at: '2026-11-24T00:00:00Z' }],
      ['PUT', '/admin/v1/views/errs', '', { page: 'calls', query }],
      ['PUT', '/admin/v1/views/other', '', { page: 'calls', query, expected_absent: true }],
      ['PUT', '/admin/v1/views/errs', '', { page: 'calls', query, expected_updated_at: errs.updated_at }],
    ]);
  });

  it('keep a view that was stored under a new name since the page read the list, and say what has the name', async () => {
    const { read, stored } = open();
    const theirs = { measures: ['calls'], where: 'vendor:fake-a' };
    stored.push({ ...view('errs', '', 'calls'), query: theirs }, view('board', ME, 'dashboard', [chart]), view('costs', ME, 'analytics'));
    // A view of this page: the server's refusal as it came, for the picker to say and to ask about.
    const taken = await saveView({ name: 'errs', shared: true, page: 'calls', query }, 'new', read).catch((e: unknown) => e);
    expect(taken).toBeInstanceOf(ApiError);
    expect((taken as ApiError).status).toBe(409);
    expect(stored[0].query).toEqual(theirs);
    // A dashboard or another page's view: there is nothing here to replace, and the sentence says what it is.
    const board = await saveView({ name: 'board', shared: false, page: 'calls', query }, 'new', read).catch((e: unknown) => e);
    expect(board).toBeInstanceOf(ViewRefused);
    expect((board as Error).message).toBe('Board is a dashboard now. Pick another name.');
    const costs = await saveView({ name: 'costs', shared: false, page: 'traces', query: { measures: ['traces'] } }, 'new', read).catch((e: unknown) => e);
    expect((costs as Error).message).toBe('Costs is a saved chart view now. Pick another name.');
    expect(stored.map((v) => [v.name, v.page])).toEqual([['errs', 'calls'], ['board', 'dashboard'], ['costs', 'analytics']]);
  });

  it('save no changes over a view the page never read: nothing is sent, and the refusal says the view is gone', async () => {
    // The page's list holds the person's own Errs. Save changes over the project's Errs, which that list does not
    // hold, has no view that was read to name: it is not written over whatever is stored there.
    const { read, stored, writes } = open(view('errs', ME, 'calls'));
    stored.push({ ...view('errs', '', 'calls'), query: { measures: ['calls'], where: 'vendor:fake-a' } });
    const gone = await saveView({ name: 'errs', shared: true, page: 'calls', query }, 'changes', read).catch((e: unknown) => e);
    expect(gone).toBeInstanceOf(ViewGone);
    expect((gone as Error).message).toBe('The view Errs was deleted since this page read it. Save this page as a new view to keep it.');
    expect(writes()).toEqual([]);
    expect(stored[1].query.where).toBe('vendor:fake-a');
  });

  it('keep a view that was stored again or deleted since it was read, and say which', async () => {
    const { read, stored } = open(view('errs', ME, 'calls'), view('team', '', 'calls'));
    stored[0] = { ...stored[0], query: { measures: ['calls'], where: 'vendor:fake-a' }, updated_at: '2026-11-24T00:05:00Z' };
    const changed = await saveView({ name: 'errs', shared: false, page: 'calls', query }, 'changes', read).catch((e: unknown) => e);
    expect(changed).toBeInstanceOf(ViewRefused);
    expect((changed as Error).message).toBe('Someone changed the view Errs since this page read it. Save changes again to replace what it holds now, or save this page as a new view.');
    expect(stored[0].query.where).toBe('vendor:fake-a');
    const kept = await deleteView({ name: 'errs', shared: false, page: 'calls' }, read).catch((e: unknown) => e);
    expect(kept).toBeInstanceOf(ViewRefused);
    expect((kept as Error).message).toBe('Someone changed the view Errs since this page read it. Look at what it holds now, then delete it again.');
    expect(stored).toHaveLength(2);
    // Deleted since: a change does not make it again, and a delete is done.
    stored.splice(1, 1);
    const gone = await saveView({ name: 'team', shared: true, page: 'calls', query }, 'changes', read).catch((e: unknown) => e);
    expect((gone as Error).message).toBe('The view Team was deleted since this page read it. Save this page as a new view to keep it.');
    // It is a refusal the picker says as any other, and one a page can tell from a view that was only changed.
    expect([gone instanceof ViewGone, gone instanceof ViewRefused, changed instanceof ViewGone]).toEqual([true, true, false]);
    expect(await deleteView({ name: 'team', shared: true, page: 'calls' }, read)).toBe(false);
    expect(stored.map((v) => v.name)).toEqual(['errs']);
    // Read as it is now, it is deleted, and the delete says so.
    expect(await deleteView({ name: 'errs', shared: false, page: 'calls' }, stored.slice())).toBe(true);
    expect(stored).toEqual([]);
  });

  it('delete no view the page never read: nothing is sent, the list is read again, and what it holds decides', async () => {
    // The page's list holds the person's own Errs. The project's Errs was stored since: the list does not hold it,
    // so a delete has no updated_at to name, and one by name alone would take a view nobody here has seen.
    const { read, stored, sent, writes } = open(view('errs', ME, 'calls'));
    stored.push({ ...view('errs', '', 'calls'), query: { measures: ['calls'], where: 'vendor:fake-a' } });
    const kept = await deleteView({ name: 'errs', shared: true, page: 'calls' }, read).catch((e: unknown) => e);
    expect(kept).toBeInstanceOf(ViewRefused);
    expect((kept as Error).message).toBe('The view Errs was saved since this page read its views. Look at what it holds now, then delete it again.');
    expect(sent.map((r) => [r.method, r.path])).toEqual([['GET', '/admin/v1/views']]);
    expect(stored).toHaveLength(2);
    // A view no list holds is deleted already, which is what the person asked for: still nothing is sent.
    expect(await deleteView({ name: 'team', shared: true, page: 'calls' }, read)).toBe(false);
    // Another page's view of the name is not this page's to delete, also when the list handed over holds it: it
    // stays, and for this page the view is gone.
    stored.push(view('board', ME, 'analytics'));
    expect(await deleteView({ name: 'board', shared: false, page: 'calls' }, read)).toBe(false);
    expect(await deleteView({ name: 'board', shared: false, page: 'calls' }, stored.slice())).toBe(false);
    expect(writes()).toEqual([]);
    expect(stored).toHaveLength(3);
  });

  // The person's own view is gone while the project has one of its name: 409 with a sentence that names shared=true
  // from one server, 404 from another. Neither sends the person on to the project's view.
  const refusals: [string, FixtureRoute[]][] = [
    ['as the demo answers', []],
    ['409', [{ method: 'DELETE', path: '/admin/v1/views/errs', reply: () => ({ status: 409, body: { error: { code: 'conflict', message: "view errs is the project's shared view, not your own: send the delete with shared=true" } } }) }]],
    ['404', [{ method: 'DELETE', path: '/admin/v1/views/errs', reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'view errs not found' } } }) }]],
  ];
  it.each(refusals)("take the person's own view that is gone as deleted, and never ask for the project's of its name: %s", async (_, routes) => {
    const stored = [view('errs', '', 'calls')];
    const sent: ApiRequest[] = [];
    const send = fixtureTransport([...routes, ...viewFixtures(stored)]);
    setTransport((req) => {
      sent.push(req);
      return send(req);
    });
    const read = [{ ...view('errs', ME, 'calls'), updated_at: '2026-11-23T00:00:00Z' }, ...stored];
    expect(await deleteView({ name: 'errs', shared: false, page: 'calls' }, read)).toBe(false);
    expect(sent.filter((r) => r.method === 'DELETE').map((r) => [r.path, r.query.toString()])).toEqual([['/admin/v1/views/errs', 'expected_updated_at=2026-11-23T00%3A00%3A00Z']]);
    expect(stored).toHaveLength(1);
  });
});

describe('one change to a dashboard two people have open', () => {
  const named = (title: string): DashboardChart => ({ title, type: 'line', span: 1, query: { measures: ['calls'] } });
  const [one, x, y] = [named('One'), named('X'), named('Y')];
  const titles = (charts: DashboardChart[]) => charts.map((c) => c.title);
  // The demo's views with the project's dashboard Team, as both people read it: what the test changes in views is
  // what the other person stored since.
  const open = (charts: DashboardChart[]) => {
    const views = [view('team', '', 'dashboard', charts)];
    const sent: ApiRequest[] = [];
    const send = fixtureTransport(viewFixtures(views));
    setTransport((req) => {
      sent.push(req);
      return send(req);
    });
    const mine = storedOf(views, ME)[0];
    // other stores the dashboard as someone else would: a later updated_at, these charts.
    const other = (now: DashboardChart[]) => {
      views[0] = { ...views[0], charts: now, updated_at: '2026-11-24T00:05:00.5Z', updated_by: 'bo@example.com' };
    };
    return { views, sent, mine, other, asked: () => sent.map((r) => `${r.method} ${r.path}`) };
  };

  it('is saved once when nobody else changed it, and answers the dashboard as it is stored now', async () => {
    const { views, mine, asked } = open([one]);
    const after = await changeDashboard(mine, added(x));
    expect(asked()).toEqual(['PUT /admin/v1/views/team?shared=true']);
    expect([after.name, after.shared, titles(after.charts)]).toEqual(['team', true, ['One', 'X']]);
    // The next change names what this one stored.
    expect(after.updatedAt).toBe(views[0].updated_at);
    expect(titles((await changeDashboard(after, added(y))).charts)).toEqual(['One', 'X', 'Y']);
  });

  it('is made again on what the dashboard holds now when someone else stored it first, so neither chart is lost', async () => {
    const { views, sent, mine, other, asked } = open([one]);
    other([one, x]);
    const after = await changeDashboard(mine, added(y));
    // Refused with what the page read, read again, then saved on the list that holds X.
    expect(asked()).toEqual(['PUT /admin/v1/views/team?shared=true', 'GET /admin/v1/views', 'PUT /admin/v1/views/team?shared=true']);
    expect(sent.filter((r) => r.method === 'PUT').map((r) => (JSON.parse(r.body!) as { expected_updated_at: string }).expected_updated_at))
      .toEqual(['2026-11-24T00:00:00Z', '2026-11-24T00:05:00.5Z']);
    expect(titles(views[0].charts!)).toEqual(['One', 'X', 'Y']);
    expect(titles(after.charts)).toEqual(['One', 'X', 'Y']);
  });

  it('follows its chart to where it is now: a removal, an edit and a move find it by what it is', async () => {
    for (const [change, want] of [
      [removed(one, 0), ['X', 'Y']],
      [replaced(one, 0, named('Uno')), ['X', 'Uno', 'Y']],
      [shifted(one, 0, 1), ['X', 'Y', 'One']],
      [putBack(named('Back'), 1), ['X', 'Back', 'One', 'Y']],
    ] as const) {
      const { views, mine, other } = open([one, y]);
      other([x, one, y]);
      await changeDashboard(mine, change);
      expect(titles(views[0].charts!)).toEqual(want);
    }
  });

  it('says so, and stores nothing, when the change cannot be made on what the dashboard holds now', async () => {
    const full = Array.from({ length: MAX_CHARTS }, (_, i) => named(`Calls ${i + 1}`));
    for (const [now, change, message] of [
      [[y], removed(one, 0), 'The chart One is no longer on the dashboard: it was changed or removed since this page read it.'],
      [[y], replaced(one, 0, named('Uno')), 'The chart One is no longer on the dashboard: it was changed or removed since this page read it.'],
      [[y], shifted(one, 0, 1), 'The chart One is no longer on the dashboard: it was changed or removed since this page read it.'],
      [[y, one], shifted(one, 0, 1), 'The chart One is the last chart now.'],
      [[y, one], shifted(y, 1, -1), 'The chart Y is the first chart now.'],
      [full, added(x), 'The dashboard holds 24 charts now, the most it can.'],
      [full, putBack(x, 0), 'The dashboard holds 24 charts now, the most it can.'],
    ] as const) {
      const { views, mine, other, asked } = open([one, y]);
      other([...now]);
      const failed = await changeDashboard(mine, change).catch((e: unknown) => e);
      expect(failed).toBeInstanceOf(Outdated);
      expect((failed as Error).message).toBe(message);
      expect(asked()).toEqual(['PUT /admin/v1/views/team?shared=true', 'GET /admin/v1/views']);
      expect(views[0].charts).toEqual(now);
    }
  });

  it('says so when the dashboard is gone, or is stored yet again while the change is made a second time', async () => {
    const gone = open([one]);
    gone.other([one, x]);
    gone.views.splice(0, 1, view('team', 'bo@example.com', 'dashboard', [one]));
    await expect(changeDashboard(gone.mine, added(y))).rejects.toThrow('The dashboard Team was deleted since this page read it.');

    // Someone stores it between the second read and the second save: one retry, then the person is told.
    const busy = open([one]);
    busy.other([one, x]);
    const send = fixtureTransport(viewFixtures(busy.views));
    setTransport(async (req) => {
      const out = await send(req);
      if (req.method === 'GET') busy.views[0] = { ...busy.views[0], updated_at: '2026-11-24T00:06:00Z' };
      return out;
    });
    const failed = await changeDashboard(busy.mine, added(y)).catch((e: unknown) => e);
    expect(failed).toBeInstanceOf(Outdated);
    expect((failed as Error).message).toBe('Someone else changed the dashboard Team at the same moment. Try again.');
    expect(titles(busy.views[0].charts!)).toEqual(['One', 'X']);
  });

  it('passes on any other refusal as it is, and reads nothing again', async () => {
    const { mine, asked } = open([one]);
    await expect(changeDashboard(mine, () => [{ ...one, title: '' }])).rejects.toThrow('charts[0].title is empty');
    expect(asked()).toEqual(['PUT /admin/v1/views/team?shared=true']);
    // A change that cannot be made on what the page itself holds is no one else's doing.
    const own = await changeDashboard({ ...mine, charts: [] } as Stored, removed(one, 0)).catch((e: unknown) => e);
    expect(own).not.toBeInstanceOf(Outdated);
    expect(asked()).toEqual(['PUT /admin/v1/views/team?shared=true']);
  });

  it('finds a chart at its old place first, then by what it is', () => {
    expect(placeOf([one, x, one], one, 2)).toBe(2);
    expect(placeOf([x, one, one], one, 0)).toBe(1);
    // The same chart whatever order its keys came in.
    expect(placeOf([x, { span: 1, query: { measures: ['calls'] }, type: 'line', title: 'One' }], one, 0)).toBe(1);
    expect(placeOf([x], one, 0)).toBe(-1);
  });
});

