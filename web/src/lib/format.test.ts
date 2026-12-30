// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  ago, compact, compactMoney, costDecimals, count, dateShort, dateTime, dateYear, decimal, delta, duration, money, NONE, oneCost, percent, sig4, stamp, stampFull, timeOfDay, tokens, totalDecimals, twoDecimals, units, utcStamp, utcTime,
  utcWhen,
} from './format';

// The tests run in Node, which reads TZ; the app's types leave Node's out.
declare const process: { env: Record<string, string | undefined> };

describe('format', () => {
  it('writes money: a dollar sign, thousands separators and two decimals; under a cent two significant digits', () => {
    expect(money(18426.4)).toBe('$18,426.40');
    expect(money(4172.82)).toBe('$4,172.82');
    expect(money(8000)).toBe('$8,000.00');
    expect(money(19095.3)).toBe('$19,095.30');
    expect(money(3000)).toBe('$3,000.00');
    expect(money(1.6)).toBe('$1.60');
    expect(money(0.5)).toBe('$0.50');
    expect(money(0.1234)).toBe('$0.12');
    expect(money(0.01)).toBe('$0.01');
    // Under a cent a cost still shows: two significant digits, never $0.00.
    expect(money(0.0042)).toBe('$0.0042');
    expect(money(0.000022)).toBe('$0.000022');
    expect(money(0.00001)).toBe('$0.000010');
    expect(money(-0.000022)).toBe('-$0.000022');
    expect(money(0.0099)).toBe('$0.0099');
    // The bound follows the value as it rounds: a cost that rounds up to a cent or a dollar reads as those do.
    expect(money(0.009999)).toBe('$0.01');
    expect(money(-0.009999)).toBe('-$0.01');
    expect(money(0.99999)).toBe('$1.00');
    expect(money(0.9999)).toBe('$1.00');
    expect(money(0)).toBe('$0.00');
    expect(money(-3.5)).toBe('-$3.50');
  });

  it('writes the cost of one call, step, run or trace with four decimals under a dollar and two from a dollar', () => {
    expect([0.027, 0.0114, 0.01, 0.6804, 0.5].map(oneCost)).toEqual(['$0.0270', '$0.0114', '$0.0100', '$0.6804', '$0.5000']);
    expect([1, 1.25, 18.5, 1204.5].map(oneCost)).toEqual(['$1.00', '$1.25', '$18.50', '$1,204.50']);
    expect(oneCost(0)).toBe('$0.0000');
    expect(oneCost(0.0000032)).toBe('<$0.0001');
    expect(oneCost(-0.012)).toBe('-$0.0120');
    // What four decimals round to a dollar is one.
    expect(oneCost(0.99996)).toBe('$1.00');
    expect(oneCost(0.9999)).toBe('$0.9999');
  });

  it('writes the costs of a column at one precision: four decimals when one of them is under a dollar, else two', () => {
    expect(costDecimals([1.2, 18.5, 1])).toBe(2);
    expect(costDecimals([0.03, 1.2, 18.5])).toBe(4);
    expect(costDecimals([0.03, 0.0042, 0.012])).toBe(4);
    // A zero is under a dollar, so it reads the same alone and in a column.
    expect(costDecimals([0, 1.5])).toBe(4);
    expect(costDecimals([0.99996, 3])).toBe(2);
    expect(costDecimals([])).toBe(2);
    // One cost alone is a column of one.
    for (const usd of [0, 0.027, 0.000051, 1.25]) expect(oneCost(usd)).toBe(money(usd, costDecimals([usd])));
    // Never more than four: one embedding call of $0.000051 does not give every row six decimals.
    expect(costDecimals([0.00042, 3])).toBe(4);
    expect(costDecimals([0.0114, 0.6804, 0.000051, 0])).toBe(4);
    expect(costDecimals([0.0000001, 3])).toBe(4);
    expect(costDecimals([-0.0042, 3])).toBe(4);
    expect(costDecimals([-3, 3])).toBe(2);
    expect(money(0.03, 4)).toBe('$0.0300');
    expect(money(0.0042, 4)).toBe('$0.0042');
    expect(money(0.012, 4)).toBe('$0.0120');
    expect(money(-0.012, 4)).toBe('-$0.0120');
    expect(money(1204.5, 4)).toBe('$1,204.5000');
    expect(money(18.5, 2)).toBe('$18.50');
    // A zero has the column's decimals too.
    expect(money(0, 4)).toBe('$0.0000');
    expect(money(0, 2)).toBe('$0.00');
    // With no decimals given an amount is written as it always was.
    expect(money(0.0042)).toBe('$0.0042');
    expect(money(0.03)).toBe('$0.03');
    expect(money(0.000051)).toBe('$0.000051');
  });

  it('writes a column of totals over a time with two decimals, four only when one is under a cent', () => {
    expect(totalDecimals([0.03, 1.2, 118.49])).toBe(2);
    expect(totalDecimals([0, 0.5])).toBe(2);
    expect(totalDecimals([])).toBe(2);
    // What two decimals write as a cent is one.
    expect(totalDecimals([0.00996, 3])).toBe(2);
    expect(totalDecimals([0.0042, 12.5, 0])).toBe(4);
    expect(totalDecimals([0.0000001, 3])).toBe(4);
    expect(totalDecimals([-0.0042, 3])).toBe(4);
  });

  it('writes an amount under the least its column can say as under that, never as nothing and never with more decimals', () => {
    const column = [0.0114, 0.6804, 0.000051, 0];
    expect(column.map((usd) => money(usd, costDecimals(column)))).toEqual(['$0.0114', '$0.6804', '<$0.0001', '$0.0000']);
    // Under the last decimal's one, whatever it would round to: $0.00006 is under $0.0001 too.
    expect(money(0.00006, 4)).toBe('<$0.0001');
    expect(money(0.0000999, 4)).toBe('<$0.0001');
    expect(money(0.0001, 4)).toBe('$0.0001');
    expect(money(0.00014, 4)).toBe('$0.0001');
    expect(money(0.0000001, 6)).toBe('<$0.000001');
    // The same in a column of cents, for an amount its decimals were not counted over.
    expect(money(0.0034, 2)).toBe('<$0.01');
    expect(money(0.01, 2)).toBe('$0.01');
    // A refund that small is under the same amount, with its sign.
    expect(money(-0.000051, 4)).toBe('-<$0.0001');
  });

  it('has one helper for amounts, and one for where a whole amount has no room', async () => {
    expect(Object.keys(await import('./format')).filter((k) => /money/i.test(k))).toEqual(['money', 'compactMoney']);
  });

  it('writes 4 significant digits, with the sign of a change when asked', () => {
    expect(sig4(0.00123456)).toBe('0.001235');
    expect(sig4(1234.5)).toBe('1,235');
    expect(sig4(144)).toBe('144');
    expect(sig4(-0.0038)).toBe('-0.0038');
    expect(sig4(144, true)).toBe('+144');
    expect(sig4(-0.0038, true)).toBe('-0.0038');
    expect(sig4(0, true)).toBe('0');
  });

  it('writes counts and tokens', () => {
    expect(count(1204)).toBe('1,204');
    expect(units(1200)).toBe('1,200');
    expect(units(12.5)).toBe('12.5');
    expect(units(3.52)).toBe('3.52');
    expect(units(0.4)).toBe('0.4');
    expect(units(2.346)).toBe('2.35');
    expect(tokens(980)).toBe('980');
    expect(tokens(1234)).toBe('1.2k');
    expect(tokens(1000)).toBe('1k');
    expect(tokens(123456)).toBe('123k');
    expect(tokens(999_999)).toBe('1M');
    expect(tokens(3_400_000)).toBe('3.4M');
  });

  it('writes a count whole under a million and compact from there: one decimal and M, then B', () => {
    expect(compact(0)).toBe('0');
    expect(compact(1204)).toBe('1,204');
    expect(compact(999_999)).toBe('999,999');
    // A count that rounds to a million is one.
    expect(compact(999_999.6)).toBe('1.0M');
    expect(compact(1_000_000)).toBe('1.0M');
    expect(compact(65_955_150)).toBe('66.0M');
    expect(compact(724_912_345)).toBe('724.9M');
    // What one decimal rounds to a thousand millions is a billion, never "1000.0M".
    expect(compact(999_960_000)).toBe('1.0B');
    expect(compact(1_340_000_000)).toBe('1.3B');
    expect(compact(2_500_000_000_000)).toBe('2,500.0B');
    expect(compact(-724_912_345)).toBe('-724.9M');
    expect(compact(-1204)).toBe('-1,204');
  });

  it('writes an amount as money under a million and compact from there: a dollar sign, one decimal and M, then B', () => {
    expect(compactMoney(0)).toBe('$0.00');
    expect(compactMoney(0.0042)).toBe('$0.0042');
    expect(compactMoney(18426.4)).toBe('$18,426.40');
    expect(compactMoney(999_999.99)).toBe('$999,999.99');
    // An amount whose cents round to a million is one.
    expect(compactMoney(999_999.996)).toBe('$1.0M');
    expect(compactMoney(1_000_000)).toBe('$1.0M');
    expect(compactMoney(1_234_567.5)).toBe('$1.2M');
    expect(compactMoney(724_912_345.67)).toBe('$724.9M');
    // What one decimal rounds to a thousand millions is a billion, never "$1000.0M".
    expect(compactMoney(999_960_000)).toBe('$1.0B');
    expect(compactMoney(1_340_000_000)).toBe('$1.3B');
    expect(compactMoney(-1_234_567.5)).toBe('-$1.2M');
    expect(compactMoney(-18426.4)).toBe('-$18,426.40');
  });

  it('writes a score with two decimals, as toFixed(2) did, and no sign on what rounds to nothing', () => {
    expect(twoDecimals(0.8249)).toBe('0.82');
    expect(twoDecimals(3)).toBe('3.00');
    expect(twoDecimals(0.005)).toBe('0.01');
    expect(twoDecimals(-0.25)).toBe('-0.25');
    expect(twoDecimals(1234.5)).toBe('1,234.50');
    expect(twoDecimals(0)).toBe('0.00');
    expect(twoDecimals(-0.001)).toBe('0.00');
  });

  it('writes fractions', () => {
    expect(delta(0.084)).toBe('+8.4%');
    expect(delta(0)).toBe('0.0%');
    expect(percent(0.6)).toBe('60%');
    expect(percent(0.075)).toBe('7.5%');
    expect(percent(0)).toBe('0%');
    expect(percent(808.348)).toBe('80,835%');
  });

  it('writes a change under zero with a real minus sign, never a hyphen', () => {
    // A hyphen before a number reads as a range or a dash; the minus sign is as wide as the plus.
    expect(delta(-0.02)).toBe('\u22122.0%');
    expect(delta(-0.02)).not.toContain('-');
    // A change that rounds to nothing has no sign.
    expect(delta(-0.0004)).toBe('0.0%');
  });

  it('writes a change in points and in seconds when told the unit', () => {
    // pts: the difference of two shares, each a fraction as percent takes it.
    expect(delta(0.021, 'pts')).toBe('+2.1\u00a0pts');
    expect(delta(-0.008, 'pts')).toBe('\u22120.8\u00a0pts');
    expect(delta(0, 'pts')).toBe('0.0\u00a0pts');
    // s: the difference of two times, in milliseconds as duration takes them.
    expect(delta(-400, 's')).toBe('\u22120.4\u00a0s');
    expect(delta(1250, 's')).toBe('+1.3\u00a0s');
    expect(delta(-12_000, 's')).toBe('\u221212.0\u00a0s');
    expect(delta(20, 's')).toBe('0.0\u00a0s');
  });

  it('takes a change from the two values as they are written when given them, and writes none for one that rounds away', () => {
    // 3.96 s after 3.94 s is written 4.0 s after 3.9 s: the change a person reads off the two is a tenth.
    expect(delta(20, 's', { now: 3960, before: 3940 })).toBe('+0.1\u00a0s');
    expect(delta(-20, 's', { now: 3940, before: 3960 })).toBe('\u22120.1\u00a0s');
    // 4.06 s after 3.94 s is 4.1 s after 3.9 s: two tenths, where the change itself rounds to one.
    expect(delta(120, 's', { now: 4060, before: 3940 })).toBe('+0.2\u00a0s');
    // Two values written the same have no change, and neither have two under a second, written to the millisecond.
    expect(delta(4, 's', { now: 3004, before: 3000 })).toBe('');
    expect(delta(30, 's', { now: 820, before: 790 })).toBe('');
    // From ten seconds a time is written to the second.
    expect(delta(800, 's', { now: 12_400, before: 11_600 })).toBe('');
    expect(delta(1200, 's', { now: 12_600, before: 11_400 })).toBe('+2.0\u00a0s');
    // A share is written to a tenth of a point under 10% and to the point from there.
    expect(delta(0.0002, 'pts', { now: 0.0266, before: 0.0264 })).toBe('+0.1\u00a0pts');
    expect(delta(0.00001, 'pts', { now: 0.02001, before: 0.02 })).toBe('');
    expect(delta(0.003, 'pts', { now: 0.102, before: 0.099 })).toBe('+0.1\u00a0pts');
    expect(delta(0.02, 'pts', { now: 0.04, before: 0.02 })).toBe('+2.0\u00a0pts');
    // A share of the value before is the change as given, and still none when it rounds away.
    expect(delta(0.2, undefined, { now: 120, before: 100 })).toBe('+20.0%');
    expect(delta(0.0001, undefined, { now: 100.01, before: 100 })).toBe('');
    expect(delta(0, undefined, { now: 1500, before: 1500 })).toBe('');
    // Without the two values it writes the change it is given, as it did.
    expect([delta(20, 's'), delta(0.00001, 'pts'), delta(0.0001)]).toEqual(['0.0\u00a0s', '0.0\u00a0pts', '0.0%']);
  });

  it('writes durations', () => {
    expect(duration(820)).toBe('820\u00a0ms');
    expect(duration(1400)).toBe('1.4\u00a0s');
    expect(duration(30_000)).toBe('30\u00a0s');
    expect(duration(9_990)).toBe('10\u00a0s');
  });

  it('never lets a line break between a number and its unit: the space there is a no-break space', () => {
    // "(was 10 s)" stays whole in a sentence that wraps, and so does "28 min ago" in a narrow card.
    const now = new Date(2026, 10, 23, 16, 30, 0);
    const said = [
      duration(820), duration(1400), duration(30_000),
      ago(new Date(2026, 10, 23, 16, 2, 0).toISOString(), now), ago(new Date(2026, 10, 23, 14, 3, 0).toISOString(), now),
      delta(0.021, 'pts'), delta(-400, 's'),
    ];
    expect(said).toEqual(['820\u00a0ms', '1.4\u00a0s', '30\u00a0s', '28\u00a0min\u00a0ago', '2\u00a0h\u00a0ago', '+2.1\u00a0pts', '\u22120.4\u00a0s']);
    for (const text of said) expect(text).not.toContain(' ');
    // Words alone, and a date, keep their plain space: they may wrap where a sentence does.
    expect(ago(new Date(2026, 10, 23, 16, 29, 30).toISOString(), now)).toBe('just now');
    expect(ago(new Date(2026, 10, 20, 9, 0, 0).toISOString(), now)).toBe('Nov 20');
  });

  it('writes a duration of a minute or more in minutes and hours, never in hundreds of seconds', () => {
    expect(duration(59_400)).toBe('59\u00a0s');
    // 59.6 s rounds to the minute: never "60 s"
    expect(duration(59_600)).toBe('1\u00a0min');
    expect(duration(90_000)).toBe('1\u00a0min 30\u00a0s');
    expect(duration(360_000)).toBe('6\u00a0min');
    // from ten minutes up the seconds are gone, as a second's decimal is from ten seconds up
    expect(duration(599_600)).toBe('10\u00a0min');
    expect(duration(2_000_000)).toBe('33\u00a0min');
    expect(duration(3_599_000)).toBe('1\u00a0h');
    expect(duration(4_800_000)).toBe('1\u00a0h 20\u00a0min');
    expect(duration(7_200_000)).toBe('2\u00a0h');
    expect(duration(93_600_000)).toBe('26\u00a0h');
  });

  it('writes times in local time', () => {
    const at = new Date(2026, 10, 23, 14, 3, 12).toISOString();
    expect(timeOfDay(at)).toBe('14:03:12');
    expect(dateShort(at)).toBe('Nov 23');
    expect(dateTime(at)).toBe('Nov 23, 14:03');
    const now = new Date(2026, 10, 23, 16, 30, 0);
    expect(ago(new Date(2026, 10, 23, 16, 29, 30).toISOString(), now)).toBe('just now');
    expect(ago(new Date(2026, 10, 23, 16, 27, 0).toISOString(), now)).toBe('3\u00a0min\u00a0ago');
    expect(ago(at, now)).toBe('2\u00a0h\u00a0ago');
    expect(ago(new Date(2026, 10, 20, 9, 0, 0).toISOString(), now)).toBe('Nov 20');
  });

  it('writes a date with its year only when that is not this year', () => {
    const now = new Date(2026, 11, 27, 10, 0, 0);
    expect(dateYear(new Date(2026, 10, 20, 12).toISOString(), now)).toBe('Nov 20');
    expect(dateYear(new Date(2025, 10, 20, 12).toISOString(), now)).toBe('Nov 20, 2025');
    expect(dateYear(new Date(2027, 0, 27, 12).toISOString(), now)).toBe('Jan 27, 2027');
    // The year is the one the browser's zone reads, as the day is: the last evening of a year is that year.
    expect(dateYear(new Date(2026, 11, 31, 23, 30).toISOString(), new Date(2026, 0, 1, 0, 30))).toBe('Dec 31');
  });

  it('writes the call and trace pages\' times in UTC, whatever the browser\'s zone', () => {
    const tz = process.env.TZ;
    process.env.TZ = 'Asia/Tokyo'; // UTC+9: 23:30 UTC on Nov 22 is 08:30 on Nov 23 there
    try {
      const late = '2026-11-22T23:30:05Z';
      expect(timeOfDay(late)).toBe('08:30:05'); // the local helpers do follow the zone
      expect(utcTime(late)).toBe('23:30:05');
      expect(utcTime(late, false)).toBe('23:30');
      expect(utcStamp(late)).toBe('Nov 22, 23:30');
      expect(utcStamp(late, true)).toBe('Nov 22, 23:30:05');
      // Today is the UTC day: at 01:00 UTC on Nov 23 (10:00 in Tokyo) a call at 23:30 UTC was yesterday.
      expect(utcWhen(late, new Date('2026-11-23T01:00:00Z'))).toBe('Nov 22, 23:30');
      expect(utcWhen(late, new Date('2026-11-22T23:59:00Z'))).toBe('23:30:05');
      expect(utcWhen('2026-11-23T00:00:00Z', new Date('2026-11-23T01:00:00Z'))).toBe('00:00:00');
    } finally {
      if (tz === undefined) delete process.env.TZ;
      else process.env.TZ = tz;
    }
  });
});

describe('decimal', () => {
  it('writes a number as a plain decimal, never with an exponent', () => {
    expect(decimal(1e-7)).toBe('0.0000001');
    expect(decimal(1.5e-7)).toBe('0.00000015');
    expect(decimal(-2.5e-8)).toBe('-0.000000025');
    expect(decimal(1e21)).toBe('1000000000000000000000');
    expect(decimal(0.25)).toBe('0.25');
    expect(decimal(1200)).toBe('1200');
  });

  it('has an en dash for an empty cell', () => {
    expect(NONE).toBe('–');
  });
});

describe('stamp', () => {
  const at = (y: number, m: number, d: number, h = 12, min = 0) => new Date(y, m, d, h, min).toISOString();

  it('is how long ago within a day, then the date, with the year only when it is not now\'s', () => {
    const now = new Date(2026, 11, 2, 12, 0);
    expect(stamp(at(2026, 11, 2, 9, 0), now)).toBe('3\u00a0h\u00a0ago');
    expect(stamp(at(2026, 10, 26), now)).toBe('Nov 26');
    expect(stamp(at(2025, 10, 26), now)).toBe('Nov 26, 2025');
    // Within a day of now it is how long ago, across a new year too.
    expect(stamp(at(2026, 11, 31, 23, 0), new Date(2027, 0, 1, 1, 0))).toBe('2\u00a0h\u00a0ago');
    expect(stamp(at(2026, 11, 30), new Date(2027, 0, 1, 1, 0))).toBe('Dec 30, 2026');
  });

  it('stampFull always has the year, and the minute', () => {
    expect(stampFull(at(2026, 10, 26, 14, 3))).toBe('Nov 26, 2026, 14:03');
  });
});

