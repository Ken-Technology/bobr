// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Invented review items and retiring models for `pnpm demo` and the tests. The list answers in id
// order and the retiring rows unsorted, so the screen's own order shows.
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import type { ReviewItem, RetiringRow } from './types';

const open = (id: number, kind: ReviewItem['kind'], subject: string, details: object, opened_at: string): ReviewItem =>
  ({ id, project: 'demo', kind, subject, details: details as ReviewItem['details'], status: 'open', opened_at });

// reviewItems are the queue: six open items and one rejected.
export function reviewItems(): ReviewItem[] {
  return [
    {
      id: 5, project: 'demo', kind: 'unmatched', subject: 'fake-b/swift-x',
      details: { vendor: 'fake-b', id: 'swift-x', reason: 'no rule matched' } as unknown as ReviewItem['details'],
      status: 'rejected', opened_at: '2026-11-20T08:00:00Z', resolved_at: '2026-11-21T10:30:00Z',
      resolved_by: 'ana@example.com', reason: 'not a real model',
    },
    open(11, 'unmatched', 'fake-a/swift-latest', { vendor: 'fake-a', id: 'swift-latest', reason: 'moving alias' }, '2026-11-24T08:00:00Z'),
    open(12, 'unmatched', 'fake-a/Swift-2',
      { vendor: 'fake-a', id: 'Swift-2', reason: 'no rule matched', suggestions: ['acme/swift-2'] }, '2026-11-24T08:00:01Z'),
    open(13, 'unmatched', 'fake-a/swift-2-0611',
      { vendor: 'fake-a', id: 'swift-2-0611', reason: 'no rule matched', suggestions: ['acme/swift-2', 'acme/swift-1'] }, '2026-11-24T08:00:02Z'),
    open(21, 'hold', 'family:swift:acme/swift-4',
      { family: 'swift', current: 'swift-3', model: 'acme/swift-4', reason: 'acme/swift-4 lacks tools, which swift-3 has' }, '2026-11-24T08:05:00Z'),
    open(31, 'guard', 'demo:offer:demo-a/swift-3 price.input', {
      run_id: 7, source: 'demo', guard: 'price',
      text: 'offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens',
    }, '2026-11-24T09:00:00Z'),
    open(32, 'guard', 'demo:size',
      { run_id: 7, source: 'demo', guard: 'shrink', text: 'the source shrank from 4 to 2 models, below 80% of its last good run 6' },
      '2026-11-24T09:00:01Z'),
  ];
}

// retiringRows are the retirement map, in an order the screen sorts.
export function retiringRows(): RetiringRow[] {
  return [
    {
      model: 'swift-2', catalog: 'acme/swift-2', retires_at: '2026-12-14', days_left: 20,
      named_by: [{ kind: 'operation', name: 'support.pinned' }, { kind: 'family', name: 'old-swift' }],
      calls: 5, spend_usd: 0.0012, successor: { identity: 'acme/swift-3', delta_monthly_usd: 0.0042 },
    },
    {
      model: 'tiny-1', catalog: 'acme/tiny-1', retires_at: '2026-11-27', days_left: 3,
      named_by: [{ kind: 'variant', name: 'support.reply/b' }],
      calls: 0, spend_usd: 0, successor: null,
    },
  ];
}

const err = (status: number, code: string, message: string) => ({ status, body: { error: { code, message } } });

// reviewRoutes answers the review and retiring routes from items and rows, and records each accept and
// reject in writes. Accepting or rejecting answers the item resolved and leaves the list as it is.
export function reviewRoutes(opts: { items?: ReviewItem[]; rows?: RetiringRow[]; writes?: ApiRequest[] } = {}): FixtureRoute[] {
  const items = opts.items ?? reviewItems();
  const rows = opts.rows ?? retiringRows();
  return [
    { method: 'GET', path: /^\/admin\/v1\/catalog\/review$/, reply: () => ({ body: { items } }) },
    {
      method: 'POST',
      path: /^\/admin\/v1\/catalog\/review\/(\d+)\/(accept|reject)$/,
      reply: (req, m) => {
        opts.writes?.push(req);
        const item = items.find((i) => String(i.id) === m![1]);
        if (!item) return err(404, 'not_found', `review item ${m![1]} not found`);
        if (item.status !== 'open') return err(409, 'conflict', `review item ${item.id} is ${item.status}, not open`);
        const resolved: ReviewItem = {
          ...item,
          status: m![2] === 'accept' ? 'accepted' : 'rejected',
          resolved_at: new Date().toISOString(),
          resolved_by: 'ana@example.com',
          reason: req.headers['X-Bobr-Reason'] ?? '',
        };
        return { body: { item: resolved, change: null, run: null } };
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
