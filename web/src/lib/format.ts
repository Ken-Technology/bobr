// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The only place screens format a number or a time, so every screen writes them the same way.

const fixed = (digits: number) =>
  new Intl.NumberFormat('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits });
const usd2 = fixed(2);
const usdSmall = new Intl.NumberFormat('en-US', { minimumSignificantDigits: 2, maximumSignificantDigits: 2 });
const whole = fixed(0);
const one = fixed(1);
const upTo2 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 });
const sig4Plain = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 4 });
const sig4Signed = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 4, signDisplay: 'exceptZero' });
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// byDecimals keeps the formatter of each precision a column asked for: a column draws one for every row.
const byDecimals = new Map<number, Intl.NumberFormat>();

// NB is the space between a number and its unit, and between the parts of "28 min ago": a no-break space, so a
// line never ends after the number ("(was 10" over "s)") or before "ago". It is drawn as a space is.
const NB = '\u00a0';

function signed(n: number, body: string): string {
  return (n < 0 ? '-' : '') + body;
}

// least is the smallest amount that many decimals write: 0.0001 for four.
const least = (decimals: number): number => Number(`1e-${decimals}`);

// money is an amount in dollars: a dollar sign, thousands separators and two decimals, "$18,426.40", "$0.50",
// "$8,000.00". An amount under a cent has two significant digits, so a small cost never reads as $0.00: "$0.0042",
// "$0.000022", "$0.000010"; 0 is "$0.00". The bound holds for the value as two significant digits round it, so
// $0.009999 is "$0.01", as $0.01 is. A price per 1M tokens or per unit is priceUsd's (lib/objects.ts), which keeps
// the decimals it was set with. What one call, step, run or trace cost is oneCost's.
// decimals is for an amount in a column of amounts, which share one precision (costDecimals or totalDecimals says
// which): the amount has exactly that many decimals, "$0.0300" over "$0.0042", and a zero has them too, "$0.0000".
// An amount under the least those decimals say, and not zero, reads as under it: "<$0.0001" in a column of four
// decimals, "<$0.01" in one of two, and "-<$0.0001" for a refund that small. So a cost never reads as zero and never
// gets decimals the column has not; what shows it (the kit's CostChip) keeps the amount, as money alone writes it,
// in a tooltip.
export function money(usd: number, decimals?: number): string {
  const a = Math.abs(usd);
  if (decimals !== undefined) {
    let to = byDecimals.get(decimals);
    if (!to) byDecimals.set(decimals, (to = fixed(decimals)));
    return signed(usd, underDecimals(usd, decimals) ? '<$' + to.format(least(decimals)) : '$' + to.format(a));
  }
  const small = a > 0 && Number(usdSmall.format(a).replace(/,/g, '')) < 0.01;
  return signed(usd, '$' + (small ? usdSmall : usd2).format(a));
}

// underDecimals says whether money writes an amount with those decimals as under their least ("<$0.0001"): the
// amount is not zero and is smaller than it. What shows such an amount says the whole of it elsewhere.
export function underDecimals(usd: number, decimals: number): boolean {
  return usd !== 0 && Math.abs(usd) < least(decimals);
}

// COST_DECIMALS is the most decimals an amount in dollars is written with: one call of a few thousandths of a cent
// does not give every row of a column six decimals, "$0.011400" over "$0.000000".
const COST_DECIMALS = 4;

// costDecimals is how many decimals the costs of one column share, for money's second argument, where each is what
// ONE call, attempt, step, run or trace cost: four when any of them is under a dollar, a zero too, else two. An
// amount that four decimals round to a dollar is one. So every row of a column has the same precision, the digits
// line up at the column's right edge, and a record reads there as it does alone (oneCost); an amount under $0.0001
// reads "<$0.0001". A cost that is missing is no amount: leave it out. A column of totals over a time is
// totalDecimals'.
export function costDecimals(amounts: readonly number[]): number {
  return amounts.some((usd) => Math.round(Math.abs(usd) * 1e4) < 1e4) ? COST_DECIMALS : 2;
}

// oneCost is what ONE call, attempt, step, run or trace cost, by costDecimals' rule: "$0.0270", "$0.0000" and
// "<$0.0001" under a dollar, "$1.25" from a dollar. So a record's cost reads the same in a list, in the panel beside
// it, on its page and in a graph. What shows "<$0.0001" keeps the amount, as money alone writes it, in a tooltip.
// A total over a time is money's: "$118.49".
export function oneCost(usd: number): string {
  return money(usd, costDecimals([usd]));
}

// totalDecimals is how many decimals a column of totals over a time shares (what each agent spent this month, what
// each operation saved in a week): two, cents, when every total is a cent or more (or zero), else four, and never
// more. A total is a cent when its two significant digits round to one, as money has it.
export function totalDecimals(amounts: readonly number[]): number {
  for (const usd of amounts) {
    if (usd !== 0 && Number(usdSmall.format(Math.abs(usd)).replace(/,/g, '')) < 0.01) return COST_DECIMALS;
  }
  return 2;
}

// count is "1,204".
export function count(n: number): string {
  return whole.format(n);
}

// units is a billed unit count, which may be fractional (seconds of audio): "1,200", "12.5", "3.52".
export function units(n: number): string {
  return upTo2.format(n);
}

// decimal writes n as a plain decimal, never with an exponent: 1e-7 is "0.0000001" and 1e21
// "1000000000000000000000", where String gives "1e-7" and "1e+21". It is what a number field shows.
export function decimal(n: number): string {
  const s = String(n);
  const m = /^(-?)(\d+)(?:\.(\d+))?e([+-]\d+)$/.exec(s);
  if (!m) return s;
  const [, sign, whole, frac = '', exp] = m;
  const digits = whole + frac;
  const point = whole.length + Number(exp); // where the decimal point goes in digits
  if (point <= 0) return `${sign}0.${'0'.repeat(-point)}${digits}`;
  if (point >= digits.length) return sign + digits + '0'.repeat(point - digits.length);
  return `${sign}${digits.slice(0, point)}.${digits.slice(point)}`;
}

// sig4 is a number with at most 4 significant digits: "0.0038", "144", "1,235". With withSign it is a change and
// always has its sign: "-0.0038", "+144", and 0 is "0".
export function sig4(n: number, withSign = false): string {
  return (withSign ? sig4Signed : sig4Plain).format(n);
}

// tokens is "980", "1.2k", "3.4M".
export function tokens(n: number): string {
  if (Math.abs(n) < 1000) return String(Math.round(n));
  const units: [number, string][] = [[1e3, 'k'], [1e6, 'M'], [1e9, 'B']];
  for (let i = 0; ; i++) {
    const [size, unit] = units[i];
    const v = n / size;
    const s = Math.abs(v) < 99.95 ? v.toFixed(1).replace(/\.0$/, '') : v.toFixed(0);
    if (Math.abs(Number(s)) < 1000 || i === units.length - 1) return s + unit;
  }
}

// short is a million or more as one decimal and its unit, "724.9M", "1.3B". a is no less than zero.
function short(a: number): string {
  // What one decimal rounds to a thousand millions is a billion.
  const billions = a >= 1e9 || Number((a / 1e6).toFixed(1)) >= 1000;
  return one.format(a / (billions ? 1e9 : 1e6)) + (billions ? 'B' : 'M');
}

// compact is a count where a whole one has no room, a chart card's total: whole under a million, "1,204" and
// "999,999", and from a million one decimal and M, "724.9M", "1.0M", from a billion B, "1.3B". The whole number
// is count's, for the title of what shows this one. tokens is shorter still, and loses the decimal from 100 up.
export function compact(n: number): string {
  const a = Math.abs(n);
  if (Math.round(a) < 1e6) return count(n);
  return signed(n, short(a));
}

// compactMoney is compact for an amount in dollars: money's under a million, "$18,426.40" and "$999,999.99",
// and from a million the dollar sign, one decimal and M, "$1.2M", from a billion B, "$1.3B". The whole amount
// is money's, for the title of what shows this one. An amount whose cents round to a million is one.
export function compactMoney(usd: number): string {
  const a = Math.abs(usd);
  if (Math.round(a * 100) < 1e8) return money(usd);
  return signed(usd, '$' + short(a));
}

// twoDecimals is a score, a mean or an agreement with two decimals: "0.82", "3.00", "1,234.50". One that rounds
// to nothing has no sign: "0.00".
export function twoDecimals(n: number): string {
  const s = usd2.format(n);
  return s === '-0.00' ? '0.00' : s;
}

// MINUS is the minus sign a change under zero is written with: as wide as the plus, and never read as a hyphen or
// a range.
const MINUS = '\u2212';

// delta is a change with its sign and one decimal, under zero with a real minus sign. With no unit it is a
// fraction written as a percent: 0.084 is "+8.4%", -0.02 is "\u22122.0%". unit pts is the difference of two shares,
// each a fraction as percent takes it, in points: 0.021 is "+2.1 pts". unit s is the difference of two times, in
// milliseconds as duration takes them, in seconds: -400 is "\u22120.4 s". A change that rounds to nothing has no
// sign: "0.0%", "0.0 pts", "0.0 s". The space before the unit is a no-break space, as a duration's is.
//
// between is the two values the change is between, for the line under a number that says what it changed by and
// against what. The change in points or in seconds is then the one between the two as they are written (percent's
// and duration's rounding), not change: 3.96 s after 3.94 s reads 4.0 s after 3.9 s, so the change is "+0.1 s", and
// the line agrees with the numbers beside it. A share of the value before stays change as given. With between a
// change that rounds to nothing is '' and never "0.0 s" or "0.0%": the caller writes "No change vs 3.9 s" where
// the two are written the same, and the earlier value alone where they are not.
export function delta(change: number, unit?: 'pts' | 's', between?: { now: number; before: number }): string {
  const moved = !between || unit === undefined ? change
    : unit === 's' ? msWritten(between.now) - msWritten(between.before) : shareWritten(between.now) - shareWritten(between.before);
  const v = Math.round(unit === 's' ? moved / 100 : moved * 1000) / 10;
  const tail = unit === undefined ? '%' : `${NB}${unit}`;
  if (v === 0) return between ? '' : `0.0${tail}`;
  return (v > 0 ? '+' : MINUS) + Math.abs(v).toFixed(1) + tail;
}

// shareWritten is a share as percent rounds it: to a tenth of a point under 10%, to the point from there.
function shareWritten(fraction: number): number {
  const p = fraction * 100;
  return (Math.abs(p) < 9.95 ? Number(p.toFixed(1)) : Math.round(p)) / 100;
}

// msWritten is a time in milliseconds as duration rounds it: to the millisecond under a second, to a tenth of a
// second under ten, to the second under ten minutes, to the minute from there.
function msWritten(ms: number): number {
  if (Math.round(ms) < 1000) return Math.round(ms);
  const s = ms / 1000;
  if (s < 9.95) return Number(s.toFixed(1)) * 1000;
  const secs = Math.round(s);
  return secs < 600 ? secs * 1000 : Math.round(secs / 60) * 60_000;
}

// percent is "60%"; under 10% it has one decimal, "7.5%"; 0 is "0%"; thousands grouped, "80,835%".
export function percent(fraction: number): string {
  const p = fraction * 100;
  if (p === 0) return '0%';
  return (Math.abs(p) < 9.95 ? p.toFixed(1) : count(Math.round(p))) + '%';
}

// duration is "820 ms", "1.4 s", and whole seconds from 10 s up, "30 s". From a minute up it is minutes and hours,
// never hundreds of seconds: "1 min 30 s" and "6 min" under ten minutes, whole minutes from there, "33 min", and
// from an hour up "1 h 20 min" and "2 h". The space between a number and its unit is a no-break space, so the two
// never part at the end of a line: "(was 10 s)" stays whole in a sentence, and "1 min 30 s" breaks only between
// its minutes and its seconds.
export function duration(ms: number): string {
  if (Math.round(ms) < 1000) return `${Math.round(ms)}${NB}ms`;
  const s = ms / 1000;
  if (s < 9.95) return `${s.toFixed(1)}${NB}s`;
  const secs = Math.round(s);
  if (secs < 60) return `${secs}${NB}s`;
  if (secs < 600) return secs % 60 === 0 ? `${secs / 60}${NB}min` : `${Math.floor(secs / 60)}${NB}min ${secs % 60}${NB}s`;
  const mins = Math.round(secs / 60);
  if (mins < 60) return `${mins}${NB}min`;
  return mins % 60 === 0 ? `${mins / 60}${NB}h` : `${Math.floor(mins / 60)}${NB}h ${mins % 60}${NB}min`;
}

const pad = (n: number) => String(n).padStart(2, '0');

// timeOfDay is "14:03:12", in local time.
export function timeOfDay(iso: string): string {
  const d = new Date(iso);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

// dateShort is "Nov 23", in local time.
export function dateShort(iso: string): string {
  const d = new Date(iso);
  return `${MONTHS[d.getMonth()]} ${d.getDate()}`;
}

// dateYear is dateShort with its year after it when that is not now's: "Nov 23", and "Nov 23, 2025" a year on. It
// is for a day that may be years back or ahead (a model's release, a retirement), where "Nov 23" alone would not
// say which November. The one place a date is written with its year: a day stored without a time (2026-11-20)
// is passed at noon UTC, which is that day in almost every zone a browser is in.
export function dateYear(iso: string, now: Date = new Date()): string {
  const year = new Date(iso).getFullYear();
  return year === now.getFullYear() ? dateShort(iso) : `${dateShort(iso)}, ${year}`;
}

// dateTime is the date and the minute, "Nov 23, 14:03", in local time.
export function dateTime(iso: string): string {
  return `${dateShort(iso)}, ${timeOfDay(iso).slice(0, 5)}`;
}

// The call and trace pages write their times in UTC, the zone their filters read a date in, so a time
// reads the same in every browser. They say so: a column's head ends in "(UTC)", and a time on its own
// in " UTC".

// utcTime is "14:03:12", in UTC; without seconds "14:03".
export function utcTime(iso: string, seconds = true): string {
  const d = new Date(iso);
  const hm = `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
  return seconds ? `${hm}:${pad(d.getUTCSeconds())}` : hm;
}

// utcStamp is the date and the minute, "Nov 20, 14:03", in UTC; with seconds "Nov 20, 14:03:12".
export function utcStamp(iso: string, seconds = false): string {
  const d = new Date(iso);
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCDate()}, ${utcTime(iso, seconds)}`;
}

// utcWhen is a time as a list shows it: the time of day when it falls on now's UTC day, "14:03:12",
// else utcStamp, "Nov 20, 14:03".
export function utcWhen(iso: string, now: Date): string {
  return new Date(iso).toISOString().slice(0, 10) === now.toISOString().slice(0, 10) ? utcTime(iso) : utcStamp(iso);
}

// ago is "just now", "3 min ago", "2 h ago", and from a day back the date, "Nov 20". The number, its unit and
// "ago" are joined by no-break spaces: "28 min ago" is never "28 min" over "ago" in a narrow card.
export function ago(iso: string, now: Date = new Date()): string {
  const s = (now.getTime() - new Date(iso).getTime()) / 1000;
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)}${NB}min${NB}ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}${NB}h${NB}ago`;
  return dateShort(iso);
}

// stamp is when something was made, used or revoked, for a list's cell: "3 h ago" within a day, then the date,
// with the year when it isn't now's: "Nov 26", "Nov 26, 2025".
export function stamp(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (now.getTime() - d.getTime() < 86_400_000 || d.getFullYear() === now.getFullYear()) return ago(iso, now);
  return `${dateShort(iso)}, ${d.getFullYear()}`;
}

// stampFull is the date and the minute with the year, for where a cell's stamp is said in full: "Nov 26, 2025, 14:03".
export function stampFull(iso: string): string {
  return `${dateShort(iso)}, ${new Date(iso).getFullYear()}, ${timeOfDay(iso).slice(0, 5)}`;
}

// NONE is what an empty cell shows: an en dash, drawn faint, so it does not read as a minus sign.
export const NONE = '–';
