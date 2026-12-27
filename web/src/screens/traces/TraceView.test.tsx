// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, tokens } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import { graphFixtures } from './fixtures_graph';
import type { SpanDetail, TraceDetail } from './traces';

describe('trace view', () => {
  it('draws the six spans as a tree, the failed one marked', async () => {
    renderWithApp({ routes: fixtures, hash: `#/traces/t/${AGENT_TRACE}` });
    const tree = await screen.findByRole('list', { name: 'Steps' });
    const rows = within(tree).getAllByRole('listitem');
    expect(rows.map((r) => r.querySelector('.tv-name')?.textContent)).toEqual([
      'invoke_agent support-bot', 'chat small-1', 'execute_tool lookup_order', 'retrieval', 'execute_tool refund', 'chat large-1',
    ]);
    expect(rows.map((r) => r.style.getPropertyValue('--depth'))).toEqual(['0', '1', '1', '1', '1', '1']);
    expect(rows.map((r) => r.classList.contains('failed'))).toEqual([false, false, false, false, true, false]);
    // Every step starts with its status, the one mark the trace list draws. The fixture's spans carry no
    // status of their own (`status: 'unset'`), as most real spans do: one that ended reads Success.
    const marks = rows.map((r) => r.querySelector('button.tv-main')!.firstElementChild!);
    expect(marks.every((m) => m.classList.contains('si'))).toBe(true);
    expect(marks.map((m) => m.getAttribute('aria-label'))).toEqual([
      'Recovered: 1 step under it failed', 'Success', 'Success', 'Success', 'Error', 'Success',
    ]);
    expect(marks.map((m) => m.getAttribute('data-tone'))).toEqual(['warn', 'ok', 'ok', 'ok', 'fail', 'ok']);
    expect(tree.textContent).not.toContain('No status');
    expect(within(rows[1]).getByRole('img', { name: 'Model call' })).toBeTruthy(); // the kind's tile
    expect(within(rows[1]).getByText('800 ms')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'invoke_agent support-bot' })).toBeTruthy();
    const meta = document.querySelector<HTMLElement>('.tv-meta')!;
    expect(within(meta).getByText('6 steps')).toBeTruthy();
    expect(within(meta).getByText('3.7 s')).toBeTruthy();
    // The header says the trace's status in the list's word and icon.
    expect(within(meta).getByText('Error').getAttribute('data-tone')).toBe('fail');
    expect(document.querySelector('main')!.textContent).not.toMatch(/\bspans?\b/i);
  });

  it('shows the 404 of a trace that is not stored', async () => {
    renderWithApp({ routes: fixtures, hash: '#/traces/t/1af7651916cd43dd8448eb211c80319c' });
    expect(await screen.findByText('trace 1af7651916cd43dd8448eb211c80319c is not stored')).toBeTruthy();
  });

  it('opens a trace from the list: beside it first, then as its full page', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/traces' });
    const table = await screen.findByRole('table', { name: 'Traces' });
    await user.click(within(table).getAllByRole('link', { name: 'invoke_agent support-bot' })[0]);
    expect(location.hash).toBe(`#/traces?peek=${AGENT_TRACE}`);
    await user.click(await screen.findByRole('link', { name: 'Open full page' }));
    expect(location.hash).toBe(`#/traces/t/${AGENT_TRACE}`);
    expect(await screen.findByRole('list', { name: 'Steps' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'invoke_agent support-bot', level: 1 })).toBeTruthy();
  });
});

const HASH = `#/traces/t/${AGENT_TRACE}`;
const [S1, S2, S3, S4] = AGENT_SPANS;

const detailRoute = (detail: TraceDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: detail }),
});
const spanRoute = (spanId: string, detail: SpanDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${spanId}`, reply: () => ({ body: detail }),
});
const tree = () => screen.findByRole('list', { name: 'Steps' });
const rowsOf = (list: HTMLElement) => within(list).getAllByRole('listitem');
const row = (list: HTMLElement, i: number) => rowsOf(list)[i];
const pick = (li: HTMLElement) => li.querySelector<HTMLButtonElement>('button.tv-main')!;

describe('trace view: header and tree', () => {
  it('the header shows the totals and links the user and session', async () => {
    const t = AGENT_DETAIL.trace;
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, trace: { ...t, truncated: true } }), ...fixtures], hash: HASH });
    await tree();
    expect(screen.getByRole('heading', { name: 'invoke_agent support-bot' })).toBeTruthy();
    const meta = document.querySelector<HTMLElement>('.tv-meta')!;
    expect(within(meta).getByText('Error').getAttribute('data-tone')).toBe('fail');
    expect(within(meta).getByText('3.7 s')).toBeTruthy();
    expect(within(meta).getByText(money(0.026967))).toBeTruthy();
    expect(within(meta).getByText(`${tokens(2739 + 1920 + 743 + 271)} tokens`)).toBeTruthy();
    expect(within(meta).getByText('beta').classList.contains('pill')).toBe(true);
    expect(within(meta).getByRole('link', { name: 'user-7' }).getAttribute('href')).toBe('#/traces/users/user-7');
    expect(within(meta).getByRole('link', { name: 'sess-42' }).getAttribute('href')).toBe('#/traces/sessions/sess-42');
    expect(screen.getByText('Summary not built yet; numbers may still change')).toBeTruthy();
    expect(screen.getByText('Only the first 6 steps are kept')).toBeTruthy();
  });

  it('the tree shows kinds in words, S5 red with its reason and S6 through bobr', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    const rows = rowsOf(list);
    expect(rows).toHaveLength(6); // S6 and its call node are one row
    expect(rows.map((r) => r.querySelector('.tv-kind')?.getAttribute('aria-label'))).toEqual([
      'Agent', 'Model call', 'Tool', 'Retrieval', 'Tool', 'Model call, through bobr',
    ]);
    expect(rows.map((r) => r.classList.contains('failed'))).toEqual([false, false, false, false, true, false]);
    expect(within(rows[1]).getByText(money(S2.cost_usd))).toBeTruthy();
    // A model step carries its model in its name line, not as a chip.
    expect(within(rows[1]).getByText('small-1').closest('.tv-name')).toBeTruthy();
    expect(within(rows[2]).queryByText('$0.00')).toBeNull(); // no cost on a subtree that cost nothing

    // The failed step: its time is the red chip, and the reason stands beside it.
    const s5 = rows[4];
    expect(within(s5).getByText('100 ms').closest('.chip')!.classList.contains('fail')).toBe(true);
    const why = within(s5).getByText('PermissionDenied');
    expect(why.classList.contains('fail')).toBe(true);
    expect(why.closest('.tv-chips')).toBeTruthy();
    expect(within(rows[1]).getByText('800 ms').closest('.chip')!.classList.contains('fail')).toBe(false);

    const s6 = rows[5];
    expect(s6.querySelector('.tv-name')!.textContent).toBe('chat large-1');
    expect(within(s6).getByText('through bobr').closest('.tv-chips')).toBeTruthy();
    expect(within(s6).getByText('fell back').classList.contains('warn')).toBe(true);
    expect(within(s6).queryByText(/cache/)).toBeNull(); // support.reply skips the response cache
    // The row's time is the step's own, the bar the timeline draws for it.
    expect(within(s6).getByText('2.2 s')).toBeTruthy();
    // The attempts and the prompt are the step's detail, not rows of the tree.
    expect(within(s6).queryByText('fake-a')).toBeNull();
    expect(within(list).queryByRole('link')).toBeNull();
  });

  it('a row is the status, the kind, then the name over one line of small chips', async () => {
    renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = row(await tree(), 1);
    const [mark, kind, text] = [...pick(s2).children];
    expect(mark.classList.contains('si')).toBe(true);
    expect(kind.classList.contains('tv-kind')).toBe(true);
    expect([...text.children].map((c) => c.tagName)).toEqual(['B', 'SPAN']);
    const chips = text.children[1];
    expect(chips.classList.contains('chips') && chips.classList.contains('one')).toBe(true);
    expect([...chips.children].every((c) => c.classList.contains('chip') && c.classList.contains('sm'))).toBe(true);
  });

  it('a call node of its own shows its facts, its budget and the call icon', async () => {
    const node = { ...AGENT_CALL, parent_span_id: S1.span_id, fell_back: false, cache_status: 'hit', budget_action: 'warn', budget_name: 'support-daily' };
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, calls: [node] }), ...fixtures], hash: HASH });
    const rows = rowsOf(await tree());
    expect(rows).toHaveLength(7);
    const call = rows[6];
    expect(call.style.getPropertyValue('--depth')).toBe('1');
    expect(call.querySelector('.tv-kind')?.getAttribute('aria-label')).toBe('Call');
    expect(call.querySelector('.tv-name')?.textContent).toBe('support.reply large-1');
    expect(within(call).getByText('budget warn').getAttribute('title')).toBe('support-daily');
    expect(within(call).queryByText('fell back')).toBeNull();
    expect(within(call).getByText('cache hit')).toBeTruthy();
    expect(within(rows[5]).queryByText('through bobr')).toBeNull();
  });

  it('a row shows its measures as chips and marks the picked one', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    const s2 = row(list, 1);
    const chips = s2.querySelector<HTMLElement>('.tv-chips')!;
    expect(within(chips).getByText('800 ms')).toBeTruthy();
    expect(within(chips).getByText(money(S2.cost_usd))).toBeTruthy();
    expect(s2.querySelector('.tv-name')!.tagName).toBe('B');
    await user.click(pick(s2));
    expect(s2.classList.contains('sel')).toBe(true);
    expect(pick(s2).getAttribute('aria-pressed')).toBe('true');
  });

  it("the attempts and the prompt's version are a section of the step's detail", async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    await user.click(pick(row(await tree(), 5)));
    await waitFor(() => expect(document.querySelector('.cpanel .sd')).toBeTruthy());
    const ledger = await within(document.querySelector<HTMLElement>('.cpanel')!).findByRole('region', { name: 'Attempts' });
    // The call answered, so the section starts folded; the line beside its title counts the attempts and says
    // the call's own time.
    const fold = within(ledger).getByRole('button', { name: 'Attempts' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(within(ledger).getByText('2 attempts, 1.9 s in bobr')).toBeTruthy();
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    const first = within(ledger).getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement; // tiers count from 0, as the ledger does
    expect(within(first).getByText('Error').getAttribute('data-tone')).toBe('fail');
    expect(within(first).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(first).getByText('fake-a/large-1')).toBeTruthy();
    expect(within(first).getByText('180 ms').closest('.chip')!.classList.contains('fail')).toBe(true);
    expect(within(first).getByText('Rate limit').getAttribute('title')).toBe('rate_limit');
    const second = within(ledger).getByText('Attempt 2, tier 0').nextElementSibling as HTMLElement; // fake-b is the other vendor of tier 0
    expect(within(second).getByText('Success').getAttribute('data-tone')).toBe('ok');
    expect(within(second).getByRole('link', { name: 'fake-b' })).toBeTruthy();
    expect(within(second).getByText('1.9 s')).toBeTruthy();
    expect(within(second).getByText(money(0.025767))).toBeTruthy();
    expect(within(first).queryByText(money(0))).toBeNull(); // an attempt that cost nothing shows no cost
    expect(within(ledger).getByRole('link', { name: 'support/reply-system@1' }).getAttribute('href')).toBe('#/prompts/support%2Freply-system?version=1');
  });

  it('the tree is one tab stop: the arrows move, fold and unfold, and Enter picks', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    const buttons = () => rowsOf(list).map(pick);
    expect(buttons().map((b) => b.tabIndex)).toEqual([0, -1, -1, -1, -1, -1]);
    buttons()[0].focus();
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(document.activeElement).toBe(buttons()[2]);
    await user.keyboard('{ArrowUp}');
    expect(document.activeElement).toBe(buttons()[1]);
    await user.keyboard('{End}');
    expect(document.activeElement).toBe(buttons()[5]);
    // Left on a step with none under it goes to its parent; Left there folds its steps away.
    await user.keyboard('{ArrowLeft}');
    expect(document.activeElement).toBe(buttons()[0]);
    expect(buttons()[0].getAttribute('aria-expanded')).toBe('true');
    await user.keyboard('{ArrowLeft}');
    expect(buttons()[0].getAttribute('aria-expanded')).toBe('false');
    expect(rowsOf(list)).toHaveLength(2);
    expect(within(list).getByRole('button', { name: 'Show 5 steps' })).toBeTruthy();
    // Right unfolds them, and Right again goes to the first of them.
    await user.keyboard('{ArrowRight}');
    expect(rowsOf(list)).toHaveLength(6);
    await user.keyboard('{ArrowRight}');
    expect(document.activeElement).toBe(buttons()[1]);
    // Enter picks the row the focus is on, and the pick becomes the tree's tab stop.
    await user.keyboard('{ArrowDown}{Enter}');
    expect(buttons()[2].getAttribute('aria-pressed')).toBe('true');
    expect(await screen.findByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();
    expect(buttons().map((b) => b.tabIndex)).toEqual([-1, -1, 0, -1, -1, -1]);
  });

  it('folded children open with show more', async () => {
    const kids = Array.from({ length: 205 }, (_, i) => ({
      ...S3, span_id: `00f067aa0b${i.toString(16).padStart(6, '0')}`, name: `step ${i}`,
      started_at: new Date(Date.parse(S3.started_at) + i).toISOString(),
    }));
    const { user } = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [S1, ...kids], calls: [] }), ...fixtures], hash: HASH });
    const list = await tree();
    expect(rowsOf(list)).toHaveLength(202);
    const more = within(list).getByRole('button', { name: 'show 5 more' });
    expect(within(list).queryByText('step 200')).toBeNull();
    await user.click(more);
    expect(rowsOf(list)).toHaveLength(206);
    expect(within(list).getByText('step 204')).toBeTruthy();
    expect(within(list).queryByRole('button', { name: /^show \d+ more$/ })).toBeNull();
  });
});

describe('trace view: side panel', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    vi.unstubAllGlobals();
    Object.assign(URL, { createObjectURL, revokeObjectURL });
  });

  const panel = (name: string) => screen.findByRole('complementary', { name });

  it('a span opens its panel with its text', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    await user.click(pick(row(list, 2)));
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('true');
    const s3 = await panel('execute_tool lookup_order');
    // A span's own input and output read as rows of keys and values, never as JSON.
    const [arg] = await within(s3).findAllByText('order_id', { selector: 'dt' });
    expect(arg.nextElementSibling?.textContent).toBe('1234');
    expect(within(s3).getByText('status', { selector: 'dt' }).nextElementSibling?.textContent).toBe('shipped');
    expect(s3.textContent).not.toMatch(/[{}]|":/);
    expect(within(s3).getByText('Tool', { selector: 'dt' }).nextElementSibling?.textContent).toBe('lookup_order'); // the tool, among the facts
    expect(within(s3).getByText('Started').nextElementSibling?.textContent).toMatch(/^[A-Z][a-z]{2} \d+, \d\d:\d\d:\d\d UTC$/);
    // The tool's cards are titled in words, never by the attribute's key.
    expect(within(within(s3).getByRole('region', { name: 'Input' })).getByText('Arguments')).toBeTruthy();
    expect(within(within(s3).getByRole('region', { name: 'Output' })).getByText('Result')).toBeTruthy();
    expect(s3.textContent).not.toContain('gen_ai.tool.call');

    await user.click(pick(row(list, 1)));
    const s2 = await panel('chat small-1');
    expect(await within(s2).findByText('Where is order 1234?')).toBeTruthy();
    expect(within(s2).getAllByText('User').length).toBeGreaterThan(0);
    expect(within(s2).getByText('lookup_order')).toBeTruthy(); // the tool call the answer made
    expect(within(s2).getByRole('link', { name: S2.call_id }).getAttribute('href')).toBe(`#/calls/${S2.call_id}`);
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('false');

    await user.click(within(s2).getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('complementary', { name: 'chat small-1' })).toBeNull();
  });

  it('a failed span shows its error first', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await user.click(pick(row(await tree(), 4)));
    const s5 = await panel('execute_tool refund');
    await within(s5).findAllByText(/refund not allowed for order 1234/);
    const err = s5.querySelector('.tv-err')!;
    expect(err.textContent).toContain('PermissionDenied');
    expect(err.textContent).toContain('refund not allowed for order 1234');
    expect(err.compareDocumentPosition(within(s5).getByRole('tablist', { name: 'Step' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(s5).getByText('exception')).toBeTruthy(); // the event
  });

  it('a sensitive span says no text is kept', async () => {
    const record = { ...S4, sensitive: true };
    const { user } = renderWithApp({
      routes: [spanRoute(S4.span_id, { span: record, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    await user.click(pick(row(await tree(), 3)));
    const s4 = await panel('retrieval');
    expect(await within(s4).findByText('Sensitive: bobr keeps no text for this step')).toBeTruthy();
    expect(s4.querySelector('.tv-none svg')).toBeTruthy(); // the lock
    expect(s4.querySelector('pre')).toBeNull();
  });

  it('media shows inline only for safe types', async () => {
    const types: Record<string, string> = { m1: 'image/png', m2: 'image/svg+xml', m3: 'text/html' };
    const fetch = vi.fn(async (url: string, _init?: RequestInit) => {
      const type = types[url.split('/').pop()!];
      return type ? { ok: true, status: 200, blob: async () => new Blob(['x'], { type }) } : { ok: false, status: 404, blob: async () => new Blob() };
    });
    let n = 0;
    const created: Blob[] = [];
    const create = vi.fn((b: Blob) => (created.push(b), `blob:media-${n++}`));
    const revoke = vi.fn();
    vi.stubGlobal('fetch', fetch);
    Object.assign(URL, { createObjectURL: create, revokeObjectURL: revoke });

    const { user } = renderWithApp({
      routes: [spanRoute(S1.span_id, { span: S1, text_format: 'none', input: null, output: null, truncated: false, media: ['m1', 'm2', 'm3', 'm4'] }), ...fixtures],
      hash: HASH,
    });
    const list = await tree();
    sessionStorage.setItem('bobr-key', 'bk_test_key'); // after the session load, which forgets a key in sign-in mode
    await user.click(pick(row(list, 0)));
    const s1 = await panel('invoke_agent support-bot');
    await within(s1).findByText('Expired');
    await waitFor(() => expect(create).toHaveBeenCalledTimes(3));

    const imgs = s1.querySelectorAll('img');
    expect(imgs).toHaveLength(1);
    const png = created.findIndex((b) => b.type === 'image/png');
    expect(imgs[0].getAttribute('src')).toBe(`blob:media-${png}`);
    const svg = within(s1).getByRole('link', { name: /image\/svg\+xml/ });
    const html = within(s1).getByRole('link', { name: /text\/html/ });
    for (const a of [svg, html]) {
      expect(a.hasAttribute('download')).toBe(true);
      expect(created[Number(a.getAttribute('href')!.split('-').pop())].type).toBe('application/octet-stream');
    }
    expect(s1.querySelectorAll('audio, video, iframe, object, embed')).toHaveLength(0);
    expect(fetch).toHaveBeenCalledWith('/admin/v1/media/m1', {
      headers: { Authorization: 'Bearer bk_test_key' }, credentials: 'same-origin', signal: expect.any(AbortSignal),
    });
    const signals = fetch.mock.calls.map((c) => c[1]!.signal!);
    expect(signals.some((sig) => sig.aborted)).toBe(false);

    await user.click(within(s1).getByRole('button', { name: 'Close' }));
    expect(revoke.mock.calls.map((c) => c[0]).sort()).toEqual(['blob:media-0', 'blob:media-1', 'blob:media-2']);
    expect(signals.every((sig) => sig.aborted)).toBe(true); // a download still running stops
  });

  it('audio and video play inline', async () => {
    const types: Record<string, string> = { a1: 'audio/mpeg', v1: 'video/mp4' };
    vi.stubGlobal('fetch', vi.fn(async (url: string) => ({ ok: true, status: 200, blob: async () => new Blob(['x'], { type: types[url.split('/').pop()!] }) })));
    Object.assign(URL, { createObjectURL: vi.fn((b: Blob) => `blob:${b.type}`), revokeObjectURL: vi.fn() });
    const { user } = renderWithApp({
      routes: [spanRoute(S1.span_id, { span: S1, text_format: 'none', input: null, output: null, truncated: false, media: ['a1', 'v1'] }), ...fixtures],
      hash: HASH,
    });
    await user.click(pick(row(await tree(), 0)));
    const s1 = await panel('invoke_agent support-bot');
    await waitFor(() => expect(s1.querySelector('video')).toBeTruthy());
    expect(s1.querySelector('audio')?.getAttribute('src')).toBe('blob:audio/mpeg');
    expect(s1.querySelector('audio')?.hasAttribute('controls')).toBe(true);
    expect(s1.querySelector('video')?.getAttribute('src')).toBe('blob:video/mp4');
    expect(s1.querySelector('video')?.hasAttribute('controls')).toBe(true);
    expect(within(s1).queryByRole('link', { name: /Download/ })).toBeNull();
  });

  it('a call that the parser cannot read shows its raw text, cut', async () => {
    const long = 'x'.repeat(20_010);
    const { user } = renderWithApp({
      routes: [spanRoute(S2.span_id, { span: S2, text_format: 'call', input: long, output: 'plain answer', truncated: true, media: [] }), ...fixtures],
      hash: HASH,
    });
    await user.click(pick(row(await tree(), 1)));
    const s2 = await panel('chat small-1');
    const raw = await within(s2).findByText('x'.repeat(20_000));
    expect(raw.tagName).toBe('PRE');
    expect(within(s2).getByText('plain answer').tagName).toBe('PRE');
    expect(within(s2).getAllByText('Cut at 20,000 characters.')).toHaveLength(1); // the answer is short
    expect(within(s2).getByText('Cut to fit 1 MiB')).toBeTruthy();
  });

  it('a span with no text says so, and its attributes come sorted by key', async () => {
    const record = { ...S4, attributes: { 'z.last': '3', 'a.first': '1', 'm.middle': '2' } };
    const { user } = renderWithApp({
      routes: [spanRoute(S4.span_id, { span: record, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    await user.click(pick(row(await tree(), 3)));
    const s4 = await panel('retrieval');
    expect(await within(s4).findByText('No text is stored for this step')).toBeTruthy();
    expect(s4.querySelector('.tv-none svg')).toBeNull(); // no lock: the span is not sensitive
    expect(within(s4).queryByText('Cut to fit 1 MiB')).toBeNull();
    expect([...s4.querySelectorAll('.tv-attrs dt')].map((dt) => dt.textContent)).toEqual(['a.first', 'm.middle', 'z.last']);
  });

  it('a span that dropped attributes with capture off says how many, and no note when it dropped none', async () => {
    const record = { ...S4, attributes: { 'gen_ai.agent.name': 'support-bot' }, dropped_attributes: 3 };
    const { user } = renderWithApp({
      routes: [spanRoute(S4.span_id, { span: record, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    await user.click(pick(row(await tree(), 3)));
    const s4 = await panel('retrieval');
    expect(await within(s4).findByText('3 attributes not kept: capture is off for this step')).toBeTruthy();
    expect([...s4.querySelectorAll('.tv-attrs dt')].map((dt) => dt.textContent)).toEqual(['gen_ai.agent.name']);
    cleanup();
    const again = renderWithApp({
      routes: [spanRoute(S4.span_id, { span: { ...S4, dropped_attributes: 0 }, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    await again.user.click(pick(row(await tree(), 3)));
    const plain = await panel('retrieval');
    expect(await within(plain).findByText('No text is stored for this step')).toBeTruthy();
    expect(plain.querySelector('.tv-dropped')).toBeNull();
  });

  it('a span that is not stored shows its message and no retry', async () => {
    const gone: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${S4.span_id}`,
      reply: () => ({ status: 404, body: { error: { code: 'not_found', message: `span ${S4.span_id} is not stored` } } }),
    };
    const { user } = renderWithApp({ routes: [gone, ...fixtures], hash: HASH });
    await user.click(pick(row(await tree(), 3)));
    const s4 = await panel('retrieval');
    expect(await within(s4).findByText(`span ${S4.span_id} is not stored`)).toBeTruthy();
    expect(within(s4).queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('a call node opens the call panel', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    const list = await tree();
    await user.click(pick(row(list, 5)));
    expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true');
    const title = await waitFor(() => {
      const t = document.querySelector<HTMLElement>('.cpanel .cp-t');
      expect(t?.textContent).toContain('support.reply');
      return t!;
    });
    expect(title).toBeTruthy();
    expect(screen.queryByRole('complementary', { name: 'chat large-1' })).toBeNull(); // no span panel for S6
    // The trace's ledger leads the call, and the call's own attempts are under Attributes.
    expect(await screen.findAllByText('Attempts')).toHaveLength(2);
  });

  it("the call panel keeps the project's external trace link", async () => {
    const settings: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings/project',
      reply: () => ({ body: { kind: 'settings', name: 'project', version: 3, spec: { observability: { trace_url: 'https://traces.example.com/t/{trace_id}' } } } }),
    };
    const { user, calls } = renderWithApp({ routes: [settings, ...fixtures, ...callFixtures], hash: HASH });
    const list = await tree();
    expect(calls.some((c) => c.path === settings.path)).toBe(false); // read only once a call opens
    await user.click(pick(row(list, 5)));
    const link = await waitFor(() => {
      const a = document.querySelector<HTMLAnchorElement>('.cpanel .ptrace a');
      expect(a?.getAttribute('target')).toBe('_blank');
      return a!;
    });
    expect(link.getAttribute('href')).toMatch(/^https:\/\/traces\.example\.com\/t\/[0-9a-f]{32}$/);
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
  });
});

describe('trace view: tabs', () => {
  it('the tabs switch views and keep the selection', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    expect(screen.getByRole('link', { name: 'Tree' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('link', { name: 'Tree' }).getAttribute('href')).toBe(HASH);
    await user.click(pick(row(list, 2)));
    expect(await screen.findByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();

    await user.click(screen.getByRole('link', { name: 'Timeline' }));
    expect(location.hash).toBe(`${HASH}?tab=timeline`);
    const bars = await screen.findByRole('list', { name: 'Timeline' });
    expect(screen.queryByRole('list', { name: 'Steps' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Timeline' }).getAttribute('aria-current')).toBe('page');
    expect(within(bars).getAllByRole('listitem')[2].querySelector('button')!.getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();

    await user.click(screen.getByRole('link', { name: 'Steps' }));
    expect(location.hash).toBe(`${HASH}?tab=steps`);
    expect(await screen.findByRole('table', { name: 'Steps' })).toBeTruthy();
    expect(screen.getByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();

    await user.click(screen.getByRole('link', { name: 'Tree' }));
    expect(location.hash).toBe(HASH);
    expect(pick(row(await tree(), 2)).getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();

    // The open panel read its scores and comments once, across the three switches.
    const reads = (path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
    expect(reads(`/admin/v1/traces/${AGENT_TRACE}/scores`)).toBe(1);
    expect(reads('/admin/v1/comments')).toBe(1);
  });
});

describe('trace view: the span parameter', () => {
  it('?span= opens the Tree at that step: a span by its id, a call node by its call id', async () => {
    renderWithApp({ routes: [...graphFixtures, ...fixtures, ...callFixtures], hash: `${HASH}?span=${S3.span_id}` });
    const list = await tree();
    expect(screen.getByRole('link', { name: 'Tree' }).getAttribute('aria-current')).toBe('page');
    expect(rowsOf(list).map((r) => pick(r).getAttribute('aria-pressed'))).toEqual(['false', 'false', 'true', 'false', 'false', 'false']);
    expect(await screen.findByRole('complementary', { name: 'execute_tool lookup_order' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Graph' }).getAttribute('href')).toBe(`${HASH}?tab=graph`);

    location.hash = `${HASH}?span=${AGENT_CALL.call_id}`;
    await waitFor(() => expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true')); // S6 and its call node are one row
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('false');
    await waitFor(() => expect(document.querySelector('.cpanel .cp-t')?.textContent).toContain('support.reply'));

    location.hash = `${HASH}?span=ffffffffffffffff`; // matches nothing: the view stays
    await new Promise((r) => setTimeout(r, 0));
    expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true');
  });

  it('?span= opens the Tree even when the link names another tab, and finds a call node by its node id', async () => {
    renderWithApp({ routes: [...graphFixtures, ...fixtures, ...callFixtures], hash: `${HASH}?tab=timeline&span=${S3.span_id}` });
    const list = await tree();
    expect(screen.queryByRole('list', { name: 'Timeline' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Tree' }).getAttribute('aria-current')).toBe('page');
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('true');

    location.hash = `${HASH}?span=${AGENT_CALL.node_id}`;
    await waitFor(() => expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true')); // S6 and its call node are one row
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('false');
  });

  it('?span= for a step past a fold opens that fold, and only that one', async () => {
    // The root and 201 children: the tree shows 200 of them and a "show 1 more" row.
    const kids = Array.from({ length: 201 }, (_, i) => ({
      ...S4, span_id: (0x1000 + i).toString(16).padStart(16, '0'), name: `step ${i + 1}`,
      started_at: new Date(Date.parse(S4.started_at) + i * 1000).toISOString(),
    }));
    const wide = detailRoute({ ...AGENT_DETAIL, spans: [S1, ...kids], calls: [] });
    const named = (list: HTMLElement, name: string) => rowsOf(list).find((r) => r.querySelector('.tv-name')?.textContent === name);

    renderWithApp({ routes: [wide, ...fixtures], hash: `${HASH}?span=${kids[200].span_id}` });
    let list = await tree();
    expect(pick(named(list, 'step 201')!).getAttribute('aria-pressed')).toBe('true');
    expect(within(list).queryByText('show 1 more')).toBeNull();
    cleanup();

    renderWithApp({ routes: [wide, ...fixtures], hash: `${HASH}?span=${kids[0].span_id}` });
    list = await tree();
    expect(pick(named(list, 'step 1')!).getAttribute('aria-pressed')).toBe('true');
    expect(within(list).getByText('show 1 more')).toBeTruthy(); // step 1 was shown: the fold stays
    expect(named(list, 'step 201')).toBeUndefined();
  });

  it('the Graph tab is absent with one step; from it, a node and then its first run open the Tree at that span', async () => {
    const one = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [S1], calls: [] }), ...fixtures], hash: `${HASH}?tab=graph` });
    await tree(); // ?tab=graph with no Graph tab shows the tree
    expect(screen.queryByRole('link', { name: 'Graph' })).toBeNull();
    expect(one.calls.some((c) => c.path.endsWith('/graph'))).toBe(false);
    cleanup();

    const { user } = renderWithApp({ routes: [...graphFixtures, ...fixtures], hash: `${HASH}?tab=graph` });
    const svg = await screen.findByRole('group', { name: 'Agent graph' });
    expect(screen.queryByRole('list', { name: 'Steps' })).toBeNull();
    await user.click(within(svg).getByRole('button', { name: /^execute_tool lookup_order,/ }));
    const panel = await screen.findByRole('complementary', { name: 'execute_tool lookup_order' });
    await user.click(within(panel).getByRole('button', { name: `Run 1 · ${S3.span_id}` }));
    expect(location.hash).toBe(`${HASH}?span=${S3.span_id}`);
    const list = await tree();
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('group', { name: 'Agent graph' })).toBeNull();
    const span = await screen.findByRole('complementary', { name: 'execute_tool lookup_order' });
    await within(span).findAllByText('order_id', { selector: 'dt' }); // the span's own panel, with its text
  });
});

describe('trace view: eval actions', () => {
  it('the header holds the two actions, disabled on a sensitive trace', async () => {
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: false } }), ...fixtures], hash: HASH });
    let header = (await screen.findByRole('heading', { name: 'invoke_agent support-bot' })).closest('header')!;
    for (const name of ['Add trace to dataset', 'Send to labels']) {
      expect((within(header).getByRole('button', { name }) as HTMLButtonElement).disabled).toBe(false);
    }
    cleanup();

    // The demo's agent run is sensitive: its gateway call, support.reply, requires zero retention.
    renderWithApp({ routes: fixtures, hash: HASH });
    header = (await screen.findByRole('heading', { name: 'invoke_agent support-bot' })).closest('header')!;
    for (const name of ['Add trace to dataset', 'Send to labels']) {
      expect((within(header).getByRole('button', { name }) as HTMLButtonElement).disabled).toBe(true);
    }
    expect(within(header).getByText('Sensitive trace: no dataset or label keeps its text')).toBeTruthy();
  });
});
