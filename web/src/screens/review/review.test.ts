// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { retiringRows, reviewItems } from './fixtures';
import {
  cut, daysTone, detailLines, kindTone, objectHref, priceText, reviewHref, signedMoney, sortItems, sortRetiring, statusOf, suggestionsOf, viewOf,
  withinOf,
} from './review';
import type { ReviewItem, RetiringRow } from './types';

const byId = (id: number) => reviewItems().find((i) => i.id === id)!;
const withDetails = (details: unknown, over: Partial<ReviewItem> = {}): ReviewItem =>
  ({ ...byId(12), details: details as ReviewItem['details'], ...over });

describe('detailLines', () => {
  it('puts the reason first, then the other keys by name, in words', () => {
    expect(detailLines(byId(11))).toEqual(['moving alias', 'Id: swift-latest', 'Vendor: fake-a']);
    expect(detailLines(byId(12))).toEqual(['no rule matched', 'Id: Swift-2', 'Vendor: fake-a']);
    expect(detailLines(byId(41))).toEqual(['Kept: acme/swift-3', 'Kept by: file', 'Refused: acme/swift-3-mini', 'Refused by: modelsdev']);
  });

  it("puts a guard's text first, its prices in dollars", () => {
    expect(detailLines(byId(32))).toEqual([
      'the source shrank from 4 to 2 models, below 80% of its last good run 6',
      'Guard: shrink',
      'Run 7',
      'Source: demo',
    ]);
    expect(detailLines(byId(31))).toEqual([
      'offer fake-a/swift-3 input price would change from $3.00 to $3,000.00: more than 3x, and outside 0.001 to 1000 USD per million tokens',
      'Guard: price',
      'Run 7',
      'Source: demo',
    ]);
  });

  it('says a price guard in dollars and leaves any other text as it is', () => {
    expect(priceText('offer fake-b/swift-2 price.cache_read would be 0.0001: outside 0.001 to 1000 USD per million tokens'))
      .toBe('offer fake-b/swift-2 cache read price would be $0.00010: outside 0.001 to 1000 USD per million tokens');
    expect(priceText('offer fake-a/swift-3 price.output would change from 15 to 2')).toBe('offer fake-a/swift-3 output price would change from $15.00 to $2.00');
    expect(priceText('offer fake-a/swift-3 price.input would change from x to 2: why')).toBe('offer fake-a/swift-3 input price would change from x to $2.00: why');
    expect(priceText('the source shrank from 4 to 2 models')).toBe('the source shrank from 4 to 2 models');
  });

  it('writes lists and objects in words, never as JSON, and skips a reason that is not text', () => {
    expect(detailLines(withDetails({ reason: 3, text: 'the text', kinds: ['a', 2], at: { x: 1, y: { z: [1200] } }, ok: false, none: null }))).toEqual([
      'the text', 'at: x: 1; y: (z: (1,200))', 'kinds: a, 2', 'none: none', 'ok: no',
    ]);
    expect(detailLines(withDetails(['not', 'an', 'object']))).toEqual([]);
    expect(detailLines(withDetails(undefined))).toEqual([]);
  });

  it('cuts a long value to 200 characters', () => {
    const [line, other] = detailLines(withDetails({ reason: 'x'.repeat(300), note: 'y'.repeat(300) }));
    expect(line).toHaveLength(200);
    expect(line.endsWith('...')).toBe(true);
    expect(other).toHaveLength(200);
    expect(other.startsWith('note: yyy')).toBe(true);
    expect(cut('short')).toBe('short');
  });

  it('never splits a character of two units', () => {
    // The emoji's two units sit at 6 and 7; a cut at 7 would keep only the first.
    expect(cut('abcdef😀ghijk', 10)).toBe('abcdef...');
    expect(cut('abcde😀ghijkl', 10)).toBe('abcde😀...');
  });
});

describe('suggestionsOf', () => {
  it('reads at most three identities', () => {
    expect(suggestionsOf(byId(11))).toEqual([]);
    expect(suggestionsOf(byId(13))).toEqual(['acme/swift-2', 'acme/swift-1']);
    expect(suggestionsOf(withDetails({ suggestions: ['a/1', 'a/2', 'a/3', 'a/4'] }))).toEqual(['a/1', 'a/2', 'a/3']);
    expect(suggestionsOf(withDetails({ suggestions: 'acme/swift-2' }))).toEqual([]);
    expect(suggestionsOf(withDetails({ suggestions: ['acme/swift-2', 3] }))).toEqual([]);
  });
});

describe('sortItems', () => {
  it('puts open items first, newest first, then the others by when they were resolved', () => {
    const items: ReviewItem[] = [
      { ...byId(5), id: 1, resolved_at: '2026-11-21T00:00:00Z' },
      { ...byId(11), id: 2, opened_at: '2026-11-22T00:00:00Z' },
      { ...byId(5), id: 3, status: 'accepted', resolved_at: '2026-11-23T00:00:00Z' },
      { ...byId(11), id: 4, opened_at: '2026-11-24T00:00:00Z' },
      { ...byId(5), id: 5, status: 'closed', resolved_at: undefined },
    ];
    expect(sortItems(items).map((i) => i.id)).toEqual([4, 2, 3, 1, 5]);
    expect(items.map((i) => i.id)).toEqual([1, 2, 3, 4, 5]);
  });
});

describe('sortRetiring', () => {
  it('puts the soonest first, then the most spend', () => {
    const [swift, tiny] = retiringRows();
    const rows: RetiringRow[] = [swift, tiny, { ...tiny, model: 'tiny-2', spend_usd: 4 }, { ...swift, model: 'swift-9', days_left: 90 }];
    expect(sortRetiring(rows).map((r) => r.model)).toEqual(['tiny-2', 'tiny-1', 'swift-2', 'swift-9']);
  });
});

describe('daysTone', () => {
  it('is red under a week and amber under a month', () => {
    expect([7, 8, 30, 31].map(daysTone)).toEqual(['fail', 'warn', 'warn', 'none']);
  });
});

describe('kindTone', () => {
  it('colors what stopped a change', () => {
    expect(['guard', 'hold', 'conflict', 'probe', 'unmatched', 'tie'].map(kindTone)).toEqual(['amber', 'amber', 'violet', 'violet', 'outline', 'outline']);
  });
});

describe('objectHref', () => {
  it('links each kind that has a page', () => {
    expect(objectHref('operation', 'support.pinned')).toBe('#/operations/support.pinned');
    expect(objectHref('variant', 'support.reply/b')).toBe('#/operations/support.reply');
    expect(objectHref('variant', 'b')).toBeUndefined();
    expect(objectHref('family', 'old-swift')).toBe('#/families/old-swift');
    expect(objectHref('settings', 'project')).toBe('#/settings');
    expect(objectHref('override', 'acme-corp/support.reply')).toBeUndefined();
    expect(objectHref('group', 'support')).toBeUndefined();
  });
});

describe('signedMoney', () => {
  it('marks a rise with +', () => {
    expect(signedMoney(0.0042)).toBe('+$0.0042');
    expect(signedMoney(-12.5)).toBe('-$12.50');
    expect(signedMoney(0)).toBe('$0.00');
  });
});

describe('the address', () => {
  it('reads the view, the status and the window, with their defaults', () => {
    const q = (s: string) => new URLSearchParams(s);
    expect([viewOf(q('')), viewOf(q('view=retiring')), viewOf(q('view=x'))]).toEqual(['queue', 'retiring', 'queue']);
    expect([statusOf(q('')), statusOf(q('status=all'))]).toEqual(['open', 'all']);
    expect([withinOf(q('')), withinOf(q('within=30')), withinOf(q('within=365')), withinOf(q('within=7'))]).toEqual([90, 30, 365, 90]);
    expect(reviewHref(q('view=retiring&within=30'), { within: undefined })).toBe('#/review?view=retiring');
    expect(reviewHref(q(''), { view: undefined })).toBe('#/review');
  });
});
