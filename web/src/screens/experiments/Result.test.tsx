// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { pageFixtures } from './fixtures.page';
import type { Replay } from './Page';
import { resultTone, sentShares, shareWords, withNames } from './Result';

type S = components['schemas'];
type ReportBody = Omit<S['Report'], 'replay'> & { replay?: Replay };

const REPLY = 'Undecided: low-thinking against control default on latency_ms is -2.7% (95% interval -8.1% to +2.7%); it needs about 3,100 units per arm to settle.';
const GUARD = 'Guardrail broken: concise made error_rate worse than control default by more than its guardrail allows: +0.25, limit +0.02.';

const open = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ routes: [...routes, ...pageFixtures], hash });
const result = () => screen.findByRole('region', { name: 'Result' });
const arm = (variant: string) => screen.getByRole('region', { name: `Variant ${variant}` });
// rows are an arm's sent groups, each as its cells' text.
const rows = (variant: string) => [...arm(variant).querySelectorAll('tbody tr')].map((tr) => [...tr.children].map((c) => c.textContent));

// patchedReport answers an experiment's report as the page fixtures do, with the body changed by edit.
function patchedReport(name: string, edit: (r: ReportBody) => ReportBody): FixtureRoute {
  return {
    method: 'GET',
    path: `/admin/v1/experiments/${name}/report`,
    reply: async (req) => {
      const f = pageFixtures.find((r) => r.method === 'GET' && (r.path as RegExp).test(req.path))!;
      const out = await f.reply(req, req.path.match(f.path as RegExp));
      return { ...out, body: edit(out.body as ReportBody) };
    },
  };
}

describe('experiment result', () => {
  it('leads the page with the result, then what each variant ran, then the numbers', async () => {
    open('#/experiments/reply-thinking');
    const res = await result();
    await screen.findByRole('heading', { name: 'Split check' });
    expect(res.querySelector('h2')!.textContent).toBe(REPLY);
    const cards = [...document.querySelectorAll('.exp-page .content .card')];
    expect(cards[0]).toBe(res);
    expect(within(cards[1] as HTMLElement).getByRole('heading', { level: 2 }).textContent).toBe('What each variant ran');
    const split = screen.getByRole('heading', { name: 'Split check' }).closest('.card')!;
    expect(cards.indexOf(split)).toBe(2);
  });

  it('writes the names in the sentence in mono', async () => {
    open('#/experiments/reply-thinking');
    const h = (await result()).querySelector('h2')!;
    expect([...h.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['low-thinking', 'default', 'latency_ms']);
  });

  it('shows the numbers the sentence reads', async () => {
    open('#/experiments/reply-thinking');
    const res = await result();
    for (const t of ['-60', 'interval -180 to +60', '-2.7%', 'interval -8.1% to +2.7%', 'About 3,100', 'units per arm']) {
      expect(within(res).getByText(t)).toBeTruthy();
    }
    expect(within(res).queryByText('Winner')).toBeNull();
    expect(res.querySelector('.xr-ic')!.className).toContain('warn');
  });

  it('lists what each variant sent, with its share of the calls', async () => {
    open('#/experiments/reply-thinking');
    await result();
    expect(rows('default')).toEqual([
      ['small-1', 'Medium', 'support/reply-system v3', '82% of calls 2,780 calls'],
      ['small-1', 'Medium', 'support/reply-system v2', '18% of calls 610 calls'],
    ]);
    expect(rows('low-thinking')).toEqual([['small-1', 'Low', 'support/reply-system v3', '100% of calls 842 calls']]);
    expect(within(arm('default')).getByText('control')).toBeTruthy();
    expect(within(arm('default')).getByText('3,390 calls')).toBeTruthy();
    expect(within(arm('low-thinking')).queryByText('control')).toBeNull();
    expect(within(arm('low-thinking')).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
  });

  it("adds each variant's shares up to 100", async () => {
    open('#/experiments/draft-concise');
    await result();
    for (const v of ['default', 'concise']) {
      const pcts = [...arm(v).querySelectorAll('.xr-share')].map((e) => parseInt(e.textContent ?? '', 10));
      expect(pcts.reduce((a, b) => a + b, 0)).toBe(100);
    }
  });

  it('says when a variant has no calls yet', async () => {
    const none = patchedReport('reply-thinking', (r) => ({
      ...r,
      arms: r.arms.map((a) => (a.variant === 'low-thinking' ? { ...a, calls: 0, sent: [] } : a)),
    }));
    open('#/experiments/reply-thinking', [none]);
    await result();
    expect(within(arm('low-thinking')).getByText('No calls yet')).toBeTruthy();
    expect(arm('low-thinking').querySelector('table')).toBeNull();
  });

  it('replaces the guardrail banner and the verdict words with the result', async () => {
    open('#/experiments/draft-concise?phase=3');
    const res = await result();
    expect(res.querySelector('h2')!.textContent).toBe(GUARD);
    expect(res.querySelector('.xr-ic')!.className).toContain('fail');
    expect(within(res).getByText('+0.25')).toBeTruthy();
    expect(within(res).getByText('interval +0.13 to +0.37')).toBeTruthy();
    expect(document.querySelector('.exp-banner')).toBeNull();
    expect((await screen.findByText(/^Phase 3, /)).textContent).not.toContain('Verdict');
    expect(rows('concise').map((c) => c[0])).toEqual(['ab-flaky', 'small-1']);
    expect(rows('concise').map((c) => c[3])).toEqual(['75% of calls 1,027 calls', '25% of calls 344 calls']);
  });

  it('keeps an older report as it was: no result, the banner, the verdict words, nothing recorded', async () => {
    open('#/experiments/draft-concise?phase=2');
    const b = (await screen.findByText(/^Untrustworthy:/)).closest('.exp-banner')!;
    expect(b).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Result' })).toBeNull();
    // The banner stands where the result would: before what each variant ran.
    const sent = screen.getByRole('heading', { name: 'What each variant ran' });
    expect(b.compareDocumentPosition(sent) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.getByText(/^Phase 2, /).textContent).toContain('Verdict: untrustworthy');
    expect(within(arm('default')).getByText('Not recorded')).toBeTruthy();
    expect(within(arm('concise')).getByText('Not recorded')).toBeTruthy();
  });
});

describe('sentShares', () => {
  it('gives whole percents that add up to 100, the largest remainders rounded up', () => {
    expect(sentShares([2780, 610])).toEqual([82, 18]);
    expect(sentShares([1027, 344])).toEqual([75, 25]);
    expect(sentShares([1, 1, 1])).toEqual([34, 33, 33]);
    expect(sentShares([1204, 1])).toEqual([100, 0]);
    expect(sentShares([])).toEqual([]);
    expect(sentShares([0, 0])).toEqual([0, 0]);
  });
});

describe('shareWords', () => {
  it('says a share of the calls, and a sliver as under 1%', () => {
    expect(shareWords(82, 2780)).toBe('82% of calls');
    expect(shareWords(0, 1)).toBe('Under 1% of calls');
    expect(shareWords(0, 0)).toBe('0% of calls');
  });
});

describe('withNames', () => {
  it('marks whole names only, the longest first', () => {
    expect(withNames('default stays; defaults stay on default.', ['default'])).toEqual([
      { name: 'default' }, ' stays; defaults stay on ', { name: 'default' }, '.',
    ]);
    expect(withNames('low-thinking beats low', ['low', 'low-thinking'])).toEqual([{ name: 'low-thinking' }, ' beats ', { name: 'low' }]);
    expect(withNames('No result yet.', [])).toEqual(['No result yet.']);
  });
});

describe('resultTone', () => {
  it('reads good, bad, waiting or neither from the status', () => {
    expect(resultTone({ status: 'better' })).toBe('ok');
    expect(resultTone({ status: 'equivalent', winner: 'b' })).toBe('ok');
    expect(resultTone({ status: 'equivalent' })).toBe('none');
    expect(resultTone({ status: 'worse' })).toBe('fail');
    expect(resultTone({ status: 'guardrail' })).toBe('fail');
    expect(resultTone({ status: 'untrustworthy' })).toBe('fail');
    expect(resultTone({ status: 'undecided' })).toBe('warn');
    expect(resultTone({ status: 'no_control' })).toBe('warn');
  });
});
