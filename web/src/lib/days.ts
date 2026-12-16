// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Days and moments in a time zone of the object's own, not the viewer's: a form that picks a day (a
// budget's "Counts from", an exemption's "until") writes that day's 00:00 in the object's time zone as
// the UTC moment the server stores, and reads a stored moment back as the day it falls on there.

// zoneOf is timeZone when the browser knows it, else UTC, as the server reads a zone it does not know.
export function zoneOf(timeZone: string | undefined): string {
  if (!timeZone) return 'UTC';
  try {
    new Intl.DateTimeFormat('en-US', { timeZone });
    return timeZone;
  } catch {
    return 'UTC';
  }
}

// wallClock is what a clock in tz shows at the moment ms, read as if that clock were UTC (whole seconds).
export function wallClock(ms: number, tz: string): number {
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: tz, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric',
  }).formatToParts(new Date(ms));
  const n = (t: Intl.DateTimeFormatPartTypes) => Number(parts.find((p) => p.type === t)?.value);
  return Date.UTC(n('year'), n('month') - 1, n('day'), n('hour'), n('minute'), n('second'));
}

// zoneMidnight is 00:00 of day ("2026-11-01") in timeZone, as the UTC moment the server stores:
// "2026-10-31T23:00:00Z" for Europe/Berlin. The server counts from that moment exactly, so a day must
// start at its 00:00 where the object's windows start. A day with no 00:00 (summer time that starts at
// midnight, as in Santiago or Havana) starts at its first moment, 01:00, never on the day before.
export function zoneMidnight(day: string, timeZone: string | undefined): string {
  const tz = zoneOf(timeZone);
  const wall = Date.parse(`${day}T00:00:00Z`);
  // The zone's offset at the moment found so far; twice, for a day whose offset changes (summer time).
  let t = wall;
  for (let i = 0; i < 2; i++) t = wall - (wallClock(t, tz) - t);
  // In a gap at midnight the clock at t reads the day before (23:00): move on by what it is short.
  const at = wallClock(t, tz);
  if (at < wall) t += wall - at;
  return new Date(t).toISOString().replace('.000Z', 'Z');
}

// dayKeyIn is the day ("2026-11-01") the moment iso falls on in timeZone: how a form reads a stored
// moment back. Undefined when iso is no date.
export function dayKeyIn(iso: string, timeZone: string | undefined): string | undefined {
  const ms = Date.parse(iso);
  return Number.isNaN(ms) ? undefined : new Date(wallClock(ms, zoneOf(timeZone))).toISOString().slice(0, 10);
}

// sameMoment says whether two stored moments are one, "…T00:00:00Z" and "…T00:00:00.000Z".
export function sameMoment(a: unknown, b: unknown): boolean {
  if (typeof a !== 'string' || typeof b !== 'string') return a === b;
  const x = Date.parse(a);
  return a === b || (!Number.isNaN(x) && x === Date.parse(b));
}
