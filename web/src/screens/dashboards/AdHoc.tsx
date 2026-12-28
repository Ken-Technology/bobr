// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A chart the address describes, open large over a dashboard: what the Analytics page was. useAdHoc reads it
// from the address and gives Board what it draws: the chart, and the chart's own toolbar over its plot (the
// saved views, the metric and the grouping, the filter).
import { useEffect, useRef } from 'react';
import { can, useSession } from '../../session/session';
import { navigate, replaceHash } from '../../shell/route';
import { Combobox, type Option } from '../../ui/Combobox';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { ViewPicker, viewWords } from '../../ui/ViewPicker';
import { BYS, grainFor, isPreset, savedNamed, saveQuery, type SavedView, type ViewList } from '../analytics/analytics';
import { TRACE_FIELDS } from '../traces/filterKeys';
import { byFor, bysOf, traceMeasure } from '../traces/list';
import { METRICS, sentence } from './AddChart';
import { type DashAddress, dashHref } from './address';
import { adhocHref, chartOf, editedSince, type Named, namedOf, openView, viewOf } from './adhoc';
import type { AdHoc } from './Board';
import { DASH_FIELDS } from './DashBar';
import { deleteView, saveView, takenElsewhere, ViewGone } from './store';

export function useAdHoc({ address: a, query, list }: {
  address: DashAddress;
  query: URLSearchParams;
  list: { data?: ViewList; error?: unknown; reload(): void }; // GET /admin/v1/views, every page's
}): AdHoc | undefined {
  const session = useSession();
  const me = session.principal?.name ?? '';
  const named = namedOf(query);
  const all = list.data?.views;
  // had is the view this chart had under a name: one a list it read held, or one saved here, with the list as it
  // was then (before). A view saved here is open before a list holds it, but only until the list is read again:
  // from then on the list decides, so a view deleted elsewhere since does not stay in the address.
  const had = useRef<{ name: string; before?: SavedView[] }>(undefined);
  // An address that names a view and no measure is the view itself: it waits for the list, then opens as the
  // view holds it. A name no analytics view has is dropped: without a word when this chart never had such a view
  // (a mistyped name, another page's view), and with one line when it had, as Calls and Traces say it. The
  // chart, its filter and its range stay. Each replaces the entry, so Back does not bounce.
  const bare = named?.view !== undefined && !query.has('measure');
  const at = named ? adhocHref(a, named) : '';
  useEffect(() => {
    if (!named?.view) return;
    const plain = adhocHref(a, { ...named, view: undefined });
    if (!all) {
      // The list did not load: the chart opens without the view, and the picker says why.
      if (bare && list.error !== undefined) replaceHash(plain);
      return;
    }
    const s = savedNamed(named.view, all);
    if (s?.page === 'analytics') {
      had.current = { name: s.name };
      if (bare) replaceHash(openView(s, all, a, named, new Date()));
      return;
    }
    const known = had.current?.name === named.view;
    if (known && had.current?.before === all) return;
    replaceHash(plain);
    if (!known) return;
    had.current = undefined;
    toast(`The view ${viewWords(named.view)} was deleted.`);
  }, [all, at, bare, list.error]);
  if (!named || bare) return undefined;

  const views = (all ?? []).filter((v) => v.page === 'analytics');
  const shown = named.view === undefined ? undefined : views.find((v) => v === savedNamed(named.view!, all ?? []));
  const go = (n: Named, next: DashAddress = a) => navigate(adhocHref(next, n));
  // The groupings of the metric's grain, in the words of the Add chart sheet.
  const dims: Option[] = (bysOf(named.measure) ?? BYS).map((b) => ({ value: b.name, label: sentence(b.name) }));
  return {
    chart: chartOf(named),
    open: { compare: a.compare ?? 'previous', order: a.order ?? 'value' },
    // Compare and Order replace the entry, as they do for a dashboard's own chart: Back closes the chart.
    onOpen: (o) => replaceHash(adhocHref({ ...a, compare: o.compare === 'week' ? 'week' : undefined, order: o.order === 'change' ? 'change' : undefined }, named)),
    onClose: () => navigate(dashHref({ ...a, chart: undefined, compare: undefined, order: undefined })),
    href: (next) => adhocHref(next, named),
    controls: (
      <Toolbar label="Chart" className="dash-pick">
        <ViewPicker views={views.map((v) => ({ name: v.name, owner: v.owner, preset: isPreset(v) }))} me={me} canChange={can(session, 'change')}
          current={shown?.name} dirty={shown ? editedSince(shown, a, named) : undefined} error={list.error}
          // A name is one view on every page, and the person's own opens before a shared one: a name a
          // dashboard or another page's view has would replace it, or open in its place there.
          taken={(name) => takenElsewhere(name, 'analytics', all ?? [], me)}
          onPick={(name, shared) => {
            const s = views.find((v) => v.name === name && (shared ? v.owner === '' : v.owner === me));
            if (s) navigate(openView(s, all ?? [], a, named, new Date()));
          }}
          // The picker asks before it replaces a chart's view; "Save changes" writes over the open one. Each write
          // says what this page read (saveView, deleteView), so a view someone stored since is not replaced or
          // deleted unseen; refused, the list is read again.
          onSave={async (name, shared, how) => {
            await saveView({ name, shared, page: 'analytics', query: saveQuery(viewOf(a, named)) }, how, views).catch((e: unknown) => {
              // The open view is gone and the picker says so: the address lets go of it here, with no second line.
              if (e instanceof ViewGone && name === named.view) {
                had.current = undefined;
                replaceHash(adhocHref(a, { ...named, view: undefined }));
              }
              throw e;
            }).finally(list.reload);
            had.current = { name, before: all };
            go({ ...named, view: name });
            toast(`Saved the view ${viewWords(name)}.`);
          }}
          onDelete={async (name, shared) => {
            const deleted = await deleteView({ name, shared, page: 'analytics' }, views).finally(list.reload);
            if (had.current?.name === name) had.current = undefined;
            // A name in both groups is open as the person's own.
            if (name === named.view && shared === !views.some((v) => v.name === name && v.owner === me)) go({ ...named, view: undefined });
            toast(deleted ? `Deleted the view ${viewWords(name)}.` : `The view ${viewWords(name)} was already deleted.`);
          }} />
        <Combobox className="dash-sel" aria-label="Metric" value={named.measure} options={METRICS}
          onChange={(m) => m && go({ ...named, measure: m, grain: grainFor(named.grain, m), by: byFor(m, named.by) })} />
        <span className="dash-by" aria-hidden="true">by</span>
        <Combobox className="dash-sel" aria-label="Group by" value={named.by} options={dims} onChange={(by) => by && go({ ...named, by })} />
        {/* The dashboard's filter, within reach: the peek covers the dashboard's bar on a phone. */}
        <FilterBuilder fields={traceMeasure(named.measure) ? TRACE_FIELDS : DASH_FIELDS} value={a.where} onChange={(w) => go(named, { ...a, where: w.trim() })} />
      </Toolbar>
    ),
  };
}
