// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { deadline, doneOf, etaOf, eventWords, type Job, type JobEvent, kindWords, lanesOf, shortId, timelineOf, when } from './batch';
import { batchData, chunk, detail, event, explain, job, T0 } from './fixtures';

const min = (n: number) => T0 + n * 60_000;
const iso = (n: number) => new Date(min(n)).toISOString();

describe('doneOf', () => {
  it('counts succeeded, failed and canceled as done', () => {
    const j = job({ counts: { total: 100, queued: 40, running: 22, succeeded: 30, failed: 5, canceled: 3 } });
    expect(doneOf(j)).toEqual({ done: 38, total: 100 });
  });

  it('is 0 of 0 for a job with no rows', () => {
    expect(doneOf(job({ counts: { total: 0, queued: 0, running: 0, succeeded: 0, failed: 0, canceled: 0 } }))).toEqual({ done: 0, total: 0 });
  });

  it('sums the states when the total is missing', () => {
    const counts = { queued: 1, running: 2, succeeded: 3, failed: 0, canceled: 0 } as Job['counts'];
    expect(doneOf(job({ counts }))).toEqual({ done: 3, total: 6 });
  });
});

describe('lanesOf', () => {
  it('lists batch 70 and sync 30 in lane order and skips lanes with no rows', () => {
    const lane = (rows: number) => ({ rows, attempts: rows, cost_usd: 0, sync_equivalent_usd: 0, savings_usd: 0, superseded_usd: 0 });
    const j = job({ by_lane: { batch: lane(70), flex: lane(0), sync: lane(30) } });
    expect(lanesOf(j)).toEqual([{ lane: 'sync', rows: 30 }, { lane: 'batch', rows: 70 }]);
  });

  it('puts an unknown lane last', () => {
    const lane = (rows: number) => ({ rows, attempts: rows, cost_usd: 0, sync_equivalent_usd: 0, savings_usd: 0, superseded_usd: 0 });
    expect(lanesOf(job({ by_lane: { other: lane(1), batch: lane(2) } })).map((l) => l.lane)).toEqual(['batch', 'other']);
  });
});

describe('etaOf', () => {
  it('projects a running job at 25 of 100 rows after 10 minutes to 30 minutes more', () => {
    const j = job({ state: 'running', started_at: iso(0), counts: { total: 100, queued: 50, running: 25, succeeded: 20, failed: 5, canceled: 0 } });
    expect(etaOf(j, new Date(min(10)))).toBe('about 30 min');
  });

  it('is undefined for a completed job, and for a running job with no row done', () => {
    expect(etaOf(job({ state: 'completed', started_at: iso(0), ended_at: iso(5) }), new Date(min(10)))).toBeUndefined();
    const fresh = job({ state: 'running', started_at: iso(0), counts: { total: 10, queued: 10, running: 0, succeeded: 0, failed: 0, canceled: 0 } });
    expect(etaOf(fresh, new Date(min(10)))).toBeUndefined();
  });

  it('says hours for a longer projection', () => {
    const j = job({ state: 'running', started_at: iso(0), counts: { total: 100, queued: 90, running: 0, succeeded: 10, failed: 0, canceled: 0 } });
    expect(etaOf(j, new Date(min(60)))).toBe('about 9 h');
  });

  it('has a short form for a table cell, without "about"', () => {
    const j = job({ state: 'running', started_at: iso(0), counts: { total: 100, queued: 50, running: 25, succeeded: 20, failed: 5, canceled: 0 } });
    expect(etaOf(j, new Date(min(10)), 'short')).toBe('30 min');
    expect(etaOf(j, new Date(min(10)))).toBe('about 30 min');
  });
});

describe('timelineOf', () => {
  it('shows the escalated case: the batch bar ends at the cancel point, the sync bar follows, the deadline is right of both', () => {
    const { escalated } = batchData(new Date(min(30)));
    const t = timelineOf(escalated.job, escalated, new Date(min(30)));
    expect(t.from).toBe(min(0));
    expect(t.deadline).toBe(min(6));
    expect(t.to).toBe(min(6));
    const [batch, sync] = t.bars;
    expect(batch).toMatchObject({ lane: 'batch', rows: 50, start: min(0), end: min(3), open: false, label: 'fake-a@batch, 50 rows' });
    // The lane is in the bar's words: no colour tells it.
    expect(sync.label).toBe('fake-a@sync, 50 rows');
    expect(timelineOf(escalated.job, { ...escalated, chunks: [{ ...escalated.chunks[0], rows: 1 }] }, new Date(min(30))).bars[0].label).toBe('fake-a@batch, 1 row');
    expect(sync).toMatchObject({ lane: 'sync', rows: 50, start: min(3), end: min(4), open: false });
    expect(t.marks).toEqual([
      { kind: 'cancel_point', at: min(3), bar: batch.id },
      { kind: 'last_moment', at: min(4), bar: batch.id },
    ]);
  });

  it('counts a cancel_ahead event once per chunk, and as the chunk\'s cancel point when the chunk has none', () => {
    const j = job({ started_at: iso(0), deadline_at: iso(10) });
    const c = chunk({ id: 'c1', submitted_at: iso(1), ended_at: iso(5) });
    const ahead = (n: number, id: number): JobEvent => event({ id, kind: 'cancel_ahead', at: iso(n), chunk_id: 'c1' });
    const t = timelineOf(j, explain(j, [c], [ahead(2, 1), ahead(3, 2)]), new Date(min(30)));
    expect(t.marks).toEqual([{ kind: 'cancel_point', at: min(2), bar: 'c1' }]);
  });

  it('ends a running chunk at now and marks it open', () => {
    const now = new Date(min(10));
    const j = job({ state: 'running', started_at: iso(0), deadline_at: iso(60) });
    const c = chunk({ id: 'c1', state: 'running', created_at: iso(0), submitted_at: iso(1) });
    const t = timelineOf(j, explain(j, [c], []), now);
    expect(t.bars).toEqual([expect.objectContaining({ id: 'c1', start: min(1), end: min(10), open: true })]);
    expect(t.to).toBe(min(60));
  });

  it('runs the axis to a mark later than the deadline, the job end and every bar', () => {
    const j = job({ state: 'completed', started_at: iso(0), deadline_at: iso(5), ended_at: iso(5) });
    const c = chunk({ id: 'c1', submitted_at: iso(1), ended_at: iso(4) });
    const late = event({ id: 1, kind: 'escalated', at: iso(8), chunk_id: 'c1' });
    const t = timelineOf(j, explain(j, [c], [late]), new Date(min(30)));
    expect(t.marks).toEqual([{ kind: 'last_moment', at: min(8), bar: 'c1' }]);
    expect(t.to).toBe(min(8));
  });

  it('runs to now while a job without a deadline runs', () => {
    const j = job({ state: 'running', started_at: iso(0), deadline_at: undefined });
    const t = timelineOf(j, explain(j, [], []), new Date(min(7)));
    expect(t).toMatchObject({ from: min(0), to: min(7), bars: [], marks: [] });
    expect(t.deadline).toBeUndefined();
  });
});

describe('eventWords', () => {
  it('says the keys the server writes in words, joined by a dot', () => {
    const e = event({ kind: 'rows_failed_over', detail: detail({ rows: 1200, from: 'fake-a@batch', to: 'fake-b@batch', est_usd: 0.0042 }) });
    expect(eventWords(e)).toBe('1,200 rows · From fake-a@batch · To fake-b@batch · Estimate $0.0042');
    expect(eventWords(event({ detail: detail({ vendor_batch_id: 'batch_demo_0001' }) }))).toBe('Vendor batch batch_demo_0001');
    expect(eventWords(event({ detail: detail({ chunks: [{ rows: 5 }, { rows: 6 }], lanes: ['sync', 'flex'], usd: 0.11 }) })))
      .toBe('2 chunks · Lanes sync, flex · Cost $0.1100');
  });

  it('writes a deadline one way everywhere, in UTC: the day and the time, today\'s too', () => {
    const now = new Date(min(30));
    expect(deadline(iso(60))).toBe('Nov 25, 11:00');
    expect(eventWords(event({ detail: detail({ deadline_at: iso(60) }) }), now)).toBe('Deadline Nov 25, 11:00 UTC');
    const later = new Date(min(3 * 24 * 60)).toISOString();
    expect(deadline(later)).toBe('Nov 28, 10:00');
    expect(eventWords(event({ detail: detail({ deadline_at: later }) }), now)).toBe('Deadline Nov 28, 10:00 UTC');
  });

  it('writes another time as the lists do, in UTC: the time today, else the day and the time', () => {
    const now = new Date(min(30));
    expect(when(iso(60), now)).toBe('11:00');
    // The day is the UTC day, whatever zone the browser is in: 23:30 UTC is still today at 10:30 UTC.
    expect(when('2026-11-25T23:30:00Z', now)).toBe('23:30');
    expect(when('2026-11-26T00:10:00Z', now)).toBe('Nov 26, 00:10');
  });

  it('leaves out the rows and the chunk the event\'s own columns show', () => {
    const e = event({ chunk_id: 'c1', rows: 50, detail: detail({ chunk: 'c1', rows: 50, target: 'fake-a@batch' }) });
    expect(eventWords(e)).toBe('Target fake-a@batch');
  });

  it('keeps an unknown key, or a known key with a value of another type, as key: value', () => {
    expect(eventWords(event({ detail: detail({ answered: 3, kind: 'timeout', deadline_at: 'soon' }) }))).toBe('answered: 3 · kind: timeout · deadline_at: soon');
  });

  it('never prints a field named text, request or response', () => {
    const e = event({ detail: detail({ text: 'secret one', request: { a: 1 }, response: 'secret two', reason: 'cleanup' }) });
    expect(eventWords(e)).toBe('Reason cleanup');
  });

  it('never prints a field named text, request or response inside a nested value', () => {
    const e = event({ detail: detail({ chunk: { rows: 5, text: 'secret one' }, rows: [{ lane: 'batch', request: 'secret two', response: { a: 1 } }] }) });
    expect(eventWords(e)).toBe('chunk: rows: 5 · rows: (lane: batch)');
  });

  it('shows a nested value in words, never as JSON, cut at 200 characters', () => {
    const long = 'x'.repeat(300);
    const words = eventWords(event({ detail: detail({ targets: [{ lane: 'batch', rows: 1200 }], note: { long } }) }));
    expect(words.startsWith('targets: (lane: batch; rows: 1,200) · note: long: xxx')).toBe(true);
    expect(words.endsWith('x...')).toBe(true);
    expect(words).toHaveLength('targets: (lane: batch; rows: 1,200) · note: '.length + 200);
  });

  it('is empty with no detail', () => {
    expect(eventWords(event({ detail: undefined }))).toBe('');
  });
});

describe('kindWords', () => {
  it('says an event kind in words, as a sentence starts', () => {
    expect(kindWords('created')).toBe('Created');
    expect(kindWords('cancel_ahead')).toBe('Cancel ahead');
    expect(kindWords('budget_exceeded')).toBe('Budget exceeded');
    expect(kindWords('')).toBe('');
  });
});

describe('shortId', () => {
  it('is the last 8 characters, which differ between ids made in the same minute', () => {
    expect(shortId('0193a1b2-0000-7000-8000-00000000abcd')).toBe('0000abcd');
  });
});
