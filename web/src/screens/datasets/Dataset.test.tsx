// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { CallRow, CaptureText } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures, SCORED } from '../calls/fixtures';
import { headerProblem } from '../registry/registry';
import type { Case } from './Dataset';
import { fixtures } from './fixtures';

type Role = 'read' | 'change' | 'admin';

// asPerson and asKey answer /admin/v1/me with a signed-in person or an API key of role.
const asPerson = (role: Role): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const asKey = (role: Role): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci', kind: 'key', role } }),
});

const GOLD = '/admin/v1/eval/datasets/support-gold';
const rowOf = (text: string) => screen.getByText(text).closest('tr') as HTMLElement;
const caseRows = () => document.querySelectorAll('table[aria-label="Cases"] tr.dtbl-row');
// cells are a case row's values after its id, as the table draws them: Side, Input, Expected, Output, Call, Changed.
const cells = (id: string) => [...rowOf(id).querySelectorAll('.dtbl-v')].map((v) => v.textContent);
const idButton = (id: string) => within(rowOf(id)).getByRole('button', { name: id });
const detailOf = (id: string) => rowOf(id).nextElementSibling!.querySelector('.ds-detail') as HTMLElement;
const caseReads = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === `${GOLD}/cases`);
const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST');
const answer = (body: unknown, status = 200): FixtureRoute => ({ method: 'POST', path: `${GOLD}/cases`, reply: () => ({ status, body }) });

const TWO = [
  '{"id":"c41","input":{"messages":[{"role":"user","content":[{"type":"text","text":"[q41] Do you ship abroad?"}]}]}}',
  '{"id":"c42","input":{"messages":[{"role":"user","content":[{"type":"text","text":"[q42] Can I pay later?"}]}]}}',
  '',
].join('\n');
const fileOf = (text: string) => new File([text], 'cases.jsonl', { type: 'application/x-ndjson' });

const ask = (text: string): Case['input'] => ({ messages: [{ role: 'user', content: [{ type: 'text', text }] }] });
const NO_TOKENS = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };
// ODD are cases of every shape: a long input with a system prompt and an emoji at the 120th
// character (two UTF-16 units: the cut keeps it whole), a JSON expected answer and a recorded
// output; an input on several lines with nothing else; and two people's labels.
const ODD: Case[] = [
  {
    id: 'x1', split: 'dev', input: { ...ask(`${'a'.repeat(119)}\u{1F600}${'b'.repeat(10)}`), system: [{ type: 'text', text: 's'.repeat(300) }] },
    expected: { best: 'doc-2' },
    recorded: { id: 'r1', vendor_model: 'fake-a/small-1', content: [{ type: 'text', text: 'The best match is doc-2.' }], finish_reason: 'stop', usage: NO_TOKENS },
  },
  { id: 'x2', split: 'dev', input: ask('Hi,\n  where is it?') },
  {
    id: 'x3', split: 'dev', input: ask('Thanks, it came today.'),
    expected: [
      { labeler: 'ana@example.com', choices: { warmth: 'warm', clarity: 'clear' }, at: '2026-11-03T15:00:00Z' },
      { labeler: 'ci', choices: { warmth: 'cold', clarity: 'unclear' }, codes: ['invented_fact'], at: '2026-11-04T15:00:00Z' },
    ],
  },
];

// openAddForm opens the page's sheet to add cases from a file.
async function openAddForm(user: ReturnType<typeof renderWithApp>['user']) {
  await user.click(await screen.findByRole('button', { name: 'Add from a file' }));
  return screen.findByRole('dialog', { name: 'Add cases from a file' });
}

describe('dataset page', () => {
  it('links each dataset to its page', async () => {
    renderWithApp({ routes: fixtures, hash: '#/datasets' });
    const link = await screen.findByRole('link', { name: 'support-gold' });
    expect(link.getAttribute('href')).toBe('#/datasets/support-gold');
  });

  it("shows a dataset's counts and its cases with held-out marked", async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/datasets/support-gold' });
    expect(await screen.findByText('40 cases, 34 dev, 6 held out')).toBeTruthy();
    await screen.findByText('c01');
    expect(caseReads(calls)[0].query.get('include_holdout')).toBe('true');
    expect(within(rowOf('c09')).getByText('held out')).toBeTruthy();
    expect(within(rowOf('c01')).getByText('dev')).toBeTruthy();
    expect(rowOf('c01').textContent).toContain('[q01]');
    expect(within(rowOf('c01')).getByText('Answer 01: point to the help page.')).toBeTruthy();
    expect(caseRows()).toHaveLength(25);
    expect(screen.getByText('25 of 40 cases')).toBeTruthy();
    expect(screen.queryByText(/held-out cases are hidden/)).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(caseRows()).toHaveLength(40));
    expect(screen.getByText('40 cases')).toBeTruthy();
    expect(caseReads(calls).at(-1)!.query.get('cursor')).toBe('c25');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('shows a case on one line: the input cut at 120 characters, the expected answer as text, labels, words or an en dash', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: `${GOLD}/cases`, reply: () => ({ body: { cases: ODD } }) }, ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('x1');
    expect(cells('x1')[1]).toBe(`${'a'.repeat(119)}\u{1F600}...`);
    expect(cells('x1')[2]).toBe('best: doc-2');
    expect(cells('x1')[3]).toBe('recorded');
    expect(cells('x2')[1]).toBe('Hi, where is it?');
    // Labels read as each person's name before the @ and their choices, not as JSON.
    expect(cells('x3')[2]).toBe('ana: warmth = warm, clarity = clear; ci: warmth = cold, clarity = unclear (codes: invented_fact)');
    // A case with no expected answer, no output, no call and no date shows the en dash in each.
    expect(cells('x2').slice(2)).toEqual([NONE, NONE, NONE, NONE]);
  });

  it('gives the input two lines on a phone before it cuts it, and one on a wide screen, the whole of it in its tooltip', async () => {
    renderWithApp({ routes: [{ method: 'GET', path: `${GOLD}/cases`, reply: () => ({ body: { cases: ODD } }) }, ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('x1');
    // The cell is the page's own part, so its sheet says where it is cut: the table would cut a text to one line.
    const input = rowOf('x2').querySelector('.ds-ask') as HTMLElement;
    expect([input.textContent, input.getAttribute('title')]).toEqual(['Hi, where is it?', 'Hi, where is it?']);
    expect(input.parentElement!.className).toBe('dtbl-v dtbl-held');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/datasets.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(css.slice(0, css.indexOf('@media (max-width:767px)'))).toMatch(/\.ds \.ds-ask\{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap\}/);
    expect(phone).toMatch(/\.ds \.ds-ask\{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;white-space:normal;overflow-wrap:anywhere\}/);
  });

  it("shows a labels dataset's labels as text", async () => {
    renderWithApp({ routes: fixtures, hash: '#/datasets/labels.helpful' });
    await screen.findByText('l001');
    expect(cells('l001')[2]).toBe('ana: helpful = no');
    expect(cells('l002')[2]).toBe('ana: helpful = yes');
    expect(document.querySelector('.ds-list')!.textContent).not.toContain('labeler');
  });

  it('opens a case in full under its row, and closes it again', async () => {
    const { user } = renderWithApp({ routes: [{ method: 'GET', path: `${GOLD}/cases`, reply: () => ({ body: { cases: ODD } }) }, ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('x1');
    expect(idButton('x1').getAttribute('aria-expanded')).toBe('false');
    expect(document.querySelector('.ds-detail')).toBeNull();

    // A click anywhere on the row opens it: the whole input, the expected answer and the output.
    await user.click(rowOf('x1').querySelectorAll('.dtbl-v')[1]);
    expect(idButton('x1').getAttribute('aria-expanded')).toBe('true');
    const part = (name: string) => within(detailOf('x1')).getByText(name, { selector: 'dt' }).nextElementSibling!.textContent;
    expect(part('Input')).toBe(`System${'s'.repeat(300)}User${'a'.repeat(119)}\u{1F600}${'b'.repeat(10)}`);
    // An expected answer that is not text reads as rows of its keys and values, never as JSON.
    expect(part('Expected')).toBe('bestdoc-2');
    expect(within(detailOf('x1')).getByText('best', { selector: 'dt' }).nextElementSibling!.textContent).toBe('doc-2');
    expect(part('Output')).toBe('AssistantThe best match is doc-2.');
    expect(caseRows()).toHaveLength(ODD.length);

    await user.click(rowOf('x1').querySelectorAll('.dtbl-v')[1]);
    expect(idButton('x1').getAttribute('aria-expanded')).toBe('false');
    expect(document.querySelector('.ds-detail')).toBeNull();

    // Enter on the id opens it from the keyboard; labels show a line per person. Both can be open at once.
    idButton('x3').focus();
    await user.keyboard('{Enter}');
    const labels = detailOf('x3');
    expect(within(labels).getByText(/^ana: warmth/).textContent)
      .toBe('ana: warmth = warm, clarity = clear\nci: warmth = cold, clarity = unclear (codes: invented_fact)');
    // No recorded output is the dash every table draws, not a hyphen.
    expect(within(labels).getByText(NONE, { selector: 'dd span' })).toBeTruthy();
    await user.click(idButton('x1'));
    expect(document.querySelectorAll('.ds-detail')).toHaveLength(2);
  });

  it('draws an open case as the message cards a trace page uses', async () => {
    const { user } = renderWithApp({ routes: [{ method: 'GET', path: `${GOLD}/cases`, reply: () => ({ body: { cases: ODD } }) }, ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('x1');
    await user.click(idButton('x1'));
    const cards = within(detailOf('x1')).getAllByRole('article');
    expect(cards.map((a) => a.getAttribute('aria-label'))).toEqual(['System message', 'User message', 'Assistant message']);
    expect(cards.every((a) => a.classList.contains('msg'))).toBe(true);
    expect(within(cards[2]).getByText('The best match is doc-2.')).toBeTruthy();
    // No hand-written role line is left.
    expect(document.querySelector('.ds-role')).toBeNull();
  });

  it('keeps the open cases in the address, so a link opens them again', async () => {
    const routes = [{ method: 'GET' as const, path: `${GOLD}/cases`, reply: () => ({ body: { cases: ODD } }) }, ...fixtures];
    const { user } = renderWithApp({ routes, hash: '#/datasets/support-gold' });
    await screen.findByText('x1');
    const entries = window.history.length;
    await user.click(idButton('x1'));
    expect(window.location.hash).toBe('#/datasets/support-gold?case=x1');
    await user.click(idButton('x3'));
    expect(window.location.hash).toBe('#/datasets/support-gold?case=x1&case=x3');
    // Opening a case is not a page to go back to.
    expect(window.history.length).toBe(entries);
    await user.click(idButton('x1'));
    expect(window.location.hash).toBe('#/datasets/support-gold?case=x3');
    await user.click(idButton('x3'));
    expect(window.location.hash).toBe('#/datasets/support-gold');
    cleanup();

    // The address alone opens the case.
    renderWithApp({ routes, hash: '#/datasets/support-gold?case=x2' });
    await screen.findByText('x2');
    expect(idButton('x2').getAttribute('aria-expanded')).toBe('true');
    expect(idButton('x1').getAttribute('aria-expanded')).toBe('false');
    expect(document.querySelectorAll('.ds-detail')).toHaveLength(1);
    expect(within(detailOf('x2')).getByRole('article', { name: 'User message' })).toBeTruthy();
  });

  it('follows a case\'s call link without opening the case', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets/from-prod' });
    const link = await screen.findByRole('link', { name: '0194a2f0-1c4b-7a00-8000-000000000001' });
    await user.click(link);
    await waitFor(() => expect(window.location.hash).toBe('#/calls/0194a2f0-1c4b-7a00-8000-000000000001'));
    expect(document.querySelector('.ds-detail')).toBeNull();
  });

  it('filters by side', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/datasets/support-gold' });
    await screen.findByText('c01');
    expect(caseReads(calls)[0].query.has('split')).toBe(false); // All sends no split
    await user.click(screen.getByRole('button', { name: 'Held out' }));
    await waitFor(() => expect(caseRows()).toHaveLength(6));
    expect(caseReads(calls).at(-1)!.query.get('split')).toBe('holdout');
    expect(screen.queryByText('c01')).toBeNull();
    expect(screen.getByText('6 cases')).toBeTruthy();
  });

  it('says when a side has no case, and goes back to all of them', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets/search-gold' });
    await screen.findByText('s01');
    await user.click(screen.getByRole('button', { name: 'Held out' }));
    expect(await screen.findByText('No cases match')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(await screen.findByText('s01')).toBeTruthy();
  });

  it('says what puts cases in a dataset that has none, with the action for who may add', async () => {
    const none: FixtureRoute = { method: 'GET', path: `${GOLD}/cases`, reply: () => ({ body: { cases: [] } }) };
    const { user } = renderWithApp({ routes: [none, ...fixtures], hash: '#/datasets/support-gold' });
    expect(await screen.findByText('No cases here')).toBeTruthy();
    expect(screen.getByText('Cases added from a file, from a call or with bobr dataset add show here.')).toBeTruthy();
    // The header's button is the page's one filled button; the empty state's is outline.
    const add = screen.getAllByRole('button', { name: 'Add from a file' });
    expect(add.map((b) => b.classList.contains('pri'))).toEqual([true, false]);
    await user.click(add[1]);
    expect(await screen.findByRole('dialog', { name: 'Add cases from a file' })).toBeTruthy();
  });

  it('says when more cases could not be loaded, with a retry', async () => {
    let fail = true;
    const list = fixtures.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test(`${GOLD}/cases`))!;
    const flaky: FixtureRoute = {
      method: 'GET', path: `${GOLD}/cases`,
      reply: (req) => (fail && req.query.has('cursor')
        ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }
        : list.reply(req, req.path.match(list.path))),
    };
    const { user } = renderWithApp({ routes: [flaky, ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('c01');
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(caseRows()).toHaveLength(25);
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(caseRows()).toHaveLength(40));
  });

  it('hides held-out cases from a key below admin', async () => {
    const { calls } = renderWithApp({ routes: [asKey('change'), ...fixtures], hash: '#/datasets/support-gold' });
    expect(await screen.findByText('6 held-out cases are hidden from this key. People signed in and admin keys see them.')).toBeTruthy();
    await screen.findByText('c01');
    expect(calls.some((c) => c.query.has('include_holdout'))).toBe(false);
    expect(screen.queryByRole('button', { name: 'Held out' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Dev' })).toBeTruthy();
    expect(screen.queryByText('c09')).toBeNull();
  });

  it('shows held-out cases to a person', async () => {
    const { calls } = renderWithApp({ routes: [asPerson('read'), ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('c09');
    expect(caseReads(calls)[0].query.get('include_holdout')).toBe('true');
    expect(screen.queryByRole('button', { name: 'Add from a file' })).toBeNull();
    // A labels dataset is written only by its label queue: no Edit either.
    expect(screen.queryByRole('button', { name: 'Edit description' })).toBeNull();
  });

  it('orders the sheet as a run does: Cancel, the dry run, then the filled button', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/datasets/support-gold' });
    const form = await openAddForm(user);
    const names = within(form).getAllByRole('button').map((b) => b.textContent).filter((t) => ['Cancel', 'Check', 'Add'].includes(t ?? ''));
    expect(names).toEqual(['Cancel', 'Check', 'Add']);
    expect(within(form).getByRole('button', { name: 'Add' }).classList.contains('pri')).toBe(true);
    expect(within(form).getByRole('button', { name: 'Check' }).classList.contains('pri')).toBe(false);
  });

  it('has no Edit for a reader', async () => {
    renderWithApp({ routes: [asPerson('read'), ...fixtures], hash: '#/datasets/support-gold' });
    await screen.findByText('40 cases, 34 dev, 6 held out');
    expect(screen.queryByRole('button', { name: 'Edit description' })).toBeNull();
  });

  it('adds cases from a file', async () => {
    const { calls, user } = renderWithApp({ routes: [asKey('change'), answer({ added: 2, changed: 0, unchanged: 0 }), ...fixtures], hash: '#/datasets/support-gold' });
    const form = await openAddForm(user);
    await user.upload(within(form).getByLabelText('File'), fileOf(TWO));
    await user.type(within(form).getByLabelText('Note (optional)'), 'seed');
    await user.type(within(form).getByLabelText(/On behalf of/), 'issue 12');
    await user.click(within(form).getByRole('button', { name: 'Check' }));
    expect(await within(form).findByText('2 to add, 0 to change, 0 unchanged')).toBeTruthy();

    const check = posts(calls)[0];
    expect(check.path).toBe(`${GOLD}/cases`);
    expect(check.query.get('dry_run')).toBe('true');
    expect(check.headers['Content-Type']).toBe('application/x-ndjson');
    expect(check.headers['X-Bobr-Reason']).toBe('seed');
    expect(check.headers['X-Bobr-On-Behalf-Of']).toBe('issue 12');
    expect(check.body).toBe(TWO);

    const reads = calls.filter((c) => c.path === GOLD).length;
    const caseReadsBefore = caseReads(calls).length;
    await user.click(within(form).getByRole('button', { name: 'Add' }));
    expect(await screen.findByText('Added 2 cases to support-gold, changed 0 and left 0 unchanged.')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'Add cases from a file' })).toBeNull();
    const add = posts(calls)[1];
    expect(add.path).toBe(`${GOLD}/cases`);
    expect(add.query.has('dry_run')).toBe(false);
    expect(add.headers['Content-Type']).toBe('application/x-ndjson');
    expect(add.headers['X-Bobr-Reason']).toBe('seed');
    expect(add.body).toBe(TWO);
    await waitFor(() => expect(calls.filter((c) => c.path === GOLD).length).toBeGreaterThan(reads));
    await waitFor(() => expect(caseReads(calls).length).toBeGreaterThan(caseReadsBefore));
  });

  it('checks cases with an empty note, sent as no header', async () => {
    const { calls, user } = renderWithApp({ routes: [asKey('change'), answer({ added: 2, changed: 0, unchanged: 0 }), ...fixtures], hash: '#/datasets/support-gold' });
    const form = await openAddForm(user);
    expect(within(form).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.upload(within(form).getByLabelText('File'), fileOf(TWO));
    await user.click(within(form).getByRole('button', { name: 'Check' }));
    expect(await within(form).findByText('2 to add, 0 to change, 0 unchanged')).toBeTruthy();
    const check = posts(calls)[0];
    expect(check.query.get('dry_run')).toBe('true');
    expect(check.headers).not.toHaveProperty('X-Bobr-Reason');
  });

  it('asks for a file first, and checks a note that is given', async () => {
    const { calls, user } = renderWithApp({ routes: [asKey('change'), ...fixtures], hash: '#/datasets/support-gold' });
    const form = await openAddForm(user);
    const check = within(form).getByRole('button', { name: 'Check' });
    await user.click(check);
    expect(within(form).getByText('Pick a file.')).toBeTruthy();

    await user.upload(within(form).getByLabelText('File'), fileOf(TWO));
    fireEvent.change(within(form).getByLabelText('Note (optional)'), { target: { value: 'seed\u0001' } });
    await user.click(check);
    expect(within(form).queryByText('Pick a file.')).toBeNull();
    expect(within(form).getByText(headerProblem('seed\u0001')!)).toBeTruthy();

    await user.clear(within(form).getByLabelText('Note (optional)'));
    await user.type(within(form).getByLabelText('Note (optional)'), 'seed');
    const big = fileOf(TWO);
    Object.defineProperty(big, 'size', { value: 10 * 1024 * 1024 + 1 });
    await user.upload(within(form).getByLabelText('File'), big);
    await user.click(check);
    expect(within(form).getByText('This file is over 10 MiB. Use bobr dataset add --file.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it("shows the server's refusal", async () => {
    const refusal = { error: { code: 'invalid', message: 'line 2: case c42 needs an input with messages' } };
    const { user } = renderWithApp({ routes: [asKey('change'), answer(refusal, 400), ...fixtures], hash: '#/datasets/support-gold' });
    const form = await openAddForm(user);
    await user.upload(within(form).getByLabelText('File'), fileOf(TWO));
    await user.type(within(form).getByLabelText('Note (optional)'), 'seed');
    await user.click(within(form).getByRole('button', { name: 'Check' }));
    expect((await within(form).findByRole('alert')).textContent).toBe('line 2: case c42 needs an input with messages');
  });

  it('has no add form for labels', async () => {
    renderWithApp({ routes: fixtures, hash: '#/datasets/labels.helpful' });
    const rubric = await screen.findByText('Rubric', { selector: 'dt' });
    expect(rubric.nextElementSibling?.textContent).toBe('helpful');
    expect(within(rubric.nextElementSibling as HTMLElement).getByRole('link').getAttribute('href')).toBe('#/labels/helpful');
    expect(within(document.querySelector('.hdr') as HTMLElement).getByText('Labels')).toBeTruthy();
    expect(screen.getByText('34 cases, 15 dev, 19 held out')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add from a file' })).toBeNull();
  });

  it('shows a failed read with a retry', async () => {
    let fail = true;
    const info = fixtures.find((r) => r.method === 'GET' && r.path instanceof RegExp && r.path.test(GOLD))!;
    const flaky: FixtureRoute = {
      method: 'GET', path: GOLD,
      reply: (req) => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } } : info.reply(req, req.path.match(info.path))),
    };
    const { user } = renderWithApp({ routes: [flaky, ...fixtures], hash: '#/datasets/support-gold' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('40 cases, 34 dev, 6 held out')).toBeTruthy();
  });

  it('names the dataset in the header as plain text, with its kind beside it and its list in the crumbs', async () => {
    renderWithApp({ routes: fixtures, hash: '#/datasets/support-gold' });
    await screen.findByText('40 cases, 34 dev, 6 held out');
    const title = document.querySelector('.hdr h1')!;
    expect(title.textContent).toBe('support-gold');
    expect(title.querySelector('.mono')).toBeNull();
    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(nav).getByRole('link', { name: 'Datasets' }).getAttribute('href')).toBe('#/datasets');
    expect(nav.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('support-gold');
    // The kind is plain text in the secondary tone: the header's outlined chip is for an id or a version.
    expect(within(document.querySelector('.hdr') as HTMLElement).getByText('Cases').className).toBe('muted');
    expect(screen.queryByRole('button', { name: /^Copy the id/ })).toBeNull();
    const operation = screen.getByText('Operation', { selector: 'dt' }).nextElementSibling as HTMLElement;
    expect(within(operation).getByRole('link').getAttribute('href')).toBe('#/operations/support.reply');
    // The page's one filled button, with no plus: that is a list's "New".
    const add = screen.getByRole('button', { name: 'Add from a file' });
    expect(add.classList.contains('pri')).toBe(true);
    expect(add.querySelector('svg')).toBeNull();
  });

  it('says what the cases of a dataset of traces are, where a dataset of calls names its operation', async () => {
    const traces: FixtureRoute = {
      method: 'GET', path: '/admin/v1/eval/datasets/agent-runs',
      reply: () => ({ body: { name: 'agent-runs', kind: 'cases', subject: 'trace', created_at: '2026-11-01T09:00:00Z', cases: 0, dev: 0, holdout: 0 } }),
    };
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/eval/datasets/agent-runs/cases', reply: () => ({ body: { cases: [] } }) };
    renderWithApp({ routes: [traces, none, ...fixtures], hash: '#/datasets/agent-runs' });
    const row = await screen.findByText('Cases are', { selector: 'dt' });
    expect(row.nextElementSibling?.textContent).toBe('Agent traces');
    expect(screen.queryByText('Operation', { selector: 'dt' })).toBeNull();
  });

  it('says when there is no such dataset', async () => {
    renderWithApp({ routes: fixtures, hash: '#/datasets/nope' });
    expect(await screen.findByText('No dataset named nope')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All datasets' }).getAttribute('href')).toBe('#/datasets');
    // The way back is the empty state's button, as on a missing trace, not a bare link.
    expect(screen.getByRole('link', { name: 'All datasets' }).classList.contains('btn')).toBe(true);
    expect(document.querySelector('.empty .empty-i')).toBeTruthy();
  });
});

// ---- the call viewer ----

const CALL = '0194b000-0000-7000-8000-0000000000c1';
const ATTEMPT_2 = '0194b000-0000-7000-8000-0000000000c2';
const REQUEST = {
  system: [{ type: 'text', text: 'Answer in one short paragraph.' }],
  messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is my order 1042?' }] }],
  max_tokens: 300,
};
const RESPONSE = { id: 'r1', vendor_model: 'fake-a/large-1', content: [{ type: 'text', text: 'Order 1042 left today.' }], finish_reason: 'stop', usage: NO_TOKENS };
const CAPTURE: CaptureText = { request: JSON.stringify(REQUEST), response: JSON.stringify(RESPONSE), truncated: false };

function callRow(over: Partial<CallRow> = {}): CallRow {
  return {
    id: CALL, call_id: CALL, attempt: 1, project: 'demo', started_at: '2026-11-23T11:58:00Z', operation: 'support.reply', group: 'support',
    type: 'chat', model: 'large-1', vendor: 'fake-a', vendor_model: 'fake-a/large-1', status: 'ok', finish_reason: 'stop', tier: 0,
    usage: NO_TOKENS, cost_usd: 0.01, latency_ms: 900, source: 'gateway', trusted: true, has_capture: true,
    tenant: 'tenant-a', entity: 'ticket-7', unit_key: 'seat-3',
    ...over,
  };
}

// callRoutes answers the calls list, the call and its capture at the panel's id.
function callRoutes(attempts: CallRow[], capture = CAPTURE, id = CALL): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: attempts, next_cursor: '' } }) },
    { method: 'GET', path: `/admin/v1/calls/${id}`, reply: () => ({ body: { call_id: CALL, attempts } }) },
    { method: 'GET', path: `/admin/v1/calls/${id}/capture`, reply: () => ({ body: capture }) },
  ];
}

// feedback shows the Feedback tab of the open call: its scores and "Add to dataset" are that tab's panel, and the
// call opens on Input.
async function feedback(user: ReturnType<typeof renderWithApp>['user']) {
  await user.click(await screen.findByRole('tab', { name: /^Feedback/ }));
}

// addToDataset opens "Add to dataset", picks support-gold, gives the note, if any, and presses Add.
async function addToDataset(user: ReturnType<typeof renderWithApp>['user'], reason = 'from prod') {
  await feedback(user);
  await user.click(await screen.findByRole('button', { name: 'Add to dataset' }));
  const form = await screen.findByRole('form', { name: 'Add to dataset' });
  const select = (await within(form).findByLabelText('Dataset')) as HTMLSelectElement;
  await user.selectOptions(select, 'support-gold');
  if (reason) await user.type(within(form).getByLabelText('Note (optional)'), reason);
  await user.click(within(form).getByRole('button', { name: 'Add' }));
  return { form, select };
}

describe('call viewer: scores and Add to dataset', () => {
  it("shows a call's scores", async () => {
    const { user } = renderWithApp({ routes: [...callFixtures, ...fixtures], hash: `#/calls/${SCORED}` });
    await feedback(user);
    expect(await screen.findByRole('heading', { name: 'Scores' })).toBeTruthy();
    const helpful = (await screen.findByText('helpful')).closest('.ds-sc') as HTMLElement;
    expect(within(helpful).getByText('yes')).toBeTruthy();
    // Where a score came from is an outlined pill, a judge's too: violet is for what is selected.
    expect(within(helpful).getByText('judge helpful v2').className).toBe('pill ol');
    const rating = screen.getByText('user_rating').closest('.ds-sc') as HTMLElement;
    expect(within(rating).getByText('0.00')).toBeTruthy();
    expect(within(rating).getByText('feedback')).toBeTruthy();
    expect(within(rating).getByText('Too short')).toBeTruthy();
  });

  it("shows a score's criterion and a grader error", async () => {
    const score = {
      id: 'sc-9', call_id: CALL, name: 'tone', criterion: 'warmth', source: 'judge', judge: 'tone', judge_version: 1,
      state: 'grader_error', created_at: '2026-11-23T12:00:00Z',
    };
    const scores: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${CALL}/scores`, reply: () => ({ body: { scores: [score] } }) };
    renderWithApp({ routes: [scores, ...callRoutes([callRow()]), ...fixtures], hash: `#/calls/${CALL}` });
    const row = (await screen.findByText('tone', { selector: '.ds-sc .mono' })).closest('.ds-sc') as HTMLElement;
    expect(within(row).getByText('warmth')).toBeTruthy();
    // A grader that failed is the kit's status mark, the amber dash and the word, as an eval run says it.
    const failed = within(row).getByText('Grader error');
    expect([failed.className, failed.getAttribute('data-tone')]).toEqual(['si-w', 'warn']);
    expect(failed.querySelector('.si')!.getAttribute('aria-hidden')).toBe('true');
    expect(row.querySelector('.st')).toBeNull();   // no dot and word
    expect(within(row).getByText('judge tone v1').className).toBe('pill ol');
  });

  it('says when a call has no scores', async () => {
    const other = '0194a3c0-5e1d-7a00-8000-000000000021'; // a support.classify call that kept its text
    const { user } = renderWithApp({ routes: [...callFixtures, ...fixtures], hash: `#/calls/${other}` });
    await feedback(user);
    expect(await screen.findByText('No scores on this call.')).toBeTruthy();
    // The rest of the call is there: its attempts over the tabs, and the other three tabs, with the tokens under
    // Attributes.
    expect(screen.getByRole('heading', { name: 'Attempts' })).toBeTruthy();
    expect(screen.getAllByRole('tab').map((t) => t.textContent!.replace(/\s*\d+$/, ''))).toEqual(['Input', 'Output', 'Attributes', 'Feedback']);
    await user.click(screen.getByRole('tab', { name: /^Attributes/ }));
    expect(screen.getByRole('heading', { name: 'Tokens' })).toBeTruthy();
  });

  it('says when the scores cannot be read, and keeps the rest of the panel', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: `/admin/v1/calls/${CALL}/scores`,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
    };
    const { calls, user } = renderWithApp({ routes: [failing, ...callRoutes([callRow()]), ...fixtures], hash: `#/calls/${CALL}` });
    await feedback(user);
    expect(await screen.findByText(/Scores could not be read\./)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'Attempts' })).toBeTruthy();
    expect(screen.getByRole('tab', { name: /^Input/ })).toBeTruthy();
    const before = calls.filter((c) => c.path.endsWith('/scores')).length;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith('/scores')).length).toBe(before + 1));
  });

  it('adds a captured call to a dataset', async () => {
    const { calls, user } = renderWithApp({
      routes: [asKey('change'), answer({ added: 1, changed: 0, unchanged: 0 }), ...callRoutes([callRow()]), ...fixtures],
      hash: `#/calls/${CALL}`,
    });
    await feedback(user);
    await user.click(await screen.findByRole('button', { name: 'Add to dataset' }));
    const form = await screen.findByRole('form', { name: 'Add to dataset' });
    const select = (await within(form).findByLabelText('Dataset')) as HTMLSelectElement;
    expect([...select.options].map((o) => o.value)).toEqual(['support-gold', 'from-prod']);
    // The kit's select, as every other form's.
    expect(select.classList.contains('sel-in')).toBe(true);

    const captureReads = () => calls.filter((c) => c.path === `/admin/v1/calls/${CALL}/capture`).length;
    const before = captureReads();
    await user.selectOptions(select, 'support-gold');
    await user.type(within(form).getByLabelText('Note (optional)'), 'from prod');
    await user.click(within(form).getByRole('button', { name: 'Add' }));
    expect(await within(form).findByText('Added to support-gold.')).toBeTruthy();
    expect(within(form).getByRole('link', { name: 'Open support-gold' }).getAttribute('href')).toBe('#/datasets/support-gold');
    expect(captureReads()).toBe(before + 1);

    const sent = posts(calls);
    expect(sent).toHaveLength(1);
    expect(sent[0].path).toBe(`${GOLD}/cases`);
    expect(sent[0].query.has('dry_run')).toBe(false);
    expect(sent[0].headers['Content-Type']).toBe('application/x-ndjson');
    expect(sent[0].headers['X-Bobr-Reason']).toBe('from prod');
    const lines = sent[0].body!.split('\n').filter(Boolean);
    expect(lines).toHaveLength(1);
    const line = JSON.parse(lines[0]) as Record<string, unknown>;
    expect(line.id).toBe(CALL);
    expect(line.meta).toEqual({ call_id: CALL, tenant: 'tenant-a', entity: 'ticket-7', unit: 'seat-3' });
    expect(line.input).toEqual(REQUEST);
    expect(line.recorded).toEqual(RESPONSE);
    expect('expected' in line).toBe(false);
  });

  it('says when the call is already there', async () => {
    // The panel is open at the second attempt's id: the case is the call's, the capture is read at the panel's id.
    const failed = callRow({ status: 'error', error_kind: 'rate_limit', has_capture: false, finish_reason: undefined, entity: undefined, unit_key: undefined });
    const ok = callRow({ id: ATTEMPT_2, attempt: 2, fell_back: true, vendor: 'fake-b', entity: undefined, unit_key: undefined });
    const { calls, user } = renderWithApp({
      routes: [asKey('change'), answer({ added: 0, changed: 0, unchanged: 1 }), ...callRoutes([failed, ok], CAPTURE, ATTEMPT_2), ...fixtures],
      hash: `#/calls/${ATTEMPT_2}`,
    });
    // An empty note is sent as no header.
    const { form } = await addToDataset(user, '');
    expect(await within(form).findByText('Already in support-gold.')).toBeTruthy();
    expect(posts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    const line = JSON.parse(posts(calls)[0].body!.trim()) as { id: string; meta: unknown };
    expect(line.id).toBe(CALL);
    expect(line.meta).toEqual({ call_id: CALL, tenant: 'tenant-a' });
  });

  it('leaves out the recorded output when the response is not a JSON object', async () => {
    const { calls, user } = renderWithApp({
      routes: [asKey('change'), answer({ added: 1, changed: 0, unchanged: 0 }), ...callRoutes([callRow()], { ...CAPTURE, response: 'plain text' }), ...fixtures],
      hash: `#/calls/${CALL}`,
    });
    const { form } = await addToDataset(user);
    expect(await within(form).findByText('Added to support-gold.')).toBeTruthy();
    const line = JSON.parse(posts(calls)[0].body!.trim()) as Record<string, unknown>;
    expect(line.input).toEqual(REQUEST);
    expect('recorded' in line).toBe(false);
  });

  it('says when the call was there and changed', async () => {
    const { user } = renderWithApp({
      routes: [asKey('change'), answer({ added: 0, changed: 1, unchanged: 0 }), ...callRoutes([callRow()]), ...fixtures],
      hash: `#/calls/${CALL}`,
    });
    const { form } = await addToDataset(user);
    expect(await within(form).findByText('Updated in support-gold.')).toBeTruthy();
  });

  it('does not offer calls that cannot become cases', async () => {
    const variants: [string, FixtureRoute[]][] = [
      ['sensitive', [asKey('change'), ...callRoutes([callRow({ sensitive: true })])]],
      ['a run', [asKey('change'), ...callRoutes([callRow({ run: 'run-7' })])]],
      ['from eval', [asKey('change'), ...callRoutes([callRow({ source: 'eval' })])]],
      ['privacy', [asKey('change'), ...callRoutes([callRow({ privacy: 'zdr', privacy_met: true })])]],
      ['no capture', [asKey('change'), ...callRoutes([callRow({ has_capture: false })])]],
      ['read role', [asPerson('read'), ...callRoutes([callRow()])]],
    ];
    for (const [label, routes] of variants) {
      const { user } = renderWithApp({ routes: [...routes, ...fixtures], hash: `#/calls/${CALL}` });
      await feedback(user);
      expect(await screen.findByText('No scores on this call.')).toBeTruthy();
      expect(screen.queryByRole('button', { name: 'Add to dataset' }), label).toBeNull();
      cleanup();
    }
  });

  it('says when no dataset takes the operation', async () => {
    const { calls, user } = renderWithApp({
      routes: [asKey('change'), ...callRoutes([callRow({ operation: 'support.classify' })]), ...fixtures],
      hash: `#/calls/${CALL}`,
    });
    await feedback(user);
    await user.click(await screen.findByRole('button', { name: 'Add to dataset' }));
    expect(await screen.findByText('No dataset for support.classify. Create one: bobr dataset create <name> --op support.classify')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull();
    expect(posts(calls)).toHaveLength(0);
  });

  it('refuses a cut capture', async () => {
    const { calls, user } = renderWithApp({
      routes: [asKey('change'), ...callRoutes([callRow()], { ...CAPTURE, truncated: true }), ...fixtures],
      hash: `#/calls/${CALL}`,
    });
    const { form } = await addToDataset(user);
    expect(await within(form).findByText('The captured text was cut, so this call cannot become a case.')).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });
});
