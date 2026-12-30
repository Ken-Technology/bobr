// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One dashboard, drawn: the section's header, the strip of dashboards, the bar, the stat tiles of a
// dashboard that has them, and the grid; and over them the chart a person opened large. The address holds
// the range, the grouping, the filter and the open chart.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import type { APIKey, CallList } from '../../api/types';
import { delta, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import type { Rest } from '../../ui/charts/fold';
import { termOf } from '../../ui/filter';
import { Button, EmptyState } from '../../ui/kit';
import { StatTile } from '../../ui/StatTile';
import { columnOf, drillQuery, formatValue, totalOf, useFailedAttempts } from '../analytics/analytics';
import { FIRST_CALL } from '../calls/SendCall';
import { kindOf } from '../keys/spenders';
import { callsHref, type DashAddress, dashHref, GROUP_OPTIONS } from './address';
import { ChartPeek } from './ChartPeek';
import { DashBar, DashRange } from './DashBar';
import { DashGrid } from './DashGrid';
import type { Open } from './peek';
import { type Plan, planFor, readAs, type Scope, windowOf } from './plan';
import { cardOf, type ChartDef, type Dashboard, everyKey } from './presets';
import { type Answer, useClock, useDashboard } from './useDashboard';

// AdHoc is a chart the address describes itself, open large over the dashboard in place of one of its own:
// the page that names it gives the chart, what it draws over the plot and in the peek's bar, where its compare,
// order and close go, and its address, so a change of range or filter keeps it open.
export interface AdHoc {
  chart: ChartDef;
  open: Open;
  onOpen(o: Open): void;
  onClose(): void;
  href(a: DashAddress): string; // the address of this chart open over the dashboard at a
  controls?: ReactNode;
  actions?: ReactNode;
}

// The window before a range, in words: "vs the 7 days before" beside a change, "Compared with the 7 days before" in a
// tooltip. A fixed window's, and any other range's, is "the window before".
const EARLIER: Record<string, string> = { '24h': 'the 24 hours before', '7d': 'the 7 days before', '30d': 'the 30 days before' };

// The measures that count the calls that ended failed or refused. Their link, the call list, filters attempts, so it
// lists every call with an attempt that failed, also one the next vendor then answered.
const ENDED_FAILED = new Set(['error_rate', 'failed_calls']);

// DashTile is one tile over the grid, a link to the calls behind its number (drill). before is the tile's value in
// the window before, in words ("13,040 before"): its note, which the tile draws on the change's line (StatTile
// noteBeside, which the row gives every tile of it alike), so a tile says its comparison once. Which window that is (against) is the note's tooltip and a part of
// the tile's name. An error rate also says there how many calls its link lists, since those are more than the rate
// counts: "Opens 96 calls with a failed attempt". The count is asked with the dashboard's
// own questions and the tile waits for it, so the row does not grow after it is drawn. A row where a tile has no
// window before to name gets no before, and then only the error rate has a note line, the count itself: its link
// lists more calls than its rate counts whatever the window before held.
function DashTile({ measure, drill, before, against, ...tile }: Omit<Parameters<typeof StatTile>[0], 'href' | 'note'> & {
  measure: string; drill: { q: string; since: string; until: string }; before?: string; against: string;
}) {
  const listed = useFailedAttempts(ENDED_FAILED.has(measure) ? drill : null);
  if (tile.value === NONE || tile.loading) return <StatTile {...tile} loading={tile.loading || listed.loading} href={callsHref(drill)} />;
  const count = listed.n ? listed.words : undefined;
  return <StatTile {...tile} loading={listed.loading} note={before ?? count}
    noteTitle={before === undefined ? undefined : `Compared with ${against}${count ? `. Opens ${count}` : ''}`} href={callsHref(drill)} />;
}
// How a comparison names the range and the window before it in a chart's legend. A fixed window has no such words.
const WORDS: Record<string, [string, string]> = {
  '24h': ['Last 24 hours', 'Previous 24 hours'], '7d': ['Last 7 days', 'Previous 7 days'], '30d': ['Last 30 days', 'Previous 30 days'],
};

// useCards sends what a dashboard's cards draw and gives each card its own answer, by the chart's key: its request's,
// read as the chart reads it when the plan had it share an answer of another shape (readAs), with the keys the card
// does not name added up where they can be (cardOf). restOf is what each chart then says of its rest, by the
// chart's key too: a title is any text, and two charts of a dashboard may have the same one.
export function useCards(charts: ChartDef[], plan: Plan, waiting = false): {
  answerOf(id: string): Answer; reload(): void; cards: { plan: Plan; answerOf(key: string): Answer }; restOf(key: string): Rest | undefined;
} {
  const { answerOf, reload } = useDashboard(waiting ? [] : everyKey(plan.requests));
  const answers: Record<string, Answer> = {};
  const rests = new Map<string, Rest | undefined>();
  for (const c of charts) {
    const a = answerOf(plan.of[c.key]);
    const card = a.data && cardOf(c, readAs(plan.reads?.[c.key], a.data), plan.sides?.[c.key]);
    answers[c.key] = card ? { ...a, data: card.data } : a;
    rests.set(c.key, card?.rest);
  }
  return {
    answerOf, reload, restOf: (key) => rests.get(key),
    cards: { plan: { ...plan, of: Object.fromEntries(charts.map((c) => [c.key, c.key])) }, answerOf: (key) => answers[key] ?? { loading: true } },
  };
}

export function Board({ dashboard: d, address: a, tabs, actions, cardActions, empty, adhoc }: {
  dashboard: Dashboard;
  address: DashAddress;
  tabs: ReactNode; // the strip of dashboards
  actions?: ReactNode; // the header's buttons
  cardActions?(c: ChartDef): ReactNode; // a card's own controls, after its total and before its expand control
  empty?: ReactNode; // drawn for a dashboard with no chart
  adhoc?: AdHoc; // a chart that is not one of the dashboard's, open large over it
}): ReactElement {
  const session = useSession();
  // The window moves with the range, not with a re-render, a grouping or a filter.
  const clock = useClock(`${a.name} ${a.range} ${a.since ?? ''} ${a.until ?? ''}`);
  // caller is a key's name, an agent's or an API key's. Who may list the keys sees the Agents preset narrowed
  // to the agents' names; everyone else sees every caller, and the cards say "by caller".
  const narrow = d.preset && d.name === 'agents' && can(session, 'admin');
  const keys = useApi<APIKey[]>(narrow ? '/admin/v1/keys' : null);
  const agents = narrow ? (keys.data ?? []).filter((k) => kindOf(k) === 'agent').map((k) => k.name) : [];
  // own is the grouping with none in the address: the preset's, or each chart's own on a stored dashboard.
  const own = d.preset ? (d.by ?? 'none') : 'own';
  const group = a.group === undefined ? own : (a.group ?? 'none');
  // Where the callers are the agents, the cards say "By agent": the bar's row for that grouping says Agent too.
  const offered = agents.length ? GROUP_OPTIONS.map((o) => (o.value === 'caller' ? { ...o, label: 'Agent' } : o)) : GROUP_OPTIONS;
  const groups = d.preset ? offered : [{ value: 'own', label: 'As saved' }, ...offered];
  const where = [agents.length ? termOf({ key: 'caller', op: 'eq', values: agents }) : '', a.where.trim()].filter(Boolean).join(' ');
  const scope: Scope = {
    ...windowOf(a, clock.now), by: group === 'own' ? undefined : group === 'none' ? null : group, where, compare: d.tiles.length > 0,
  };
  const plan = planFor(d, scope);
  // The Agents preset waits for the keys, so it asks once and not again with the names.
  const waiting = narrow && keys.loading;
  const { answerOf, reload, cards, restOf } = useCards(d.charts, plan, waiting);
  const answers = plan.requests.map((r) => answerOf(r.id));
  // A filter of the address that the server refuses fails every request the same way: it is said once, for the
  // page, with the way to clear it. A request refused with no filter in the address, or beside one that was
  // answered, is its chart's own (a key or a filter of its own that its grain does not have): its card says so.
  const refusal = answers.map((x) => x.error).find((e): e is ApiError => e instanceof ApiError && e.status === 400);
  const refused = a.where.trim() && !answers.some((x) => x.data !== undefined) ? refusal : undefined;
  // A preset with no row in any answer is one empty page. A stored dashboard draws its cards whatever they
  // hold: each says its own empty state, and keeps the menu that changes or removes its chart.
  const none = !waiting && answers.length > 0 && answers.every((x) => x.data !== undefined && x.data.rows.length === 0);
  const blank = d.preset && none;
  // A stored dashboard whose every card has nothing to draw keeps the way to ask again that the one empty page
  // has, under its cards. Not under a filter of the address: the bar holds it, and clearing it there is the way on.
  const again = !d.preset && none && !a.where.trim();
  // A preset with nothing to draw and no filter may be a project that has not sent a call yet: one call of any
  // time is asked for, to know. Then the way on is the first call, not asking the range again. A project's own
  // dashboard is never one empty page, and keeps its header's one filled button, Add chart: it is not asked.
  const unfiltered = blank && !a.where.trim();
  const ledger = useApi<CallList>(unfiltered ? '/admin/v1/calls' : null, { limit: 1 });
  const asking = unfiltered && ledger.loading;
  const first = unfiltered && ledger.data !== undefined && ledger.data.calls.length === 0;
  const byLabel = agents.length ? 'agent' : undefined;
  // The tiles' numbers, from the totals of the answers the cards read.
  const tiles = d.tiles.map((m) => {
    const c = d.charts.find((x) => x.query.measures?.[0] === m);
    const res = c ? answerOf(plan.of[c.key]) : undefined;
    return { m, c, res, t: res?.data && totalOf(res.data, m) };
  });
  // Every tile of the row has the same lines: the value before is said beside the change only when each tile has a
  // window before to name there, and the change then says no "vs" of its own. What the error rate's link lists is
  // said either way (DashTile).
  const noted = tiles.every((x) => x.t && x.t.value !== null && x.t.previous !== undefined);
  const against = a.since && a.until ? 'the window before' : (EARLIER[a.range] ?? 'the window before');
  const words = a.since && a.until ? undefined : WORDS[a.range];
  // A change of range, grouping or filter keeps an open chart open.
  const go = (patch: Partial<DashAddress>) => navigate((adhoc ? adhoc.href : dashHref)({ ...a, ...patch }));
  // Closing a chart, or stepping to another, drops how it compared and ranked.
  const shut = { chart: undefined, compare: undefined, order: undefined };
  const onRange = (range: string) => go({ range, since: undefined, until: undefined });
  // A custom range from the chip is a fixed window, which wins over the range in the address.
  const onDates = (since: string, until: string) => go({ since, until });
  const clear = <Button onClick={() => go({ where: '' })}>Clear filter</Button>;
  const refresh = () => {
    clock.refresh();
    reload();
  };
  // A card opens its chart large, over the dashboard: chart=<key> in the address.
  const expandFor = (c: ChartDef): string => dashHref({ ...a, ...shut, chart: c.key });
  const at = d.charts.findIndex((c) => c.key === a.chart);
  const opened = at < 0 ? undefined : d.charts[at];
  // Previous and Next replace the address, as Compare and Order do: Back closes the chart and never replays
  // each one a person stepped through.
  const step = (to: ChartDef) => replaceHash(dashHref({ ...a, ...shut, chart: to.key }));
  // The open chart covers the dashboard's bar on a phone, so its own bar has the range chip too.
  const range = <DashRange address={a} onRange={onRange} onDates={onDates} />;

  return (
    <div className="dash">
      <SectionHeader tab="dashboards" actions={actions} />
      <div className="dash-bar">
        {tabs}
        <DashBar address={a} group={group} groups={groups}
          onRange={onRange} onDates={onDates}
          onGroup={(g) => go({ group: g === own ? undefined : g === 'none' ? null : g })}
          onWhere={(w) => go({ where: w })} />
      </div>
      <div className="dash-body">
        {refused ? <EmptyState icon="warn" title="This filter cannot run" action={clear}>{refused.message}</EmptyState>
          : d.charts.length === 0 ? empty
          : blank && a.where.trim() ? <EmptyState icon="filter" title="No calls match this filter" action={clear}>Clear the filter to see every call in the range.</EmptyState>
          : asking ? <div className="dash-wait" role="status" aria-label="Loading the dashboard" />
          : first ? <EmptyState icon="chart" title="No calls yet" {...FIRST_CALL}>Every call that goes through the gateway is counted here within a minute.</EmptyState>
          : blank ? <EmptyState icon="chart" title="No calls in this range" action={<Button onClick={refresh}>Refresh</Button>}>Calls made through bobr show up here within a minute.</EmptyState>
          : (
            <>
              {d.tiles.length > 0 && (
                <div className="tiles dash-tiles">
                  {tiles.map(({ m, c, res, t }) => {
                    const unit = res?.data ? columnOf(res.data, m).unit : undefined;
                    // The change against the window before, when that window had a value to compare with. Without
                    // one (a request that failed, a window before with nothing in it) the tile says no "vs".
                    const change = t && t.value !== null && t.previous ? delta((t.value - t.previous) / t.previous) : undefined;
                    return (
                      <DashTile key={m} measure={m} label={c?.title ?? m} loading={!res || res.loading}
                        value={t && unit ? formatValue(t.value, unit) : NONE}
                        before={noted && t && unit ? `${formatValue(t.previous!, unit)} before` : undefined} noteBeside={noted}
                        delta={change ? { text: change, tone: 'neutral' } : undefined}
                        hint={change && !noted ? `vs ${against}` : undefined} against={against}
                        drill={drillQuery({ where, by: [], keys: [], measure: m, since: scope.since, until: scope.until })} />
                    );
                  })}
                </div>
              )}
              <DashGrid charts={d.charts} scope={scope} plan={cards.plan} answerOf={cards.answerOf} restOf={restOf} reload={reload} now={clock.now}
                expandFor={expandFor} byLabel={byLabel} cardActions={cardActions}
                words={words} />
              {again && (
                <p className="dash-again">
                  <span>Calls made through bobr show up here within a minute.</span>
                  <Button size="sm" onClick={refresh}>Refresh</Button>
                </p>
              )}
            </>
          )}
      </div>
      {waiting ? null : adhoc ? (
        // A chart of its own ranks its keys by its own measure, not by the dashboard's.
        <ChartPeek dashboard={{ lead: adhoc.chart.query.measures?.[0] ?? d.lead }} chart={adhoc.chart} scope={scope} now={clock.now} byLabel={adhoc.chart.query.by?.[0] === 'caller' ? byLabel : undefined} words={words}
          open={adhoc.open} onOpen={adhoc.onOpen} onClose={adhoc.onClose} controls={adhoc.controls} actions={<>{adhoc.actions}{range}</>} />
      ) : opened && (
        <ChartPeek key={opened.key} dashboard={d} chart={opened} scope={scope} now={clock.now} byLabel={byLabel} words={words}
          open={{ compare: a.compare ?? 'previous', order: a.order ?? 'value' }}
          onOpen={(o) => replaceHash(dashHref({ ...a, compare: o.compare === 'week' ? 'week' : undefined, order: o.order === 'change' ? 'change' : undefined }))}
          onClose={() => go(shut)} position={`${at + 1} of ${d.charts.length}`} actions={range}
          onPrev={at > 0 ? () => step(d.charts[at - 1]) : undefined}
          onNext={at < d.charts.length - 1 ? () => step(d.charts[at + 1]) : undefined} />
      )}
    </div>
  );
}
