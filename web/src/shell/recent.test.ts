// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { forget, forgetRecent, moved, pageOf, recent, remember, useRecent } from './recent';

// T is a moment in the last minute: the pages of these tests were viewed just now, T + 1 before T + 2.
const T = Date.now() - 60_000;
const DAY = 24 * 60 * 60 * 1000;
const stored = (key: string) => JSON.parse(localStorage.getItem(key) ?? 'null') as unknown;

describe('recently viewed', () => {
  it('keeps the eight newest, newest first', () => {
    for (let i = 1; i <= 10; i++) remember('p-eight', { href: `#/operations/op-${i}`, label: `op-${i}` }, T + i);
    expect(recent('p-eight').map((r) => r.label)).toEqual(['op-10', 'op-9', 'op-8', 'op-7', 'op-6', 'op-5', 'op-4', 'op-3']);
    expect(JSON.parse(localStorage.getItem('bobr-recent:p-eight')!)).toHaveLength(8);
  });

  it('keeps an address once, moving it to the front with its newest name', () => {
    remember('p-once', { href: '#/models/large-1', label: 'large-1' }, T + 1);
    remember('p-once', { href: '#/vendors/fake-a', label: 'fake-a' }, T + 2);
    remember('p-once', { href: '#/models/large-1', label: 'large-1 (renamed)' }, T + 3);
    expect(recent('p-once')).toEqual([
      { href: '#/models/large-1', label: 'large-1 (renamed)', at: T + 3 },
      { href: '#/vendors/fake-a', label: 'fake-a', at: T + 2 },
    ]);
  });

  it('does not write again for the page already first', () => {
    remember('p-same', { href: '#/models/large-1', label: 'large-1' }, T + 1);
    remember('p-same', { href: '#/models/large-1', label: 'large-1' }, T + 9);
    expect(recent('p-same')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: T + 1 }]);
  });

  it('keeps each project apart', () => {
    remember('p-a', { href: '#/models/large-1', label: 'large-1' }, T + 1);
    expect(recent('p-b')).toEqual([]);
  });

  it('ignores a page with no name or no address in the app', () => {
    remember('p-none', { href: '#/models/large-1', label: '  ' }, T + 1);
    remember('p-none', { href: 'https://example.com/', label: 'elsewhere' }, T + 2);
    expect(recent('p-none')).toEqual([]);
  });

  it('reads nothing from a store that holds something else', () => {
    localStorage.setItem('bobr-recent:p-odd', JSON.stringify([{ href: 7 }, 'x', { href: '#/models/large-1', label: 'large-1', at: T + 4 }]));
    expect(recent('p-odd')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: T + 4 }]);
    localStorage.setItem('bobr-recent:p-odd', JSON.stringify({ href: '#/models/large-1' }));
    expect(recent('p-odd')).toEqual([]);
  });

  it('tells a mounted reader when a page is viewed', () => {
    const { result } = renderHook(() => useRecent('p-live'));
    expect(result.current).toEqual([]);
    act(() => remember('p-live', { href: '#/budget/support', label: 'support' }, T + 5));
    expect(result.current).toEqual([{ href: '#/budget/support', label: 'support', at: T + 5 }]);
  });
  it('keeps each person of a project apart, under a key with the person in it', () => {
    remember('p-who', { href: '#/models/large-1', label: 'large-1' }, T + 1, 'ana@example.com');
    expect(recent('p-who', 'ana@example.com')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: T + 1 }]);
    expect(recent('p-who', 'bo@example.com')).toEqual([]);
    expect(recent('p-who')).toEqual([]);
    expect(localStorage.getItem('bobr-recent:p-who:ana%40example.com')).not.toBeNull();
  });

  it('keeps an object once whatever its query says, and a list address by its query', () => {
    remember('p-query', { href: '#/operations/support.reply', label: 'support.reply' }, T + 1);
    remember('p-query', { href: '#/vendors/fake-a', label: 'fake-a' }, T + 2);
    remember('p-query', { href: '#/operations/support.reply?tab=route', label: 'support.reply' }, T + 3);
    expect(recent('p-query').map((r) => r.href)).toEqual(['#/operations/support.reply', '#/vendors/fake-a']);
    // An agent has no page of its own: its calls are one address with a query, and two agents are two pages.
    remember('p-query', { href: '#/calls?caller=support-bot', label: 'support-bot' }, T + 4);
    remember('p-query', { href: '#/calls?caller=shop-search', label: 'shop-search' }, T + 5);
    expect(recent('p-query').map((r) => r.href).slice(0, 2)).toEqual(['#/calls?caller=shop-search', '#/calls?caller=support-bot']);
    expect([pageOf('#/prompts/support%2Freply?version=3'), pageOf('#/calls?caller=a'), pageOf('#/inbox')]).toEqual(['#/prompts/support%2Freply', '#/calls?caller=a', '#/inbox']);
  });

  it('keeps the kind a page was kept with, also when the page reports itself again without one', () => {
    remember('p-kind', { href: '#/calls?caller=support-bot', label: 'support-bot', kind: 'Agent' }, T + 1);
    remember('p-kind', { href: '#/vendors/fake-a', label: 'fake-a' }, T + 2);
    remember('p-kind', { href: '#/calls?caller=support-bot', label: 'support-bot' }, T + 3);
    expect(recent('p-kind')).toEqual([
      { href: '#/calls?caller=support-bot', label: 'support-bot', at: T + 3, kind: 'Agent' },
      { href: '#/vendors/fake-a', label: 'fake-a', at: T + 2 },
    ]);
  });

  it('reads no entry whose address is outside the app', () => {
    localStorage.setItem('bobr-recent:p-out', JSON.stringify([
      { href: 'https://example.com/x', label: 'elsewhere', at: T + 2 },
      { href: '#/models/large-1', label: 'large-1', at: T + 1 },
    ]));
    expect(recent('p-out')).toEqual([{ href: '#/models/large-1', label: 'large-1', at: T + 1 }]);
  });

  it('reads no page viewed more than 30 days ago', () => {
    const HOUR = DAY / 24;
    localStorage.setItem('bobr-recent:p-old:ana%40example.com', JSON.stringify([
      { href: '#/models/large-1', label: 'large-1', at: T - DAY },
      { href: '#/traces/users/user-17', label: 'user-17', at: T - 30 * DAY + HOUR },
      { href: '#/traces/users/user-9', label: 'user-9', at: T - 30 * DAY - HOUR },
      { href: '#/vendors/fake-a', label: 'fake-a', at: T - 400 * DAY },
    ]));
    expect(recent('p-old', 'ana@example.com').map((r) => r.label)).toEqual(['large-1', 'user-17']);
    // The age is counted from the moment of the read: two hours on, the page of 30 days less an hour is gone too.
    expect(recent('p-old', 'ana@example.com', T + 2 * HOUR).map((r) => r.label)).toEqual(['large-1']);
    expect(recent('p-old', 'ana@example.com', T + 40 * DAY)).toEqual([]);
  });

  it('writes no old page back when a page is viewed', () => {
    localStorage.setItem('bobr-recent:p-again', JSON.stringify([
      { href: '#/models/large-1', label: 'large-1', at: T - DAY },
      { href: '#/traces/users/user-9', label: 'user-9', at: T - 31 * DAY },
    ]));
    remember('p-again', { href: '#/vendors/fake-a', label: 'fake-a' }, T);
    expect(stored('bobr-recent:p-again')).toEqual([
      { href: '#/vendors/fake-a', label: 'fake-a', at: T },
      { href: '#/models/large-1', label: 'large-1', at: T - DAY },
    ]);
  });

  it('takes the old pages out of the browser when a list is read: the lists of other people and projects too', () => {
    const fresh = { href: '#/models/large-1', label: 'large-1', at: T - DAY };
    const old = { href: '#/traces/users/user-9', label: 'user-9', at: T - 31 * DAY };
    localStorage.setItem('bobr-recent:p-sweep:ana%40example.com', JSON.stringify([fresh, old]));
    // Lists this page never read: a person who has not come back, and another project.
    localStorage.setItem('bobr-recent:p-sweep:bo%40example.com', JSON.stringify([old]));
    localStorage.setItem('bobr-recent:p-far:ana%40example.com', JSON.stringify([fresh, old, old]));
    localStorage.setItem('bobr-theme', 'dark');
    const { result } = renderHook(() => useRecent('p-sweep', 'ana@example.com'));
    expect(result.current).toEqual([fresh]);
    expect(stored('bobr-recent:p-sweep:ana%40example.com')).toEqual([fresh]);
    expect(stored('bobr-recent:p-far:ana%40example.com')).toEqual([fresh]);
    // A list with no page left goes whole: its key holds the person's name.
    expect(localStorage.getItem('bobr-recent:p-sweep:bo%40example.com')).toBeNull();
    expect(recent('p-sweep', 'bo@example.com')).toEqual([]);
    expect(localStorage.getItem('bobr-theme')).toBe('dark');
  });

  it('leaves a list with no old page as it is stored', () => {
    const list = [{ href: '#/models/large-1', label: 'large-1', at: T - DAY, kind: 'Model' }];
    localStorage.setItem('bobr-recent:p-kept:ana%40example.com', JSON.stringify(list));
    const before = localStorage.getItem('bobr-recent:p-kept:ana%40example.com');
    renderHook(() => useRecent('p-kept', 'ana@example.com'));
    expect(localStorage.getItem('bobr-recent:p-kept:ana%40example.com')).toBe(before);
  });

  it('forgets every list on the browser, and tells a mounted reader', () => {
    const { result } = renderHook(() => useRecent('p-gone', 'ana@example.com'));
    act(() => remember('p-gone', { href: '#/budget/support', label: 'support' }, T + 5, 'ana@example.com'));
    // A list another page of the app wrote, which this page never read.
    localStorage.setItem('bobr-recent:p-other:bo%40example.com', JSON.stringify([{ href: '#/models/large-1', label: 'large-1', at: T + 1 }]));
    // And one with a page that is old already: it goes with the rest.
    localStorage.setItem('bobr-recent:p-aged:ana%40example.com', JSON.stringify([{ href: '#/models/large-1', label: 'large-1', at: T - 31 * DAY }]));
    localStorage.setItem('bobr-theme', 'dark');
    expect(result.current).toHaveLength(1);
    act(() => forgetRecent());
    expect(result.current).toEqual([]);
    expect(recent('p-gone', 'ana@example.com')).toEqual([]);
    expect(Object.keys(localStorage).filter((k) => k.startsWith('bobr-recent:'))).toEqual([]);
    expect(localStorage.getItem('bobr-theme')).toBe('dark');
  });

  it("forgets one person's list in one project and no other: another person's, the person's own elsewhere, a list with no name", () => {
    const { result } = renderHook(() => useRecent('p-own', 'ana@example.com'));
    act(() => remember('p-own', { href: '#/budget/support', label: 'support' }, T + 5, 'ana@example.com'));
    const page = [{ href: '#/models/large-1', label: 'large-1', at: T + 1 }];
    // Lists this page never read: another person's in the project, Ana's in another project, and the list kept
    // with no name, in a project whose name is the person's.
    const others = ['bobr-recent:p-own:bo%40example.com', 'bobr-recent:p-else:ana%40example.com', 'bobr-recent:ana%40example.com'];
    for (const key of others) localStorage.setItem(key, JSON.stringify(page));
    remember('p-own', { href: '#/models/large-2', label: 'large-2' }, T + 2);
    expect(result.current).toHaveLength(1);
    act(() => forgetRecent('p-own', 'ana@example.com'));
    expect(result.current).toEqual([]);
    expect(recent('p-own', 'ana@example.com', T + 6)).toEqual([]);
    expect(Object.keys(localStorage).filter((k) => k.startsWith('bobr-recent:')).sort()).toEqual([...others, 'bobr-recent:p-own'].sort());
    for (const key of others) expect(JSON.parse(localStorage.getItem(key)!)).toEqual(page);
    expect(recent('p-own', 'bo@example.com', T + 6)).toEqual(page);
    expect(recent('p-own', undefined, T + 6).map((r) => r.href)).toEqual(['#/models/large-2']);
  });

  it('moves every page of a renamed object to its new name, where it stood, and renames the ones named after it', () => {
    remember('p-moved', { href: '#/operations/support.reply/route', label: 'Route of support.reply' }, T + 1);
    remember('p-moved', { href: '#/models/large-1', label: 'large-1' }, T + 2);
    remember('p-moved', { href: '#/operations/support.reply', label: 'support.reply', kind: 'Operation' }, T + 3);
    remember('p-moved', { href: '#/operations/support.classify', label: 'support.classify' }, T + 4);
    moved('p-moved', '#/operations/support.reply?tab=x', '#/operations/support.answer');
    expect(recent('p-moved')).toEqual([
      { href: '#/operations/support.classify', label: 'support.classify', at: T + 4 },
      { href: '#/operations/support.answer', label: 'support.answer', at: T + 3, kind: 'Operation' },
      { href: '#/models/large-1', label: 'large-1', at: T + 2 },
      { href: '#/operations/support.answer/route', label: 'Route of support.reply', at: T + 1 },
    ]);
  });

  it('moves a page whose name needs encoding, and keeps a page already under the new address once', () => {
    remember('p-enc', { href: '#/prompts/support%2Freply', label: 'support/reply' }, T + 1);
    remember('p-enc', { href: '#/prompts/support%2Fanswer', label: 'support/answer' }, T + 2);
    moved('p-enc', '#/prompts/support%2Freply', '#/prompts/support%2Fanswer');
    expect(recent('p-enc')).toEqual([{ href: '#/prompts/support%2Fanswer', label: 'support/answer', at: T + 2 }]);
  });

  it('leaves the list alone when the address only changed its query, or went to another kind of page, or nothing was kept', () => {
    remember('p-same', { href: '#/traces/t/abc', label: 'abc' }, T + 1);
    const before = recent('p-same');
    moved('p-same', '#/traces/t/abc?span=1', '#/traces/t/abc?span=2');
    moved('p-same', '#/capacity', '#/models');
    moved('p-same', '#/alerts/cost-spike', '#/alerts/support-errors');
    moved('p-same', '#/traces/t/abc', '#/traces/t/abc/spans/s1');
    expect(recent('p-same')).toEqual(before);
  });

  it('forgets one page by its address, whatever its query says', () => {
    remember('p-one', { href: '#/operations/support.reply', label: 'support.reply' }, T + 1);
    remember('p-one', { href: '#/models/large-1', label: 'large-1' }, T + 2);
    forget('p-one', '#/operations/support.reply?tab=route');
    expect(recent('p-one').map((r) => r.href)).toEqual(['#/models/large-1']);
    forget('p-one', '#/vendors/fake-a');
    expect(recent('p-one').map((r) => r.href)).toEqual(['#/models/large-1']);
  });
});
