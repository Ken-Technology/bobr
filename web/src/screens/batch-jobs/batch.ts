// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The batch jobs screen's pure parts: rows done, rows per lane, a projected finish, the timeline of a
// job's chunks, and an event's detail in plain words.
import type { components } from '../../api/schema';
import { count, oneCost, utcStamp, utcTime } from '../../lib/format';
import { valueLine } from '../../lib/valueWords';
import { countText } from '../../ui/listTools';

type S = components['schemas'];
export type Job = S['BatchJob'];
export type Explain = S['BatchExplain'];
export type Chunk = S['BatchChunk'];
export type JobEvent = S['BatchEvent'];
export type JobPage = S['BatchJobPage'];

// LANES is the order lanes show in: the normal call, the cheaper slower tier, the vendor's batch API.
export const LANES = ['sync', 'flex', 'batch'];

// shortId is an id's last 8 characters. A job id is a UUIDv7, whose first characters are its creation
// time, so jobs made in the same minute share them; the last ones are random.
export function shortId(id: string): string {
  return id.replace(/-/g, '').slice(-8);
}

// when is a time to the minute, in UTC as the lists write theirs: "14:03" on now's UTC day, else "Nov 23, 14:03".
// What shows it says the zone: a column's head ends in "(UTC)", a time on its own in " UTC".
export function when(iso: string, now: Date): string {
  const d = new Date(iso);
  const today = d.getUTCFullYear() === now.getUTCFullYear() && d.getUTCMonth() === now.getUTCMonth() && d.getUTCDate() === now.getUTCDate();
  return today ? utcTime(iso, false) : utcStamp(iso);
}

// deadline is a job's deadline, written one way wherever it shows (the list's column, the job's page, an event's
// detail): the day and the time to the minute, in UTC, today's too, "Nov 23, 14:03". So a column of deadlines
// reads down as one, and a deadline never changes its shape at midnight. What shows it says the zone, as for when.
export const deadline = (iso: string): string => utcStamp(iso);

// rowsOf is a row count with its word, "1 row", "1,200 rows".
export const rowsOf = (n: number) => countText(n, n, ['row', 'rows']);

// kindWords is an event's kind in words, as a sentence starts: "cancel_ahead" is "Cancel ahead".
export function kindWords(kind: string): string {
  const words = kind.replace(/_/g, ' ').trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

// doneOf is the rows in a terminal state (succeeded, failed, canceled) over all rows: the counts' own
// total when it is set, else the sum of every state.
export function doneOf(job: Job): { done: number; total: number } {
  const c = job.counts;
  const done = (c.succeeded ?? 0) + (c.failed ?? 0) + (c.canceled ?? 0);
  const total = c.total || (c.queued ?? 0) + (c.running ?? 0) + done;
  return { done, total };
}

const laneRank = (lane: string) => {
  const i = LANES.indexOf(lane);
  return i < 0 ? LANES.length : i;
};

// lanesOf is the rows each lane ran, sync, flex and batch first and any other lane after them by name;
// a lane with no rows is left out.
export function lanesOf(job: Job): { lane: string; rows: number }[] {
  return Object.entries(job.by_lane ?? {})
    .filter(([, t]) => t.rows > 0)
    .sort(([a], [b]) => laneRank(a) - laneRank(b) || (a < b ? -1 : a > b ? 1 : 0))
    .map(([lane, t]) => ({ lane, rows: t.rows }));
}

// left is a time still to go in rough words: "30 min", "9 h", "3 days".
function left(ms: number): string {
  const minutes = Math.max(1, Math.round(ms / 60_000));
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.round(minutes / 60);
  if (hours < 48) return `${hours} h`;
  return `${Math.round(hours / 24)} days`;
}

// etaOf projects a running job's finish from the rows done so far, started_at + elapsed x total / done,
// and says how long is left. It is undefined for a job that is not running, has not started, has no row
// done yet, or has every row done. The short form, for a table cell under a header that explains it,
// leaves out "about".
export function etaOf(job: Job, now: Date, form: 'long' | 'short' = 'long'): string | undefined {
  if (job.state !== 'running' || !job.started_at) return undefined;
  const { done, total } = doneOf(job);
  if (done <= 0 || done >= total) return undefined;
  const start = Date.parse(job.started_at);
  const elapsed = now.getTime() - start;
  if (!(elapsed > 0)) return undefined;
  const finish = start + (elapsed * total) / done;
  const words = left(finish - now.getTime());
  return form === 'short' ? words : `about ${words}`;
}

// Bar is one chunk on the timeline, in milliseconds since the epoch; open is a chunk with no end yet,
// drawn to now. Its label names the target as the CLI does, "fake-a@batch, 50 rows": the lane is told by
// that word, since every bar is one colour.
export interface Bar { id: string; lane: string; label: string; rows: number; start: number; end: number; open: boolean }
// Mark is a cancel point or a last moment, on the row of its chunk (bar) when it names one.
export interface Mark { kind: 'cancel_point' | 'last_moment'; at: number; bar?: string }
export interface Timeline { from: number; to: number; deadline?: number; bars: Bar[]; marks: Mark[] }

const time = (iso: string | undefined): number | undefined => {
  if (!iso) return undefined;
  const t = Date.parse(iso);
  return Number.isNaN(t) ? undefined : t;
};

// timelineOf lays a job's chunks on a time axis. A bar runs from the chunk's submit (else its creation)
// to its end; an abandoned chunk with a cancel request ends there, since its rows left it then; a chunk
// with no end yet ends at now and is open. Cancel points are each chunk's cancel request and each
// cancel_ahead event, once per chunk; last moments are the escalated events. The axis runs from the
// job's start (else its creation) to the latest of its deadline, its end, the bars' ends and the
// marks, and to now while the job runs.
export function timelineOf(job: Job, explain: Explain, now: Date): Timeline {
  const nowMs = now.getTime();
  const bars: Bar[] = (explain.chunks ?? []).map((c) => {
    const start = time(c.submitted_at) ?? time(c.created_at) ?? nowMs;
    const cut = c.state === 'abandoned' ? time(c.cancel_requested_at) : undefined;
    const ended = cut ?? time(c.ended_at);
    const end = ended ?? nowMs;
    return {
      id: c.id,
      lane: c.lane,
      label: `${c.vendor}@${c.lane}, ${rowsOf(c.rows)}`,
      rows: c.rows,
      start,
      end: Math.max(start, end),
      open: ended === undefined,
    };
  });

  const marks: Mark[] = [];
  const cancelled = new Set<string>();
  for (const c of explain.chunks ?? []) {
    const at = time(c.cancel_requested_at);
    if (at === undefined) continue;
    marks.push({ kind: 'cancel_point', at, bar: c.id });
    cancelled.add(c.id);
  }
  const events = [...(explain.events ?? [])].sort((a, b) => (time(a.at) ?? 0) - (time(b.at) ?? 0));
  for (const e of events) {
    const at = time(e.at);
    if (at === undefined) continue;
    if (e.kind === 'cancel_ahead') {
      const key = e.chunk_id ?? `event-${e.id}`;
      if (cancelled.has(key)) continue;
      cancelled.add(key);
      marks.push(e.chunk_id ? { kind: 'cancel_point', at, bar: e.chunk_id } : { kind: 'cancel_point', at });
    } else if (e.kind === 'escalated') {
      marks.push(e.chunk_id ? { kind: 'last_moment', at, bar: e.chunk_id } : { kind: 'last_moment', at });
    }
  }
  marks.sort((a, b) => a.at - b.at);

  const from = time(job.started_at) ?? time(job.created_at) ?? nowMs;
  const deadline = time(job.deadline_at);
  const ends = [deadline, time(job.ended_at), ...bars.map((b) => b.end), ...marks.map((m) => m.at)].filter((t): t is number => t !== undefined);
  const running = !job.ended_at && (job.state === 'running' || job.state === 'canceling');
  if (running || !ends.length) ends.push(nowMs);
  let to = Math.max(...ends);
  if (to <= from) to = from + 60_000;
  return { from, to, deadline, bars, marks };
}

// HIDDEN are fields an event's detail never holds, at any depth; the guard keeps a row's text out even
// if one did.
const HIDDEN = new Set(['text', 'request', 'response']);
const MAX_VALUE = 200;

// shown is v with every HIDDEN key left out, at any depth.
function shown(v: unknown): unknown {
  if (Array.isArray(v)) return v.map(shown);
  if (v === null || typeof v !== 'object') return v;
  return Object.fromEntries(Object.entries(v).filter(([k]) => !HIDDEN.has(k)).map(([k, x]) => [k, shown(x)]));
}

function value(key: string, v: unknown): string {
  if (typeof v === 'number') {
    if (key.endsWith('_usd')) return oneCost(v);
    return Number.isInteger(v) ? count(v) : String(v);
  }
  if (typeof v === 'string') return v.length > MAX_VALUE ? v.slice(0, MAX_VALUE) + '...' : v;
  if (typeof v === 'boolean') return v ? 'yes' : 'no';
  return valueLine(shown(v), MAX_VALUE);
}

const plural = (n: number, one: string) => countText(n, n, [one, `${one}s`]);
const str = (v: unknown): v is string => typeof v === 'string';
const num = (v: unknown): v is number => typeof v === 'number';

// WORDS are the detail keys the server writes, each as a phrase. A value of an unexpected type gives
// undefined, and keeps the raw "key: value" form.
const WORDS = new Map<string, (v: unknown, now: Date) => string | undefined>([
  ['rows', (v) => (num(v) ? plural(v, 'row') : undefined)],
  ['chunks', (v) => (Array.isArray(v) ? plural(v.length, 'chunk') : num(v) ? plural(v, 'chunk') : undefined)],
  ['chunk', (v) => (str(v) ? `Chunk ${shortId(v)}` : undefined)],
  ['deadline_at', (v) => (str(v) && !Number.isNaN(Date.parse(v)) ? `Deadline ${deadline(v)} UTC` : undefined)],
  ['est_usd', (v) => (num(v) ? `Estimate ${oneCost(v)}` : undefined)],
  ['usd', (v) => (num(v) ? `Cost ${oneCost(v)}` : undefined)],
  ['vendor_batch_id', (v) => (str(v) ? `Vendor batch ${v}` : undefined)],
  ['source', (v) => (str(v) ? `Source ${v}` : undefined)],
  ['reason', (v) => (str(v) ? `Reason ${v}` : undefined)],
  ['target', (v) => (str(v) ? `Target ${v}` : undefined)],
  ['from', (v) => (str(v) ? `From ${v}` : undefined)],
  ['to', (v) => (str(v) ? `To ${v}` : undefined)],
  ['lanes', (v) => (Array.isArray(v) && v.every(str) ? `Lanes ${v.join(', ')}` : undefined)],
]);

// eventWords is an event's detail in words joined by " · ": a known key as a phrase ("Deadline Nov 23, 17:13 UTC",
// "Estimate $0.8400", "Vendor batch batch_0001"), any other as "key: value", whole numbers with count,
// money (a key ending in _usd) with oneCost, and a nested value in words (valueLine), cut at 200 characters. Rows
// and a chunk the event's own columns show already are left out.
export function eventWords(e: JobEvent, now: Date = new Date()): string {
  const detail = e.detail as Record<string, unknown> | undefined;
  if (!detail || typeof detail !== 'object') return '';
  return Object.entries(detail)
    .filter(([k, v]) => !HIDDEN.has(k) && v !== null && v !== undefined)
    .filter(([k, v]) => !(k === 'rows' && v === e.rows) && !(k === 'chunk' && v === e.chunk_id))
    .map(([k, v]) => WORDS.get(k)?.(v, now) ?? `${k}: ${value(k, v)}`)
    .join(' · ');
}
