// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The only place screens format a number or a time, so every screen writes them the same way.

const fixed = (digits: number) =>
  new Intl.NumberFormat('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits });
const usd2 = fixed(2);
const usd4 = fixed(4);
const usdSmall = new Intl.NumberFormat('en-US', { minimumSignificantDigits: 2, maximumSignificantDigits: 2 });
const whole = fixed(0);
const upTo2 = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 });
const sig4Plain = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 4 });
const sig4Signed = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 4, signDisplay: 'exceptZero' });
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

function signed(n: number, body: string): string {
  return (n < 0 ? '-' : '') + body;
}

// money is "$18,426.40"; from $0.01 to $1 it has four decimals, "$0.5000"; under $0.01 it has two
// significant digits, so a small cost still shows: "$0.0042", "$0.000022", "$0.000010"; 0 is "$0.00".
// The bounds hold for the value as four decimals round it, so $0.009999 is "$0.0100", as $0.01 is.
export function money(usd: number): string {
  const a = Math.abs(usd);
  const r = a < 1 ? Number(usd4.format(a)) : a;
  const f = a === 0 || r >= 1 ? usd2 : r < 0.01 ? usdSmall : usd4;
  return signed(usd, '$' + f.format(a));
}

// moneyShort is "$24,180" from $1,000 up, else money.
export function moneyShort(usd: number): string {
  const a = Math.abs(usd);
  return a >= 1000 ? signed(usd, '$' + whole.format(a)) : money(usd);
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

// delta is a change as a signed percent with one decimal: 0.084 is "+8.4%", -0.02 is "-2.0%".
export function delta(fraction: number): string {
  const p = Math.round(fraction * 1000) / 10;
  if (p === 0) return '0.0%';
  return (p > 0 ? '+' : '-') + Math.abs(p).toFixed(1) + '%';
}

// percent is "60%"; under 10% it has one decimal, "7.5%"; 0 is "0%"; thousands grouped, "80,835%".
export function percent(fraction: number): string {
  const p = fraction * 100;
  if (p === 0) return '0%';
  return (Math.abs(p) < 9.95 ? p.toFixed(1) : count(Math.round(p))) + '%';
}

// duration is "820 ms", "1.4 s", and whole seconds from 10 s up, "30 s".
export function duration(ms: number): string {
  if (Math.round(ms) < 1000) return `${Math.round(ms)} ms`;
  const s = ms / 1000;
  return s < 9.95 ? `${s.toFixed(1)} s` : `${Math.round(s)} s`;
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

// ago is "just now", "3 min ago", "2 h ago", and from a day back the date, "Nov 20".
export function ago(iso: string, now: Date = new Date()): string {
  const s = (now.getTime() - new Date(iso).getTime()) / 1000;
  if (s < 60) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return dateShort(iso);
}

// NONE is what an empty cell shows: an en dash, drawn faint, so it does not read as a minus sign.
export const NONE = '–';
