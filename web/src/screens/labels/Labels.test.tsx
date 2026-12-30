// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderSettled, renderWithApp } from '../../test/render';
import { overviews } from '../judges/fixtures.overview';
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

    expect(await screen.findByText('35 of 68')).toBeTruthy();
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
    expect(pill().textContent).toBe('–');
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
    expect(judge.getAttribute('data-tone')).toBe('ok');
    expect(posts(calls, '/admin/v1/eval/labels/li-1/submit')).toHaveLength(1);
    expect(body(posts(calls, '/admin/v1/eval/labels/li-1/submit')[0])).toEqual({ choices: { helpful: 'yes' } });
    expect(pill().textContent).toBe('100%');
    expect(pill().getAttribute('title')).toBe('1 of 1 marks so far');
    // The marks are locked once they are in.
    expect(choice(group('helpful'), 'no').disabled).toBe(true);
    await user.keyboard('2');
    expect(pressed(group('helpful'), 'yes')).toBe(true);
  });

  // Where an answer came from is said with the kit's entity links, as on every page: the operation and the model
  // open their pages; a variant is an id and stays mono.
  it('names the operation and the model an answer came from as links to their pages', async () => {
    await open();
    const meta = document.querySelector('.lb-meta') as HTMLElement;
    const op = within(meta).getByRole('link', { name: 'support.reply' });
    expect([op.getAttribute('href'), op.className]).toEqual(['#/operations/support.reply', 'ent']);
    expect(within(meta).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect([...meta.querySelectorAll('span.mono')].map((n) => n.textContent)).toEqual(['default']);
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
    expect(screen.getByText('35 of 68')).toBeTruthy();
    await user.keyboard('1');
    await user.keyboard('{Enter}');
    await screen.findByText('Judge: yes');
    // The counts read again after the submit count the item done: the bar moves, the number stays.
    expect(await screen.findByText('33 left')).toBeTruthy();
    expect(calls.filter((c) => c.method === 'GET' && c.path === LIST).length).toBeGreaterThan(1);
    expect(screen.getByText('35 of 68')).toBeTruthy();
    expect(screen.queryByText('36 of 68')).toBeNull();
    expect(screen.getByRole('progressbar', { name: 'Labelled' }).getAttribute('aria-valuenow')).toBe('35');

    await user.keyboard('{Enter}');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(await screen.findByText('36 of 68')).toBeTruthy();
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
    expect(await screen.findByText('36 of 68')).toBeTruthy();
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
    expect(judge.getAttribute('data-tone')).toBe('fail');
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
    expect(await screen.findByText('35 of 67')).toBeTruthy();

    // Capital S skips too; the Skip button does the same.
    await user.keyboard('S');
    expect(await screen.findByText('Nothing left to label in helpful')).toBeTruthy();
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
    expect(await screen.findByText('Nothing left to label in helpful')).toBeTruthy();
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
    // The system prompt is the message card the trace page draws, folded to one line.
    const system = () => screen.getByRole('article', { name: 'System message' });
    const folded = () => system().classList.contains('one');
    expect(folded()).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Show the whole System message' }));
    expect(folded()).toBe(false);
    expect(screen.getByRole('button', { name: 'Show less of the System message' })).toBeTruthy();

    await user.keyboard('s');
    expect(await screen.findByText(SECOND)).toBeTruthy();
    expect(folded()).toBe(true);
    expect(screen.getByRole('button', { name: 'Show the whole System message' })).toBeTruthy();
  });

  it('draws the input and the output as the message cards a trace page uses', async () => {
    await open();
    const input = document.querySelector('.lb-in') as HTMLElement;
    expect(within(input).getAllByRole('article').map((a) => a.getAttribute('aria-label'))).toEqual(['System message', 'User message']);
    expect(within(within(input).getByRole('article', { name: 'User message' })).getByText('Where is my order 4417? I placed it last Monday.')).toBeTruthy();
    const output = within(document.querySelector('.lb-out') as HTMLElement).getByRole('article', { name: 'Assistant message' });
    expect(within(output).getByText(FIRST)).toBeTruthy();
    expect(output.classList.contains('msg')).toBe(true);
    // No hand-written turn blocks are left beside them.
    expect(document.querySelector('.lb-turn, .lb-role, .lb-text')).toBeNull();
  });

  it('shows no answer on every line when the judge gave none', async () => {
    const none: FixtureRoute = { method: 'POST', path: '/admin/v1/eval/labels/lt-1/submit', reply: () => ({ body: { judge: null } }) };
    const { user } = await open('tone', [none, ...labelRoutes()]);
    await user.keyboard('31{Enter}');
    expect(await within(group('warmth')).findByText('Judge: no answer')).toBeTruthy();
    expect(within(group('clarity')).getByText('Judge: no answer')).toBeTruthy();
    expect(pill().textContent).toBe('–');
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
    expect(pill().textContent).toBe('–');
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
    expect(within(group('warmth')).getByText('Judge: warm').getAttribute('data-tone')).toBe('fail');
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
    expect(await screen.findByText('Nothing left to label in helpful')).toBeTruthy();
    // The way back is the empty state's button, as on every other list, not a link in a sentence.
    const back = screen.getByRole('link', { name: 'All label queues' });
    expect(back.getAttribute('href')).toBe('#/labels');
    expect(back.classList.contains('btn')).toBe(true);
    expect(screen.queryByRole('link', { name: 'Back to Labels' })).toBeNull();
    expect(posts(calls, NEXT)).toHaveLength(3);
    await user.keyboard('{Enter}');
    expect(posts(calls, NEXT)).toHaveLength(3);
  });

  it('explains the people-only rule', async () => {
    renderWithApp({ routes: [refuse('POST', NEXT, 403, 'forbidden'), ...labelRoutes()], hash: '#/labels/helpful' });
    expect(await screen.findByText('Only people label')).toBeTruthy();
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
    expect(pill().textContent).toBe('–');

    await user.keyboard('s');
    expect(await screen.findByText('Nothing left to label in helpful')).toBeTruthy();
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
    expect(within(group('helpful')).getByText('Judge: yes').getAttribute('data-tone')).toBe('fail');
  });

  // queueRow is a queue's row in the table, by its rubric's link.
  // A judge of the same name is a link in the row too, so the rubric's is the one in the row's header cell.
  const queueRow = async (rubric: string) => (await within(await screen.findByRole('table', { name: 'Label queues' })).findByRole('rowheader', { name: rubric })).closest('tr') as HTMLElement;
  const cellOf = (r: HTMLElement, label: string) => [...r.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === label)!;

  // The rows gave no way forward: no status, no progress and no action. A row now leads with
  // its status mark, says how many of its answers are labelled, and ends with Label.
  it('lists the queues in a table: the status mark, the rubric, labelled of total, what is left and a Label action', async () => {
    renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    const helpful = await queueRow('helpful');
    const link = within(within(helpful).getByRole('rowheader')).getByRole('link', { name: 'helpful' });
    expect(link.getAttribute('href')).toBe('#/labels/helpful');
    // The name is the table's own title link, and the whole row opens the queue with it.
    expect(link.className).toBe('dtbl-link');
    expect(link.closest('th')!.className).toContain('dtbl-title');
    // The status mark is the first thing in the row: the empty ring while answers wait, named Open.
    const mark = within(helpful).getByRole('img', { name: 'Open' });
    expect(mark.getAttribute('data-tone')).toBe('none');
    expect(helpful.firstElementChild).toBe(mark.closest('td'));
    expect(mark.closest('td')!.className).toContain('dtbl-ic');
    // Progress is plain numbers at the right, labelled of total.
    expect(cellOf(helpful, 'Labelled').querySelector('.dtbl-v')!.textContent).toBe('34 of 68');
    expect(cellOf(helpful, 'Labelled').classList.contains('r')).toBe(true);
    expect(cellOf(helpful, 'To label').querySelector('.dtbl-v')!.textContent).toBe('34');
    expect(cellOf(helpful, 'To label').classList.contains('r')).toBe(true);
    // On a phone the two counts keep their words before them.
    expect(cellOf(helpful, 'To label').classList.contains('dtbl-named')).toBe(true);
    expect(cellOf(helpful, 'Labelled').classList.contains('dtbl-named')).toBe(true);
    // The row's action starts labelling its queue; it is an outline button, the page's filled one is the header's.
    const label = within(helpful).getByRole('link', { name: 'Label helpful' });
    expect([label.textContent, label.getAttribute('href'), label.className]).toEqual(['Label', '#/labels/helpful', 'btn out sm']);
    const tone = await queueRow('tone');
    expect(within(within(tone).getByRole('rowheader')).getByRole('link', { name: 'tone' }).getAttribute('href')).toBe('#/labels/tone');
    expect(cellOf(tone, 'To label').querySelector('.dtbl-v')!.textContent).toBe('18');
    expect(within(tone).getByRole('link', { name: 'Label tone' }).getAttribute('href')).toBe('#/labels/tone');
    expect(screen.getByRole('table', { name: 'Label queues' }).closest('.card')).toBeNull();
    // One name for the thing the page lists: label queues, in the search, the table and the count.
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('2 label queues');
    expect(screen.getByRole('textbox', { name: 'Search label queues' })).toBeTruthy();
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Status', 'Rubric', 'Labelled', 'To label', 'Judge', 'Actions']);
    expect(window.location.hash).toBe('#/labels');
    expect(screen.getByRole('heading', { name: 'Evals' })).toBeTruthy();
    // The tab says how many queues there are, as every tab over a list does.
    expect(within(screen.getByRole('navigation', { name: 'Evals' })).getByRole('link', { name: 'Label queues 2' }).getAttribute('aria-current')).toBe('page');
  });

  it("counts as labelled in a demo queue the answers its judge's page says people labelled", async () => {
    // The judge's page says "On the 34 answers people labelled" from its overview's labels_now: the queue of its
    // rubric holds the same answers as done, so the two pages never contradict each other.
    const list = labelRoutes().find((r) => r.method === 'GET' && r.path === LIST)!;
    const { queues } = (await list.reply({} as ApiRequest, null)).body as { queues: Queue[] };
    expect(queues.map((q) => [q.rubric, q.done])).toEqual([['helpful', overviews.helpful.trust.labels_now], ['tone', overviews.tone.trust.labels_now]]);
    renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    expect(cellOf(await queueRow('helpful'), 'Labelled').querySelector('.dtbl-v')!.textContent).toBe('34 of 68');
    expect(cellOf(await queueRow('tone'), 'Labelled').querySelector('.dtbl-v')!.textContent).toBe('22 of 40');
  });

  it('says in each row how many more held-out labels each judge of its rubric needs, the judge a link to its page', async () => {
    renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    const tone = await queueRow('tone');
    expect(cellOf(tone, 'Judge').querySelector('.dtbl-v')!.textContent).toBe('tone needs 18 more held-out labels');
    const helpful = cellOf(await queueRow('helpful'), 'Judge');
    expect(helpful.querySelector('.dtbl-v')!.textContent).toBe('helpful needs 11 more held-out labels');
    // The judge is the kit's tag of a judge, as the suites list names one; the queue's rubric has the same name.
    const judge = within(helpful).getByRole('link', { name: 'helpful' });
    expect([judge.getAttribute('href'), judge.className]).toEqual(['#/judges/helpful', 'chip ol']);
    expect(helpful.querySelector('.mono')).toBeNull();
  });

  it('shows a queue with nothing left as done: the green check, every answer labelled and no Label action', async () => {
    renderWithApp({ routes: [queueList([{ rubric: 'helpful', pending: 4 }, { rubric: 'tone', pending: 2 }, { rubric: 'old', done: 9 }]), ...labelRoutes()], hash: '#/labels' });
    const old = await queueRow('old');
    expect(cellOf(old, 'To label').querySelector('.dtbl-v')!.textContent).toBe('0');
    expect(cellOf(old, 'Labelled').querySelector('.dtbl-v')!.textContent).toBe('9 of 9');
    expect(within(old).getByRole('img', { name: 'Done' }).getAttribute('data-tone')).toBe('ok');
    expect(within(old).queryByRole('link', { name: 'Label old' })).toBeNull();
    // No judge needs labels there: the cell is the table's dash.
    expect(cellOf(old, 'Judge').querySelector('.dtbl-v')!.textContent).toBe('–');
  });

  it('has one toolbar, searches the queues and filters them by what is left', async () => {
    const { user } = renderWithApp({ routes: [queueList([{ rubric: 'helpful', pending: 4 }, { rubric: 'tone', pending: 2 }, { rubric: 'old', done: 9 }]), ...labelRoutes()], hash: '#/labels' });
    await queueRow('old');
    const bar = screen.getByRole('toolbar', { name: 'Label queues' });
    expect(within(bar).getByRole('button', { name: 'Add filter' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Columns' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    const names = () => [...document.querySelectorAll('tbody th.dtbl-title a.dtbl-link')].map((a) => a.textContent);
    await user.type(within(bar).getByLabelText('Search label queues'), 'ton');
    await waitFor(() => expect(names()).toEqual(['tone']));
    await user.clear(within(bar).getByLabelText('Search label queues'));
    await user.type(within(bar).getByLabelText('Search label queues'), 'pending:>0{Enter}');
    await waitFor(() => expect(names()).toEqual(['helpful', 'tone']));
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('2 of 3 label queues');
    await user.clear(within(bar).getByLabelText('Search label queues'));
    await user.type(within(bar).getByLabelText('Search label queues'), 'nothing-like-it');
    expect(await screen.findByText('No label queues match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(names()).toEqual(['helpful', 'tone', 'old']));
  });

  it('hides a column from the columns menu and keeps it hidden', async () => {
    const { user } = renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    await queueRow('helpful');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Labelled' }));
    expect(screen.queryByRole('columnheader', { name: 'Labelled' })).toBeNull();
    expect(JSON.parse(localStorage.getItem('bobr-cols:labels') ?? '[]')).toEqual(['done']);
  });

  // The page's one filled button is the next thing to do. While a queue has answers that is labelling them, and
  // New rubric stands before it as an outline button; with nothing to label New rubric is the filled one.
  it('makes Start labelling the one filled button while a queue has answers, after an outline New rubric', async () => {
    const { user } = renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
    await queueRow('helpful');
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Start labelling']);
    const acts = [...document.querySelectorAll<HTMLElement>('.acts .btn')];
    expect(acts.map((b) => [b.textContent, b.classList.contains('pri')])).toEqual([['New rubric', false], ['Start labelling', true]]);
    // It opens the first queue with answers to label, and is the small button every list's header has.
    const start = screen.getByRole('link', { name: 'Start labelling' });
    expect(start.getAttribute('href')).toBe('#/labels/helpful');
    expect(start.classList.contains('sm')).toBe(true);
    expect(screen.getByRole('button', { name: 'New rubric' }).classList.contains('sm')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'New rubric' }));
    expect(await screen.findByRole('dialog', { name: /^New rubric/ })).toBeTruthy();
  });

  it("on a phone, keeps New rubric in the header's More and out of the new rubric's own More when the screen turns", async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    // jsdom lays nothing out and has no ResizeObserver: here the actions share the title's line only once the bar
    // folded its plain button, and turned() tells every watcher that its box changed.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.matches('.hdr-bar > .title')) return new DOMRect(44, 10, 90, 24);
      if (this.matches('.hdr-bar > .acts')) return new DOMRect(150, this.parentElement!.hasAttribute('data-acts') ? 6 : 42, 200, 32);
      return new DOMRect(0, 0, 0, 0);
    });
    const watchers: ResizeObserverCallback[] = [];
    vi.stubGlobal('ResizeObserver', class {
      constructor(cb: ResizeObserverCallback) {
        watchers.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    });
    const turned = () => act(() => watchers.forEach((cb) => cb([], {} as ResizeObserver)));
    try {
      const { user } = renderWithApp({ routes: labelRoutes(), hash: '#/labels' });
      await screen.findByRole('link', { name: 'Start labelling' });
      const bar = document.querySelector<HTMLElement>('header.hdr .hdr-bar')!;
      await waitFor(() => expect(bar.getAttribute('data-acts')).toBe('more'));
      const own = () => bar.querySelector<HTMLElement>(':scope > .acts > .hdr-more');
      const labels = (menu: HTMLElement) => within(menu).getAllByRole('menuitem').map((r) => r.querySelector('.more-t > span')!.textContent);
      await user.click(within(own()!).getByRole('button', { name: 'More' }));
      expect(labels(own()!)).toEqual(['New rubric']);
      await user.click(within(own()!).getByRole('menuitem', { name: 'New rubric' }));
      const sheet = await screen.findByRole('dialog', { name: /^New rubric/ });
      turned();
      await user.click(within(sheet).getByRole('button', { name: 'More' }));
      expect(labels(sheet)).toEqual(['Copy as JSON']);
      expect(bar.getAttribute('data-acts')).toBe('more');
      expect(own()).toBeTruthy();
      expect(screen.getAllByRole('dialog', { name: /^New rubric/ })).toEqual([sheet]);
    } finally {
      vi.unstubAllGlobals();
      vi.restoreAllMocks();
    }
  });

  it('keeps New rubric on the list: a labeling session has no filled button in its header', async () => {
    await open();
    expect(screen.queryByRole('button', { name: 'New rubric' })).toBeNull();
    expect(document.querySelector('.page-h .btn.pri, .sec-h .btn.pri')).toBeNull();
  });

  it('marks the picked choice as a selection, whatever its score', async () => {
    const { user } = await open();
    for (const key of ['1', '2']) {
      await user.keyboard(key);
      const picked = [...group('helpful').querySelectorAll('.lb-choice')].filter((b) => b.getAttribute('aria-pressed') === 'true');
      expect(picked.map((b) => b.className)).toEqual(['lb-choice on']);
    }
    // No choice is drawn green or red: a pick is not a verdict.
    expect(document.querySelector('.lb-good, .lb-bad, .lb-mid')).toBeNull();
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
    const done = (await screen.findByText('Nothing left to label in helpful')).closest('.empty') as HTMLElement;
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

  it('lists the queues: says when nothing is left to label anywhere, with the way to eval runs', async () => {
    renderWithApp({ routes: [queueList([{ rubric: 'helpful', done: 34 }, { rubric: 'tone', done: 3 }]), ...labelRoutes()], hash: '#/labels' });
    const empty = (await screen.findByText('Nothing to label')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(empty.textContent).toContain('Answers reach a queue from an eval run: tick its cases, then Ask people to label, or send a trace with Send to labels.');
    const go = within(empty).getByRole('link', { name: 'Open eval runs' });
    expect(go.getAttribute('href')).toBe('#/evals');
    expect(go.className).toBe('btn out');
    // The queues say rubrics exist: the way on is the eval runs, and New rubric stays the header's filled button.
    expect(within(empty).queryByRole('button', { name: 'New rubric' })).toBeNull();
    expect(within(empty).getAllByRole('link')).toHaveLength(1);
    expect([...document.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['New rubric']);
    expect(document.querySelector('.btn.pri')!.closest('.empty')).toBeNull();
    expect(empty.textContent).not.toContain('bobr label');
    expect(screen.queryByRole('table', { name: 'Label queues' })).toBeNull();
    expect(screen.queryByRole('toolbar', { name: 'Label queues' })).toBeNull();
    expect(window.location.hash).toBe('#/labels');
  });

  it('with no queue at all, puts New rubric in the empty list and not in the header', async () => {
    renderWithApp({ routes: [queueList([]), ...labelRoutes()], hash: '#/labels' });
    const empty = (await screen.findByText('No label queues yet')).closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('A rubric says what people and judges mark, and its queue shows here once answers are sent to it to label.');
    expect(within(empty).getByRole('button', { name: 'New rubric' }).className).toContain('pri');
    expect(within(empty).getByRole('button', { name: 'New rubric' }).classList.contains('sm')).toBe(false);
    expect(screen.getAllByRole('button', { name: 'New rubric' })).toHaveLength(1);
    // An empty list says nothing about rubrics, so the one action is New rubric, with no link to the eval runs.
    expect(within(empty).queryByRole('link', { name: 'Open eval runs' })).toBeNull();
    expect(screen.queryByRole('toolbar', { name: 'Label queues' })).toBeNull();
  });

  it('tells a reader who may create a rubric', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    renderWithApp({ routes: [reader, queueList([]), ...labelRoutes()], hash: '#/labels' });
    const empty = (await screen.findByText('No label queues yet')).closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('A person with the change role creates a rubric here.');
    expect(screen.queryByRole('button', { name: 'New rubric' })).toBeNull();
  });

  it('says a failed read of the queues, with a retry', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET', path: LIST,
      reply: (req, m) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } } : labelRoutes().find((r) => r.method === 'GET' && r.path === LIST)!.reply(req, m)),
    };
    const { user } = renderWithApp({ routes: [flaky, ...labelRoutes()], hash: '#/labels' });
    expect(await screen.findByText('Label queues did not load')).toBeTruthy();
    expect(screen.getByText('the store is down')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table', { name: 'Label queues' })).toBeTruthy();
  });

  it('draws the agreement as a neutral chip and the judge\'s answer as a status mark with its words', async () => {
    const { user } = await open();
    expect(pill().className).not.toContain('vi');
    expect(pill().className).not.toContain('pill');
    expect(pill().className).toContain('chip');
    await user.keyboard('1{Enter}');
    const judge = await within(group('helpful')).findByText(/^Judge: /);
    expect(judge.className).toContain('lb-judge');
    expect(['ok', 'fail']).toContain(judge.getAttribute('data-tone'));
  });

  it('gives the states of a queue an icon, and a way back from one only people label', async () => {
    await renderSettled({ routes: [refuse('POST', NEXT, 403, 'forbidden'), ...labelRoutes()], hash: '#/labels/helpful' });
    const empty = (await screen.findByText('Only people label')).closest('.empty') as HTMLElement;
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(within(empty).getByRole('link', { name: 'All label queues' }).getAttribute('href')).toBe('#/labels');
  });

  it('keeps violet for selection only in its stylesheet', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/labels.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const violet = [...css.matchAll(/([^{}]+)\{[^}]*--violet[^}]*\}/g)].map((m) => m[1].trim());
    expect(violet).toEqual(['.lb-row.lb-current', '.lb-choice.on,.lb-code.on']);
    expect(css).toMatch(/\.lb-bar i\{[^}]*background:var\(--text\)/);
    // The Enter key on the filled Next is in the button's own ink, which reads on the fill in both themes: the
    // kit's rule for a key hint in any filled button, which this sheet no longer repeats.
    const kit = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../../styles/kit.css`, 'utf8');
    expect(kit).toMatch(/\.btn\.pri \.kbd\{[^}]*color:inherit\}/);
    expect(css).not.toMatch(/\.pri \.kbd/);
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
    expect(within(document.querySelector('.lb-output') as HTMLElement).getByText('Order 1234 ships today.')).toBeTruthy();
    expect(screen.queryByText(/Judge:/)).toBeNull();

    await user.keyboard('1');
    expect(pressed(group('helpful'), 'yes')).toBe(true);
    await user.keyboard('{Enter}');
    expect(await within(group('helpful')).findByText('Judge: no')).toBeTruthy();
    expect(body(posts(calls, '/admin/v1/eval/labels/li-t/submit')[0])).toEqual({ choices: { helpful: 'yes' } });
  });
});
