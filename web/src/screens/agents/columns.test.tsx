// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import type { APIKey, Change } from '../../api/types';
import { statusOf } from '../../ui/status';
import type { Quota } from '../keys/quota';
import { ErrorCell, errorRates, errorRateSpec, keyState, type KeyStateName, QuotaLine, ratesByKey, RoleCell, stateOf } from './columns';

const NOW = new Date('2026-12-27T12:00:00Z');
const key = (over: Partial<APIKey> = {}): APIKey => ({
  id: 'key-1', project: 'demo', name: 'support-bot', role: 'change', prefix: 'bobr_Tf6pAa2', created_at: '2026-12-01T00:00:00Z', ...over,
});
const quota = (over: Partial<Quota> = {}): Quota => ({
  budget: 'quota.caller.support-bot', caller: 'support-bot', limit_usd: 50, window: 'month', alert_at: 0.8, at_limit: 'block', spent_usd: 50, share: 1, ...over,
});

describe('keyState', () => {
  it('says active for a key used in the last 15 minutes', () => {
    expect(keyState(key({ last_used_at: '2026-12-27T11:58:00Z' }), undefined, NOW)).toEqual({ state: 'active', tone: 'ok', label: 'Active: used 2\u00a0min\u00a0ago' });
    expect(keyState(key({ last_used_at: '2026-12-27T11:45:00Z' }), undefined, NOW).state).toBe('active');
  });

  it('says idle from 15 minutes to 7 days, and stale after', () => {
    expect(keyState(key({ last_used_at: '2026-12-27T07:00:00Z' }), undefined, NOW)).toEqual({ state: 'idle', tone: 'none', label: 'Idle: last used 5\u00a0h\u00a0ago' });
    expect(keyState(key({ last_used_at: '2026-12-15T09:00:00Z' }), undefined, NOW)).toEqual({ state: 'stale', tone: 'warn', label: 'Stale: last used Dec 15' });
  });

  it('says not used yet for a key with no last use', () => {
    expect(keyState(key(), undefined, NOW)).toEqual({ state: 'unused', tone: 'none', label: 'Not used yet' });
  });

  it('says active for a key that has calls before its last use is written', () => {
    // The server writes a last use to about a minute: a key whose first call just arrived has calls and no last use.
    expect(keyState(key(), undefined, NOW, 1)).toEqual({ state: 'active', tone: 'ok', label: 'Active: made its first call' });
    expect(keyState(key(), undefined, NOW, 12)).toEqual({ state: 'active', tone: 'ok', label: 'Active: made its first calls' });
    expect(stateOf(key(), false, NOW, 3).state).toBe('active');
    // No calls, or none known, is still not used.
    expect(keyState(key(), undefined, NOW, 0).state).toBe('unused');
    expect(stateOf(key(), false, NOW, undefined).state).toBe('unused');
  });

  it('reads the last use, not the calls, once one is written, and keeps revoked and blocked first', () => {
    expect(keyState(key({ last_used_at: '2026-12-15T09:00:00Z' }), undefined, NOW, 3)).toEqual({ state: 'stale', tone: 'warn', label: 'Stale: last used Dec 15' });
    expect(keyState(key(), quota(), NOW, 3).state).toBe('blocked');
    expect(keyState(key({ revoked_at: '2026-12-09T10:00:00Z' }), undefined, NOW, 3).state).toBe('revoked');
  });

  it('says blocked when the quota is used up and blocks, even for a key in use', () => {
    expect(keyState(key({ last_used_at: '2026-12-27T11:58:00Z' }), quota(), NOW)).toEqual({ state: 'blocked', tone: 'fail', label: 'Blocked: its quota is used up' });
    // A quota that only alerts, or one with room, blocks nothing.
    expect(keyState(key({ last_used_at: '2026-12-27T11:58:00Z' }), quota({ at_limit: 'alert' }), NOW).state).toBe('active');
    expect(keyState(key({ last_used_at: '2026-12-27T11:58:00Z' }), quota({ share: 0.99 }), NOW).state).toBe('active');
  });

  it('says revoked before anything else, in the tone the kit gives a revoked thing', () => {
    expect(keyState(key({ revoked_at: '2026-12-09T10:00:00Z', last_used_at: '2026-12-27T11:58:00Z' }), quota(), NOW)).toEqual({ state: 'revoked', tone: 'off', label: 'Revoked Dec 9' });
  });

  it("takes every state's tone from the kit's status words, and names none itself", () => {
    const cases: [KeyStateName, APIKey, Quota | undefined][] = [
      ['active', key({ last_used_at: '2026-12-27T11:58:00Z' }), undefined],
      ['idle', key({ last_used_at: '2026-12-27T07:00:00Z' }), undefined],
      ['stale', key({ last_used_at: '2026-12-15T09:00:00Z' }), undefined],
      ['blocked', key(), quota()],
      ['unused', key(), undefined],
      ['revoked', key({ revoked_at: '2026-12-09T10:00:00Z' }), undefined],
    ];
    for (const [state, k, q] of cases) {
      const s = keyState(k, q, NOW);
      expect([s.state, s.tone]).toEqual([state, statusOf(state).tone]);
    }
  });
});

describe('ratesByKey', () => {
  const renamed = (name: string, renamed_from: string) => ({ kind: 'key', name, renamed_from }) as Change;

  it("counts the calls a renamed key made under its former names as the key's own", () => {
    const rates = new Map([['helper-bot', { calls: 100, rate: 0.01 }], ['support-bot', { calls: 300, rate: 0.05 }], ['ci-deploy', { calls: 10, rate: 0.5 }]]);
    const got = ratesByKey(rates, [renamed('helper-bot', 'support-bot')]);
    // 1 of 100 and 15 of 300 failed: 16 of 400.
    expect(got.get('helper-bot')).toEqual({ calls: 400, rate: 0.04 });
    expect(got.has('support-bot')).toBe(false);
    expect(got.get('ci-deploy')).toEqual({ calls: 10, rate: 0.5 });
  });

  it('gives a key renamed twice the calls of both names, and one that only called under the old name its rate', () => {
    const rates = new Map([['a-1', { calls: 50, rate: 0.1 }], ['a-2', { calls: 50, rate: 0.3 }]]);
    expect(ratesByKey(rates, [renamed('a-3', 'a-2'), renamed('a-3', 'a-1')]).get('a-3')).toEqual({ calls: 100, rate: 0.2 });
    // A key renamed back holds its own name as a former one: nothing moves.
    expect(ratesByKey(rates, [renamed('a-1', 'a-1')])).toEqual(rates);
    expect(ratesByKey(rates, [])).toBe(rates);
  });
});

describe('errorRates', () => {
  const answer = {
    columns: [{ name: 'caller', kind: 'key' as const }, { name: 'calls', kind: 'measure' as const }, { name: 'error_rate', kind: 'measure' as const }],
    rows: [{ keys: ['support-bot'], values: [212, 0.0613] }, { keys: ['checkout-web'], values: [0, null] }, { keys: ['_other'], values: [9, 0.5] }],
    totals: { keys: [], values: [221, 0.08] }, filters: [], source: 'raw' as const, approximate: false,
  };

  it('reads calls and the error rate by caller, whatever order the measures come in', () => {
    expect(errorRates(answer).get('support-bot')).toEqual({ calls: 212, rate: 0.0613 });
    const swapped = { ...answer, columns: [answer.columns[0], answer.columns[2], answer.columns[1]], rows: [{ keys: ['support-bot'], values: [0.0613, 212] }] };
    expect(errorRates(swapped).get('support-bot')).toEqual({ calls: 212, rate: 0.0613 });
  });

  it('knows nothing of a caller with no calls, of the folded row, or without an answer', () => {
    const rates = errorRates(answer);
    expect(rates.has('checkout-web')).toBe(false);
    expect(rates.has('_other')).toBe(false);
    expect(errorRates(undefined).size).toBe(0);
  });

  it('asks for the week by caller, the 50 with the most calls', () => {
    expect(errorRateSpec('2026-12-21T00:00:00Z')).toEqual({
      grain: 'calls', measures: ['calls', 'error_rate'], by: ['caller'], since: '2026-12-21T00:00:00Z', limit: 50, order: '-calls',
    });
  });
});

describe('ErrorCell', () => {
  it('writes the rate, red over 5%, with the failed calls in its tooltip', () => {
    const { rerender } = render(<ErrorCell rate={{ calls: 212, rate: 0.0613 }} />);
    const bad = screen.getByText('6.1%');
    expect(bad.className).toBe('ky-err ky-bad');
    expect(bad.getAttribute('title')).toBe('13 of 212 calls failed');
    rerender(<ErrorCell rate={{ calls: 2927, rate: 0.024 }} />);
    expect(screen.getByText('2.4%').className).toBe('ky-err');
  });

  it('draws a dash for a caller it knows nothing of', () => {
    const { container } = render(<ErrorCell />);
    expect(container.textContent).toBe('-');
  });
});

describe('RoleCell', () => {
  it('is one chip with the role, a link to Access', () => {
    render(<RoleCell k={key()} />);
    const chip = screen.getByRole('link', { name: 'Change' });
    expect(chip.getAttribute('href')).toBe('#/access');
    expect(chip.className).toContain('chip');
    expect(screen.queryByText(/^\+/)).toBeNull();
  });

  it('is tinted, never ringed: a ring is a button\'s', () => {
    render(<RoleCell k={key()} />);
    expect(screen.getByRole('link', { name: 'Change' }).className).toBe('chip sm');
  });

  it('counts what else binds the key after the chip, a tenant and each grant, and names them in the tooltip', () => {
    render(<RoleCell k={key({ role: 'call', tenant: 'tenant-a', grants: ['tenant_keys', 'budget-limits:support', 'prompts:support/', 'made_up'] })} />);
    const more = screen.getByText('+5');
    const names = 'Tenant tenant-a, sets tenant keys, sets bucket limits of budget support, writes prompts under support/, made_up';
    expect([more.className, more.getAttribute('title'), more.getAttribute('aria-label')]).toEqual(['chip sm ol', names, `5 more: ${names}`]);
  });
});

describe('QuotaLine', () => {
  it('is one line under its bar, linked to its budget', () => {
    render(<QuotaLine q={quota({ limit_usd: 5000, spent_usd: 4075.26, share: 0.815 })} />);
    const link = screen.getByRole('link', { name: /82% of \$5,000\.00/ });
    expect(link.getAttribute('href')).toContain('quota.caller.support-bot');
    expect(link.querySelector('.qt')?.className).toBe('qt warn');
    // The bar is the kit's Meter, amber from the quota's alert on.
    const bar = link.querySelector('[role="meter"]')!;
    expect([bar.className, bar.getAttribute('aria-label')]).toEqual(['mtr sm qt-bar', 'support-bot quota used']);
    expect(bar.querySelector('.mtr-fill')!.className).toBe('mtr-fill warn');
    expect(link.querySelector('.qt-t')?.textContent).toBe('82% of $5,000.00');
  });

  it('says what a used-up quota does in words of its color, and its window when it is a day', () => {
    const words = () => [document.querySelector('.qt')?.className, document.querySelector('.qt-t')?.textContent, document.querySelector('.qt-t .qt-over')?.textContent];
    const { rerender } = render(<QuotaLine q={quota()} />);
    // One that blocks is red, and says so.
    expect(words()).toEqual(['qt over', '100% of $50.00, blocked', 'blocked']);
    expect(document.querySelector('.mtr-fill')?.className).toBe('mtr-fill fail');
    // One that only alerts lets the calls through: amber, as on Home, and the words say the calls go on.
    rerender(<QuotaLine q={quota({ at_limit: 'alert', window: 'day', spent_usd: 60, share: 1.2 })} />);
    expect(words()).toEqual(['qt warn', '120% of $50.00 a day, still calling', 'still calling']);
    expect(document.querySelector('.mtr-fill')?.className).toBe('mtr-fill warn');
    rerender(<QuotaLine q={quota({ at_limit: 'switch', switch_to: 'small-1', share: 1 })} />);
    expect(words()).toEqual(['qt warn', '100% of $50.00, switched', 'switched']);
    expect(document.querySelector('.mtr-fill')?.className).toBe('mtr-fill warn');
    // Under its limit a quota has no state to say: the amounts alone, in grey.
    rerender(<QuotaLine q={quota({ spent_usd: 45, share: 0.9 })} />);
    expect(words()).toEqual(['qt warn', '90% of $50.00', undefined]);
  });
});
