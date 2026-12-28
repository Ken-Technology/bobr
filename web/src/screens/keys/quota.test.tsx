// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import type { Change, QuotaSetResult } from '../../api/types';
import { atLimitWords, type Quota, QuotaCell, quotaText, quotaTone } from './quota';
import { describeQuota, quotaAction, quotaResult } from './QuotaDrawer';

const q = (more: Partial<Quota> = {}): Quota => ({
  budget: 'quota.caller.ci-bot', caller: 'ci-bot', limit_usd: 1000, window: 'month', alert_at: 0.8, at_limit: 'block',
  spent_usd: 412.06, share: 0.5, ...more,
}) as Quota;

describe('a quota in words', () => {
  it('says what was spent of how much, per day or month', () => {
    expect(quotaText(q())).toBe('$412.06 of $1,000.00 a month');
    expect(quotaText(q({ spent_usd: 5837, limit_usd: 8000, window: 'day' }))).toBe('$5,837.00 of $8,000.00 a day');
    expect(quotaText(q({ limit_usd: 12.5 }))).toBe('$412.06 of $12.50 a month');
    expect([atLimitWords(q()), atLimitWords(q({ at_limit: 'switch', switch_to: 'small-1' })), atLimitWords(q({ at_limit: 'alert' }))])
      .toEqual(['block calls', 'switch to small-1', 'only alert']);
    expect(atLimitWords(q({ at_limit: 'switch', switch_to: 'small-1' }), true)).toBe('switch to `small-1`');
  });

  it('draws a bar, amber from the alert on and red past the limit with what that does, or says there is none', () => {
    const { container, rerender } = render(<QuotaCell q={q()} />);
    // The bar is the kit's Meter, its small size: a meter named by whose quota it is, grey under the alert.
    const bar = () => container.querySelector<HTMLElement>('[role="meter"]')!;
    const fill = () => bar().querySelector<HTMLElement>('.mtr-fill')!;
    expect(bar().className).toBe('mtr sm qt-bar');
    expect(bar().getAttribute('aria-label')).toBe('ci-bot quota used');
    expect([bar().getAttribute('aria-valuenow'), bar().getAttribute('aria-valuetext')]).toEqual(['50', '50%']);
    expect(container.querySelector('.qt-fill')).toBeNull();
    expect(container.querySelector('.qt')!.classList.contains('warn')).toBe(false);
    expect(fill().style.width).toBe('50%');
    expect(fill().className).toBe('mtr-fill');
    expect(container.textContent).toBe('$412.06 of $1,000.00 a month');
    rerender(<QuotaCell q={q({ share: 0.85, spent_usd: 850 })} />);
    expect(container.querySelector('.qt')!.classList.contains('warn')).toBe(true);
    expect(fill().className).toBe('mtr-fill warn');
    expect(container.querySelector('.qt-over')).toBeNull();
    rerender(<QuotaCell q={q({ share: 1.4, spent_usd: 1400 })} />);
    expect(container.querySelector('.qt')!.classList.contains('over')).toBe(true);
    expect(container.querySelector('.qt')!.classList.contains('warn')).toBe(false);
    expect(fill().style.width).toBe('100%');
    expect(fill().className).toBe('mtr-fill fail');
    expect(bar().getAttribute('aria-valuetext')).toBe('140%');
    expect(container.querySelector('.qt-over')!.textContent).toBe('Blocking');
    // Red is for a quota that refuses calls. One past its limit that lets them through is amber, as Home's budgets are.
    rerender(<QuotaCell q={q({ share: 1, spent_usd: 1000, at_limit: 'switch', switch_to: 'small-1' })} />);
    expect(container.querySelector('.qt-over')!.textContent).toBe('Switched to small-1');
    expect([container.querySelector('.qt')!.className, fill().className]).toEqual(['qt warn', 'mtr-fill warn']);
    rerender(<QuotaCell q={q({ share: 2, spent_usd: 2000, at_limit: 'alert' })} />);
    expect(container.querySelector('.qt-over')!.textContent).toBe('Over, alerting only');
    expect([container.querySelector('.qt')!.className, fill().className]).toEqual(['qt warn', 'mtr-fill warn']);
    // A tenant's quota is named by its tenant.
    rerender(<QuotaCell q={q({ caller: undefined, tenant: 'tenant-7', budget: 'quota.tenant.tenant-7' })} />);
    expect(bar().getAttribute('aria-label')).toBe('tenant-7 quota used');
    rerender(<QuotaCell />);
    expect(container.textContent).toBe('No quota');
  });
});

describe('quotaTone', () => {
  it('is red only for a quota that blocks calls, amber past the alert or over without blocking, else none', () => {
    expect(quotaTone(q())).toBeUndefined();
    expect(quotaTone(q({ share: 0.8 }))).toBe('warn');
    expect(quotaTone(q({ share: 1 }))).toBe('fail');
    expect(quotaTone(q({ share: 1.12, at_limit: 'alert' }))).toBe('warn');
    expect(quotaTone(q({ share: 1.12, at_limit: 'switch', switch_to: 'small-1' }))).toBe('warn');
  });
});

describe('the quota review', () => {
  const spec = { match: { caller: ['ci-bot'] }, metric: 'usd', limit: 1000, window: 'month', hard: true };
  const answer = (changes: Partial<Change>[], quotas: Quota[]): QuotaSetResult => ({
    change_set: null, quotas,
    changes: changes.map((c) => ({ id: 0, project: 'demo', kind: 'budget', version: 2, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z', ...c })),
  }) as unknown as QuotaSetResult;

  it('names each caller or tenant, not its budget, and lists the rest as already as asked', () => {
    const r = quotaResult(answer(
      [{ name: 'quota.caller.ci-bot', before: spec as never, after: { ...spec, limit: 500 } as never }],
      [q({ limit_usd: 500, share: 0.82412 }), q({ budget: 'quota.tenant.tenant-7', caller: undefined, tenant: 'tenant-7' })],
    ));
    expect(r.changes.map((c) => [c.kind, c.name])).toEqual([['caller', 'ci-bot']]);
    expect(r.unchanged).toEqual(['tenant tenant-7']);
    expect(describeQuota(r.changes[0])).toEqual([
      'Quota: $1,000.00 a month → $500.00 a month.',
      'Already spent $412.06 this month, 82% of the new quota.',
    ]);
  });

  it('says none for a new quota, and today for a daily one', () => {
    const r = quotaResult(answer(
      [{ name: 'quota.caller.ci-bot', version: 1, before: null, after: spec as never }],
      [q({ window: 'day', limit_usd: 20, at_limit: 'switch', switch_to: 'small-1', spent_usd: 18, share: 0.9 })],
    ));
    expect(describeQuota(r.changes[0])).toEqual([
      'Quota: none → $20.00 a day.',
      'At the limit: none → switch to `small-1`.',
      'Alert at: none → 80%.',
      'Already spent $18.00 today, 90% of the new quota.',
    ]);
  });

  it('says what starts at apply when the holder is already past the new quota', () => {
    const cases: [Partial<Quota>, string][] = [
      [{ at_limit: 'block' }, 'Already spent $4,041.74 this month, over the new quota of $5.00: once it applies, its calls are refused until the month starts over.'],
      [{ at_limit: 'switch', switch_to: 'small-1' }, 'Already spent $4,041.74 this month, over the new quota of $5.00: once it applies, its calls run on `small-1` until the month starts over.'],
      [{ at_limit: 'alert' }, 'Already spent $4,041.74 this month, over the new quota of $5.00: once it applies, it alerts, and its calls go ahead.'],
      [{ at_limit: 'block', window: 'day' }, 'Already spent $4,041.74 today, over the new quota of $5.00: once it applies, its calls are refused until the day starts over.'],
    ];
    for (const [more, line] of cases) {
      const r = quotaResult(answer(
        [{ name: 'quota.caller.ci-bot', version: 1, before: null, after: { ...spec, limit: 5 } as never }],
        [q({ limit_usd: 5, spent_usd: 4041.74, share: 808.348, ...more })],
      ));
      expect(describeQuota(r.changes[0])!.at(-1)).toBe(line);
    }
  });

  it('leaves other kinds to describeChange', () => {
    expect(describeQuota({ kind: 'operation' } as Change)).toBeUndefined();
  });

  it('greys Set quota past 1,000 rows', () => {
    const a = quotaAction<string>({ field: 'caller', nameOf: (s) => s, quotas: [] });
    expect(a.label).toBe('Set quota');
    expect(a.why?.(Array.from({ length: 1001 }, (_, i) => `c-${i}`))).toBe('Set a quota on at most 1,000 at once');
    expect(a.why?.(['c-1'])).toBeUndefined();
  });
});
