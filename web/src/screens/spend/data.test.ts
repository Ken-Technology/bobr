// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import {
  axisFormat, callerLink, callsLink, changeText, dailyCost, deltaText, isoMidnight, monthOf, nextMonth, niceMax, previousMonth, type Row, sameDays, shareText, totalsByKey,
} from './data';

const now = new Date('2026-11-23T12:00:00Z');

function row(key: string, day: string, cost_usd: number, extra: Partial<Row> = {}): Row {
  return { key, day, calls: 10, cost_usd, input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0,
    cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0, errors: 0, ...extra };
}

describe('months', () => {
  it('counts the days of a UTC month', () => {
    const feb = monthOf('2026-02', now);
    expect(feb.days).toBe(28);
    expect(feb.key).toBe('2026-02');
    expect(feb.name).toBe('February');
    expect(feb.long).toBe('February 2026');
    expect(monthOf('2028-02', new Date('2029-05-01T00:00:00Z')).days).toBe(29);
  });

  it("gives now's month for a bad, missing or future key", () => {
    for (const key of ['nope', null, '2026-13', '2026-1', '2026-12', '2027-01']) {
      expect(monthOf(key, now).key).toBe('2026-11');
    }
    const nov = monthOf('2026-11', now);
    expect(isoMidnight(nov.start)).toBe('2026-11-01T00:00:00Z');
    expect(isoMidnight(nov.end)).toBe('2026-12-01T00:00:00Z');
    expect(nov.days).toBe(30);
  });

  it('steps across years', () => {
    const jan = monthOf('2026-01', now);
    expect(previousMonth(jan).key).toBe('2025-12');
    expect(previousMonth(jan).long).toBe('December 2025');
    expect(nextMonth(previousMonth(jan)).key).toBe('2026-01');
    expect(nextMonth(monthOf('2025-12', now)).key).toBe('2026-01');
  });

  it('writes a midnight without milliseconds', () => {
    expect(isoMidnight(new Date('2026-11-23T17:45:12.345Z'))).toBe('2026-11-23T00:00:00Z');
  });
});

describe('sums', () => {
  const nov = monthOf('2026-11', now);

  it('puts each row on its day and adds the rows of one day', () => {
    const days = dailyCost([row('a', '2026-11-23', 5), row('b', '2026-11-23', 2), row('a', '2026-11-01', 1)], nov);
    expect(days).toHaveLength(30);
    expect(days[22]).toBe(7);
    expect(days[0]).toBe(1);
    expect(days[1]).toBe(0);
  });

  it("follows one key and leaves out the others row and other months' rows", () => {
    const rows = [row('a', '2026-11-02', 5), row('', '2026-11-02', 9, { others: true }), row('a', '2026-10-02', 4)];
    expect(dailyCost(rows, nov, 'a')[1]).toBe(5);
    expect(dailyCost(rows, nov, '')[1]).toBe(0);
    expect(dailyCost(rows, nov)[1]).toBe(14);
  });

  it('totals each key, costliest first, the others row last', () => {
    const rows = [
      row('', '2026-11-01', 500, { others: true, unpriced_calls: 4 }),
      row('small', '2026-11-01', 10, { errors: 2, wasted_cost_usd: 1.5 }),
      row('big', '2026-11-02', 50),
      row('small', '2026-11-30', 100),
    ];
    const all = totalsByKey(rows);
    expect(all.map((t) => t.key)).toEqual(['small', 'big', '']);
    expect(all[0]).toEqual({ key: 'small', calls: 20, cost: 110, errors: 2, wasted: 1.5, unpriced: 0, others: false });
    expect(all[2].others).toBe(true);
    expect(all[2].unpriced).toBe(4);

    const through = totalsByKey(rows, 23);
    expect(through.map((t) => [t.key, t.cost])).toEqual([['big', 50], ['small', 10], ['', 500]]);
  });

  it('links to the calls of a month', () => {
    expect(callsLink(nov.start, nov.end, { model: 'small-1' })).toBe('#/calls?model=small-1&since=2026-11-01&until=2026-12-01');
    expect(callsLink(nov.start, nov.end, {})).toBe('#/calls?since=2026-11-01&until=2026-12-01');
  });
});

describe('demo fixtures', () => {
  it('answer the same total by every dimension, up to now', async () => {
    const { fixtures } = await import('./fixtures');
    const ask = async (by: string, extra: Record<string, string> = {}) => {
      const query = new URLSearchParams({ by, interval: 'day', since: '2026-11-01T00:00:00Z', until: '2026-12-01T00:00:00Z', ...extra });
      const out = await fixtures[0].reply({ method: 'GET', path: '/admin/v1/spend', query, headers: {} }, null);
      return (out.body as { rows: Row[] }).rows;
    };
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(now);
    try {
      const totals = await Promise.all(['group', 'operation', 'model', 'vendor', 'tenant', 'variant'].map(async (by) =>
        Math.round(totalsByKey(await ask(by)).reduce((s, t) => s + t.cost, 0) * 100)));
      expect(new Set(totals).size).toBe(1);
      expect(totals[0]).toBeGreaterThan(0);
      const rows = await ask('operation', { group: 'search' });
      expect(new Set(rows.map((r) => r.key))).toEqual(new Set(['search.embed', 'search.rerank']));
      expect(rows.every((r) => r.day! <= '2026-11-23')).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  // The demo's ledger ends where it was when the page loaded, so a page left open does not count new calls
  // between two of its requests. A clock a test moved elsewhere is read as it is.
  it('answer the same numbers for as long as the page lives', async () => {
    const { fixtures } = await import('./fixtures');
    const { BORN } = await import('../../fixtures/ledger');
    const query = new URLSearchParams({ by: 'tenant', since: new Date(BORN - 30 * 86_400_000).toISOString() });
    const ask = async (at: number) => {
      vi.setSystemTime(new Date(at));
      return (await fixtures[0].reply({ method: 'GET', path: '/admin/v1/spend', query, headers: {} }, null)).body;
    };
    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      expect(await ask(BORN + 3 * 3_600_000)).toEqual(await ask(BORN + 60_000));
      expect(await ask(BORN - 3 * 86_400_000)).not.toEqual(await ask(BORN + 60_000));
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('niceMax', () => {
  it('rounds the top up to three round steps', () => {
    expect(niceMax(951)).toEqual({ top: 1200, step: 400 });
    expect(niceMax(1200)).toEqual({ top: 1200, step: 400 });
    expect(niceMax(1201)).toEqual({ top: 1500, step: 500 });
    expect(niceMax(50)).toEqual({ top: 60, step: 20 });
    expect(niceMax(7)).toEqual({ top: 7.5, step: 2.5 });
    expect(niceMax(0.5)).toEqual({ top: 0.6, step: 0.2 });
  });

  it('has a positive top with nothing spent', () => {
    expect(niceMax(0).top).toBeGreaterThan(0);
    expect(niceMax(0).step * 3).toBe(niceMax(0).top);
  });
});

describe('axisFormat', () => {
  // labels are the chart's y labels for a day's top spend, as the chart draws them.
  const labels = (max: number) => {
    const { top, step } = niceMax(max);
    const f = axisFormat(step, top);
    return [0, step, 2 * step, top].map(f);
  };

  it('writes every label of an axis in the precision of its step', () => {
    expect(labels(0.00011)).toEqual(['$0', '$0.00004', '$0.00008', '$0.00012']); // not $0.000040 beside $0.00012
    expect(labels(0.002)).toEqual(['$0', '$0.001', '$0.002', '$0.003']);
    expect(labels(0.5)).toEqual(['$0', '$0.20', '$0.40', '$0.60']); // cents have two decimals at least
    expect(labels(7)).toEqual(['$0', '$2.50', '$5.00', '$7.50']); // not $5 beside $2.50
    expect(labels(50)).toEqual(['$0', '$20', '$40', '$60']);
    expect(labels(951)).toEqual(['$0', '$400', '$800', '$1,200']);
    expect(labels(7000)).toEqual(['$0', '$2,500', '$5,000', '$7,500']);
    expect(labels(11_000)).toEqual(['$0', '$4k', '$8k', '$12k']);
    expect(labels(2e7)).toEqual(['$0', '$10M', '$20M', '$30M']);
  });

  it('writes the baseline alone as $0', () => {
    expect(axisFormat(1, 3)(0)).toBe('$0');
  });
});

describe('sameDays', () => {
  it('is the days of a month the headline compares with, up to its last', () => {
    const oct = monthOf('2026-10', new Date('2026-11-23T12:00:00Z'));
    const nov = monthOf('2026-11', new Date('2026-11-23T12:00:00Z'));
    expect(sameDays(oct, 23)).toBe('Oct 1\u201323');
    expect(sameDays(oct, 1)).toBe('Oct 1');
    expect(sameDays(nov, 31)).toBe('Nov 1\u201330'); // on Dec 31, November's same days end on Nov 30
  });
});

describe('callerLink', () => {
  it("opens a caller's calls this month on the Calls page, quoted as the Calls page quotes a value", () => {
    const now = new Date('2026-12-15T12:00:00Z');
    expect(callerLink('checkout-web', now)).toBe('#/calls?q=caller%3Acheckout-web&since=2026-12-01&until=2027-01-01');
    expect(callerLink('ana@example.com', now)).toBe('#/calls?q=caller%3Aana%40example.com&since=2026-12-01&until=2027-01-01');
    expect(callerLink('my bot', now)).toBe('#/calls?q=caller%3A%22my+bot%22&since=2026-12-01&until=2027-01-01');
    // A quote or a backslash in a name is escaped inside the quotes, so the server reads the name whole.
    expect(new URLSearchParams(callerLink('a"b\\c', now).split('?')[1]).get('q')).toBe('caller:"a\\"b\\\\c"');
  });
});

describe('deltaText', () => {
  it('writes a fall with a real minus sign', () => {
    expect(deltaText(-0.026)).toBe('\u22122.6%');
    expect(deltaText(0.084)).toBe('+8.4%');
    expect(deltaText(0)).toBe('0.0%');
  });
});

describe('changeText and shareText', () => {
  it('writes a change as its signed percent, and nothing against a month with no spend', () => {
    expect(changeText(300, 150)).toEqual({ text: '+100.0%' });
    expect(changeText(100, 200)).toEqual({ text: '\u221250.0%' });
    expect(changeText(1000, 100)).toEqual({ text: '+900.0%' });
    expect(changeText(5, 0)).toEqual({ text: '' });
  });
  it('writes a change over 1,000% in words, with the number in its tooltip', () => {
    // 123.26 against 0.4442 is +27,648%: a number that long says less than "over 1,000%" beside "+11.1%".
    expect(changeText(277.464, 1)).toEqual({ text: 'over 1,000%', exact: '+27,646%' });
    expect(changeText(1200, 100)).toEqual({ text: 'over 1,000%', exact: '+1,100%' });
    // Ten times and one more is exactly +1,000%: that is not over it, and it is written with its separator.
    expect(changeText(1100, 100)).toEqual({ text: '+1,000%' });
  });
  it('writes a share under 0.1% of a key that spent something as "<0.1%", never "0.0%"', () => {
    expect(shareText(0.19, 3237)).toBe('<0.1%');
    expect(shareText(3.12, 3237)).toBe('<0.1%'); // 0.096%: "0.1%" would round it up to the line it is under
    expect(shareText(3.5, 3237)).toBe('0.1%');
    expect(shareText(123.26, 3237)).toBe('3.8%');
    expect(shareText(3085, 3237)).toBe('95%');
    // A key that spent nothing has no share, and neither has any key of a month that spent nothing.
    expect(shareText(0, 3237)).toBe('0%');
    expect(shareText(0, 0)).toBe('0%');
  });
});
