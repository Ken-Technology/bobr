// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled, renderWithApp } from '../../test/render';
import { labelItems, labelRoutes, rubricObjects } from './fixtures';
import type { Item, NextAnswer, Queue } from './labels';

const NEXT = '/admin/v1/eval/labels/next';
const FIRST = labelItems.helpful[0].output;
const SECOND = labelItems.helpful[1].output;
const LIST = '/admin/v1/eval/labels';

const posts = (calls: ApiRequest[], path: string) => calls.filter((c) => c.method === 'POST' && c.path === path);
const body = (c: ApiRequest | undefined) => JSON.parse(c?.body ?? 'null') as unknown;
const submits = (calls: ApiRequest[]) => calls.filter((c) => c.path.endsWith('/submit'));

const group = (name: string) => screen.getByRole('group', { name });
const choice = (row: HTMLElement, key: string) => within(row).getByText(key, { selector: '.lb-ck' }).closest('button')!;
const pressed = (row: HTMLElement, key: string) => choice(row, key).getAttribute('aria-pressed') === 'true';
const pill = () => screen.getByTitle(/marks so far|No marks yet/);

const queueList = (queues: Partial<Queue>[]): FixtureRoute => ({
  method: 'GET',
  path: LIST,
  reply: () => ({ body: { queues: queues.map((q) => ({ rubric: '', pending: 0, done: 0, skipped: 0, locked: 0, judges: [], ...q })) } }),
});

const refuse = (method: string, path: string, status: number, code: string): FixtureRoute => ({
  method,
  path,
  reply: () => ({ status, body: { error: { code, message: `refused with ${code}` } } }),
});

// open loads a rubric's first item. The load is the session, the shell, then the queues, the rubric
// and the next item; it settles inside act, so a slow runner cannot run out a findBy's 1 s first.
async function open(rubric = 'helpful', routes: FixtureRoute[] = labelRoutes()) {
  const app = await renderSettled({ routes, hash: `#/labels/${rubric}` });
  screen.getByRole('group', { name: rubric === 'helpful' ? 'helpful' : 'warmth' });
  return app;
}

describe('labels', () => {
  it('shows the item blind', async () => {
    const routes = labelRoutes();
    const next = routes.find((r) => r.path === NEXT)!;
    // This next answer carries the judge's choice anyway: the screen must still not show it.
    const leaky: FixtureRoute = {
      method: 'POST',
      path: NEXT,
      reply: async (req, m) => {
        const { item } = (await next.reply(req, m)).body as NextAnswer;
        const judge = { judge: 'helpful-judge', version: 1, choices: { helpful: 'yes' } };
        return { body: { item: item && { ...item, judge }, judge } };
      },
    };
    const { calls } = await open('helpful', [leaky, ...routes]);

    expect(await screen.findByText('1 of 34')).toBeTruthy();
    expect(screen.getByText('34 left')).toBeTruthy();
    expect(screen.getByText('Where is my order 4417? I placed it last Monday.')).toBeTruthy();
    expect(screen.getByText(FIRST)).toBeTruthy();
    expect(screen.getByText('Does the reply answer what the customer asked?')).toBeTruthy();
    const row = group('helpful');
    expect(within(choice(row, 'yes')).getByText('1').tagName).toBe('KBD');
    expect(within(choice(row, 'no')).getByText('2').tagName).toBe('KBD');
    expect(screen.getByText('Random sample')).toBeTruthy();
    expect(screen.getByText('support.reply')).toBeTruthy();
    expect(screen.queryByText(/Judge:/)).toBeNull();
    expect(screen.getByText('Judge agrees with you').classList.contains('hide-phone')).toBe(true);
    // A phone, too narrow for the whole label, says it short instead of leaving the pill alone.
    expect(screen.getByText('Judge agrees').classList.contains('only-phone')).toBe(true);
    expect(pill().textContent).toBe('-');
    expect(pill().getAttribute('title')).toBe('No marks yet');

    expect(posts(calls, NEXT)).toHaveLength(1);
    expect(body(posts(calls, NEXT)[0])).toEqual({ rubric: 'helpful' });
    expect(calls.some((c) => /judge/.test(c.path))).toBe(false);
  });

  it('marks with a number key and submits with Enter', async () => {
    const { user, calls } = await open();
    await user.keyboard('1');
    expect(pressed(group('helpful'), 'yes')).toBe(true);
    expect(pressed(group('helpful'), 'no')).toBe(false);

    await user.keyboard('{Enter}');
    const judge = await within(group('helpful')).findByText('Judge: yes');
    expect(judge.classList.contains('ok')).toBe(true);
    expect(posts(calls, '/admin/v1/eval/labels/li-1/submit')).toHaveLength(1);
    expect(body(posts(calls, '/admin/v1/eval/labels/li-1/submit')[0])).toEqual({ choices: { helpful: 'yes' } });
    expect(pill().textContent).toBe('100%');
    expect(pill().getAttribute('title')).toBe('1 of 1 marks so far');
    // The marks are locked once they are in.
    expect(choice(group('helpful'), 'no').disabled).toBe(true);
    await user.keyboard('2');
    expect(pressed(group('helpful'), 'yes')).toBe(true);
  });

  it('refuses to submit an unmarked line', async () => {
    const { user, calls } = await open();
    await user.keyboard('{Enter}');
    expect(screen.getByText('Mark every line first.')).toBeTruthy();
    expect(submits(calls)).toHaveLength(0);
    expect(screen.queryByText(/Judge:/)).toBeNull();
  });

  it('keeps the answered item\'s number until Next', async () => {
    const { user, calls } = await open();
    expect(screen.getByText('1 of 34')).toBeTruthy();
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    await screen.findByText('Judge: yes');
    // The counts read again after the submit count the item done: the bar moves, the number stays.
    expect(await screen.findByText('33 left')).toBeTruthy();
    expect(calls.filter((c) => c.method === 'GET' && c.path === LIST).length).toBeGreaterThan(1);
    expect(screen.getByText('1 of 34')).toBeTruthy();
    expect(screen.queryByText('2 of 34')).toBeNull();
    expect(screen.getByRole('progressbar', { name: 'Labelled' }).getAttribute('aria-valuenow')).toBe('1');

    await user.keyboard('{Enter}');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(await screen.findByText('2 of 34')).toBeTruthy();
  });

  it('says when the rubric does not exist', async () => {
    // Whether next refuses the name, as the server does, or answers no item, the missing rubric is what the page says.
    const none: FixtureRoute = { method: 'POST', path: NEXT, reply: () => ({ body: { item: null } satisfies NextAnswer }) };
    for (const routes of [labelRoutes(), [none, ...labelRoutes()]]) {
      renderWithApp({ routes, hash: '#/labels/nope' });
      expect(await screen.findByText('No rubric named nope')).toBeTruthy();
      expect(screen.getByRole('link', { name: 'All label queues' }).getAttribute('href')).toBe('#/labels');
      expect(screen.queryByText(/Nothing left to label/)).toBeNull();
      expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
      expect(screen.queryByText('Judge agrees with you')).toBeNull();
      cleanup();
    }
  });

  it('loads the next item with Enter after submit', async () => {
    const { user, calls } = await open();
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    await screen.findByText('Judge: yes');

    // S after submit does nothing.
    await user.keyboard('s');
    expect(calls.some((c) => c.path.endsWith('/skip'))).toBe(false);

    await user.keyboard('{Enter}');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(posts(calls, NEXT)).toHaveLength(2);
    expect(await screen.findByText('2 of 34')).toBeTruthy();
    expect(screen.getByText('33 left')).toBeTruthy();
    expect(screen.getByText("The judge's panel split")).toBeTruthy();
    expect(screen.queryByText(/Judge:/)).toBeNull();
    expect(pressed(group('helpful'), 'yes')).toBe(false);
    expect(choice(group('helpful'), 'yes').disabled).toBe(false);
  });

  it('counts disagreements in the session', async () => {
    const { user } = await open();
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    await screen.findByText('Judge: yes');
    await user.keyboard('{Enter}');
    await screen.findByText(SECOND);

    await user.keyboard('1');
    await user.keyboard('{Enter}');
    const judge = await within(group('helpful')).findByText('Judge: no');
    expect(judge.classList.contains('fail')).toBe(true);
    expect(pill().textContent).toBe('50%');
    expect(pill().getAttribute('title')).toBe('1 of 2 marks so far');
  });

  it('skips with S', async () => {
    const { user, calls } = await open();
    await user.keyboard('s');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(posts(calls, '/admin/v1/eval/labels/li-1/skip')).toHaveLength(1);
    expect(posts(calls, '/admin/v1/eval/labels/li-1/skip')[0].body).toBeUndefined();
    expect(submits(calls)).toHaveLength(0);
    expect(await screen.findByText('1 of 33')).toBeTruthy();

    // Capital S skips too; the Skip button does the same.
    await user.keyboard('S');
    expect(await screen.findByText('Nothing left to label in helpful.')).toBeTruthy();
    expect(posts(calls, '/admin/v1/eval/labels/li-2/skip')).toHaveLength(1);
    expect(submits(calls)).toHaveLength(0);
  });

  it('skips and submits from the buttons', async () => {
    const { user, calls } = await open();
    await user.click(screen.getByRole('button', { name: /Skip/ }));
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(posts(calls, '/admin/v1/eval/labels/li-1/skip')).toHaveLength(1);

    await user.click(choice(group('helpful'), 'no'));
    expect(pressed(group('helpful'), 'no')).toBe(true);
    await user.click(screen.getByRole('button', { name: /Next/ }));
    expect(await screen.findByText('Judge: no')).toBeTruthy();
    expect(body(posts(calls, '/admin/v1/eval/labels/li-2/submit')[0])).toEqual({ choices: { helpful: 'no' } });
    await user.click(screen.getByRole('button', { name: /Next/ }));
    expect(await screen.findByText('Nothing left to label in helpful.')).toBeTruthy();
  });

  it('ignores keys with a modifier', async () => {
    const { user, calls } = await open();
    await user.keyboard('{Control>}1{/Control}');
    await user.keyboard('{Alt>}1{/Alt}');
    await user.keyboard('{Meta>}1{/Meta}');
    expect(pressed(group('helpful'), 'yes')).toBe(false);
    await user.keyboard('{Control>}s{/Control}');
    expect(calls.some((c) => c.path.endsWith('/skip'))).toBe(false);
  });

  it('leaves Enter to a focused link outside the session', async () => {
    const { user, calls } = await open();
    await user.keyboard('1');
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    within(nav).getByRole('link', { name: 'Calls' }).focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(window.location.hash).toBe('#/calls'));
    expect(submits(calls)).toHaveLength(0);
  });

  it('leaves Enter to a focused button in the session that is not a choice or a code', async () => {
    const { user, calls } = await open();
    await user.keyboard('1');
    screen.getByRole('button', { name: /Skip/ }).focus();
    await user.keyboard('{Enter}');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(posts(calls, '/admin/v1/eval/labels/li-1/skip')).toHaveLength(1);
    expect(submits(calls)).toHaveLength(0);

    // After a click on a choice, Enter still submits.
    await user.click(choice(group('helpful'), 'no'));
    await user.keyboard('{Enter}');
    expect(await screen.findByText('Judge: no')).toBeTruthy();
  });

  it('ignores keys typed in a field', async () => {
    const { user, calls } = await open();
    const field = document.body.appendChild(document.createElement('input'));
    field.focus();
    await user.keyboard('1s{Enter}');
    field.remove();
    expect(pressed(group('helpful'), 'yes')).toBe(false);
    expect(posts(calls, NEXT)).toHaveLength(1);
    expect(calls.some((c) => c.path.endsWith('/skip') || c.path.endsWith('/submit'))).toBe(false);
  });

  it('folds a long system prompt, and folds it again on the next item', async () => {
    const { user } = await open();
    const folded = () => document.querySelector('.lb-sys .lb-text')!.classList.contains('lb-fold');
    expect(folded()).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Show all' }));
    expect(folded()).toBe(false);
    expect(screen.getByRole('button', { name: 'Show less' })).toBeTruthy();

    await user.keyboard('s');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(folded()).toBe(true);
    expect(screen.getByRole('button', { name: 'Show all' })).toBeTruthy();
  });

  it('shows no answer on every line when the judge gave none', async () => {
    const none: FixtureRoute = { method: 'POST', path: '/admin/v1/eval/labels/lt-1/submit', reply: () => ({ body: { judge: null } }) };
    const { user } = await open('tone', [none, ...labelRoutes()]);
    await user.keyboard('31{Enter}');
    expect(await within(group('warmth')).findByText('Judge: no answer')).toBeTruthy();
    expect(within(group('clarity')).getByText('Judge: no answer')).toBeTruthy();
    expect(pill().textContent).toBe('-');
  });

  it('reads a criterion named like an object property as one the judge did not answer', async () => {
    const spec = { criteria: [{ name: 'constructor', question: 'Is it put together well?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }] };
    const item: Item = { ...labelItems.helpful[0], id: 'lp-1', rubric: 'proto' };
    const { user } = await renderSettled({
      routes: [
        { method: 'GET', path: '/admin/v1/objects/rubric/proto', reply: () => ({ body: { ...rubricObjects.helpful, name: 'proto', spec } }) },
        { method: 'POST', path: NEXT, reply: () => ({ body: { item } satisfies NextAnswer }) },
        { method: 'POST', path: '/admin/v1/eval/labels/lp-1/submit', reply: () => ({ body: { judge: { judge: 'proto-judge', version: 1, choices: {} } } }) },
        ...labelRoutes(),
      ],
      hash: '#/labels/proto',
    });
    await user.keyboard('1{Enter}');
    expect(await within(group('constructor')).findByText('Judge: no answer')).toBeTruthy();
    expect(pill().textContent).toBe('-');
  });

  it('moves through criteria and lets a click change a mark', async () => {
    const { user, calls } = await open('tone');
    expect(group('warmth').classList.contains('lb-current')).toBe(true);
    expect(group('clarity').classList.contains('lb-current')).toBe(false);

    await user.keyboard('3');
    expect(pressed(group('warmth'), 'warm')).toBe(true);
    expect(group('clarity').classList.contains('lb-current')).toBe(true);
    expect(group('warmth').classList.contains('lb-current')).toBe(false);

    await user.keyboard('2');
    expect(pressed(group('clarity'), 'unclear')).toBe(true);

    await user.click(choice(group('warmth'), 'cold'));
    expect(pressed(group('warmth'), 'cold')).toBe(true);
    expect(pressed(group('warmth'), 'warm')).toBe(false);

    await user.keyboard('{Enter}');
    expect(await within(group('warmth')).findByText('Judge: warm')).toBeTruthy();
    expect(body(posts(calls, '/admin/v1/eval/labels/lt-1/submit')[0])).toEqual({ choices: { warmth: 'cold', clarity: 'unclear' } });
    expect(within(group('warmth')).getByText('Judge: warm').classList.contains('fail')).toBe(true);
    expect(within(group('clarity')).getByText('Judge: no answer')).toBeTruthy();
    expect(pill().textContent).toBe('0%');
    expect(pill().getAttribute('title')).toBe('0 of 1 marks so far');
  });

  it('sends the codes', async () => {
    const { user, calls } = await open();
    const code = within(group('Codes')).getByRole('button', { name: 'invented_fact' });
    expect(code.getAttribute('title')).toBe('States something the input does not support');
    await user.click(code);
    expect(code.getAttribute('aria-pressed')).toBe('true');
    await user.keyboard('2');
    await user.keyboard('{Enter}');
    await screen.findByText('Judge: yes');
    expect(body(posts(calls, '/admin/v1/eval/labels/li-1/submit')[0])).toEqual({ choices: { helpful: 'no' }, codes: ['invented_fact'] });
  });

  it('says when nothing is left', async () => {
    const { user, calls } = await open();
    for (const out of ['Judge: yes', 'Judge: no']) {
      await user.keyboard('1');
      await user.keyboard('{Enter}');
      await screen.findByText(out);
      await user.keyboard('{Enter}');
    }
    expect(await screen.findByText('Nothing left to label in helpful.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Back to Labels' }).getAttribute('href')).toBe('#/labels');
    expect(posts(calls, NEXT)).toHaveLength(3);
    await user.keyboard('{Enter}');
    expect(posts(calls, NEXT)).toHaveLength(3);
  });

  it('explains the people-only rule', async () => {
    renderWithApp({ routes: [refuse('POST', NEXT, 403, 'forbidden'), ...labelRoutes()], hash: '#/labels/helpful' });
    expect(await screen.findByText('Only people label.')).toBeTruthy();
    expect(screen.getByText('Sign in as a person with change rights. On a server with no sign-in, use an admin key.')).toBeTruthy();
    expect(screen.queryByRole('group', { name: 'helpful' })).toBeNull();
  });

  it('recovers from a lost lock', async () => {
    const routes = [
      refuse('POST', '/admin/v1/eval/labels/li-1/submit', 409, 'conflict'),
      refuse('POST', '/admin/v1/eval/labels/li-2/skip', 404, 'not_found'),
      ...labelRoutes(),
    ];
    const { user, calls } = await open('helpful', routes);
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    expect(await screen.findByText("This item's lock ran out.")).toBeTruthy();
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(posts(calls, NEXT)).toHaveLength(2);
    expect(screen.queryByText(/Judge:/)).toBeNull();
    expect(pill().textContent).toBe('-');

    await user.keyboard('s');
    expect(await screen.findByText('Nothing left to label in helpful.')).toBeTruthy();
    expect(screen.getByText("This item's lock ran out.")).toBeTruthy();
  });

  it('shows any other error with a retry', async () => {
    const routes = labelRoutes();
    const next = routes.find((r) => r.path === NEXT)!;
    let failed = false;
    const flaky: FixtureRoute = {
      method: 'POST',
      path: NEXT,
      reply: (req, m) => {
        if (failed) return next.reply(req, m);
        failed = true;
        return { status: 500, body: { error: { code: 'internal', message: 'the queue did not answer' } } };
      },
    };
    const { user } = renderWithApp({ routes: [flaky, ...routes], hash: '#/labels/helpful' });
    expect(await screen.findByText('the queue did not answer')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText(FIRST)).toBeTruthy();
  });

  it('retries a failed submit with the marks on screen', async () => {
    const routes = labelRoutes();
    const submit = routes.find((r) => String(r.path).includes('submit'))!;
    let failed = false;
    const flaky: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/eval/labels/li-1/submit',
      reply: (req) => {
        if (failed) return submit.reply(req, req.path.match(submit.path as RegExp));
        failed = true;
        return { status: 500, body: { error: { code: 'internal', message: 'the label did not save' } } };
      },
    };
    const { user, calls } = await open('helpful', [flaky, ...routes]);
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    expect(await screen.findByText('the label did not save')).toBeTruthy();
    expect(screen.queryByText(/Judge:/)).toBeNull();

    await user.keyboard('2');
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Judge: yes')).toBeTruthy();
    const sent = posts(calls, '/admin/v1/eval/labels/li-1/submit');
    expect(sent).toHaveLength(2);
    expect(body(sent[1])).toEqual({ choices: { helpful: 'no' } });
    expect(within(group('helpful')).getByText('Judge: yes').classList.contains('fail')).toBe(true);
  });

  it('lists the queues', async () => {
    renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    const helpful = await screen.findByRole('link', { name: 'helpful' });
    expect(helpful.getAttribute('href')).toBe('#/labels/helpful');
    expect(within(helpful.closest('li')!).getByText('34 to label')).toBeTruthy();
    expect(within(helpful.closest('li')!).getByText('0 done')).toBeTruthy();
    const tone = screen.getByRole('link', { name: 'tone' });
    expect(tone.getAttribute('href')).toBe('#/labels/tone');
    expect(within(tone.closest('li')!).getByText('18 to label')).toBeTruthy();
    expect(window.location.hash).toBe('#/labels');
    expect(screen.getByRole('heading', { name: 'Evals' })).toBeTruthy();
    expect(within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: 'Labels' }).getAttribute('aria-current')).toBe('page');
  });

  it('says under each queue how many more held-out labels each judge of its rubric needs', async () => {
    renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    const tone = await screen.findByRole('link', { name: 'tone' });
    expect(tone.closest('li')!.querySelector('.lb-needs')!.textContent).toBe('Judge tone needs 18 more held-out labels.');
    const helpful = screen.getByRole('link', { name: 'helpful' });
    expect(helpful.closest('li')!.querySelector('.lb-needs')!.textContent).toBe('Judge helpful needs 11 more held-out labels.');
  });

  it("says a judge's need above the item, one label in the singular", async () => {
    await open('helpful', [queueList([{ rubric: 'helpful', pending: 34, judges: [{ judge: 'helpful', to_go: 1 }] }]), ...labelRoutes()]);
    expect(document.querySelector('.lb-needs')!.textContent).toBe('Judge helpful needs 1 more held-out label.');
  });

  it("says a judge's need under the done queue's message too", async () => {
    const { user } = await open();
    await user.keyboard('s');
    await screen.findByText(SECOND);
    await user.keyboard('s');
    const done = (await screen.findByText('Nothing left to label in helpful.')).closest('.empty') as HTMLElement;
    expect(done.querySelector('.lb-needs')!.textContent).toBe('Judge helpful needs 11 more held-out labels.');
  });

  it('names no judge when none needs labels', async () => {
    await open('helpful', [queueList([{ rubric: 'helpful', pending: 34 }]), ...labelRoutes()]);
    expect(document.querySelector('.lb-needs')).toBeNull();
  });

  it('lists the queues: opens the only queue with items to label', async () => {
    renderWithApp({ routes: [queueList([{ rubric: 'helpful', pending: 34 }, { rubric: 'tone', done: 3 }]), ...labelRoutes()], hash: '#/labels' });
    await waitFor(() => expect(window.location.hash).toBe('#/labels/helpful'));
    expect(await screen.findByText(FIRST)).toBeTruthy();
  });

  it('lists the queues: says when nothing is left to label anywhere', async () => {
    renderWithApp({ routes: [queueList([{ rubric: 'helpful', done: 34 }, { rubric: 'tone', done: 3 }]), ...labelRoutes()], hash: '#/labels' });
    expect(await screen.findByText('Nothing to label')).toBeTruthy();
    const empty = screen.getByText('Nothing to label').closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('Outputs reach a queue from an eval run: tick its cases, then Ask people to label. A trace can be sent too, with Send to labels.');
    expect(within(empty).getByRole('link', { name: 'eval run' }).getAttribute('href')).toBe('#/evals');
    expect(empty.textContent).not.toContain('bobr label');
    expect(window.location.hash).toBe('#/labels');
  });

  it('lights Evals in the sidebar', async () => {
    for (const hash of ['#/labels', '#/labels/helpful']) {
      renderWithApp({ routes: labelRoutes(), hash });
      const nav = await screen.findByRole('navigation', { name: 'Sections' });
      expect(within(nav).getByRole('link', { name: 'Evals' }).getAttribute('aria-current')).toBe('page');
      cleanup();
    }
  });
});

describe('labels: trace tasks', () => {
  it('a trace task shows the transcript', async () => {
    const trace: NonNullable<Item['trace']> = {
      trace_id: '0af7651916cd43dd8448eb211c80319c', input: 'Where is order 1234?', output: 'Order 1234 ships today.', duration_ms: 2000, cost_usd: 0.5,
      steps: [
        { span_id: '00f067aa0ba90202', depth: 1, type: 'tool', name: 'execute_tool lookup_order', status: 'ok', latency_ms: 300, cost_usd: 0 },
        { span_id: '00f067aa0ba90204', depth: 1, type: 'tool', name: 'execute_tool refund', status: 'error', error_type: 'PermissionDenied', latency_ms: 500, cost_usd: 0 },
      ],
    };
    const item: Item = {
      ...labelItems.helpful[0], id: 'li-t', call_id: undefined, operation: undefined, variant: undefined, model: undefined,
      input: { messages: [{ role: 'user', content: [{ type: 'text', text: trace.input }] }] }, output: trace.output, trace,
    };
    let served = false;
    const routes: FixtureRoute[] = [
      {
        method: 'POST', path: NEXT,
        reply: () => {
          const first = !served;
          served = true;
          return { body: { item: first ? item : null } satisfies NextAnswer };
        },
      },
      {
        method: 'POST', path: '/admin/v1/eval/labels/li-t/submit',
        reply: () => ({ body: { judge: { judge: 'helpful-judge', version: 1, choices: { helpful: 'no' } } } }),
      },
      ...labelRoutes(),
    ];
    const { user, calls } = await open('helpful', routes);
    const steps = within(screen.getByRole('list', { name: 'Steps' })).getAllByRole('listitem');
    expect(steps.map((r) => r.querySelector('.tr-name')?.textContent)).toEqual(['execute_tool lookup_order', 'execute_tool refund']);
    expect(within(steps[1]).getByText('PermissionDenied')).toBeTruthy();
    // The transcript takes the Input card's place; the Output card stays.
    expect(document.querySelector('.lb-in .card-h')?.textContent).toBe('Run');
    expect(screen.getByText('Where is order 1234?', { selector: '.tr pre' })).toBeTruthy();
    expect(screen.getByText('Order 1234 ships today.', { selector: '.lb-output' })).toBeTruthy();
    expect(screen.queryByText(/Judge:/)).toBeNull();

    await user.keyboard('1');
    expect(pressed(group('helpful'), 'yes')).toBe(true);
    await user.keyboard('{Enter}');
    expect(await within(group('helpful')).findByText('Judge: no')).toBeTruthy();
    expect(body(posts(calls, '/admin/v1/eval/labels/li-t/submit')[0])).toEqual({ choices: { helpful: 'yes' } });
  });
});
