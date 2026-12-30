// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { retiringRows, reviewItems } from './fixtures';
import {
  acceptLabel, cut, daysTone, priceJump, rejectLabel, kindsOfItem, kindWords, namesOfItem, NOT_ROUTED, NOT_SENT, objectHref, reasonLines, reviewHref, ROUTED, routedLine, signedMoney,
  sortItems, sortRetiring, soonWords, statusOf, subjectLabel, suggestionsOf, viewOf, withinOf,
} from './review';
import type { ReviewItem, RetiringRow } from './types';

const byId = (id: number) => reviewItems().find((i) => i.id === id)!;
const withDetails = (details: unknown, over: Partial<ReviewItem> = {}): ReviewItem =>
  ({ ...byId(12), details: details as ReviewItem['details'], ...over });

describe('reasonLines', () => {
  it('says only what the sentence leaves out: a moving alias, and why a probe fails', () => {
    expect(reasonLines(byId(11))).toEqual(['It is a moving alias: its target changes without notice, so it cannot be mapped. Reject it.']);
    expect(reasonLines(byId(51))).toEqual(['three probes in a row failed on fake-b: unavailable, HTTP 500']);
    for (const id of [5, 12, 13, 14, 21, 22, 31, 32, 41]) expect(reasonLines(byId(id))).toEqual([]);
    expect(reasonLines(withDetails(undefined, { kind: 'probe' }))).toEqual([]);
    expect(reasonLines(withDetails({ reason: 3 }, { kind: 'probe' }))).toEqual([]);
  });

  it('cuts a long reason to 200 characters', () => {
    const [line] = reasonLines(withDetails({ reason: 'x'.repeat(300) }, { kind: 'probe' }));
    expect(line).toHaveLength(200);
    expect(line.endsWith('...')).toBe(true);
    expect(cut('short')).toBe('short');
  });

  it('never splits a character of two units', () => {
    // The emoji's two units sit at 6 and 7; a cut at 7 would keep only the first.
    expect(cut('abcdef😀ghijk', 10)).toBe('abcdef...');
    expect(cut('abcde😀ghijkl', 10)).toBe('abcde😀...');
  });
});

describe('acceptLabel and rejectLabel', () => {
  const pair = (id: number) => [acceptLabel(byId(id)), rejectLabel(byId(id))];
  it('name the two choices of an item by what each does to it, never as the same thing', () => {
    expect(pair(12)).toEqual(['Map this id', 'Reject this id']);
    expect(pair(31)).toEqual(['Run without guards', 'Keep the current price']);
    expect(pair(32)).toEqual(['Run without guards', 'Reject the change']);
    expect(pair(21)).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair(22)).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair(51)).toEqual(['Keep the current model', 'Dismiss']);
    expect(pair(41)).toEqual(['Keep this link', 'Dismiss']);
    const held = { ...byId(31), details: { source: 'demo', guard: 'price', scope: 'price', offer: 'fake-a/swift-3' } } as unknown as ReviewItem;
    expect([acceptLabel(held), rejectLabel(held)]).toEqual(['Write this price', 'Keep the current price']);
    // A kind this screen does not know keeps the plain words.
    const other = { ...byId(21), kind: 'later' } as unknown as ReviewItem;
    expect([acceptLabel(other), rejectLabel(other)]).toEqual(['Keep as is', 'Reject']);
  });
});

describe('priceJump', () => {
  const guard = (details: object) => ({ ...byId(31), details }) as unknown as ReviewItem;
  it('is how many times a guard item would change a price, a fall counted as a rise', () => {
    expect(priceJump(byId(31))).toBe(1000);
    expect(priceJump(guard({ guard: 'price', text: 'offer a/b price.input would change from 2.4 to 24: more than 3x' }))).toBeCloseTo(10);
    expect(priceJump(guard({ guard: 'price', text: 'offer a/b price.output would change from 30 to 0.3: more than 3x' }))).toBeCloseTo(100);
    // A held price carries both prices: the largest move of any rate both set.
    expect(priceJump(guard({ scope: 'price', stored: { input: 3, output: 15 }, price: { input: 3, output: 300 } }))).toBe(20);
    // Several refused rates in one text: the largest.
    expect(priceJump(guard({ text: 'offer a/b price.input would change from 1 to 4: more than 3x; offer a/b price.output would change from 2 to 50: more than 3x' }))).toBe(25);
  });

  it('is 1 where no price changes: another guard, another kind, a price from or to nothing', () => {
    expect(priceJump(byId(32))).toBe(1);
    expect(priceJump(byId(21))).toBe(1);
    expect(priceJump(guard({ scope: 'price', stored: {}, price: { input: 3 } }))).toBe(1);
    expect(priceJump(guard({ text: 'offer a/b price.input would change from 0 to 4: outside 0.001 to 1000 USD per million tokens' }))).toBe(1);
  });
});

describe('namesOfItem', () => {
  it("names each value an item's details hold, with its page when it has one", () => {
    expect([...namesOfItem(byId(21))]).toStrictEqual([
      ['swift', '#/families/swift'], ['large-1', '#/models/large-1'], ['acme/swift-4', '#/catalog/acme/swift-4'],
    ]);
    expect([...namesOfItem(byId(12))]).toStrictEqual([['fake-a', '#/vendors/fake-a'], ['Swift-2', undefined]]);
    expect([...namesOfItem(byId(31))]).toStrictEqual([['demo', undefined], ['fake-a/swift-3', undefined]]);
    // cirrus-1 has no lab before it, so it may not be a model of the project: no page.
    expect([...namesOfItem(byId(51))]).toStrictEqual([
      ['fake-b', '#/vendors/fake-b'], ['cirrus', '#/families/cirrus'], ['cirrus-1', undefined], ['nimbus/cirrus-1', '#/catalog/nimbus/cirrus-1'],
    ]);
  });
});

describe('kindsOfItem', () => {
  it('says what each name is: a thing with a page, an id, or a word', () => {
    expect([...kindsOfItem(byId(21))]).toStrictEqual([['swift', 'family'], ['large-1', 'model'], ['acme/swift-4', 'catalog']]);
    expect([...kindsOfItem(byId(12))]).toStrictEqual([['fake-a', 'vendor'], ['Swift-2', 'id']]);
    // A source's name is a word, as the inbox writes it; the offer it read is an id.
    expect([...kindsOfItem(byId(31))]).toStrictEqual([['demo', 'word'], ['fake-a/swift-3', 'id']]);
    expect([...kindsOfItem(byId(51))]).toStrictEqual([['fake-b', 'vendor'], ['cirrus', 'family'], ['cirrus-1', 'id'], ['nimbus/cirrus-1', 'catalog']]);
    expect([...kindsOfItem(withDetails(undefined))]).toStrictEqual([]);
  });
});

describe('subjectLabel', () => {
  it("reads an item's key as what it is about, its name and what a guard checks", () => {
    expect(subjectLabel(byId(32))).toEqual({ lead: 'Source', name: 'demo', tail: 'size check' });
    expect(subjectLabel(withDetails({ source: 'demo', guard: 'churn' }, { kind: 'guard', subject: 'demo:churn' })))
      .toEqual({ lead: 'Source', name: 'demo', tail: 'change check' });
    expect(subjectLabel(withDetails({ source: 'demo', guard: 'disagree' }, { kind: 'guard', subject: 'demo:disagree' })).tail)
      .toBe('check against the other sources');
    expect(subjectLabel(withDetails({}, { kind: 'hold', subject: 'family:x:a/b' }))).toEqual({ lead: 'Family', name: 'x' });
    expect(subjectLabel(byId(41))).toEqual({ lead: 'Offer', name: 'fake-a/swift-3' });
    expect(subjectLabel(byId(12))).toEqual({ lead: '', name: 'fake-a/Swift-2' });
    expect(subjectLabel(withDetails({}, { kind: 'later' as unknown as ReviewItem['kind'], subject: 'x:y' }))).toEqual({ lead: '', name: 'x:y' });
  });
});

describe('kindWords', () => {
  it('names each kind in words, and keeps one it does not know', () => {
    expect(['unmatched', 'conflict', 'tie', 'hold', 'probe', 'guard', 'other'].map(kindWords)).toEqual([
      'No catalog match', 'Sources disagree', 'Versions tie', 'Family held', 'Test calls fail', 'Source to check', 'other',
    ]);
  });
});

describe('routedLine', () => {
  it('says whether a route sends the id, and names the inbox only for an open item', () => {
    expect(routedLine(byId(14))).toBe(ROUTED);
    expect(routedLine(byId(12))).toBe(NOT_ROUTED);
    expect(routedLine(byId(5))).toBe(NOT_SENT);
    expect(routedLine({ ...byId(5), routed: true })).toBe(ROUTED);
    expect(routedLine(byId(31))).toBeUndefined();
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
  it('is amber under a month and never red: a model that retires soon has not failed', () => {
    expect([0, 3, 7, 8, 30, 31].map(daysTone)).toEqual(['warn', 'warn', 'warn', 'warn', 'warn', 'none']);
  });
});

describe('soonWords', () => {
  it('tells the week and the month apart in words', () => {
    expect([3, 7, 8, 30, 31].map(soonWords)).toEqual([
      'Retires within a week', 'Retires within a week', 'Retires within a month', 'Retires within a month', 'Retires in more than a month',
    ]);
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
