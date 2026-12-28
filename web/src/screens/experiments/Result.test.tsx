// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { pageFixtures } from './fixtures.page';
import type { Replay } from './Page';
import { headline, resultTone, sentShares, shareWords, withNames } from './Result';

type S = components['schemas'];
type ReportBody = Omit<S['Report'], 'replay'> & { replay?: Replay };

const REPLY = 'Undecided: low-thinking against control default on latency_ms is -2.7% (95% interval -8.1% to +2.7%); it needs about 3,100 units per arm to settle.';
const GUARD = 'Guardrail broken: concise made error_rate worse than control default by more than its guardrail allows: +25.0%, limit +2.0%.';

const open = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ routes: [...routes, ...pageFixtures], hash });
const result = () => screen.findByRole('region', { name: 'Result' });
const arm = (variant: string) => screen.getByRole('region', { name: `Variant ${variant}` });
// rows are an arm's sent groups, each as its cells' text.
// rows are a variant's rows as its table's cells say them, without the column name a phone row shows before a value.
const rows = (variant: string) => [...arm(variant).querySelectorAll('tbody tr')].map((tr) => [...tr.children].map((c) => (c.querySelector('.dtbl-v') ?? c).textContent));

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
    // The server's sentence, its negative numbers with the minus sign the numbers under it have, not a hyphen;
    // a name's hyphen stays.
    // The interval and the units to decide are the numbers under it, so the line does not say them again.
    expect(res.querySelector('h2')!.textContent).toBe('Undecided: low-thinking against control default on latency_ms is \u22122.7%.');
    expect(res.querySelector('.xr-rest')).toBeNull();
    const cards = [...document.querySelectorAll('.exp-page .content .card')];
    expect(cards[0]).toBe(res);
    expect(within(cards[1] as HTMLElement).getByRole('heading', { level: 2 }).textContent).toBe('What each variant ran');
    const split = screen.getByRole('heading', { name: 'Split check' }).closest('.card')!;
    expect(cards.indexOf(split)).toBe(2);
  });

  it('writes the sentence in one face: no name in it is in the code font', async () => {
    open('#/experiments/reply-thinking');
    const h = (await result()).querySelector('h2')!;
    expect(h.children).toHaveLength(0);
  });

  it('shows the numbers the sentence reads', async () => {
    open('#/experiments/reply-thinking');
    const res = await result();
    for (const t of ['\u221260 ms', '95% interval \u2212180 ms to +60 ms', '\u22122.7%', '95% interval \u22128.1% to +2.7%', 'About 3,100', 'units per arm']) {
      expect(within(res).getByText(t)).toBeTruthy();
    }
    expect(within(res).queryByText('Winner')).toBeNull();
    // Undecided is no warning, here as on the list and beside the metric.
    expect(res.querySelector('.xr-ic')!.className).toContain('none');
    // The card leads with the kit's status mark of the result, as a run's result does: the neutral ring.
    const mark = res.querySelector('.xr-ic [role="img"]')!;
    expect([mark.className, mark.getAttribute('data-tone'), mark.getAttribute('aria-label')]).toEqual(['si s20', 'none', 'Undecided']);
    expect(res.querySelector('.xr-ic > svg')).toBeNull();
    // A metric is a name: the text face, in the headline and over its number.
    expect(within(res).getByText('Change on latency_ms')).toBeTruthy();
    expect(res.querySelector('.mono')).toBeNull();
  });

  it('lists what each variant sent, with its share of the calls', async () => {
    open('#/experiments/reply-thinking');
    await result();
    expect(rows('default')).toEqual([
      ['large-1', 'Medium', 'support/reply-system v3', '82% of calls 2,780 calls'],
      ['large-1', 'Medium', 'support/reply-system v2', '18% of calls 610 calls'],
    ]);
    expect(rows('low-thinking')).toEqual([['large-1', 'Low', 'support/reply-system v3', '100% of calls 842 calls']]);
    expect(within(arm('default')).getByText('control').className).toBe('chip ol');
    expect(within(arm('default')).getByText('3,390 calls')).toBeTruthy();
    expect(within(arm('low-thinking')).queryByText('control')).toBeNull();
    // A model and a prompt are outlined tags, each the link to its page.
    const model = within(arm('low-thinking')).getByRole('link', { name: 'large-1' });
    expect(model.getAttribute('href')).toBe('#/models/large-1');
    expect(model.className.split(' ')).toEqual(expect.arrayContaining(['chip', 'ol']));
    expect(within(arm('low-thinking')).getByRole('link', { name: 'support/reply-system v3' }).className.split(' ')).toContain('chip');
  });

  it("draws what a variant ran in the kit's table, which names each cell's column for a phone row", async () => {
    open('#/experiments/reply-thinking');
    await result();
    const table = within(arm('low-thinking')).getByRole('table', { name: 'What low-thinking ran' });
    expect(table.classList.contains('dtbl')).toBe(true);
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Model', 'Thinking', 'Prompt', 'Share']);
    // The model is the row's name; the cells after it carry their column's name for the phone.
    const row = table.querySelector('tbody tr') as HTMLElement;
    expect(within(row.querySelector('th.dtbl-title') as HTMLElement).getByRole('link', { name: 'large-1' })).toBeTruthy();
    expect([...row.querySelectorAll('td .dtbl-lbl')].map((l) => l.textContent)).toEqual(['Thinking', 'Prompt', 'Share']);
    expect(document.querySelector('.exp-table')).toBeNull();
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

  it('says a group sent no level, a draft prompt, no prompt, and a sliver of the calls', async () => {
    // The groups as the server sends them: a group with no prompt has no prompt_version, a draft's is 0.
    const odd = patchedReport('reply-thinking', (r) => ({
      ...r,
      arms: r.arms.map((a) => (a.variant === 'low-thinking'
        ? {
          ...a,
          calls: 1000,
          sent: JSON.parse(`[
            {"model":"small-1","calls":998},
            {"model":"large-1","thinking":"high","prompt":"support/reply-system","prompt_version":0,"calls":1},
            {"model":"small-1","prompt":"support/reply-system","prompt_version":4,"calls":1}
          ]`) as typeof a.sent,
        }
        : a)),
    }));
    open('#/experiments/reply-thinking', [odd]);
    await result();
    expect(rows('low-thinking')).toEqual([
      ['small-1', 'Not sent', 'No prompt', '100% of calls 998 calls'],
      ['large-1', 'High', 'support/reply-system draft', 'Under 1% of calls 1 call'],
      ['small-1', 'Not sent', 'support/reply-system v4', 'Under 1% of calls 1 call'],
    ]);
    expect(within(arm('low-thinking')).getByText('1,000 calls')).toBeTruthy();
  });

  it('reads a prompt with no version as a draft, as a report an older server stored writes one', async () => {
    const stored = patchedReport('reply-thinking', (r) => ({
      ...r,
      arms: r.arms.map((a) => (a.variant === 'low-thinking'
        ? { ...a, calls: 842, sent: [{ model: 'small-1', thinking: 'low', prompt: 'support/reply-system', calls: 842 }] }
        : a)),
    }));
    open('#/experiments/reply-thinking', [stored]);
    await result();
    expect(rows('low-thinking')).toEqual([['small-1', 'Low', 'support/reply-system draft', '100% of calls 842 calls']]);
  });

  it('reads an equivalent result with a winner as good and names the winner', async () => {
    const sentence = 'low-thinking is as good as control default on latency_ms and cheaper per call: -2.7% (95% interval -8.1% to +2.7%).';
    const won = patchedReport('reply-thinking', (r) => ({
      ...r,
      result: { status: 'equivalent', winner: 'low-thinking', control: 'default', arm: 'low-thinking', metric: 'latency_ms', relative: -0.0271, sentence },
    }));
    open('#/experiments/reply-thinking', [won]);
    const res = await result();
    expect(res.querySelector('.xr-ic')!.className).toContain('ok');
    expect(res.querySelector('.xr-ic [role="img"]')!.getAttribute('data-tone')).toBe('ok');
    // The winner is a variant by its name: the text face.
    const winner = within(res).getByText('Winner').closest('.xr-num')!;
    expect(winner.querySelector('dd.xr-v')!.textContent).toBe('low-thinking');
    expect(winner.querySelector('.mono')).toBeNull();
    expect(within(res).queryByText('To decide')).toBeNull();
    expect(res.querySelector('h2')!.textContent).toBe('low-thinking is as good as control default on latency_ms and cheaper per call: \u22122.7% (95% interval \u22128.1% to +2.7%).');
    expect(screen.queryByText(/winner low-thinking/)).toBeNull();
  });

  it('reads an equivalent result with no winner as neither good nor bad, with no numbers', async () => {
    const tie = patchedReport('reply-thinking', (r) => ({
      ...r,
      result: {
        status: 'equivalent', control: 'default', arm: 'low-thinking', metric: 'latency_ms',
        sentence: 'No arm beats control default: low-thinking is equivalent on latency_ms but not shown to be cheaper per call.',
      },
    }));
    open('#/experiments/reply-thinking', [tie]);
    const res = await result();
    expect(res.querySelector('.xr-ic')!.className).toContain('none');
    expect(res.querySelector('.xr-nums')).toBeNull();
    expect(res.querySelector('h2')!.textContent).toBe('No arm beats control default.');
    expect(res.querySelector('.xr-rest')!.textContent).toBe('low-thinking is equivalent on latency_ms but not shown to be cheaper per call.');
  });

  it('draws no variants card for a report with no arms', async () => {
    open('#/experiments/reply-thinking', [patchedReport('reply-thinking', (r) => ({ ...r, arms: [] }))]);
    await result();
    await screen.findByRole('heading', { name: 'Split check' });
    expect(screen.queryByRole('heading', { name: 'What each variant ran' })).toBeNull();
  });

  it('keeps the state lines that warn, with a result on screen', async () => {
    open('#/experiments/reply-thinking', [patchedReport('reply-thinking', (r) => ({ ...r, stale: true, not_in_force: true }))]);
    await result();
    // They open the page, over the result they put in doubt.
    const lines = document.querySelector('.exp-lines') as HTMLElement;
    expect([...lines.children].map((p) => p.className)).toEqual(['exp-warn-t', 'exp-warn-t']);
    expect(lines.nextElementSibling).toBe(screen.getByRole('region', { name: 'Result' }));
    expect(screen.getByText('This report is stale: the last two runs did not finish.')).toBeTruthy();
    expect(screen.getByText('Not in force: another experiment runs on this operation.')).toBeTruthy();
  });

  it('replaces the guardrail banner and the verdict words with the result', async () => {
    open('#/experiments/draft-concise?phase=3');
    const res = await result();
    expect(res.querySelector('h2')!.textContent).toBe('Guardrail broken: concise made error_rate worse than control default by more than its guardrail allows.');
    expect(res.querySelector('.xr-rest')!.textContent).toBe('Its limit is +2.0%.');
    expect(res.querySelector('.xr-ic')!.className).toContain('fail');
    expect(res.querySelector('.xr-ic [role="img"]')!.getAttribute('data-tone')).toBe('fail');
    expect(within(res).getByText('+25.0%')).toBeTruthy();
    expect(within(res).getByText('interval +13.0% to +37.0%')).toBeTruthy();
    expect(document.querySelector('.exp-banner')).toBeNull();
    expect(document.querySelector('.exp-lines')).toBeNull();
    expect(rows('concise').map((c) => c[0])).toEqual(['mid-1', 'small-1']);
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
    expect(document.querySelector('.exp-lines')!.textContent).toBe('Verdict: untrustworthy.');
    // Why nothing is recorded is text a person reads, on a phone too, not a tooltip.
    const why = 'Not recorded. This report was stored before what each call sent was recorded.';
    for (const name of ['default', 'concise']) {
      const line = within(arm(name)).getByText(why);
      expect(line.getAttribute('title')).toBeNull();
    }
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

describe('headline', () => {
  it('keeps the result as one line and gives what follows it a line of its own', () => {
    expect(headline(REPLY)).toEqual({
      line: 'Undecided: low-thinking against control default on latency_ms is -2.7% (95% interval -8.1% to +2.7%).',
      rest: 'It needs about 3,100 units per arm to settle.',
    });
    expect(headline(GUARD)).toEqual({
      line: 'Guardrail broken: concise made error_rate worse than control default by more than its guardrail allows.',
      rest: 'Change +25.0%, limit +2.0%.',
    });
    expect(headline('a is better than control b on m: +4.1% (95% interval +1.0% to +7.2%). Other arms: c worse, d undecided.', { interval: true })).toEqual({
      line: 'a is better than control b on m: +4.1%.', rest: 'Other arms: c worse, d undecided.',
    });
    expect(headline('Untrustworthy: 1,204 units reached an arm of weight 0, so no number on this report counts until the callers are checked.')).toEqual({
      line: 'Untrustworthy: 1,204 units reached an arm of weight 0.', rest: 'No number on this report counts until the callers are checked.',
    });
  });

  it('leaves out what the numbers under it say, and only that', () => {
    const shown = { change: true, interval: true, units: true };
    expect(headline(REPLY, shown)).toEqual({ line: 'Undecided: low-thinking against control default on latency_ms is -2.7%.' });
    expect(headline(GUARD, shown).rest).toBe('Its limit is +2.0%.');
    const over = 'Undecided: a against control b on m is +1.0% (interval -1.0% to +3.0%); it needs more than 10 times the units it has to settle. Other arms: c worse.';
    expect(headline(over, shown)).toEqual({
      line: 'Undecided: a against control b on m is +1.0%.',
      rest: 'It needs more than 10 times the units it has to settle. Other arms: c worse.',
    });
  });

  it('keeps a sentence it does not know whole', () => {
    for (const s of [
      'Undecided: the report has no metric yet.', 'No result yet: control default has had no units in this phase.',
      'No result: control default has weight 0 in this phase, so no arm is compared with it.', 'A newer server says: something else, with no limit.',
    ]) expect(headline(s, { change: true, interval: true, units: true })).toEqual({ line: s });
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
  it('reads good, bad or neither from the status: waiting is no warning', () => {
    expect(resultTone({ status: 'better' })).toBe('ok');
    expect(resultTone({ status: 'equivalent', winner: 'b' })).toBe('ok');
    expect(resultTone({ status: 'equivalent' })).toBe('none');
    expect(resultTone({ status: 'worse' })).toBe('fail');
    expect(resultTone({ status: 'guardrail' })).toBe('fail');
    expect(resultTone({ status: 'untrustworthy' })).toBe('fail');
    expect(resultTone({ status: 'undecided' })).toBe('none');
    expect(resultTone({ status: 'no_control' })).toBe('none');
  });
});
