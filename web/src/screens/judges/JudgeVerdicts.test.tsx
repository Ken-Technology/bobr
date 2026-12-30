// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures, overviews } from './fixtures';
import { at } from './fixtures.data';
import { verdicts } from './fixtures.verdicts';
import type { JudgeOverview } from './judges';
import { JudgeRecentVerdicts, NOT_COUNTED, caseHref, choiceWords, leftOutLine } from './JudgeVerdicts';

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const PATH = (name: string) => `/admin/v1/eval/judges/${name}/verdicts`;

const overviewRoute = (name: string, body: unknown): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/eval/judges/${name}`, reply: () => ({ body }),
});
const verdictsRoute = (name: string, reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: PATH(name), reply });

// section is the section's card: its heading is the card's header, over the table or the empty state.
async function section(): Promise<HTMLElement> {
  const h = await screen.findByRole('heading', { name: 'Recent verdicts' });
  expect(h.parentElement!.className).toBe('card-h');
  return h.closest('.card') as HTMLElement;
}

const rows = (card: HTMLElement) => [...card.querySelectorAll('tbody tr')] as HTMLElement[];

const DOWN = { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } };

describe("a judge's recent verdicts", () => {
  it('lists the newest verdicts: when, the case on its run, the answer, the choice and why', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const card = await section();
    within(card).getByRole('table', { name: 'Recent verdicts' });
    const all = rows(card);
    expect(all).toHaveLength(10);
    const v = verdicts.helpful.verdicts[0];
    for (const text of ['4\u00a0h\u00a0ago', v.answer!, 'yes', v.reason!]) expect(all[0].textContent).toContain(text);
    expect(within(all[0]).getByText('yes').className).toBe('pill ol');
    expect(within(all[0]).getByRole('link', { name: 'c12' }).getAttribute('href')).toBe('#/evals/runs/run-q2?case=c12');
    // The case is the kit's tag of a linked record.
    expect(within(all[0]).getByRole('link', { name: 'c12' }).className).toBe('chip ol');
    // The run under it is the run's own tag, as the case over it and the rest of the judge's page: no mono link.
    const run = within(all[0]).getByRole('link', { name: 'run-q2' });
    expect([run.getAttribute('href'), run.className, run.querySelector('svg') !== null]).toEqual(['#/evals/runs/run-q2', 'chip ol', true]);
    expect(card.querySelector('.jgv-run a.ent.mono')).toBeNull();
    // The UTC time is the relative time's title.
    expect(within(all[0]).getByText('4 h ago').getAttribute('title')).toMatch(/^[A-Z][a-z]{2} \d{1,2}, \d{2}:\d{2} UTC$/);
    // c12 on variant:default: the judge said no.
    expect(all[1].textContent).toContain('The reply does not answer the question.');
    // One question: the criterion is not named.
    expect(within(all[0]).queryByText('helpful')).toBeNull();
    const read = calls.find((c) => c.path === PATH('helpful'));
    expect(read?.query.get('version')).toBe('2');
    expect(read?.query.get('limit')).toBe('10');
    expect(read?.query.get('cursor')).toBeNull();
  });

  it('leads with the case, the candidate under it when there are several, and the time beside it on a phone', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const card = await section();
    const table = within(card).getByRole('table', { name: 'Recent verdicts' });
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Case', 'When', 'Answer', 'Choice', 'Why']);
    const first = rows(card)[0];
    // The case is the row's title (the phone card's title), the time is drawn beside it there.
    expect(first.querySelector('.dtbl-title')!.textContent).toContain('c12');
    expect(within(first).getByText('4 h ago').closest('td')!.classList.contains('dtbl-aside')).toBe(true);
    expect(within(first).getByText('variant:concise').className).toContain('mono');
    expect(first.querySelector('.jgv-run')!.textContent).toBe('variant:concise · run-q2');
    expect(within(rows(card)[1]).getByText('variant:default')).toBeTruthy();
  });

  it('shows no candidate line when the verdicts name one candidate or none', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const card = await section();
    expect(rows(card).length).toBeGreaterThan(0);
    expect(card.querySelector('.jgv-cand')).toBeNull();
  });

  it('shows no candidate line when every verdict is on the same candidate', async () => {
    const concise = verdicts.helpful.verdicts.filter((v) => v.candidate === 'variant:concise').slice(0, 5);
    expect(concise).toHaveLength(5);
    renderWithApp({
      routes: [verdictsRoute('helpful', () => ({ body: { judge: 'helpful', version: 2, verdicts: concise } })), ...fixtures],
      hash: '#/judges/helpful',
    });
    const card = await section();
    expect(rows(card)).toHaveLength(5);
    expect(within(card).queryByText('variant:concise')).toBeNull();
    expect(card.querySelector('.jgv-cand')).toBeNull();
    // The case still leads, with its run under it.
    expect(rows(card)[0].querySelector('.dtbl-title')!.textContent).toBe(`${concise[0].case}${concise[0].run}`);
  });

  it('sits after what it judges and before the numbers', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const h = await screen.findByRole('heading', { name: 'Recent verdicts' });
    const what = screen.getByRole('heading', { name: 'What it judges' });
    const numbers = screen.getByRole('heading', { name: 'The numbers' });
    expect(what.compareDocumentPosition(h) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(h.compareDocumentPosition(numbers) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows older verdicts by the next cursor until there are none', async () => {
    const { calls, user } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const card = await section();
    expect(rows(card)).toHaveLength(10);
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(20));
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(26));
    expect(within(card).queryByRole('button', { name: 'Load more' })).toBeNull();
    const reads = calls.filter((c) => c.path === PATH('helpful'));
    const last = reads[reads.length - 1];
    expect(last.query.get('cursor')).toBe('v20');
    expect(last.query.get('version')).toBe('2');
    expect(last.query.get('limit')).toBe('10');
    // The judge erred on c05 of run-q1.
    const c05 = rows(card).find((r) => within(r).queryByRole('link', { name: 'c05' }));
    expect(c05?.textContent).toContain('Could not score');
    expect(c05?.textContent).toContain('the judge answered text that is not JSON');
  });

  it('shows one choice, or the verdicts it could not score, among those read so far', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    const card = await section();
    const filter = within(card).getByRole('group', { name: 'Show verdicts' });
    expect(within(filter).getAllByRole('button').map((b) => b.textContent))
      .toEqual(['All', ...overviews.helpful.what.criteria[0].choices.map((c) => c.key), 'Could not score']);
    expect(card.textContent).not.toContain('read so far');
    await user.click(within(filter).getByRole('button', { name: 'no' }));
    expect(rows(card).length).toBeGreaterThan(0);
    expect(card.textContent).toContain(`${rows(card).length} of the 10 verdicts read so far. Load more reads older ones.`);
    for (const r of rows(card)) expect(r.querySelector('td .pill')!.textContent).toBe('no');
    await user.click(within(filter).getByRole('button', { name: 'Could not score' }));
    expect(rows(card)).toHaveLength(0);
    expect(card.textContent).toContain('None of the 10 verdicts read so far. Load more reads older ones.');
    // c05 of run-q1 is the 19th verdict (fixtures.verdicts.ts: run-q2's 14, then run-q1's 12), on the second page.
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(1));
    expect(rows(card)[0].textContent).toContain('Could not score');
    expect(within(rows(card)[0]).getByRole('link', { name: 'c05' })).toBeTruthy();
  });

  it('on a phone, sets the verdict card rows 8px apart and shows up to 4 lines of the answer', async () => {
    const css = await cssOf('judge-verdicts.css');
    const phone = css.slice(css.lastIndexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.jg \.jgv \.dtbl tbody th,\.jg \.jgv \.dtbl tbody td\{padding-top:0;padding-bottom:0\}/);
    expect(phone).toMatch(/\.jg \.jgv \.dtbl \.dtbl-row\{row-gap:8px\}/);
    expect(phone).toMatch(/\.jg \.jgv-ex\{-webkit-line-clamp:4\}/);
  });

  it('keeps the rows and says why when an older page fails', async () => {
    const first = { judge: 'helpful', version: 2, verdicts: verdicts.helpful.verdicts.slice(0, 20), next_cursor: 'v20' };
    const { user } = renderWithApp({
      routes: [verdictsRoute('helpful', (req) => (req.query.get('cursor') ? DOWN : { body: first })), ...fixtures],
      hash: '#/judges/helpful',
    });
    const card = await section();
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    expect((await within(card).findByRole('alert')).textContent).toContain('the store is down');
    expect(rows(card)).toHaveLength(20);
    expect(within(card).getByRole('button', { name: 'Load more' })).toBeTruthy();
  });

  it('says the verdicts are shown and not counted while the version is not trusted', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful' });
    expect((await section()).textContent).toContain('Shown and not counted: this version is not trusted yet.');
  });

  it('says nothing of the kind once the version is trusted', async () => {
    const trusted = { ...overviews.helpful, trust: { ...overviews.helpful.trust, counts: true, status: 'gate' } };
    renderWithApp({ routes: [overviewRoute('helpful', trusted), ...fixtures], hash: '#/judges/helpful' });
    const card = await section();
    expect(rows(card)).toHaveLength(10);
    expect(card.textContent).not.toContain('not counted');
  });

  it('leaves out held-out verdicts this key may not see, and says how many', async () => {
    const [a, b, c] = verdicts.helpful.verdicts;
    const hidden = { at: a.at, version: 2, run: 'run-q2', candidate: 'variant:default', criterion: 'helpful', choice: 'yes', value: 1, state: 'scored', held_out: true };
    renderWithApp({
      routes: [verdictsRoute('helpful', () => ({ body: { judge: 'helpful', version: 2, verdicts: [a, hidden, b, hidden, c] } })), ...fixtures],
      hash: '#/judges/helpful',
    });
    const card = await section();
    expect(rows(card)).toHaveLength(3);
    expect(card.textContent).toContain('2 held-out verdicts are left out: your key may not see held-out answers.');
    expect(within(card).queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('marks a held-out verdict a person may see', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const card = await section();
    const all = rows(card);
    expect(all).toHaveLength(6);
    expect(all.every((r) => r.textContent?.includes('run-cal-t4'))).toBe(true);
    expect(all.filter((r) => within(r).queryByText('held out'))).toHaveLength(3);
    expect(within(all[0]).queryByText('held out')).toBeNull();
    const x03 = all.find((r) => within(r).queryByRole('link', { name: 'x-t03' }));
    expect(x03 && within(x03).getByText('held out')).toBeTruthy();
    expect(within(x03!).getByRole('link', { name: 'x-t03' }).getAttribute('href')).toBe('#/evals/runs/run-cal-t4?case=x-t03');
    expect(card.textContent).not.toContain('left out');
  });

  it('names the question beside the choice when the rubric asks more than one', async () => {
    const clarity = { name: 'clarity', question: 'Is the reply clear?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] };
    const two = { ...overviews.tone, what: { ...overviews.tone.what, criteria: [...overviews.tone.what.criteria, clarity] } };
    renderWithApp({ routes: [overviewRoute('tone', two), ...fixtures], hash: '#/judges/tone' });
    const first = rows(await section())[0];
    expect(within(first).getByText('warmth')).toBeTruthy();
    expect(first.textContent).toContain('warm');
  });

  it('links a verdict on a call to the call', async () => {
    const onCall = { at: new Date().toISOString(), version: 2, call: 'call-7', criterion: 'helpful', choice: 'yes', value: 1, state: 'scored', reason: 'It answers.' };
    renderWithApp({
      routes: [verdictsRoute('helpful', () => ({ body: { judge: 'helpful', version: 2, verdicts: [onCall] } })), ...fixtures],
      hash: '#/judges/helpful',
    });
    const row = rows(await section())[0];
    expect(within(row).getByRole('link', { name: 'call-7' }).getAttribute('href')).toBe('#/calls/call-7');
    expect(row.textContent).toContain('just now');
  });

  it('says when there are no verdicts yet, with a way to some', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful-pair' });
    const none = await section();
    expect(none.className).toContain('card');
    const empty = none.querySelector('.empty') as HTMLElement;
    expect(empty.className).toContain('sm');
    expect(empty.querySelector('.empty-i')).toBeTruthy();
    expect(within(empty).getByText('No verdicts yet').className).toBe('empty-t');
    expect(empty.textContent).toContain('This version has judged no answer yet: its verdicts show here after an eval run that uses it.');
    const go = within(empty).getByRole('link', { name: 'Open eval runs' });
    expect(go.getAttribute('href')).toBe('#/evals');
    expect(go.className).toBe('btn out sm');
    expect(screen.queryByRole('table', { name: 'Recent verdicts' })).toBeNull();
  });

  it('shows a failed read with a retry', async () => {
    let fail = true;
    const first = { judge: 'helpful', version: 2, verdicts: verdicts.helpful.verdicts.slice(0, 20), next_cursor: 'v20' };
    const { user } = renderWithApp({
      routes: [verdictsRoute('helpful', () => (fail ? DOWN : { body: first })), ...fixtures],
      hash: '#/judges/helpful',
    });
    const card = await section();
    expect(within(card).getByText('the store is down')).toBeTruthy();
    fail = false;
    await user.click(within(card).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('table', { name: 'Recent verdicts' });
    expect(rows(await section())).toHaveLength(20);
  });

  it('starts over on a new calibration or version', async () => {
    const calls: ApiRequest[] = [];
    const answer = fixtureTransport(fixtures);
    setTransport((req) => {
      calls.push(req);
      return answer(req);
    });
    const user = userEvent.setup();
    const o = overviews.helpful;
    const draw = (ov: JudgeOverview) => <div className="jg"><JudgeRecentVerdicts overview={ov} /></div>;
    const { rerender } = render(draw(o));
    const card = await section();
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(20));
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(26));
    // The same version calibrated again: the first page again, without the older ones.
    rerender(draw({ ...o, trust: { ...o.trust, calibrated_at: at(25) } }));
    await waitFor(() => expect(rows(document.body)).toHaveLength(10));
    expect(within(await section()).getByRole('button', { name: 'Load more' })).toBeTruthy();
    // A new version reads that version.
    rerender(draw({ ...o, version: 3 }));
    expect((await screen.findByText('No verdicts yet')).className).toBe('empty-t');
    const last = calls.filter((c) => c.path === PATH('helpful')).pop();
    expect(last?.query.get('version')).toBe('3');
    expect(last?.query.get('cursor')).toBeNull();
  });

  it('draws nothing, not even its heading, while the first page loads', async () => {
    let answer: (r: { body: unknown }) => void = () => {};
    const pending = new Promise<{ body: unknown }>((resolve) => { answer = resolve; });
    const { calls } = renderWithApp({ routes: [verdictsRoute('helpful', () => pending), ...fixtures], hash: '#/judges/helpful' });
    await screen.findByRole('heading', { name: 'The numbers' });
    await waitFor(() => expect(calls.some((c) => c.path === PATH('helpful'))).toBe(true));
    expect(screen.queryByRole('heading', { name: 'Recent verdicts' })).toBeNull();
    answer({ body: { judge: 'helpful', version: 2, verdicts: verdicts.helpful.verdicts.slice(0, 3) } });
    expect(rows(await section())).toHaveLength(3);
  });

  it('counts the held-out verdicts it leaves out across the pages it read', async () => {
    const [a, b] = verdicts.helpful.verdicts;
    const hidden = { at: a.at, version: 2, run: 'run-q2', criterion: 'helpful', choice: 'yes', value: 1, state: 'scored' as const, held_out: true };
    const { user } = renderWithApp({
      routes: [
        verdictsRoute('helpful', (req) => ({
          body: req.query.get('cursor') === 'p2'
            ? { judge: 'helpful', version: 2, verdicts: [hidden, b] }
            : { judge: 'helpful', version: 2, verdicts: [a, hidden], next_cursor: 'p2' },
        })),
        ...fixtures,
      ],
      hash: '#/judges/helpful',
    });
    const card = await section();
    expect(rows(card)).toHaveLength(1);
    expect(card.textContent).toContain('1 held-out verdict is left out: your key may not see held-out answers.');
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(2));
    expect(card.textContent).toContain('2 held-out verdicts are left out: your key may not see held-out answers.');
  });

  it('reads a failed older page again on the next click and clears its error', async () => {
    // Pages of three after the first, so the page read on the retry still has older ones behind it.
    let fail = true;
    const list = verdicts.helpful.verdicts;
    const { calls, user } = renderWithApp({
      routes: [
        verdictsRoute('helpful', (req) => {
          const cursor = req.query.get('cursor');
          if (!cursor) return { body: { judge: 'helpful', version: 2, verdicts: list.slice(0, 20), next_cursor: 'v20' } };
          if (fail) return DOWN;
          const from = Number(cursor.slice(1));
          return { body: { judge: 'helpful', version: 2, verdicts: list.slice(from, from + 3), next_cursor: `v${from + 3}` } };
        }),
        ...fixtures,
      ],
      hash: '#/judges/helpful',
    });
    const card = await section();
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await within(card).findByRole('alert');
    fail = false;
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(23));
    expect(within(card).queryByRole('alert')).toBeNull();
    // The failed read asked for v20 and so did the retry; the next click asks for the page after it.
    expect(calls.filter((c) => c.path === PATH('helpful')).map((c) => c.query.get('cursor'))).toEqual([null, 'v20', 'v20']);
    await user.click(within(card).getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(rows(card)).toHaveLength(26));
    expect(calls.filter((c) => c.path === PATH('helpful')).pop()?.query.get('cursor')).toBe('v23');
  });

  it('leaves the judges list as it was: the list reads no verdicts', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges' });
    // The judge's own link, and its rubric's tag of the same name.
    await waitFor(() => expect(screen.getAllByRole('link', { name: 'tone' }).some((a) => a.classList.contains('dtbl-link'))).toBe(true));
    expect(calls.some((c) => c.path.endsWith('/verdicts'))).toBe(false);
    expect(screen.queryByRole('heading', { name: 'Recent verdicts' })).toBeNull();
  });
});

describe('the words of a verdict', () => {
  const v = { at: '2026-11-24T09:00:00Z', version: 1, state: 'scored' as const };

  it('says the choice, a value, or why there is none', () => {
    expect(choiceWords({ ...v, choice: 'warm', value: 1 })).toBe('warm');
    expect(choiceWords({ ...v, value: 0.75 })).toBe('0.75');
    expect(choiceWords({ ...v, state: 'grader_error' })).toBe('Could not score');
    expect(choiceWords({ ...v, state: 'unscored' })).toBe('Not scored');
    expect(choiceWords(v)).toBe('');
  });

  it('says how many held-out verdicts are left out', () => {
    expect(leftOutLine(1)).toBe('1 held-out verdict is left out: your key may not see held-out answers.');
    expect(leftOutLine(3)).toBe('3 held-out verdicts are left out: your key may not see held-out answers.');
  });

  it('says a version not yet trusted does not count', () => {
    expect(NOT_COUNTED).toBe('Shown and not counted: this version is not trusted yet.');
  });

  it('links a case on its run', () => {
    expect(caseHref('run-q2', 'c12')).toBe('#/evals/runs/run-q2?case=c12');
    expect(caseHref('run 1', 'a/b')).toBe('#/evals/runs/run%201?case=a%2Fb');
  });
});
