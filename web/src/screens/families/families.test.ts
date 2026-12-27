// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { byMove, changeText, editRole, evalText, familyNotices, familyState, followOf, signedMoney } from './families';
import { move, notice } from './fixtures';
import type { FamilySpec, FamilyStatus, Notice } from './types';

describe('familyNotices', () => {
  it("keeps the family's own notices, newest first", () => {
    const all = [
      notice(1, 'family.waiting', 'family:swift:acme/swift-3', '2026-11-22T09:00:00Z', 'waits'),
      notice(2, 'family.moved', 'family:swift', '2026-11-23T14:05:00Z', 'moved'),
      notice(3, 'price.changed', 'family:swift', '2026-11-23T15:00:00Z', 'another type'),
      notice(4, 'family.moved', 'family:other', '2026-11-23T15:00:00Z', 'another family'),
      notice(5, 'family.moved', 'family:swiftly', '2026-11-23T15:00:00Z', 'a longer name'),
      notice(6, 'family.held', 'family:swiftly:acme/swift-3', '2026-11-23T15:00:00Z', 'a longer name, held'),
    ];
    expect(familyNotices(all, 'swift').map((n) => n.id)).toEqual([2, 1]);
  });
});

describe('byMove', () => {
  const moves = [move({ id: 3, created_at: '2026-11-23T15:10:00Z' }), move({ id: 2, created_at: '2026-11-23T14:05:00Z' })];

  it('gives each notice to the newest move at or before it, and older ones to before', () => {
    const at = notice(10, 'family.moved', 'family:swift', '2026-11-23T14:05:00Z', 'at move 2');
    const between = notice(11, 'family.reverted', 'family:swift', '2026-11-23T15:00:00Z', 'between');
    const after = notice(12, 'family.measured', 'family:swift', '2026-11-30T15:10:00Z', 'after move 3');
    const old = notice(9, 'family.waiting', 'family:swift:acme/swift-3', '2026-11-22T09:00:00Z', 'before every move');
    const { before, of } = byMove(moves, [old, at, after, between]);
    expect(of.get(3)!.map((n) => n.id)).toEqual([12]);
    expect(of.get(2)!.map((n) => n.id)).toEqual([11, 10]);
    expect(before.map((n) => n.id)).toEqual([9]);
  });

  it('gives a notice to the move its data names, and falls back to the time', () => {
    const withData = (n: Notice, data: object): Notice => ({ ...n, data: data as Notice['data'] });
    // Move 2's measure comes 7 days after it, so it is later than move 3 too.
    const measured = withData(notice(12, 'family.measured', 'family:swift', '2026-11-30T14:05:00Z', 'measure of move 2'), { move_id: 2 });
    const unknown = withData(notice(13, 'family.eval_reported', 'family:swift', '2026-11-30T15:00:00Z', 'a move not listed'), { move_id: 99 });
    const odd = withData(notice(14, 'family.measured', 'family:swift', '2026-11-30T16:00:00Z', 'not a number'), { move_id: '2' });
    const { of } = byMove(moves, [measured, unknown, odd]);
    expect(of.get(2)!.map((n) => n.id)).toEqual([12]);
    expect(of.get(3)!.map((n) => n.id)).toEqual([14, 13]);
  });

  it('gives every move a list, and everything to before when there is no move', () => {
    expect(byMove(moves, []).of.get(2)).toEqual([]);
    const n = notice(1, 'family.waiting', 'family:swift:acme/swift-3', '2026-11-22T09:00:00Z', 'waits');
    expect(byMove([], [n]).before).toEqual([n]);
  });
});

describe('money and change', () => {
  it('signs a rise and leaves a fall to money', () => {
    expect(signedMoney(0.0192)).toBe('+$0.02');
    expect(signedMoney(0)).toBe('$0.00');
    expect(signedMoney(-2.5)).toBe('-$2.50');
  });

  it('reads a change a month, or unknown', () => {
    expect(changeText({ delta_monthly_usd: 0.021 })).toBe('+$0.02 a month');
    expect(changeText({ delta_monthly_usd: -2.5 })).toBe('-$2.50 a month');
    expect(changeText({ delta_monthly_usd: null })).toBe('unknown');
    expect(changeText({})).toBe('unknown');
    expect(changeText(null)).toBe('unknown');
  });
});

describe('roles and follow', () => {
  it('asks admin for a locked family, change otherwise', () => {
    expect(editRole({ catalog_family: 'acme/swift', current: 'swift-3', locked: true })).toBe('admin');
    expect(editRole({ catalog_family: 'acme/swift', current: 'swift-3' })).toBe('change');
  });

  it('reads follow as latest only when it is latest', () => {
    expect(followOf({ catalog_family: 'acme/swift', current: 'swift-3', follow: 'latest' })).toBe('latest');
    expect(followOf({ catalog_family: 'acme/swift', current: 'swift-3', follow: '' })).toBe('off');
    expect(followOf({ catalog_family: 'acme/swift', current: 'swift-3' })).toBe('off');
  });
});

describe('evalText', () => {
  it('writes an eval run as its operation and state, else as short JSON', () => {
    expect(evalText({ operation: 'support.reply', status: 'passed' })).toBe('support.reply: passed');
    expect(evalText({ operation: 'support.reply', done: false })).toBe('support.reply: running');
    expect(evalText({ operation: 'support.reply', done: true, gate: 'pass' })).toBe('support.reply: done, gate pass');
    expect(evalText({ operation: 'support.reply', done: true, error: 'no test set' })).toBe('support.reply: failed: no test set');
    expect(evalText({ id: 'r-1' })).toBe('id: r-1');
    expect(evalText({ note: 'x'.repeat(200) })).toHaveLength(80);
  });
});

describe('familyState', () => {
  it("says a family's state as its status mark shows it", () => {
    const spec = { catalog_family: 'acme/swift', current: 'large-1', follow: 'latest' } as FamilySpec;
    expect(familyState(spec)).toEqual({ tone: 'ok', label: 'Following the latest release' });
    expect(familyState({ ...spec, follow: 'off' })).toEqual({ tone: 'off', label: 'Not following' });
    expect(familyState({ ...spec, follow: '' } as FamilySpec)).toEqual({ tone: 'off', label: 'Not following' });
    // A member that waits wins while the family follows: it is what a person must look at.
    const waiting = { waiting: { model: 'acme/swift-4', reason: 'lacks tools' } } as FamilyStatus;
    expect(familyState(spec, waiting)).toEqual({ tone: 'warn', label: 'Waiting for acme/swift-4' });
    // With following off the family waits for nothing, though the server still names the member its checks hold.
    expect(familyState({ ...spec, follow: 'off' }, waiting)).toEqual({ tone: 'off', label: 'Not following' });
  });
});
