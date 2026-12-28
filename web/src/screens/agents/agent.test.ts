// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { SpendRow } from '../../api/types';
import type { QueryResult } from '../analytics/analytics';
import type { Change } from '../../api/types';
import { parseHash } from '../../shell/route';
import { placeFromUrl } from '../calls/calls';
import { addressOf } from '../dashboards/address';
import { namedOf } from '../dashboards/adhoc';
import {
  AGENT_TABS, agentHref, attemptsSpec, callerTerm, callsByOperation, callsHref, chartHref, dailySpend, dayLabel, errorsSpec, FAILING_SHARE, failingVendors, formerNames,
  recentTraceIds, renamedTo, tabOf, tileSpec, tilesOf, twoWeeksStart,
} from './agent';

// The tests run on Node, which reads TZ again when it is set.
declare const process: { env: Record<string, string | undefined> };

const NOW = new Date('2026-12-27T12:00:00Z');
const SINCE = '2026-12-21T00:00:00Z';

describe('the reads', () => {
  it('names the caller as a filter term, quoted when it must be', () => {
    expect(callerTerm('support-bot')).toBe('caller:support-bot');
    expect(callerTerm('ana lee')).toBe('caller:"ana lee"');
  });

  it('asks for the four tiles in one query, against the window before', () => {
    expect(tileSpec('support-bot', SINCE)).toEqual({
      grain: 'calls', measures: ['cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms'], where: 'caller:support-bot', since: SINCE, compare: 'previous',
    });
  });

  it('asks for the failed attempts by vendor', () => {
    expect(errorsSpec('support-bot', SINCE)).toEqual({ measures: ['errors'], by: ['vendor'], where: 'caller:support-bot -status:ok', since: SINCE });
  });

  it("names a renamed key's former names beside its name, so its calls from before the rename count", () => {
    expect(callerTerm('helper-bot', ['support-bot'])).toBe('caller:helper-bot,support-bot');
    expect(callerTerm('helper-bot', [])).toBe('caller:helper-bot');
    expect(tileSpec('helper-bot', SINCE, ['support-bot', 'old bot']).where).toBe('caller:helper-bot,support-bot,"old bot"');
    expect(errorsSpec('helper-bot', SINCE, ['support-bot']).where).toBe('caller:helper-bot,support-bot -status:ok');
  });

  it('starts the daily read 13 days before today', () => {
    expect(twoWeeksStart(NOW)).toBe('2026-12-14T00:00:00.000Z');
  });
});

describe('tilesOf', () => {
  const answer = (values: (number | null)[], previous?: (number | null)[]): QueryResult => ({
    columns: ['cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms'].map((name) => ({ name, kind: 'measure' as const })),
    rows: [], totals: { keys: [], values, previous }, filters: [], source: 'raw', approximate: false,
  } as QueryResult);

  it('words the four totals, their change and what they are compared with', () => {
    const tiles = tilesOf(answer([120, 1500, 0.04, 2400], [100, 1500, 0.02, 3000]));
    expect(tiles.map((t) => [t.label, t.value])).toEqual([
      ['Spend, 7 days', '$120.00'], ['Calls, 7 days', '1,500'], ['Error rate, 7 days', '4.0%'], ['p95 latency, 7 days', '2.4\u00a0s'],
    ]);
    expect(tiles.map((t) => t.hint)).toEqual(['vs $100.00', 'vs 1,500', 'vs 2.0%', 'vs 3.0\u00a0s']);
    // Spend and calls change by a share of the value before, and a change is neither good nor bad.
    expect(tiles[0].delta).toEqual({ text: '+20.0%', tone: 'neutral' });
    expect(tiles[1].delta).toEqual({ text: '0.0%', tone: 'neutral' });
    // A rate changes in points and a time in seconds. More errors is worse, a faster agent is better.
    expect(tiles[2].delta).toEqual({ text: '+2.0\u00a0pts', tone: 'fail' });
    expect(tiles[3].delta).toEqual({ text: '\u22120.6\u00a0s', tone: 'ok' });
  });

  it('has no color for a change that rounds to nothing', () => {
    expect(tilesOf(answer([1, 10, 0.02001, 3004], [1, 10, 0.02, 3000])).map((t) => t.delta)).toEqual([
      { text: '0.0%', tone: 'neutral' }, { text: '0.0%', tone: 'neutral' }, { text: '0.0\u00a0pts', tone: 'neutral' }, { text: '0.0\u00a0s', tone: 'neutral' },
    ]);
  });

  it('measures a rate against a week that had calls and no failure', () => {
    const tiles = tilesOf(answer([5, 10, 0.1, 900], [0, 10, 0, 800]));
    // No spend before: nothing to take a share of, so the line says what the week before had and no change.
    expect([tiles[0].delta, tiles[0].hint]).toEqual([undefined, 'vs $0.00']);
    expect([tiles[2].delta?.text, tiles[2].hint]).toEqual(['+10.0\u00a0pts', 'vs 0%']);
  });

  it('leaves the change out with nothing to compare, and draws a dash for no value', () => {
    const tiles = tilesOf(answer([0, 0, null, null], [0, 0, null, null]));
    expect(tiles.map((t) => t.value)).toEqual(['$0.00', '0', '–', '–']);
    // The week before is on the line of a total, also when it had nothing; a dash has no line.
    expect(tiles.map((t) => [t.delta, t.hint])).toEqual([[undefined, 'vs $0.00'], [undefined, 'vs 0'], [undefined, undefined], [undefined, undefined]]);
    // An answer with no window before has no line at all.
    expect(tilesOf(answer([3, 2, 0.5, 100])).every((t) => t.delta === undefined && t.hint === undefined)).toBe(true);
    // A rate and a time of a week whose week before had no call are measured against nothing, and say so.
    expect(tilesOf(answer([3, 2, 0.5, 100], [0, 0, null, null])).map((t) => [t.delta, t.hint])).toEqual([
      [undefined, 'vs $0.00'], [undefined, 'vs 0'], [undefined, 'vs no calls'], [undefined, 'vs no calls'],
    ]);
    // A week with no call has no rate and no time, whatever number the answer holds for them.
    expect(tilesOf(answer([0, 0, 0, 0], [2, 5, 0.1, 900])).map((t) => [t.value, t.delta?.text])).toEqual([
      ['$0.00', '\u2212100.0%'], ['0', '\u2212100.0%'], ['–', undefined], ['–', undefined],
    ]);
    expect(tilesOf(undefined).map((t) => t.value)).toEqual(['–', '–', '–', '–']);
  });
});

describe('dailySpend', () => {
  const row = (day: string, cost_usd: number) => ({ key: 'support-bot', day, cost_usd, calls: 1 } as SpendRow);

  it('lays the last 7 days beside the 7 before, a missing day as 0', () => {
    const d = dailySpend([row('2026-12-27', 5), row('2026-12-21', 2), row('2026-12-20', 7), row('2026-12-14', 1)], NOW);
    expect(d.buckets).toEqual(['2026-12-21', '2026-12-22', '2026-12-23', '2026-12-24', '2026-12-25', '2026-12-26', '2026-12-27']);
    expect(d.week).toEqual([2, 0, 0, 0, 0, 0, 5]);
    expect(d.before).toEqual([1, 0, 0, 0, 0, 0, 7]);
  });

  it('sums two rows of one day: a renamed key spends under two names', () => {
    expect(dailySpend([row('2026-12-27', 5), row('2026-12-27', 1.5)], NOW).week[6]).toBe(6.5);
  });
});

describe('callsHref', () => {
  it("opens the month's calls under every name a renamed key had, and the plain link of a key never renamed", () => {
    expect(callsHref('helper-bot', ['support-bot'], NOW)).toBe('#/calls?q=caller%3Ahelper-bot%2Csupport-bot&since=2026-12-01&until=2027-01-01');
    expect(callsHref('support-bot', [], NOW)).toBe('#/calls?q=caller%3Asupport-bot&since=2026-12-01&until=2027-01-01');
  });

  it("opens the week's calls for a number of the last 7 days: today and the six days before it", () => {
    // The tiles' week starts at 00:00 UTC on Dec 21 (SINCE) and holds today, so the list ends before Dec 28.
    expect(callsHref('support-bot', [], NOW, { week: true })).toBe('#/calls?q=caller%3Asupport-bot&since=2026-12-21&until=2026-12-28');
    expect(callsHref('helper-bot', ['support-bot'], NOW, { week: true })).toBe('#/calls?q=caller%3Ahelper-bot%2Csupport-bot&since=2026-12-21&until=2026-12-28');
    // A minute before midnight is still that day's week.
    expect(callsHref('support-bot', [], new Date('2026-12-27T23:59:00Z'), { week: true })).toContain('since=2026-12-21&until=2026-12-28');
  });

  it('opens the failed attempts alone for a count of them, as the errors query filters', () => {
    expect(callsHref('support-bot', [], NOW, { week: true, failed: true })).toBe('#/calls?q=caller%3Asupport-bot+-status%3Aok&since=2026-12-21&until=2026-12-28');
    expect(callsHref('support-bot', [], NOW, { failed: true })).toBe('#/calls?q=caller%3Asupport-bot+-status%3Aok&since=2026-12-01&until=2027-01-01');
  });
});

describe('a tile and the calls behind it', () => {
  it('opens the calls that ended failed for a rate of them, and the slowest first for a time', () => {
    expect(callsHref('support-bot', [], NOW, { week: true, ended: 'failed' })).toBe('#/calls?q=caller%3Asupport-bot&outcome=failed&since=2026-12-21&until=2026-12-28');
    expect(callsHref('support-bot', [], NOW, { week: true, sort: '-duration' })).toBe('#/calls?q=caller%3Asupport-bot&sort=-duration&since=2026-12-21&until=2026-12-28');
    // The Calls page reads both back from that address.
    const read = (to: string) => placeFromUrl(parseHash(to).query);
    expect(read(callsHref('support-bot', [], NOW, { week: true, ended: 'failed' })).outcome).toBe('failed');
    expect(read(callsHref('support-bot', [], NOW, { week: true, sort: '-duration' })).sort).toBe('-duration');
  });

  it('gives every tile the calls it opens, whatever its value', () => {
    const lists = [{}, {}, { ended: 'failed' }, { sort: '-duration' }];
    expect(tilesOf(undefined).map((t) => t.list)).toEqual(lists);
    const r = { columns: ['cost_usd', 'calls', 'error_rate', 'call_latency_p95_ms'].map((name) => ({ name, kind: 'measure' })), rows: [], totals: { values: [10, 5, 0.2, 900], previous: [5, 5, 0.1, 800] } };
    expect(tilesOf(r as never).map((t) => t.list)).toEqual(lists);
  });
});

describe('the vendors that are failing for a caller', () => {
  it('are those with more than 5% of their attempts failed, and none whose attempts are not known', () => {
    const failed = [{ key: 'fake-a', value: 53 }, { key: 'fake-b', value: 5 }, { key: 'fake-c', value: 16 }];
    const attempts = [{ key: 'fake-a', value: 700 }, { key: 'fake-b', value: 100 }];
    expect([...failingVendors(failed, attempts)]).toEqual(['fake-a']);
    expect(FAILING_SHARE).toBe(0.05);
    expect(attemptsSpec('helper-bot', SINCE, ['support-bot'])).toEqual({ measures: ['attempts'], by: ['vendor'], where: 'caller:helper-bot,support-bot', since: SINCE });
  });
});

describe('the tabs of the page', () => {
  it('are in its address after the name, the overview as the page itself', () => {
    expect(AGENT_TABS.map((t) => agentHref('support-bot', t))).toEqual(['#/agents/support-bot', '#/agents/support-bot/traces', '#/agents/support-bot/access']);
    expect([tabOf(undefined), tabOf('access'), tabOf('nope')]).toEqual(['overview', 'access', 'overview']);
  });
});

describe('chartHref', () => {
  // The address a chart card's expand control opens, read back as the dashboards read it.
  const read = (href: string) => {
    const r = parseHash(href);
    return { path: r.path, at: addressOf(r.rest, r.query), chart: namedOf(r.query) };
  };

  it("opens each chart large over the Overview dashboard, for this caller and the page's week", () => {
    const spend = read(chartHref('support-bot', [], NOW, 'spend'));
    expect(spend.path).toBe('dashboards');
    expect(spend.at).toMatchObject({ name: 'overview', where: 'caller:support-bot', since: SINCE, until: '2026-12-27T13:00:00Z' });
    expect(spend.chart).toEqual({ measure: 'cost_usd', by: 'caller' });
    expect(read(chartHref('support-bot', [], NOW, 'calls')).chart).toEqual({ measure: 'calls', by: 'operation' });
    expect(read(chartHref('support-bot', [], NOW, 'errors')).chart).toEqual({ measure: 'errors', by: 'vendor' });
  });

  it('keeps the names a renamed key had in the filter', () => {
    expect(read(chartHref('helper-bot', ['support-bot'], NOW, 'calls')).at.where).toBe('caller:helper-bot,support-bot');
  });
});

describe('callsByOperation', () => {
  const row = (key: string, calls: number, over: Partial<SpendRow> = {}) => ({ key, calls, cost_usd: 1, ...over } as SpendRow);

  it('ranks the operations by calls, whatever they cost, and sums every call', () => {
    const got = callsByOperation([row('support.reply', 3, { cost_usd: 90 }), row('support.tag', 400, { cost_usd: 0.02 }), row('support.idle', 0)]);
    expect(got.bars).toEqual([{ key: 'support.tag', calls: 400 }, { key: 'support.reply', calls: 3 }]);
    expect(got.total).toBe(403);
  });

  it('keeps the ten busiest and sums the rest into Others, so the total is every call', () => {
    const rows = Array.from({ length: 12 }, (_, i) => row(`op.${i + 1}`, i + 1));
    const got = callsByOperation(rows);
    expect(got.bars.map((b) => b.key)).toEqual(['op.12', 'op.11', 'op.10', 'op.9', 'op.8', 'op.7', 'op.6', 'op.5', 'op.4', 'op.3', undefined]);
    expect(got.bars.at(-1)).toEqual({ calls: 3 });
    expect(got.total).toBe(78);
  });

  it("counts the server's own others row and the calls with no operation in Others", () => {
    const got = callsByOperation([row('support.reply', 5), row('', 40, { others: true }), row('', 2)]);
    expect(got.bars).toEqual([{ key: 'support.reply', calls: 5 }, { calls: 42 }]);
    expect(got.total).toBe(47);
    expect(callsByOperation([])).toEqual({ bars: [], total: 0 });
  });
});

describe('dayLabel', () => {
  it('writes a UTC day as that day, also west of UTC where its midnight is the evening before', () => {
    const tz = process.env.TZ;
    try {
      for (const zone of ['America/New_York', 'UTC', 'Asia/Tokyo']) {
        process.env.TZ = zone;
        expect(dayLabel('2026-12-15')).toBe('Dec 15');
        expect(dayLabel('2026-12-01')).toBe('Dec 1');
        expect(dailySpend([], NOW).buckets.map(dayLabel).at(-1)).toBe('Dec 27');
      }
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });
});

describe('recentTraceIds', () => {
  it('takes the first five distinct trace ids, in the order the calls come', () => {
    const calls = ['a', 'a', '', 'b', undefined, 'c', 'b', 'd', 'e', 'f'].map((trace_id) => ({ trace_id }));
    expect(recentTraceIds(calls)).toEqual(['a', 'b', 'c', 'd', 'e']);
    expect(recentTraceIds([])).toEqual([]);
  });
});

describe("a key's renames, from its change rows", () => {
  // The server moves a key's rows to its new name, so every row of a key carries the name it has now.
  const row = (name: string, renamed_from?: string, kind = 'key') => ({ kind, name, renamed_from }) as Change;
  const rows = [
    row('helper-bot', 'support-2'), row('helper-bot', 'support-bot'), row('helper-bot'),
    row('ci-bot', 'ci-bot'), row('ci-bot', 'ci-2'), // renamed to ci-2 and back
    row('helper-bot', 'a-model', 'model'),
  ];

  it('lists the names a key had, newest rename first, never its own and each once', () => {
    expect(formerNames(rows, 'helper-bot')).toEqual(['support-2', 'support-bot']);
    expect(formerNames(rows, 'ci-bot')).toEqual(['ci-2']);
    expect(formerNames([...rows, row('helper-bot', 'support-bot')], 'helper-bot')).toEqual(['support-2', 'support-bot']);
    expect(formerNames(rows, 'batch-bot')).toEqual([]);
  });

  it('finds the name a key has now from one it had, and nothing for a name no key had', () => {
    expect(renamedTo(rows, 'support-bot')).toBe('helper-bot');
    expect(renamedTo(rows, 'support-2')).toBe('helper-bot');
    expect(renamedTo(rows, 'ci-2')).toBe('ci-bot');
    // Its own name again after a rename back: the key is at this name, nothing to follow.
    expect(renamedTo(rows, 'ci-bot')).toBeUndefined();
    expect(renamedTo(rows, 'a-model')).toBeUndefined();
    expect(renamedTo(rows, 'nobody')).toBeUndefined();
  });
});
