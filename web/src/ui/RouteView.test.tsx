// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import { setTransport } from '../api/client';
import type { RouteVendor, Tier } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import { RouteLanes, RouteNames, RouteTags, RouteView, routeSentence, takenOrder } from './RouteView';

const A: RouteVendor = { vendor: 'fake-a', vendor_model: 'a-large' };
const B: RouteVendor = { vendor: 'fake-b', vendor_model: 'b-large' };
const C: RouteVendor = { vendor: 'fake-c', vendor_model: 'c-large' };
// LARGE is large-1's route in the registry tests: fake-a (weight 3, with timeouts) and fake-b, then fake-c.
const LARGE: Tier[] = [
  { vendors: [{ ...A, weight: 3, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000 }, B] },
  { vendors: [{ ...C, capabilities: { thinking_levels: ['low', 'high'] } }] },
];
const texts = (root: ParentNode, selector: string) => [...root.querySelectorAll(selector)].map((e) => e.textContent);
// note is the line under a vendor's row: its sentence, the words that say how many more rules there are (the kit's
// Term) and those rules, which the words' tooltip holds.
const note = (row: ParentNode) => ({
  line: row.querySelector('.rv-notes .rv-note')?.textContent,
  more: row.querySelector('.rv-notes .rv-more > .term')?.textContent,
  tip: row.querySelector('.rv-notes .rv-more > [role="tooltip"]')?.textContent,
});

describe('routeSentence', () => {
  it('says who a route sends calls to, tier by tier', () => {
    expect(routeSentence([{ vendors: [A] }, { vendors: [B] }])).toBe('Calls go to `fake-a`. If it fails or is at its limit, they go to `fake-b`.');
    expect(routeSentence([{ vendors: [A] }])).toBe('Calls go to `fake-a`.');
    expect(routeSentence(LARGE)).toBe('Calls go to `fake-a` (75%) and `fake-b` (25%). If both fail or are at their limits, they go to `fake-c`.');
    expect(routeSentence([{ vendors: [A, B], pool: { queue_ms: 2000 } }, { vendors: [C] }])).toBe(
      'Calls go to `fake-a` and `fake-b`, shared by the limits bobr learns. If both fail or are at their limits, they go to `fake-c`.',
    );
    expect(routeSentence([{ vendors: [A, B, { ...C, on: { timeout: 'stop', server_error: 'next_vendor' } }] }, { vendors: [{ ...C, vendor: 'fake-d' }] }])).toBe(
      'Calls go to `fake-a` (33%), `fake-b` (33%) and `fake-c` (33%). If all 3 fail or are at their limits, they go to `fake-d`. `fake-c` has its own rules for some failures.',
    );
  });

  it('follows a vendor order, and says when it names a vendor the route lacks', () => {
    expect(routeSentence(LARGE, { vendors: ['fake-c', 'fake-a'] })).toBe('Calls go to `fake-c`. If it fails or is at its limit, they go to `fake-a`.');
    expect(routeSentence(LARGE, { vendors: ['fake-c', 'fake-x'] })).toBe('Calls fail: the vendor order names `fake-x`, which is not in this route.');
  });

  it('says each lane apart', () => {
    const lanes: Tier[] = [{ vendors: [A, { ...B, lane: 'flex' }, { ...C, lane: 'batch' }] }, { vendors: [{ ...C, lane: 'flex' }, { ...B, lane: 'batch' }] }];
    expect(routeSentence(lanes, { lane: 'flex' })).toBe('On the flex lane, calls go to `fake-b`. If it fails or is at its limit, they go to `fake-c`.');
    expect(routeSentence(lanes, { lane: 'batch' })).toBe('Batch jobs can send their rows to `fake-c` and `fake-b`.');
    expect(routeSentence([{ vendors: [{ ...A, lane: 'flex' }] }])).toBe('This model has no route for live calls.');
    expect(routeSentence([{ vendors: [A] }], { lane: 'batch' })).toBe('This model has no batch lane.');
  });
});

describe('RouteView', () => {
  it("draws each entry's vendor as the record it is: the kit's tag, with the vendor's icon, that opens its page", () => {
    render(<RouteView route={LARGE} model="large-1" />);
    expect([...document.querySelectorAll('.vrow .n a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['fake-a', '#/vendors/fake-a', 'chip ol'], ['fake-b', '#/vendors/fake-b', 'chip ol'], ['fake-c', '#/vendors/fake-c', 'chip ol'],
    ]);
    // The tag is the one RouteTags draws on a list: the icon first, then the name, and nothing else in the cell.
    const tag = document.querySelector('.vrow .n')!;
    expect([tag.children.length, tag.querySelector('a > svg:first-child') !== null]).toEqual([1, true]);
    render(<RouteTags tiers={[{ vendors: [A] }]} />);
    expect(document.querySelector('.rv-tags a')!.innerHTML).toBe(tag.querySelector('a')!.innerHTML);
    // A vendor's name is a name, in the text's font; the id the vendor knows the model by is in the code font.
    expect(tag.querySelector('.mono')).toBeNull();
    expect(document.querySelector('.vrow .vm > .mono')!.textContent).toBe(A.vendor_model);
  });

  it('writes a route as names in the text font, and never ends a line on the arrow', async () => {
    const { container } = render(<RouteNames route={[{ vendors: [A, B] }, { vendors: [C] }]} />);
    const route = container.querySelector('.rg-route')!;
    expect(route.textContent).toBe('fake-a, fake-b → fake-c');
    expect([...route.querySelectorAll('a')].map((a) => a.className)).toEqual(['ent', 'ent', 'ent']);
    // The arrow and the name after it are one piece that does not break.
    expect(route.querySelector('.rv-keep')!.textContent).toBe('→ fake-c');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/route.css`, 'utf8');
    expect(css).toContain('.rv-keep{white-space:nowrap}');
  });

  it("names a third tier's place in words, with its stored number under it", () => {
    render(<RouteView route={[{ vendors: [A] }, { vendors: [B] }, { vendors: [C] }]} model="large-1" />);
    expect(texts(document, '.tier .tl b')).toEqual(['First choice', 'Fallback', 'Second fallback']);
    expect(texts(document, '.tier .tl small')).toEqual(['Tier 0', 'Tier 1', 'Tier 2']);
  });

  it("names a fourth tier's place in words too, and keeps each tier's group named by its stored number", () => {
    render(<RouteView route={[{ vendors: [A] }, { vendors: [B] }, { vendors: [C] }, { vendors: [A] }]} model="large-1" />);
    expect(texts(document, '.tier .tl b')).toEqual(['First choice', 'Fallback', 'Second fallback', 'Third fallback']);
    expect(screen.getByRole('group', { name: 'Tier 3' }).querySelector('.tl small')?.textContent).toBe('Tier 3');
  });

  it('draws the sentence, then each tier counted from 0 and named by its place, with the hop between', () => {
    render(<RouteView route={LARGE} model="large-1" />);
    const route = screen.getByRole('group', { name: 'Route of large-1' });
    expect(route.querySelector('.rv-say')?.textContent).toBe('Calls go to fake-a (75%) and fake-b (25%). If both fail or are at their limits, they go to fake-c.');
    // A vendor's name is a name: the text face, and no code font in the sentence.
    expect(texts(route, '.rv-say .nm')).toEqual(['fake-a', 'fake-b', 'fake-c']);
    expect(texts(route, '.rv-say .mono')).toEqual([]);
    expect(within(screen.getByRole('group', { name: 'Tier 0' })).getByText('First choice').tagName).toBe('B');
    expect(within(screen.getByRole('group', { name: 'Tier 1' })).getByText('Fallback').tagName).toBe('B');
    expect(texts(route, '.tier .tl small')).toEqual(['Tier 0', 'Tier 1']);
    expect(texts(route, '.hop')).toEqual(['If every vendor of the first tier fails or is at its limit, the second tier']);
    expect([...route.querySelectorAll('.rseg')].map((x) => x.getAttribute('title'))).toEqual(['fake-a 75%', 'fake-b 25%', 'fake-c 100%']);
    expect(route.querySelector('.rseg.first')).toBeTruthy();
  });

  it("says each vendor's limits in its row and its timeout on one line under it, its other rules in that line's tooltip, and the route's rules once", () => {
    const route: Tier[] = [
      { vendors: [{ ...A, limits: { concurrency: 32, rpm: 1200 }, timeout_ms: 30000, on: { timeout: 'retry', rate_limit: 'next_tier' }, retry_ms: 30000 }] },
      { vendors: [B] },
    ];
    render(<RouteView route={route} model="large-1" />);
    const [a, b] = [...document.querySelectorAll('.vrow')];
    expect(a.querySelector('.lim')?.textContent).toBe('32 at once, 1,200 a minute');
    // Each limit is one piece with its unit: a narrow row breaks between two of them, never inside one.
    expect(texts(a, '.lim > .rv-keep')).toEqual(['32 at once,', '1,200 a minute']);
    // One line under the row: how long a try may take. What else the entry sets is in the tooltip of the words
    // after it, which say how many rules that is.
    expect(a.querySelectorAll('.rv-notes p')).toHaveLength(1);
    expect(note(a)).toEqual({
      line: 'Each try may take up to 30\u00a0s (a stream, up to its first chunk), then counts as failed.',
      more: '2 more rules',
      tip: "On a timeout, bobr retries it for up to 30\u00a0s, then tries another vendor. On the vendor's rate limit, the call goes straight to the next tier.",
    });
    // The words take the focus, and the tooltip is their description: a keyboard and a screen reader get the rules.
    const words = a.querySelector<HTMLElement>('.rv-more > .term')!;
    expect([words.tabIndex, words.getAttribute('aria-describedby')]).toEqual([0, a.querySelector('.rv-more > [role="tooltip"]')!.id]);
    expect(b.querySelector('.lim')?.textContent).toBe('No limits');
    // An entry with nothing more to say has the line alone.
    expect(note(b)).toEqual({ line: "Each try may take as long as the call's own deadline.", more: undefined, tip: undefined });
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails', 'When a vendor is at its limit']);
    expect(texts(document, '.rv-rules dd')).toEqual([
      'bobr tries another vendor of the tier, then the next tier. A refusal, a bad request or a canceled call stops the call. Rules a vendor sets for itself are under its row.',
      'A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure.',
    ]);
  });

  it("draws the line under a row muted, and holds a vendor's tag to its cell", async () => {
    // jsdom lays nothing out, so the rules are read from the stylesheet, without its comments.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/route.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toContain('.rv .rv-notes{grid-column:2 / -1;font-size:12.5px;color:var(--muted)}');
    // A long vendor name is cut inside its tag, which never leaves the name's column: the tag is a block there,
    // as a flex box ends no text in an ellipsis, with its icon set as the chip's own gap sets it.
    expect(css).toContain('.rv .vrow .n{min-width:0}');
    expect(css).toContain('.rv .vrow .n > a{display:block;width:fit-content;max-width:100%;line-height:22px;overflow:hidden;text-overflow:ellipsis}');
    expect(css).toContain('.rv .vrow .n > a > svg{display:inline-block;margin-right:4px;vertical-align:-2px}');
  });

  it("says when a vendor's own rule for bobr's own limit replaces the skip", () => {
    // The gate refuses a full entry with the failure kind limited, and the engine follows the entry's rule for it.
    render(<RouteView route={[{ vendors: [{ ...A, limits: { concurrency: 4 }, on: { limited: 'stop' } }] }]} />);
    expect(note(document)).toMatchObject({ more: '1 more rule', tip: "On bobr's own limit, the call stops with that error." });
    expect(texts(document, '.rv-rules dd')[1]).toBe(
      "A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure. A vendor with its own rule for bobr's own limit follows that rule when its limits are full.",
    );
  });

  it('names no vendor for a try that was refused before the route', () => {
    render(<RouteView route={LARGE} attempts={[{ vendor: '', ok: false, error: 'Budget' }, { vendor: 'fake-a', ok: true }]} />);
    expect(document.querySelector('.rv-gone')).toBeNull();
    expect(texts(document, '.vrow .st')).toEqual(['Answered']);
  });

  it("says a stream's bounds, and leaves out the limit rule when nothing is limited", () => {
    render(<RouteView route={LARGE} />);
    const a = document.querySelector('.vrow') as HTMLElement;
    expect(note(a)).toEqual({
      line: 'Each try may take up to 30\u00a0s (a stream, up to its first chunk), then counts as failed.',
      more: '1 more rule',
      tip: 'A stream counts as failed when its first output takes over 3.0\u00a0s, its first answer text takes over 6.0\u00a0s or a gap between chunks passes 10\u00a0s.',
    });
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails']);
  });

  it("names the body fields an entry sends, in name order", () => {
    render(<RouteView route={[{ vendors: [{ ...A, body: { route_hint: 'x', provider: { ignore: ['h1'] } } }] }]} />);
    const a = document.querySelector('.vrow') as HTMLElement;
    // In a tooltip a field's name is the name alone, with no mark around it.
    expect(note(a).tip).toBe('Each request to it sends the body fields provider, route_hint as set here.');
  });

  it("draws a pool tier's sharing, and its wait as the first tier's", () => {
    render(<RouteView route={[{ vendors: [A, B], pool: { initial: 8, min: 2, queue_ms: 2000 } }, { vendors: [C] }]} />);
    expect(texts(document, '.rv-pool')).toEqual([
      'Its vendors share the load by the limits bobr learns. A new vendor starts at 8 at once, never below 2 at once. When every vendor is full, a call waits up to 2.0\u00a0s for a free slot.',
    ]);
    expect(texts(document, '.rv-rules dd')[1]).toBe(
      'When every vendor of the first tier is full, a call waits up to 2.0\u00a0s for a free slot. A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure.',
    );
  });

  it("keeps each row's billed price, own price, own capabilities and claims", () => {
    const route: Tier[] = [{
      vendors: [
        { ...A, price: { input: 2, output: 10 }, capabilities: { thinking_levels: ['low', 'high'] }, privacy: { zdr: 'account', evidence: 'Demo DPA' } },
        B,
      ],
    }];
    render(<RouteView route={route} modelPrice={{ input: 3, output: 15 }} />);
    const [a, b] = [...document.querySelectorAll('.vrow')] as HTMLElement[];
    expect(a.querySelector('.pr')?.textContent).toBe('$2.00 in, $10.00 out per 1M tokens');
    expect(a.querySelector('.pr')?.getAttribute('title')).toBeNull();
    expect(b.querySelector('.pr')?.textContent).toBe('$3.00 in, $15.00 out per 1M tokens');
    expect(b.querySelector('.pr')?.getAttribute('title')).toBe("The model's price");
    expect(within(a).getByText('Own price').getAttribute('title')).toBe("This vendor's price replaces the model's");
    expect(within(a).getByText('Own capabilities').getAttribute('title')).toBe('Thinking: low, high.');
    expect(within(a).getByText('Zero retention').getAttribute('title')).toBe('zdr: account. Evidence: Demo DPA');
    expect(within(b).queryByText('Own price')).toBeNull();
  });

  it('says No price, faint, when neither the vendor nor the model has one', () => {
    render(<RouteView route={[{ vendors: [A] }]} />);
    const pr = document.querySelector('.vrow .pr') as HTMLElement;
    expect(pr.textContent).toBe('No price');
    expect(pr.classList.contains('faint')).toBe(true);
  });

  it("marks what a call's tries at each vendor came to, and names a vendor the route no longer has", () => {
    render(
      <RouteView
        route={LARGE}
        model="large-1"
        attempts={[
          { vendor: 'fake-a', tier: 0, ok: false, error: 'Timeout' },
          { vendor: 'fake-a', tier: 0, ok: false, error: 'Timeout' },
          { vendor: 'fake-x', tier: 0, ok: false, error: 'Server error' },
          { vendor: 'fake-c', tier: 1, ok: true },
        ]}
      />,
    );
    const [a, b, c] = [...document.querySelectorAll('.vrow')] as HTMLElement[];
    const failed = within(a).getByText('Failed 2 times: Timeout');
    expect(failed.classList.contains('fail')).toBe(true);
    expect(within(b).getByText('Not tried')).toBeTruthy();
    expect(within(c).getByText('Answered').classList.contains('ok')).toBe(true);
    expect(document.querySelector('.rv-gone')?.textContent).toBe('This call also tried fake-x, which is not in this route now.');
  });

  it('draws only the sentence when compact, or when the vendor order names a vendor the route lacks', () => {
    const { unmount } = render(<RouteView route={LARGE} compact />);
    const route = screen.getByRole('group', { name: 'Route' });
    expect(route.textContent).toBe('Calls go to fake-a (75%) and fake-b (25%). If both fail or are at their limits, they go to fake-c.');
    expect(route.querySelector('.tier')).toBeNull();
    unmount();
    render(<RouteView route={LARGE} model="large-1" vendors={['fake-c', 'fake-x']} />);
    const say = screen.getByRole('group', { name: 'Route of large-1' }).querySelector('.rv-say') as HTMLElement;
    expect(say.textContent).toBe('Calls fail: the vendor order names fake-x, which is not in this route.');
    expect(say.classList.contains('rv-warn')).toBe(true);
    expect(screen.queryByRole('group', { name: 'Tier 0' })).toBeNull();
  });

  it('draws what load gives in each row', () => {
    render(<RouteView route={LARGE} load={(v, at) => `${v.vendor} at tier ${at.tier}, ${at.lane}`} />);
    expect(texts(document, '.vrow .ld')).toEqual(['fake-a at tier 0, sync', 'fake-b at tier 0, sync', 'fake-c at tier 1, sync']);
  });
});

describe('RouteTags', () => {
  it("draws the kit's arrow before each tier after the first, named for a screen reader, and no text arrow", () => {
    const { container } = render(<RouteTags tiers={[{ vendors: [A, B, A] }, { vendors: [] }, { vendors: [C] }]} />);
    // A vendor named twice in a tier is drawn once, and a tier with no vendor is left out.
    expect([...container.querySelectorAll('.rv-tier')].map((t) => t.textContent)).toEqual(['fake-afake-b', 'fake-c']);
    const then = screen.getAllByRole('img', { name: 'then' });
    expect(then).toHaveLength(1);
    expect(then[0].querySelector('svg')).toBeTruthy();
    expect(then[0].parentElement!.textContent).toBe('fake-c');
    expect(container.textContent).not.toContain('→');
  });

  it('says "No route" for a route with no vendor', () => {
    const { container } = render(<RouteTags tiers={[{ vendors: [] }]} />);
    expect(container.textContent).toBe('No route');
  });
});

describe('RouteLanes', () => {
  it('draws each lane of a model under its title, the batch lane without rules', () => {
    const lanes: Tier[] = [{ vendors: [A, { ...B, vendor_model: 'b-flex', lane: 'flex' }, { ...C, vendor_model: 'c-batch', lane: 'batch' }] }];
    render(<RouteLanes route={lanes} model="large-1" />);
    expect(screen.getAllByRole('heading').map((h) => h.textContent)).toEqual(['Live calls', 'Flex lane', 'Batch lane']);
    const flex = screen.getByRole('region', { name: 'Flex lane' });
    expect(flex.querySelector('.rv-say')?.textContent).toBe('On the flex lane, calls go to fake-b.');
    const batch = screen.getByRole('region', { name: 'Batch lane' });
    expect(batch.querySelector('.rv-say')?.textContent).toBe('Batch jobs can send their rows to fake-c.');
    expect(batch.querySelector('.rv-rules')).toBeNull();
    expect(batch.querySelector('.rv-notes')).toBeNull();
  });

  it('draws a route with live entries only as one view with no title', () => {
    render(<RouteLanes route={LARGE} model="large-1" />);
    expect(screen.queryByRole('heading')).toBeNull();
    expect(screen.getAllByRole('group', { name: 'Route of large-1' })).toHaveLength(1);
  });
});

describe('RouteView says what the server does', () => {
  it('drops a pool when a vendor order makes the route, so no shared load or wait is drawn', () => {
    render(<RouteView route={[{ vendors: [A, B], pool: { initial: 8, queue_ms: 2000 } }, { vendors: [C] }]} vendors={['fake-b', 'fake-a']} />);
    expect(document.querySelector('.rv-say')?.textContent).toBe('Calls go to fake-b. If it fails or is at its limit, they go to fake-a.');
    expect(document.querySelector('.rv-pool')).toBeNull();
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails']);
  });

  it('says a retry with no retry_ms as up to 2 more tries', () => {
    render(<RouteView route={[{ vendors: [{ ...A, on: { server_error: 'retry', timeout: 'retry' } }] }]} />);
    expect(note(document)).toEqual({
      line: "Each try may take as long as the call's own deadline.",
      more: '1 more rule',
      tip: 'On a server error or a timeout, bobr retries it up to 2 times, then tries another vendor.',
    });
  });

  it("says a later tier's pool wait does not apply", () => {
    render(<RouteView route={[{ vendors: [A] }, { vendors: [B, C], pool: { queue_ms: 2000 } }]} />);
    expect(texts(document, '.rv-pool')).toEqual(['Its vendors share the load by the limits bobr learns. Its wait for a free slot applies only on the first tier.']);
    expect(texts(document, '.rv-rules dd')[1]).toBe('A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure.');
  });

  it('still draws only the live entries on the sync lane, numbering tiers after dropping one left empty', () => {
    render(<RouteView route={[{ vendors: [{ ...A, lane: 'batch' }] }, { vendors: [B, { ...C, lane: 'flex' }] }]} model="large-1" />);
    expect(texts(document, '.vrow .n')).toEqual(['fake-b']);
    expect(within(screen.getByRole('group', { name: 'Tier 0' })).getByText('First choice')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'Tier 1' })).toBeNull();
  });
});

describe('RouteView says when bobr stops sending to a vendor', () => {
  const status = (extra: object) => fixtureTransport([{ method: 'GET', path: '/admin/v1/status', reply: () => ({ body: {
    ready: true, version: 'test', project: 'demo', last_change_id: 1, skipped_objects: [], ...extra,
  } }) }]);
  // The other cases send no transport: put back one that answers nothing, so their order does not matter.
  afterEach(() => setTransport(fixtureTransport([])));

  it('says when bobr stops sending to a vendor, with the numbers the server runs', async () => {
    setTransport(status({ breaker: { failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 } }));
    render(<RouteView route={LARGE} />);
    await waitFor(() => expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails', 'When a vendor keeps failing']));
    expect(texts(document, '.rv-rules dd')[1]).toMatch(/^After 5 failures in a row, bobr stops sending this model's calls to that vendor for 30\u00a0s/);
  });

  it('puts it between a failed try and a vendor at its limit', async () => {
    setTransport(status({ breaker: { failures: 3, cool_down_ms: 60_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 } }));
    render(<RouteView route={[{ vendors: [{ ...A, limits: { concurrency: 4 } }] }]} />);
    await waitFor(() => expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails', 'When a vendor keeps failing', 'When a vendor is at its limit']));
    expect(texts(document, '.rv-rules dd')[1]).toMatch(/^After 3 failures in a row, .* for 1 minute, then/);
  });

  it('draws no breaker line when the server does not say, or does not answer', async () => {
    let asked = 0;
    setTransport(async (req) => {
      asked++;
      return status({})(req);
    });
    const { unmount } = render(<RouteView route={LARGE} />);
    await waitFor(() => expect(asked).toBe(1));
    await new Promise((r) => setTimeout(r, 50));
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails']);
    unmount();
    setTransport(fixtureTransport([{ method: 'GET', path: '/admin/v1/status', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'down' } } }) }]));
    render(<RouteView route={LARGE} />);
    await new Promise((r) => setTimeout(r, 50));
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails']);
  });

  it('reads the status once for every route on the page, and draws no rules on the batch lane', async () => {
    const asked: string[] = [];
    const answer = status({ breaker: { failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 } });
    setTransport((req) => {
      asked.push(req.path);
      return answer(req);
    });
    const lanes: Tier[] = [{ vendors: [A, { ...B, lane: 'flex' }, { ...C, lane: 'batch' }] }];
    render(<RouteLanes route={lanes} model="large-1" />);
    await waitFor(() => expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails', 'When a vendor keeps failing', 'When a try fails', 'When a vendor keeps failing']));
    expect(asked).toEqual(['/admin/v1/status']);
    expect(screen.getByRole('region', { name: 'Batch lane' }).querySelector('.rv-rules')).toBeNull();
  });

  it('draws no breaker line until the status answers, then draws it', async () => {
    const answer = status({ breaker: { failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 } });
    let release: () => void = () => {};
    const held = new Promise<void>((r) => {
      release = r;
    });
    setTransport(async (req) => {
      await held;
      return answer(req);
    });
    render(<RouteView route={LARGE} />);
    await new Promise((r) => setTimeout(r, 50));
    expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails']);
    release();
    await waitFor(() => expect(texts(document, '.rv-rules dt')).toEqual(['When a try fails', 'When a vendor keeps failing']));
  });

  it('leaves the other rules and a compact route as they were', async () => {
    setTransport(status({ breaker: { failures: 5, cool_down_ms: 30_000, vendor_cool_down_ms: 300_000, max_open_ms: 3_600_000, slow_timeout_ms: 5_000 } }));
    const { unmount } = render(<RouteView route={[{ vendors: [{ ...A, limits: { concurrency: 4 }, on: { timeout: 'retry' } }] }]} />);
    await waitFor(() => expect(texts(document, '.rv-rules dt')).toHaveLength(3));
    const dd = texts(document, '.rv-rules dd');
    expect(dd[0]).toBe('bobr tries another vendor of the tier, then the next tier. A refusal, a bad request or a canceled call stops the call. Rules a vendor sets for itself are under its row.');
    expect(dd[2]).toBe('A vendor at its limit is skipped at once: the call goes to the next vendor, as after a failure.');
    unmount();
    render(<RouteView route={LARGE} model="large-1" compact />);
    await new Promise((r) => setTimeout(r, 50));
    const route = screen.getByRole('group', { name: 'Route of large-1' });
    expect(route.children).toHaveLength(1);
    expect(route.querySelector('.rv-rules')).toBeNull();
  });
});

describe('takenOrder', () => {
  it("is nothing when a call's tries fit the route, else the vendors it went to by tier, less those the route lost", () => {
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-a', tier: 0 }, { vendor: 'fake-c', tier: 1 }])).toBeUndefined();
    expect(takenOrder(LARGE, 'sync', [{ vendor: '' }, { vendor: 'fake-b', tier: 0 }])).toBeUndefined();
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-a', tier: 1 }, { vendor: 'fake-c', tier: 0 }])).toEqual(['fake-c', 'fake-a']);
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-d', tier: 0 }, { vendor: 'fake-a', tier: 1 }])).toEqual(['fake-a']);
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-d', tier: 0 }])).toBeUndefined();
  });

  it('is nothing when a call tried two vendors in one tier: a vendor order sends one vendor per tier', () => {
    // fake-a and fake-b at tier 0, then fake-d at tier 1, which the route has lost since: the route changed, no
    // vendor order sent the call, and its tier 0 is the route's.
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-a', tier: 0 }, { vendor: 'fake-b', tier: 0 }, { vendor: 'fake-d', tier: 1 }])).toBeUndefined();
    // Tries again at one vendor are still one vendor in the tier.
    expect(takenOrder(LARGE, 'sync', [{ vendor: 'fake-c', tier: 0 }, { vendor: 'fake-c', tier: 0 }, { vendor: 'fake-a', tier: 1 }])).toEqual(['fake-c', 'fake-a']);
  });
});
