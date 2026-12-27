// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented review items and retiring models for `pnpm demo` and the tests. The list answers in id
// order and the retiring rows unsorted, so the screen's own order shows.
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { ReviewItem, RetiringRow } from './types';

// open is an open item of demo with the sentence the server answers for it and, for an unmatched id, routed.
const open = (id: number, kind: ReviewItem['kind'], subject: string, details: object, opened_at: string, sentence: string,
  routed?: boolean): ReviewItem =>
  ({ id, project: 'demo', kind, subject, details: details as ReviewItem['details'], status: 'open', opened_at, sentence,
    ...(routed === undefined ? {} : { routed }) });

// reviewItems are the queue: ten open items, at least one of each kind, and one rejected. The demo's swift
// family is on large-1, acme/swift-3: acme/swift-4 is held, and ties with acme/swift-4b (both released 2026-11-22).
// The demo's route sends mid-1-b at fake-b (model mid-1), so that unmatched id is the routed one, as in the inbox.
export function reviewItems(): ReviewItem[] {
  return [
    {
      id: 5, project: 'demo', kind: 'unmatched', subject: 'fake-b/swift-x',
      details: { vendor: 'fake-b', id: 'swift-x', reason: 'no rule matched' } as unknown as ReviewItem['details'],
      status: 'rejected', opened_at: '2026-11-20T08:00:00Z', resolved_at: '2026-11-21T10:30:00Z',
      resolved_by: 'ana@example.com', reason: 'not a real model',
      sentence: 'fake-b lists swift-x, and no catalog model matches it.', routed: false,
    },
    open(11, 'unmatched', 'fake-a/swift-latest', { vendor: 'fake-a', id: 'swift-latest', reason: 'moving alias' }, '2026-11-24T08:00:00Z',
      'fake-a lists swift-latest, and no catalog model matches it.', false),
    open(12, 'unmatched', 'fake-a/Swift-2',
      { vendor: 'fake-a', id: 'Swift-2', reason: 'no rule matched', suggestions: ['acme/swift-2'] }, '2026-11-24T08:00:01Z',
      'fake-a lists Swift-2, and no catalog model matches it.', false),
    open(13, 'unmatched', 'fake-a/swift-2-0611',
      { vendor: 'fake-a', id: 'swift-2-0611', reason: 'no rule matched', suggestions: ['acme/swift-2', 'acme/swift-1'] }, '2026-11-24T08:00:02Z',
      'fake-a lists swift-2-0611, and no catalog model matches it.', false),
    open(14, 'unmatched', 'fake-b/mid-1-b', { vendor: 'fake-b', id: 'mid-1-b', reason: 'no rule matched' }, '2026-11-24T08:00:03Z',
      'fake-b lists mid-1-b, and no catalog model matches it.', true),
    open(21, 'hold', 'family:swift:acme/swift-4',
      { family: 'swift', current: 'large-1', model: 'acme/swift-4', reason: 'acme/swift-4 lacks tools, which large-1 has' }, '2026-11-24T08:05:00Z',
      'Family swift will not move to acme/swift-4 on its own: acme/swift-4 lacks tools, which large-1 has.'),
    open(22, 'tie', 'family:swift:acme/swift-4b', {
      family: 'swift', current: 'large-1', model: 'acme/swift-4b', release_date: '2026-11-22',
      reason: 'acme/swift-4 and acme/swift-4b have the same release date, 2026-11-22',
    }, '2026-11-24T08:05:01Z', 'Family swift waits for a person: acme/swift-4b came out the same day as another version.'),
    {
      ...open(41, 'conflict', 'offer:fake-a/swift-3',
        { kept: 'acme/swift-3', kept_by: 'file', refused: 'acme/swift-3-mini', refused_by: 'modelsdev' }, '2026-11-24T06:00:02Z',
        'Two sources link fake-a/swift-3 to different catalog models: bobr kept acme/swift-3 and set acme/swift-3-mini aside.'),
      project: '',
    },
    open(51, 'probe', 'family:cirrus:nimbus/cirrus-1', {
      family: 'cirrus', model: 'cirrus-1', identity: 'nimbus/cirrus-1', vendor: 'fake-b',
      reason: 'three probes in a row failed on fake-b: unavailable, HTTP 500',
    }, '2026-11-24T08:10:00Z', 'Family cirrus will not move to nimbus/cirrus-1: its test calls on fake-b keep failing.'),
    open(31, 'guard', 'demo:offer:fake-a/swift-3 price.input', {
      run_id: 7, source: 'demo', guard: 'price',
      text: 'offer fake-a/swift-3 price.input would change from 3 to 3000: more than 3x, and outside 0.001 to 1000 USD per million tokens',
    }, '2026-11-24T09:00:00Z',
    'The catalog source demo needs a check: offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x, ' +
      'and outside 0.001 to 1000 USD per million tokens.'),
    open(32, 'guard', 'demo:size',
      { run_id: 7, source: 'demo', guard: 'shrink', text: 'the source shrank from 4 to 2 models, below 80% of its last good run 6' },
      '2026-11-24T09:00:01Z', 'The catalog source demo needs a check: the source shrank from 4 to 2 models, below 80% of its last good run 6.'),
  ];
}

// dateIn is the UTC date days from now.
const dateIn = (days: number) => new Date(Date.now() + days * 86400e3).toISOString().slice(0, 10);

// retiringRows are the retirement map, in an order the screen sorts. swift-2 is the model the swift family
// left for large-1: support.classify names it directly, so the move did not take it along.
export function retiringRows(): RetiringRow[] {
  return [
    {
      model: 'swift-2', catalog: 'acme/swift-2', retires_at: '2026-12-14', days_left: 20,
      named_by: [{ kind: 'operation', name: 'support.classify' }],
      calls: 5, spend_usd: 0.0012, successor: { identity: 'acme/swift-3', delta_monthly_usd: 0.0042 },
    },
    {
      model: 'tiny-1', catalog: 'acme/tiny-1', retires_at: dateIn(3), days_left: 3,
      named_by: [{ kind: 'variant', name: 'support.reply/low-thinking' }],
      calls: 0, spend_usd: 0, successor: null,
    },
  ];
}

const err = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

const STATUSES = ['open', 'accepted', 'rejected', 'closed', 'all'];

// reviewRoutes answers the review and retiring routes from items and rows, and records each accept,
// reject and reopen in writes. The list answers its status like the server (all when none is given).
// Accepting, rejecting or reopening (reject with undo=true, a rejected unmatched item only) answers the
// item and keeps it, so the next list holds what the toast said: a decided item leaves Open and shows under All.
// The routes keep their own copy of items, so the caller's list stays as it was given.
export function reviewRoutes(opts: { items?: ReviewItem[]; rows?: RetiringRow[]; writes?: ApiRequest[] } = {}): FixtureRoute[] {
  const items = [...(opts.items ?? reviewItems())];
  const keep = (next: ReviewItem) => {
    items[items.findIndex((i) => i.id === next.id)] = next;
    return { body: { item: next, change: null, run: null } };
  };
  const rows = opts.rows ?? retiringRows();
  return [
    {
      method: 'GET',
      path: /^\/admin\/v1\/catalog\/review$/,
      reply: (req) => {
        const status = req.query.get('status') || 'all';
        if (!STATUSES.includes(status)) return err(400, 'invalid', 'status must be open, accepted, rejected, closed or all');
        // source lists only that source's guard items, as the server does.
        const source = req.query.get('source');
        const ofSource = (i: ReviewItem) => !source || (i.kind === 'guard' && (i.details as { source?: string } | undefined)?.source === source);
        return { body: { items: items.filter((i) => (status === 'all' || i.status === status) && ofSource(i)) } };
      },
    },
    {
      method: 'POST',
      path: /^\/admin\/v1\/catalog\/review\/(\d+)\/(accept|reject)$/,
      reply: (req, m) => {
        opts.writes?.push(req);
        const item = items.find((i) => String(i.id) === m![1]);
        if (!item) return err(404, 'not_found', `review item ${m![1]} not found`);
        if (m![2] === 'reject' && req.query.get('undo') === 'true') {
          if (item.kind !== 'unmatched' || item.status !== 'rejected') {
            return err(409, 'conflict', `review item ${item.id} is not a rejected unmatched item, so it cannot be reopened`);
          }
          return keep({ ...item, status: 'open', resolved_at: undefined, resolved_by: undefined, reason: undefined });
        }
        if (item.status !== 'open') return err(409, 'conflict', `review item ${item.id} is ${item.status}, not open`);
        return keep({
          ...item,
          status: m![2] === 'accept' ? 'accepted' : 'rejected',
          resolved_at: new Date().toISOString(),
          resolved_by: 'ana@example.com',
          reason: req.headers['X-Bobr-Reason'] ?? '',
        });
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/catalog\/retiring$/,
      reply: (req) => {
        const within = Number(req.query.get('within_days') ?? 90);
        if (!Number.isInteger(within) || within < 0) return err(400, 'invalid', 'within_days must be a whole number of days');
        return { body: { models: rows.filter((r) => r.days_left <= within) } };
      },
    },
  ];
}

export const fixtures: FixtureRoute[] = reviewRoutes();
