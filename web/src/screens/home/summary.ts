// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Home's tiles and summary tables show, worked out from the answers of its reads: the numbers, each row's
// status and, for a row that is not green, why. Pure, so the page only draws what these return.
import type { APIKey, ApiObject, GroupSpec, OperationSpec, SettingsSpec, SpendReport } from '../../api/types';
import { count, delta, duration, money, NONE, percent } from '../../lib/format';
import { type KeyStateName, OVER, stateOf } from '../agents/columns';
import { OTHER, type QueryResult, type QuerySpec, windowFor } from '../analytics/analytics';
import { blockedCallers, type BudgetList, type BudgetStatus, shownState } from '../budgets/budgets';
import { byCaller, weekStart } from '../keys/spenders';
import { effectiveSettings } from '../registry/registry';
import { DASHBOARDS } from './links';
import { connectedAgents } from './steps';

export const ROWS = 5;
// UNHEALTHY is the share of an operation's calls, failed or on a second attempt, from which its row says so.
const UNHEALTHY = 0.05;

// Why is the pill after the name of a row that is not green.
export interface Why { text: string; tone: 'fail' | 'warn' }

// change is how a tile writes what moved: a share of the value before (spend, calls), or the difference itself,
// in points for a rate and in seconds for a time. worseUp: more of it is bad news, so a rise is red and a fall
// green. Spend and calls are neither.
const TILES: { measure: string; label: string; write(v: number): string; change?: 'pts' | 's'; worseUp: boolean }[] = [
  { measure: 'cost_usd', label: 'Spend', write: money, worseUp: false },
  { measure: 'calls', label: 'Calls', write: count, worseUp: false },
  { measure: 'error_rate', label: 'Error rate', write: percent, change: 'pts', worseUp: true },
  { measure: 'call_latency_p95_ms', label: 'p95 latency', write: duration, change: 's', worseUp: true },
];

// tileSpec is the one query behind the four tiles: the chart page's 24-hour window, and the window before it.
export function tileSpec(now: Date): QuerySpec {
  const { since, until } = windowFor({ measure: 'cost_usd', by: 'operation', range: '24h' }, now);
  return { grain: 'calls', measures: TILES.map((t) => t.measure), since, until, compare: 'previous' };
}

// measuresOf reads a measure out of a row of r by its name: the values come in the order of the measure columns.
function measuresOf(r: QueryResult | undefined): (list: (number | null)[] | undefined, measure: string) => number | undefined {
  const names = (r?.columns ?? []).filter((c) => c.kind === 'measure').map((c) => c.name);
  return (list, measure) => list?.[names.indexOf(measure)] ?? undefined;
}

// callsOf is the calls of the tiles' window, 0 before the answer.
export function callsOf(r: QueryResult | undefined): number {
  return measuresOf(r)(r?.totals.values, 'calls') ?? 0;
}

export interface Tile { key: string; label: string; value: string; delta?: { text: string; tone: 'ok' | 'fail' | 'neutral' }; hint?: string; href?: string }

// tilesOf writes the tiles. No answer yet is four blank tiles: a dash each. A window with no call is four too, and
// each says so under its dash (none: "No calls yet" for a project that never had one). A tile shows its value alone
// when the window before had no call, and spend or calls also when there was none of it to take a share of.
export function tilesOf(r: QueryResult | undefined, none = 'No calls'): Tile[] {
  const at = measuresOf(r);
  const calls = at(r?.totals.values, 'calls') ?? 0;
  const callsBefore = at(r?.totals.previous, 'calls') ?? 0;
  return TILES.map((t) => {
    const v = at(r?.totals.values, t.measure);
    if (!r || calls === 0 || v === undefined) return { key: t.measure, label: t.label, value: NONE, hint: r && calls === 0 ? none : undefined };
    const tile: Tile = { key: t.measure, label: t.label, value: t.write(v), href: DASHBOARDS[t.measure] };
    const before = at(r.totals.previous, t.measure);
    const d = at(r.totals.delta, t.measure);
    if (callsBefore > 0 && before !== undefined && d !== undefined && (t.change || before > 0)) {
      // A rate's and a time's change is the one between the two values as they are written (lib/format.ts delta,
      // between), so the line agrees with its tile, in the color of its sign. A change of nothing is not written:
      // a value written as the one before reads "No change vs 3.9 s", and two written apart the earlier one alone.
      const text = delta(t.change ? d : d / before, t.change, { now: v, before });
      const was = t.write(before);
      if (text) tile.delta = { text, tone: !t.worseUp ? 'neutral' : text.startsWith('+') ? 'fail' : 'ok' };
      tile.hint = !text && tile.value === was ? `No change vs ${was}` : `vs ${was}`;
    }
    return tile;
  });
}

// AgentStatus is an agent's state in the kit's status words (ui/status.ts), which give it its mark.
export type AgentStatus = KeyStateName;

export interface AgentRow { name: string; client?: string; calls: number; cost: number; status: AgentStatus; label: string; why?: Why }

// The states that are not green, each with why in a word.
const WHY: Partial<Record<AgentStatus, Why>> = { blocked: { text: 'quota blocked', tone: 'fail' }, stale: { text: 'stale', tone: 'warn' } };

// agentStatus is an agent's status from what Home has read: its key, and whether a spent quota blocks it. The
// rule is the Agents list's (stateOf): blocked, never used, used in the last 15 minutes, quiet for more than a
// week. label is the state with its fact, for the mark's name and tooltip. calls is the agent's calls of the week:
// with them, an agent whose last use the server has not written yet is active, as in the list.
export function agentStatus(k: APIKey, blocked: boolean, now: Date, calls?: number): Pick<AgentRow, 'status' | 'label' | 'why'> {
  const s = stateOf(k, blocked, now, calls);
  return { status: s.state, label: s.label, why: WHY[s.state] };
}

// agentRows is every connected agent (steps.ts connectedAgents, the rule of the step Connect an agent) with its week
// and its status, highest spend first, then by name.
export function agentRows(keys: APIKey[] | undefined, week: SpendReport | undefined, budgets: BudgetList | undefined, now: Date): AgentRow[] {
  const cost = byCaller(week, 'cost_usd');
  const calls = byCaller(week, 'calls');
  const blocked = new Set((budgets?.budgets ?? []).flatMap(blockedCallers));
  return connectedAgents(keys)
    .map((k): AgentRow => ({ name: k.name, client: k.client, calls: calls.of(k.name) ?? 0, cost: cost.of(k.name) ?? 0, ...agentStatus(k, blocked.has(k.name), now, calls.of(k.name)) }))
    .sort((a, b) => b.cost - a.cost || (a.name < b.name ? -1 : 1));
}

// opsSpec is the query behind the Operations table: the week's five operations by spend, with the two shares
// their status reads. It ends where the tiles' window ends.
export function opsSpec(now: Date): QuerySpec {
  return { grain: 'calls', measures: ['cost_usd', 'calls', 'error_rate', 'fallback_rate'], by: ['operation'],
    since: weekStart(now), until: tileSpec(now).until, order: '-cost_usd', limit: ROWS };
}

export interface OperationRow { name: string; calls: number; cost: number; tone: 'ok' | 'warn' | 'fail'; label: string; why?: Why }

// operationRows is the answer's operations by spend, without the row that folds the rest and without the calls
// that name no operation (one refused before it had any): they are no operation to open, and stay in Calls. An
// operation is red when too many of its calls failed, amber when too many needed a second attempt, else green.
export function operationRows(r: QueryResult | undefined): OperationRow[] {
  const at = measuresOf(r);
  return (r?.rows ?? []).filter((row) => !!row.keys[0] && row.keys[0] !== OTHER).map((row): OperationRow => {
    const base = { name: row.keys[0], calls: at(row.values, 'calls') ?? 0, cost: at(row.values, 'cost_usd') ?? 0 };
    const failed = at(row.values, 'error_rate') ?? 0;
    const again = at(row.values, 'fallback_rate') ?? 0;
    if (failed > UNHEALTHY) {
      return { ...base, tone: 'fail', label: `Failing: ${percent(failed)} of its calls failed this week`, why: { text: `${percent(failed)} errors`, tone: 'fail' } };
    }
    if (again > UNHEALTHY) {
      return { ...base, tone: 'warn', label: `Falling back: ${percent(again)} of its calls took more than one attempt`, why: { text: 'fallback', tone: 'warn' } };
    }
    return { ...base, tone: 'ok', label: 'Healthy' };
  }).sort((a, b) => b.cost - a.cost || (a.name < b.name ? -1 : 1)).slice(0, ROWS);
}

// modelOf is the model an operation's calls run on, as the Operations list says it: the operation's own, else its
// group's, else the project's default, and its one variant's when it has exactly one (registry opView). The lists are
// the registry's objects of each kind. undefined: the lists do not hold the operation, or no level sets a model.
export function modelOf(name: string, operations: ApiObject[] | undefined, groups: ApiObject[] | undefined, settings: ApiObject[] | undefined): string | undefined {
  const o = operations?.find((x) => x.name === name);
  if (!o) return undefined;
  const spec = o.spec as unknown as OperationSpec;
  const group = groups?.find((g) => g.name === spec.group)?.spec as unknown as GroupSpec | undefined;
  const project = settings?.find((x) => x.name === 'project')?.spec as unknown as SettingsSpec | undefined;
  const only = spec.variants?.length === 1 ? spec.variants[0] : undefined;
  const m = effectiveSettings(spec, group, project, only).model?.value;
  return typeof m === 'string' && m ? m : undefined;
}

// budgetRows is the budgets nearest their limit: the most used first, then by name.
export function budgetRows(list: BudgetList | undefined): BudgetStatus[] {
  return [...(list?.budgets ?? [])].sort((a, b) => b.used - a.used || (a.name < b.name ? -1 : 1)).slice(0, ROWS);
}

// UsedLine is the line under a budget's bar, after its percent: the limit it is of, and for a budget past it what
// that does to the calls it counts, in a word and its color.
export interface UsedLine { text: string; over?: { word: string; tone: 'fail' | 'warn' } }

// limitWords is a budget's limit after "of": "$50.00", "3,420 calls", "426,000 tokens".
function limitWords(b: BudgetStatus): string {
  const m = b.spec.metric;
  if (m === 'calls') return `${count(b.limit)} ${b.limit === 1 ? 'call' : 'calls'}`;
  return m === 'tokens' ? `${count(b.limit)} tokens` : money(b.limit);
}

// usedLine is that line, short enough for one: "81% of $5,000.00". What was spent is in the cell's tooltip and the
// budget's card. Past its limit a budget ends with the Agents list's word for a quota (agents/columns QuotaLine,
// OVER): "103% of $50.00, blocked" in red for one that blocks its calls, "130% of $50.00, still calling" in amber
// for one that lets them through, and "switched" for one that runs them on its other model. A split budget's percent
// is its fullest tenant's (or bucket's) and its limit is each one's: "85% of $3.00 each".
export function usedLine(b: BudgetStatus): UsedLine {
  const text = `of ${limitWords(b)}${b.spec.split_by?.length ? ' each' : ''}`;
  const state = shownState(b.spec, b.state);
  if (state !== 'blocking' && state !== 'over') return { text };
  const word = OVER[state === 'blocking' ? 'block' : b.spec.switch_to ? 'switch' : 'alert'];
  return { text, over: { word, tone: state === 'blocking' ? 'fail' : 'warn' } };
}
