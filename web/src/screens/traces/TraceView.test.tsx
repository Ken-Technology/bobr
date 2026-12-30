// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE, oneCost, tokens } from '../../lib/format';
import { recent } from '../../shell/recent';
import { ICONS } from '../../ui/icons';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import { graphFixtures } from './fixtures_graph';
import { at } from './list';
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
    const header = screen.getByRole('heading', { name: 'invoke_agent support-bot', level: 1 }).closest('header')!;
    // The header says the trace's one status, its root step's: the same mark, the word, and the sentence as its tooltip.
    const status = within(header).getByText('Recovered');
    expect(status.getAttribute('data-tone')).toBe('warn');
    expect(status.getAttribute('title')).toBe(marks[0].getAttribute('aria-label'));
    expect(within(header).queryByText('Error')).toBeNull();
    const meta = screen.getByRole('group', { name: 'Trace totals' });
    expect(within(meta).getByText('6 steps')).toBeTruthy();
    expect(within(meta).getByText('3.7 s')).toBeTruthy();
    expect(within(meta).queryByText('Error')).toBeNull();
    // The first step is shown until another is picked, as beside the list.
    expect(rows[0].querySelector('button.tv-main')!.getAttribute('aria-pressed')).toBe('true');
    const first = await screen.findByRole('region', { name: 'Step' });
    expect(await within(first).findByRole('heading', { name: 'invoke_agent support-bot', level: 2 })).toBeTruthy();
    expect(document.querySelector('main')!.textContent).not.toMatch(/\bspans?\b/i);
  });

  it('an unknown trace id is a not-found page: the id in its chip, why, and the way back, with no retry and no server sentence', async () => {
    const id = 'ffffffffffffffffffffffffffffffff';
    const { user } = renderWithApp({ routes: fixtures, hash: `#/traces/t/${id}` });
    // The title says what happened; the id is the chip that copies it, not the title.
    const header = (await screen.findByRole('heading', { name: 'Trace not found', level: 1 })).closest('header')!;
    await user.click(within(header).getByRole('button', { name: `Copy the id ${id}` }));
    expect(await navigator.clipboard.readText()).toBe(id);
    expect(screen.queryByRole('heading', { name: id })).toBeNull();
    const main = document.querySelector('main')!;
    // The kit's empty state: an icon, a title with no period, a sentence.
    const state = within(main).getByText('This trace is not stored').closest('.empty')!;
    expect(state.querySelector('svg')).toBeTruthy();
    expect(within(main).getByText('It is older than the kept period, or the id is wrong.')).toBeTruthy();
    // A page that is not there is no page to come back to: Search does not list it under Recently viewed.
    await waitFor(() => expect(recent('demo', 'ana@example.com')).toEqual([]));
    // Asking again would answer the same, and the server's own sentence is not for a person.
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(main.textContent).not.toContain(`trace ${id}`);
    // A trace that is not there has no status, no totals, no link to copy and nothing to add to a dataset.
    expect(header.querySelector('.si, .si-w')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Trace totals' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Copy link' })).toBeNull();
    const back = within(main).getAllByRole('link', { name: 'Back to Traces' });
    expect(back).toHaveLength(1);
    expect(back[0].classList.contains('pri')).toBe(true); // the page's one filled button
    await user.click(back[0]);
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(await screen.findByRole('table', { name: 'Traces' })).toBeTruthy();
  });

  it('any other error keeps the error state: what the server said, and Try again', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => (fail ? { status: 503, body: { error: { code: 'unavailable', message: 'The trace store is not reachable.' } } } : { body: AGENT_DETAIL }),
    };
    const { user } = renderWithApp({ routes: [flaky, ...fixtures], hash: `#/traces/t/${AGENT_TRACE}` });
    expect(await screen.findByText('The trace store is not reachable.')).toBeTruthy();
    // The id stays the page's name until the trace answers, and nothing says it is not stored.
    expect(screen.getByRole('heading', { name: AGENT_TRACE, level: 1 })).toBeTruthy();
    expect(screen.queryByText('This trace is not stored')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Back to Traces' })).toBeNull();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('list', { name: 'Steps' })).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'invoke_agent support-bot', level: 1 })).toBeTruthy();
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
// The picked step is the right side of the split: a region named "Step" whose h2 is the step's name.
const step = () => screen.findByRole('region', { name: 'Step' });
const stepNamed = async (name: string) => {
  const s = await step();
  await within(s).findByRole('heading', { name, level: 2 });
  return s;
};
const view = () => screen.getByRole('group', { name: 'View' });
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');
// pane is one of a step's four panels, shown or not; its tab is its title.
const pane = (step: HTMLElement, tab: 'input' | 'output' | 'attributes' | 'feedback') => step.querySelector<HTMLElement>(`[role="tabpanel"][data-step="${tab}"]`)!;
const stepTab = (step: HTMLElement, name: string) => within(within(step).getByRole('tablist', { name: 'Step sections' })).getByRole('tab', { name: new RegExp(`^${name}`) });

describe('trace view: header and tree', () => {
  it('the header names the trace with its id and status, and the totals are chips', async () => {
    const t = AGENT_DETAIL.trace;
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, trace: { ...t, truncated: true } }), ...fixtures], hash: HASH });
    await tree();
    const header = screen.getByRole('heading', { name: 'invoke_agent support-bot', level: 1 }).closest('header')!;
    expect(within(within(header).getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')]).at(-1))
      .toEqual(['Traces', '#/traces']);
    expect(within(header).getByRole('button', { name: `Copy the id ${AGENT_TRACE}` })).toBeTruthy();
    expect(within(header).getByRole('button', { name: 'Copy link' })).toBeTruthy();
    expect(header.querySelector('.btn.pri')).toBeNull(); // nothing is created here: no filled button

    const meta = screen.getByRole('group', { name: 'Trace totals' });
    expect([...meta.querySelectorAll('.chip')].map((c) => c.textContent)).toEqual(
      ['3.7\u00a0s', `${tokens(2739 + 1920 + 743 + 271)} tokens`, '$0.0270', '6 steps', 'user-7', 'sess-42', 'beta', 'First 6 steps', 'Sensitive']);
    expect(within(meta).getByText('beta').className).toBe('chip sm ol'); // a tag is an outlined chip, as in the list
    expect(within(meta).getByText(at(t.started_at)).tagName).toBe('TIME');
    // Its user and its session are records: each the chip a record is, with the record's icon, and named with its kind.
    for (const [name, to] of [['User user-7', '#/traces/users/user-7'], ['Session sess-42', '#/traces/sessions/sess-42']]) {
      const record = within(meta).getByRole('link', { name });
      expect([record.getAttribute('href'), record.classList.contains('chip'), !!record.querySelector('svg')]).toEqual([to, true, true]);
    }
    // A summary on its way is a state that asks nothing: the kit's neutral ring and its words, not the amber of a warning.
    const pending = within(meta).getByText('Summary pending').closest<HTMLElement>('[data-tone]')!;
    expect([pending.getAttribute('data-tone'), !!pending.querySelector('svg')]).toEqual(['none', true]);
    expect(within(header).getByText('Recovered').getAttribute('data-tone')).toBe('warn');
    // What a tag means and what to know about the trace are a sentence each, and no banner under the line: the steps
    // come next. The Tab key reaches each chip, and its sentence is its description, drawn while it has the focus.
    expect(meta.nextElementSibling!.classList.contains('trb')).toBe(true);
    for (const [chip, sentence] of [
      ['beta', 'The app tagged this trace "beta".'],
      ['Summary pending', 'The summary of this trace is not built yet, so its numbers may still change.'],
      ['First 6 steps', 'Only the first 6 steps of this trace are kept.'],
      ['Sensitive', 'A step of this trace is sensitive, so no dataset or label takes the trace.'],
    ]) {
      const c = within(meta).getByText(chip);
      const word = c.closest<HTMLElement>('[tabindex="0"]')!;
      const tip = document.getElementById(word.getAttribute('aria-describedby')!)!;
      expect([tip.textContent, tip.hidden]).toEqual([sentence, true]);
      act(() => word.focus());
      expect(tip.hidden).toBe(false);
    }
  });

  it('a trace with no name shows its id as the title and no id chip; a passing one says Success', async () => {
    const t = { ...AGENT_DETAIL.trace, name: '', status: 'ok' as const, stale: false };
    // A passing trace has no failed step: with one under its root, the header would say Recovered, as the root does.
    const spans = AGENT_SPANS.filter((s) => s.status !== 'error');
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, trace: t, spans, failing: [] }), ...fixtures], hash: HASH });
    await tree();
    const header = screen.getByRole('heading', { name: AGENT_TRACE, level: 1 }).closest('header')!;
    expect(within(header).queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    expect(within(header).getByText('Success').getAttribute('data-tone')).toBe('ok');
    expect(screen.queryByText('Summary pending')).toBeNull();
  });

  it('every icon button of the page has a name and the same words as its tooltip: the four views and Copy link', async () => {
    renderWithApp({ routes: [...graphFixtures, ...fixtures], hash: HASH });
    await tree();
    const views = within(screen.getByRole('group', { name: 'View' })).getAllByRole('button');
    expect(views.map((b) => [b.getAttribute('aria-label'), b.getAttribute('title')]))
      .toEqual(['Tree', 'Timeline', 'Step totals', 'Graph'].map((w) => [w, w]));
    expect(screen.getByRole('button', { name: 'Copy link' }).getAttribute('title')).toBe('Copy link');
  });

  it('Copy link puts the address of the page on the clipboard and says so', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: `${HASH}?span=${S3.span_id}` });
    await tree();
    const writeText = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
    await user.click(screen.getByRole('button', { name: 'Copy link' }));
    expect(writeText).toHaveBeenCalledWith(location.href);
    expect(location.href).toContain(`span=${S3.span_id}`);
    expect(await screen.findByText('Copied the link to this trace.')).toBeTruthy();
    writeText.mockRestore();
  });

  it('a trace with no step says so and can be read again', async () => {
    let arrived = false;
    const none: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => ({ body: arrived ? AGENT_DETAIL : { ...AGENT_DETAIL, spans: [], calls: [] } }),
    };
    const { user } = renderWithApp({ routes: [none, ...fixtures], hash: HASH });
    expect(await screen.findByText('No steps yet')).toBeTruthy();
    expect(screen.getByText('Steps are stored as they arrive, so a trace that just started can be empty for a moment.')).toBeTruthy();
    arrived = true;
    await user.click(screen.getByRole('button', { name: 'Check again' }));
    expect(await tree()).toBeTruthy();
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
    expect(within(rows[1]).getByText(oneCost(S2.cost_usd))).toBeTruthy();
    // A model step carries its model in its name line, not as a chip.
    expect(within(rows[1]).getByText('small-1').closest('.tv-name')).toBeTruthy();
    expect(within(rows[2]).queryByText('$0.00')).toBeNull(); // no cost on a subtree that cost nothing

    // The failed step: its mark is red, and so is the chip that says why, as the trace list's chip of the failed
    // step is. Its time is a plain chip beside it.
    const s5 = rows[4];
    expect(within(s5).getByRole('img', { name: 'Error' }).getAttribute('data-tone')).toBe('fail');
    expect(within(s5).getByText('100 ms').closest('.chip')!.classList.contains('fail')).toBe(false);
    const why = within(s5).getByText('PermissionDenied');
    expect(why.closest('.tv-chips')).toBeTruthy();
    expect(why.classList.contains('fail')).toBe(true);
    expect(s5.querySelectorAll('.chip.fail')).toHaveLength(1);

    const s6 = rows[5];
    expect(s6.querySelector('.tv-name')!.textContent).toBe('chat large-1');
    expect(within(s6).getByText('through bobr').closest('.tv-chips')).toBeTruthy();
    expect(within(s6).getByText('fell back').classList.contains('warn')).toBe(true);
    expect(within(s6).getByText('fell back').getAttribute('title')).toBe('Fell back from fake-a to fake-b'); // from where to where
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

  it('a call that failed with no cost recorded shows a dash, in its row and in its header', async () => {
    const failed = { ...AGENT_CALL, parent_span_id: S1.span_id, status: 'error', fell_back: false, cost_usd: 0, attempts: AGENT_CALL.attempts.slice(0, 1) };
    const { user } = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, calls: [failed] }), ...fixtures], hash: HASH });
    const call = rowsOf(await tree())[6];
    expect(within(call).getByTitle('No cost recorded').textContent).toBe(NONE);
    expect(within(call).queryByText(oneCost(0))).toBeNull();
    // A tool of the app is no call: with no cost it says nothing about one.
    expect(within(row(await tree(), 2)).queryByTitle('No cost recorded')).toBeNull();
    await user.click(pick(call));
    const meta = (await stepNamed('support.reply large-1')).querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByTitle('No cost recorded').textContent).toBe(NONE);
  });

  it('a row shows its measures as chips and marks the picked one', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    const s2 = row(list, 1);
    const chips = s2.querySelector<HTMLElement>('.tv-chips')!;
    expect(within(chips).getByText('800 ms')).toBeTruthy();
    expect(within(chips).getByText(oneCost(S2.cost_usd))).toBeTruthy();
    expect(s2.querySelector('.tv-name')!.tagName).toBe('B');
    await user.click(pick(s2));
    expect(s2.classList.contains('sel')).toBe(true);
    expect(pick(s2).getAttribute('aria-pressed')).toBe('true');
  });

  it("the attempts and the prompt's version are a section of the step's detail", async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    await user.click(pick(row(await tree(), 5)));
    const ledger = await within(await stepNamed('chat large-1')).findByRole('region', { name: 'Attempts' });
    // The call answered, so the section starts folded; the line beside its title counts the attempts and says
    // the call's own time.
    const fold = within(ledger).getByRole('button', { name: 'Attempts' });
    expect(fold.getAttribute('aria-expanded')).toBe('false');
    expect(within(ledger).getByText('2 attempts, 1.9 s in bobr')).toBeTruthy();
    await user.click(fold);
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    const first = within(ledger).getByText('Attempt 1, tier 0').nextElementSibling as HTMLElement; // tiers count from 0, as the ledger does
    expect(within(first).getByText('Error').getAttribute('data-tone')).toBe('fail');
    // The vendor is said once: its model's name starts with it, and that name is the vendor's link.
    expect(within(first).getByRole('link', { name: 'fake-a/large-1' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(first.textContent!.split('fake-a')).toHaveLength(2);
    expect(within(first).getByText('180 ms')).toBeTruthy();
    // Why the attempt failed is a red chip, as a step's reason is; its time is plain.
    expect([...first.querySelectorAll('.chip.fail')].map((c) => c.textContent)).toEqual(['Rate limit']);
    expect(within(first).getByText('Rate limit').getAttribute('title')).toBe('rate_limit');
    const second = within(ledger).getByText('Attempt 2, tier 0').nextElementSibling as HTMLElement; // fake-b is the other vendor of tier 0
    expect(within(second).getByText('Success').getAttribute('data-tone')).toBe('ok');
    expect(within(second).getByRole('link', { name: /^fake-b/ })).toBeTruthy();
    expect(within(second).getByText('1.9 s')).toBeTruthy();
    expect(within(second).getByText('$0.0258')).toBeTruthy();
    expect(within(first).queryByText(oneCost(0))).toBeNull(); // an attempt that cost nothing shows no cost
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
    await stepNamed('execute_tool lookup_order');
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

describe('trace view: the picked step', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    vi.unstubAllGlobals();
    Object.assign(URL, { createObjectURL, revokeObjectURL });
  });

  const panel = stepNamed;

  it('a span is drawn at the right of the split with its header and its text', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    await user.click(pick(row(list, 2)));
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('true');
    const s3 = await panel('execute_tool lookup_order');
    // The step's own header: its name, its id to copy and its measures. It has no close: a trace always shows a step.
    expect(within(s3).getByRole('button', { name: `Copy the span id ${S3.span_id}` })).toBeTruthy();
    expect(s3.querySelector('.sd-meta')).toBeTruthy();
    expect(within(s3).queryByRole('button', { name: 'Close' })).toBeNull();
    expect(within(document.querySelector('main')!).queryByRole('complementary')).toBeNull(); // no panel floats over the page
    // A span's own input and output read as rows of keys and values, never as JSON.
    const [arg] = await within(s3).findAllByText('order_id', { selector: 'dt' });
    expect(arg.nextElementSibling?.textContent).toBe('1234');
    expect(within(s3).getByText('status', { selector: 'dt' }).nextElementSibling?.textContent).toBe('shipped');
    expect(s3.textContent).not.toMatch(/[{}]|":/);
    expect(within(s3).getByText('Tool', { selector: 'dt' }).nextElementSibling?.textContent).toBe('lookup_order'); // the tool, among the facts
    expect(within(s3).getByText('Started').nextElementSibling?.textContent).toMatch(/^[A-Z][a-z]{2} \d+, \d\d:\d\d:\d\d UTC$/);
    // The tool's cards are titled in words, never by the attribute's key.
    expect(within(pane(s3, 'input')).getByText('Arguments')).toBeTruthy();
    expect(within(pane(s3, 'output')).getByText('Result')).toBeTruthy();
    expect(s3.textContent).not.toContain('gen_ai.tool.call');

    await user.click(pick(row(list, 1)));
    const s2 = await panel('chat small-1');
    expect(await within(s2).findByText('Where is order 1234?')).toBeTruthy();
    expect(within(s2).getAllByText('User').length).toBeGreaterThan(0);
    expect(within(s2).getByText('lookup_order')).toBeTruthy(); // the tool call the answer made
    // Its call is a link among its attributes.
    expect(within(pane(s2, 'attributes')).getByText(S2.call_id!, { selector: 'a' }).getAttribute('href')).toBe(`#/calls/${S2.call_id}`);
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('false');
  });

  it('a failed span shows its error first', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    await user.click(pick(row(await tree(), 4)));
    const s5 = await panel('execute_tool refund');
    await within(s5).findAllByText(/refund not allowed for order 1234/);
    const err = s5.querySelector('.tv-err')!;
    expect(err.textContent).toContain('PermissionDenied');
    expect(err.textContent).toContain('refund not allowed for order 1234');
    expect(err.compareDocumentPosition(within(s5).getByRole('tablist', { name: 'Step sections' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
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
    // In the text's place, under Input and under Output.
    // The words and the lock are the ones a call's panel and the call list say it with.
    const said = 'Not stored: this step is sensitive, so bobr keeps no text of it';
    expect(await within(pane(s4, 'input')).findByText(said)).toBeTruthy();
    expect(within(pane(s4, 'output')).getByText(said)).toBeTruthy();
    expect(s4.querySelector('.tv-none svg')!.innerHTML.replace(/><\/\w+>/g, '/>')).toBe(ICONS.lock);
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
      hash: `${HASH}?span=${S4.span_id}`, // the page opens at another step: the first one is read once the key is set
    });
    const list = await tree();
    await panel('retrieval');
    sessionStorage.setItem('bobr-key', 'bk_test_key'); // after the session load, which forgets a key in sign-in mode
    await user.click(pick(row(list, 0)));
    const s1 = await panel('invoke_agent support-bot');
    await user.click(stepTab(s1, 'Attributes'));   // the media are among the step's attributes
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

    // Another step takes its place: what it drew is let go.
    await user.click(pick(row(list, 3)));
    await panel('retrieval');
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
    expect(await within(pane(s4, 'input')).findByText('No text is stored for this step')).toBeTruthy();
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
    expect(await within(pane(plain, 'input')).findByText('No text is stored for this step')).toBeTruthy();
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

  it('a step through bobr is drawn in the same place, under its own name', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    const list = await tree();
    await user.click(pick(row(list, 5)));
    expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true');
    const s6 = await panel('chat large-1');
    // The operation is a linked tag, and the call's own page is one press away.
    expect(await within(s6).findByRole('link', { name: 'support.reply' })).toBeTruthy();
    expect(within(s6).getByRole('link', { name: 'Open call' }).getAttribute('href')).toBe(`#/calls/${AGENT_CALL.call_id}`);
    expect(within(s6).getByRole('button', { name: `Copy the call id ${AGENT_CALL.call_id}` })).toBeTruthy();
    expect(location.hash).toBe(`${HASH}?span=${AGENT_CALL.call_id}`);
    // The trace's ledger leads the call, and it is the one place the attempts show.
    expect(await screen.findAllByText('Attempts')).toHaveLength(1);
  });

  it("a step through bobr keeps the project's external trace link", async () => {
    const settings: FixtureRoute = {
      method: 'GET', path: '/admin/v1/objects/settings/project',
      reply: () => ({ body: { kind: 'settings', name: 'project', version: 3, spec: { observability: { trace_url: 'https://traces.example.com/t/{trace_id}' } } } }),
    };
    const { user, calls } = renderWithApp({ routes: [settings, ...fixtures, ...callFixtures], hash: HASH });
    const list = await tree();
    expect(calls.some((c) => c.path === settings.path)).toBe(false); // read only once a call opens
    await user.click(pick(row(list, 5)));
    const s6 = await panel('chat large-1');
    await user.click(await within(s6).findByRole('tab', { name: /^Attributes/ }));
    // "Open trace" stays bobr's own trace; the project's tool is the link beside it, in a new tab.
    const link = await waitFor(() => {
      const a = s6.querySelector<HTMLAnchorElement>('.ptrace a[target]');
      expect(a?.getAttribute('target')).toBe('_blank');
      return a!;
    });
    expect(link.textContent).toBe('Open in traces.example.com');
    expect(within(s6).getByRole('link', { name: 'Open trace' }).getAttribute('href')).toMatch(/^#\/traces\/t\/[0-9a-f]{32}$/);
    expect(link.getAttribute('href')).toMatch(/^https:\/\/traces\.example\.com\/t\/[0-9a-f]{32}$/);
    expect(link.getAttribute('rel')).toBe('noopener noreferrer');
    expect(pane(s6, 'attributes').contains(link)).toBe(true);
  });
});

describe('trace view: the view, the step and its tab are the address', () => {
  it('a pick, a tab and a view each replace the address, and a reload shows the same', async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: HASH });
    const list = await tree();
    const before = history.length;
    expect(within(view()).getAllByRole('button').map((b) => b.getAttribute('aria-label'))).toEqual(['Tree', 'Timeline', 'Step totals', 'Graph']);
    expect(within(view()).getByRole('button', { name: 'Tree' }).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('navigation', { name: /Tree|Steps/ })).toBeNull(); // no second row of tabs

    await user.click(pick(row(list, 2)));
    await waitFor(() => expect(location.hash).toBe(`${HASH}?span=${S3.span_id}`));
    const s3 = await stepNamed('execute_tool lookup_order');
    await user.click(stepTab(s3, 'Attributes'));
    await waitFor(() => expect(hashQuery().get('tab')).toBe('attributes'));
    // Another step of the trace opens on the tab the person picked, and back.
    await user.click(pick(row(list, 1)));
    await waitFor(() => expect(hashQuery().get('span')).not.toBe(S3.span_id));
    expect(hashQuery().get('tab')).toBe('attributes');
    await user.click(pick(row(list, 2)));
    await waitFor(() => expect(location.hash).toBe(`${HASH}?span=${S3.span_id}&tab=attributes`));

    await user.click(within(view()).getByRole('button', { name: 'Timeline' }));
    await waitFor(() => expect(location.hash).toBe(`${HASH}?view=timeline&span=${S3.span_id}&tab=attributes`));
    const bars = await screen.findByRole('list', { name: 'Timeline' });
    expect(screen.queryByRole('list', { name: 'Steps' })).toBeNull();
    expect(within(bars).getAllByRole('listitem')[2].querySelector('button')!.getAttribute('aria-pressed')).toBe('true');
    await stepNamed('execute_tool lookup_order'); // the step stays beside the timeline

    await user.click(within(view()).getByRole('button', { name: 'Step totals' }));
    await waitFor(() => expect(hashQuery().get('view')).toBe('steps'));
    expect(await screen.findByRole('table', { name: 'Step totals' })).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Step' })).toBeNull(); // the totals take the whole body

    await user.click(within(view()).getByRole('button', { name: 'Tree' }));
    await waitFor(() => expect(hashQuery().get('view')).toBeNull());
    expect(pick(row(await tree(), 2)).getAttribute('aria-pressed')).toBe('true');
    await stepNamed('execute_tool lookup_order');
    expect(history.length).toBe(before); // every move replaced the address: Back leaves the trace

    // The open trace read its scores and comments once, across the two steps shown and the four switches: both
    // lists are the trace's, and each step picks its own out of them.
    const reads = (path: string) => calls.filter((c) => c.method === 'GET' && c.path === path).length;
    expect(reads(`/admin/v1/traces/${AGENT_TRACE}/scores`)).toBe(1);
    expect(reads('/admin/v1/comments')).toBe(1);
  });

  it('opens at the view, the step and the tab its address names', async () => {
    renderWithApp({ routes: fixtures, hash: `${HASH}?view=timeline&span=${S3.span_id}&tab=feedback` });
    await screen.findByRole('list', { name: 'Timeline' });
    const s3 = await stepNamed('execute_tool lookup_order');
    expect(stepTab(s3, 'Feedback').getAttribute('aria-selected')).toBe('true');
    expect(pane(s3, 'feedback').hidden).toBe(false);
  });

  it('an address from before the split still opens its view', async () => {
    renderWithApp({ routes: fixtures, hash: `${HASH}?tab=timeline` });
    expect(await screen.findByRole('list', { name: 'Timeline' })).toBeTruthy();
    cleanup();
    renderWithApp({ routes: fixtures, hash: `${HASH}?tab=steps` });
    expect(await screen.findByRole('table', { name: 'Step totals' })).toBeTruthy();
    cleanup();
    renderWithApp({ routes: [...graphFixtures, ...fixtures], hash: `${HASH}?tab=graph` });
    expect(await screen.findByRole('group', { name: 'Agent graph' })).toBeTruthy();
  });

  it('on the page too the step shows one panel at a time, under its tab and no title of the same name', async () => {
    renderWithApp({ routes: fixtures, hash: `${HASH}?span=${S3.span_id}` });
    const s3 = await stepNamed('execute_tool lookup_order');
    expect(within(s3).getAllByRole('tabpanel').map((p) => p.getAttribute('data-step'))).toEqual(['input']);
    for (const name of ['Input', 'Output', 'Attributes', 'Feedback']) {
      expect(within(s3).queryByRole('region', { name })).toBeNull();
      expect(within(s3).queryByRole('heading', { name })).toBeNull();
    }
  });
});

describe('trace view: the span parameter', () => {
  it('?span= opens the Tree at that step: a span by its id, a call node by its call id', async () => {
    renderWithApp({ routes: [...graphFixtures, ...fixtures, ...callFixtures], hash: `${HASH}?span=${S3.span_id}` });
    const list = await tree();
    expect(within(view()).getByRole('button', { name: 'Tree' }).getAttribute('aria-pressed')).toBe('true');
    expect(rowsOf(list).map((r) => pick(r).getAttribute('aria-pressed'))).toEqual(['false', 'false', 'true', 'false', 'false', 'false']);
    await stepNamed('execute_tool lookup_order');
    expect(within(view()).getByRole('button', { name: 'Graph' }).getAttribute('aria-pressed')).toBe('false');

    location.hash = `${HASH}?span=${AGENT_CALL.call_id}`;
    await waitFor(() => expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true')); // S6 and its call node are one row
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('false');
    await stepNamed('chat large-1');

    location.hash = `${HASH}?span=ffffffffffffffff`; // matches nothing: the view stays
    await new Promise((r) => setTimeout(r, 0));
    expect(pick(row(list, 5)).getAttribute('aria-pressed')).toBe('true');
  });

  it('?span= opens the Tree even when the link names another tab, and finds a call node by its node id', async () => {
    renderWithApp({ routes: [...graphFixtures, ...fixtures, ...callFixtures], hash: `${HASH}?tab=timeline&span=${S3.span_id}` });
    const list = await tree();
    expect(screen.queryByRole('list', { name: 'Timeline' })).toBeNull();
    expect(within(view()).getByRole('button', { name: 'Tree' }).getAttribute('aria-pressed')).toBe('true');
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

  it('the Graph view is absent with one step; from it, a node and then its first run open the Tree at that span', async () => {
    const one = renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, spans: [S1], calls: [] }), ...fixtures], hash: `${HASH}?tab=graph` });
    await tree(); // ?tab=graph with no Graph view shows the tree
    expect(within(view()).queryByRole('button', { name: 'Graph' })).toBeNull();
    expect(one.calls.some((c) => c.path.endsWith('/graph'))).toBe(false);
    cleanup();

    const { user } = renderWithApp({ routes: [...graphFixtures, ...fixtures], hash: `${HASH}?tab=graph` });
    const svg = await screen.findByRole('group', { name: 'Agent graph' });
    expect(screen.queryByRole('list', { name: 'Steps' })).toBeNull();
    expect(screen.queryByRole('region', { name: 'Step' })).toBeNull(); // the graph takes the whole body
    const entries = history.length;
    await user.click(within(svg).getByRole('button', { name: /^execute_tool lookup_order,/ }));
    const panel = await screen.findByRole('complementary', { name: 'execute_tool lookup_order' });
    await user.click(within(panel).getByRole('button', { name: `Run 1 · ${S3.span_id}` }));
    expect(location.hash).toBe(`${HASH}?span=${S3.span_id}`);
    expect(history.length).toBe(entries + 1); // a new entry: Back returns to the graph
    const list = await tree();
    expect(pick(row(list, 2)).getAttribute('aria-pressed')).toBe('true');
    expect(screen.queryByRole('group', { name: 'Agent graph' })).toBeNull();
    const span = await stepNamed('execute_tool lookup_order');
    await within(span).findAllByText('order_id', { selector: 'dt' }); // the step, with its text
  });
});

describe('trace view: eval actions', () => {
  it('the header holds the two actions; on a sensitive trace, where they could do nothing, neither is drawn and a chip says why', async () => {
    renderWithApp({ routes: [detailRoute({ ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: false } }), ...fixtures], hash: HASH });
    let header = (await screen.findByRole('heading', { name: 'invoke_agent support-bot', level: 1 })).closest('header')!;
    for (const name of ['Add trace to dataset', 'Send to labels']) {
      expect(within(header).getByRole('button', { name }).getAttribute('aria-disabled')).toBeNull();
    }
    expect(screen.queryByText('Sensitive')).toBeNull();
    cleanup();

    // The demo's agent run is sensitive: its gateway call, support.reply, requires zero retention.
    renderWithApp({ routes: fixtures, hash: HASH });
    header = (await screen.findByRole('heading', { name: 'invoke_agent support-bot', level: 1 })).closest('header')!;
    for (const name of ['Add trace to dataset', 'Send to labels']) expect(screen.queryByRole('button', { name })).toBeNull();
    expect(header.querySelector('[aria-disabled="true"], :disabled')).toBeNull();
    const chip = within(screen.getByRole('group', { name: 'Trace totals' })).getByText('Sensitive', { selector: '.chip' });
    expect(document.getElementById(chip.closest('[aria-describedby]')!.getAttribute('aria-describedby')!)!.textContent)
      .toBe('A step of this trace is sensitive, so no dataset or label takes the trace.');
    // A shield, not the lock: the lock says that one call's or one step's text is not stored.
    expect(chip.querySelector('svg')!.innerHTML.replace(/><\/\w+>/g, '/>')).toBe(ICONS.shield);
  });
});
