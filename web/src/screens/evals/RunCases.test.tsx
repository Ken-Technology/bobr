// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { duration, money, NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { candidatesOf, type RunCasePage } from './evals';
import { calibrationRoute, explains, fixtures, runs } from './fixtures';
import { casePage } from './fixtures.cases';

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a rule is read from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures, calibrationRoute] });
const answer = (method: string, path: string | RegExp, body: unknown, status = 200): FixtureRoute => ({ method, path, reply: () => ({ status, body }) });
// The cases are the kit's table: a row per case, the open case in a row of its own under its row.
const rows = () => [...document.querySelectorAll<HTMLElement>('table[aria-label="Cases"] > tbody > tr.dtbl-row')];
// A row's id is its title: the name alone when a pill follows it.
const idOf = (r: HTMLElement) => (r.querySelector('th .dtbl-n') ?? r.querySelector('th'))!.textContent;
const ids = () => rows().map(idOf);
const row = (id: string) => rows().find((r) => idOf(r) === id)!;
const cell = (r: HTMLElement, i: number) => r.children[i].querySelector('.dtbl-v')!.textContent;
// scoreOf is an answer's mark and its score: the kit's status icon, named by the kit's word, before the number.
const scoreOf = (answer: HTMLElement) => {
  const n = answer.querySelector('.cs-n')!;
  const mark = within(n as HTMLElement).getByRole('img');
  return [mark.getAttribute('aria-label'), mark.getAttribute('data-tone'), n.textContent];
};
const detail = (id: string) => screen.findByRole('region', { name: `Case ${id}` });
const caseCalls = (calls: ApiRequest[], runId: string) => calls.filter((c) => c.path === `/admin/v1/eval/runs/${runId}/cases`);
// paged answers a run's cases 20 to a page whatever the limit asked, so 34 cases take two pages.
const paged = (runId: string, hidden = 0, measure?: RunCasePage['measure']): FixtureRoute => ({
  method: 'GET',
  path: `/admin/v1/eval/runs/${runId}/cases`,
  reply: (req) => ({ body: casePage(runId, { show: req.query.get('show') ?? undefined, cursor: req.query.get('cursor') ?? undefined, limit: 20 }, hidden, measure) }),
});
// judged answers a run's cases as the server does once its judge counts: pass and fail on the full score, so on
// run-q2 c12 and c18 fail on the default variant and c14 on the concise one. The demo's run-q2 reads the code score.
const judged = (runId: string): FixtureRoute => ({
  method: 'GET',
  path: `/admin/v1/eval/runs/${runId}/cases`,
  reply: (req) => ({
    body: casePage(runId, { show: req.query.get('show') ?? undefined, cursor: req.query.get('cursor') ?? undefined, limit: Number(req.query.get('limit') || 50) }, 0, 'score'),
  }),
});

describe('a run: cases', () => {
  it('shows each case with its input, expected answer and each answer on one line', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    const table = await screen.findByRole('table', { name: 'Cases' });
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(ids().slice(0, 3)).toEqual(['c01', 'c02', 'c03']);
    const cands = candidatesOf(runs['run-q2']);
    expect([...table.querySelectorAll('thead th[scope="col"]')].map((th) => th.textContent)).toEqual(['Case', 'Input', 'Expected', ...cands]);
    // A candidate's column is headed by its name, in the text face: only the case's id is in the code font.
    expect([...table.querySelectorAll('thead th[scope="col"] .cs-cand')].map((e) => e.textContent)).toEqual(cands);
    expect(table.querySelector('thead .mono')).toBeNull();
    expect(cell(row('c11'), 2)).toBe('[q11] Can I change my billing address?');
    expect(cell(row('c11'), 3)).toBe('Answer 11: point to the help page.');
    expect(cell(row('c12'), 3)).toBe(NONE);

    const c12 = row('c12');
    expect(within(c12).getByText('Changed')).toBeTruthy();
    expect(within(row('c01')).queryByText('Changed')).toBeNull();
    const base = c12.children[4 + cands.indexOf('variant:default')] as HTMLElement;
    expect(base.querySelector('.cs-1')!.textContent).toBe('GOOD question. I cannot help with that.');
    expect(scoreOf(base)).toEqual(['Failed', 'fail', '0.000']);
    expect(base.querySelector('.cs-fl')!.textContent).toBe('did not pass helpful/helpful');
    const other = c12.children[4 + cands.indexOf('variant:concise')] as HTMLElement;
    expect(other.querySelector('.cs-1')!.textContent).toBe('GOOD reply');
    expect(scoreOf(other)).toEqual(['Passed', 'ok', '1.000']);
    expect(other.querySelector('.cs-fl')).toBeNull();

    const c05 = row('c05').children[4] as HTMLElement;
    expect(within(c05).getByText('No score').getAttribute('data-tone')).toBe('warn');
    expect(c05.querySelector('.cs-fl')!.textContent).toBe('could not grade helpful/helpful');
    expect(screen.queryByText(/ of 34 cases$/)).toBeNull();
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  // On a phone a row is two lines, and each value of the second has its column's name before it: without it both
  // sides' answers ran together with nothing to say whose each was.
  it("names each side's answer with its candidate on a phone row", async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const cands = candidatesOf(runs['run-q2']);
    const cells = [...row('c12').querySelectorAll<HTMLElement>(':scope > td:not(.dtbl-ck)')];
    expect(cells.map((td) => td.querySelector('.dtbl-lbl')!.textContent)).toEqual(['Input', 'Expected', ...cands]);
    expect(cells.every((td) => td.classList.contains('dtbl-named'))).toBe(true);
    expect(cells.slice(2).map((td) => td.querySelector('.dtbl-lbl .cs-cand')?.textContent)).toEqual(cands);
  });

  it("shows an answer's error and its kind in words, as the kit's failing mark", async () => {
    const page = casePage('run-q2');
    const first = page.cases[0];
    page.cases = [{ ...first, answers: first.answers.map((a) => ({ ...a, status: 'error' as const, error: 'rate_limit', first_line: '', score: null, passed: null })) }];
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', page)]);
    await waitFor(() => expect(ids()).toEqual([first.case]));
    const one = row(first.case).children[4] as HTMLElement;
    expect(within(one).getByText('Error: rate limit').getAttribute('data-tone')).toBe('fail');
    expect(within(one).getByText('No answer')).toBeTruthy();
  });

  it('keeps a long case id in its column, whole in its title', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const title = row('c01').querySelector('th')!;
    expect(title.getAttribute('title')).toBe('c01');
    expect(title.classList.contains('dtbl-cut')).toBe(true);
  });

  it('keeps the cases that changed, failed or errored, with a count for each, and leaves the address alone', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const seg = screen.getByRole('group', { name: 'Show cases' });
    expect([...seg.querySelectorAll('button')].map((b) => b.textContent)).toEqual(['All 34', 'Changed 3', 'Failed 3', 'Errors 1']);
    expect(caseCalls(calls, 'run-q2')[0].query.get('show')).toBe('all');

    await user.click(within(seg).getByRole('button', { name: 'Changed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    expect(caseCalls(calls, 'run-q2').at(-1)!.query.get('show')).toBe('changed');
    await user.click(within(seg).getByRole('button', { name: 'Errors 1' }));
    await waitFor(() => expect(ids()).toEqual(['c05']));
    expect(window.location.hash).toBe('#/evals/runs/run-q2');
  });

  it('says which checks did not pass and which could not grade, apart', async () => {
    const cands = candidatesOf(runs['run-q2']);
    const page = casePage('run-q2');
    const first = page.cases[0];
    page.cases = [{
      ...first,
      answers: first.answers.map((a) => (a.candidate === cands[0]
        ? { ...a, score: 0.5, passed: false, failed: ['good'], grader_errors: ['helpful/answers'] }
        : { ...a, score: 1, passed: true, failed: undefined, grader_errors: ['tone'] })),
    }];
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', page)]);
    await waitFor(() => expect(ids()).toEqual([first.case]));
    const words = (i: number) => [...(row(first.case).children[4 + i] as HTMLElement).querySelectorAll('.cs-fl')].map((e) => e.textContent);
    expect(words(0)).toEqual(['did not pass good', 'could not grade helpful/answers']);
    expect(words(1)).toEqual(['could not grade tone']);
  });

  // While a judge does not count, the result reads the code checks, and the cases answer says it read them too.
  it('says in its heading when pass and fail read the code checks', async () => {
    at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', { ...casePage('run-q2'), measure: 'code_score' })]);
    const heading = await screen.findByRole('heading', { name: 'Cases' });
    expect(await within(heading.parentElement!).findByText('Pass and fail on the code checks')).toBeTruthy();
    // The title, the note and the filter are the header of the card that holds the table.
    expect(heading.parentElement!.classList.contains('card-h')).toBe(true);
    expect(heading.closest('.card')).toBe((await screen.findByRole('table', { name: 'Cases' })).closest('.card'));
    expect(within(heading.parentElement!).getByRole('group', { name: 'Show cases' })).toBeTruthy();
  });

  // The demo's run-q2 passed on the code checks while helpful is advisory: its cases say the same, every case
  // passing on its code score. A judge's error is shown on its case but not counted, so no case errs.
  it('passes and fails the demo run on the measure its result reads', async () => {
    at('#/evals/runs/run-q2');
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect([...screen.getByRole('group', { name: 'Show cases' }).querySelectorAll('button')].map((b) => b.textContent))
      .toEqual(['All 34', 'Changed 0', 'Failed 0', 'Errors 0']);
    expect(screen.getByText('Pass and fail on the code checks')).toBeTruthy();
    const c05 = row('c05').children[4] as HTMLElement;
    expect(scoreOf(c05)).toEqual(['Passed', 'ok', '1.000']);
  });

  it('says nothing of the score it read when it is the full score', async () => {
    at('#/evals/runs/run-q2', [judged('run-q2')]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(screen.queryByText('Pass and fail on the code checks')).toBeNull();
  });

  it('says a run that has scored no case yet has no results, with no filter and no step to take', async () => {
    const none = { ...casePage('run-q3', {}), cases: [], counts: { all: 0, changed: 0, failed: 0, errors: 0, hidden: 0 }, next_cursor: undefined };
    at('#/evals/runs/run-q3', [answer('GET', '/admin/v1/eval/runs/run-q3/cases', none)]);
    const empty = (await screen.findByText('No results yet')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe('Each case shows here with its result once the run has scored it.');
    expect(empty.querySelector('.empty-a')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Show cases' })).toBeNull();
  });

  it('says when no case is left by the filter', async () => {
    const { user } = at('#/evals/runs/run-q3');
    await waitFor(() => expect(ids()).toHaveLength(9));
    await user.click(screen.getByRole('button', { name: 'Changed 0' }));
    // The kit's empty state: which filter is empty, what it lists, and the way back to every case.
    const empty = (await screen.findByText('No case changed against the baseline')).closest('.empty')!;
    expect(empty.querySelector('.empty-b')!.textContent).toBe('A case whose pass or fail differs from the baseline shows here.');
    expect(screen.queryByRole('table', { name: 'Cases' })).toBeNull();
    await user.click(within(empty as HTMLElement).getByRole('button', { name: 'Show all cases' }));
    await waitFor(() => expect(ids()).toHaveLength(9));
    expect(document.querySelector('.cs-card .empty')).toBeNull();
  });

  it('reads 50 cases at a time, adds the next page, and starts again for a new filter', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', [paged('run-q2', 0, 'score')]);
    await waitFor(() => expect(ids()).toHaveLength(20));
    const first = caseCalls(calls, 'run-q2')[0];
    expect(first.query.get('limit')).toBe('50');
    expect(first.query.get('cursor')).toBeNull();
    expect(screen.getByRole('status').textContent).toBe('20 of 34 cases');

    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(caseCalls(calls, 'run-q2')[1].query.get('cursor')).toBe(casePage('run-q2', { limit: 20 }).next_cursor);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Failed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    expect(caseCalls(calls, 'run-q2').at(-1)!.query.get('cursor')).toBeNull();
  });

  it('loads at most 50 more cases at a time', async () => {
    const page = casePage('run-q2');
    const many = { ...page, counts: { ...page.counts, all: 120 }, next_cursor: 'c40' };
    const { calls, user } = at('#/evals/runs/run-q2', [answer('GET', '/admin/v1/eval/runs/run-q2/cases', many)]);
    const more = await screen.findByRole('button', { name: 'Load more' });
    expect(screen.getByRole('status').textContent).toBe('34 of 120 cases');
    await user.click(more);
    await waitFor(() => expect(caseCalls(calls, 'run-q2')).toHaveLength(2));
    expect(caseCalls(calls, 'run-q2')[1].query.get('limit')).toBe('50');
    expect(caseCalls(calls, 'run-q2')[1].query.get('cursor')).toBe('c40');
  });

  it('drops the answer to an older filter, and keeps the counts while a new one reads', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const slowChanged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/eval/runs/run-q2/cases',
      reply: async (req) => {
        const show = req.query.get('show') ?? undefined;
        if (show === 'changed') await held;
        return { body: casePage('run-q2', { show }, 0, 'score') };
      },
    };
    const { user } = at('#/evals/runs/run-q2', [slowChanged]);
    await waitFor(() => expect(ids()).toHaveLength(34));
    const seg = screen.getByRole('group', { name: 'Show cases' });

    await user.click(within(seg).getByRole('button', { name: 'Changed 3' }));
    // The loaded pages go at once; the filter and its counts stay, and no empty state shows while it reads.
    await waitFor(() => expect(ids()).toEqual([]));
    expect([...screen.getByRole('group', { name: 'Show cases' }).querySelectorAll('button')].map((b) => b.textContent))
      .toEqual(['All 34', 'Changed 3', 'Failed 3', 'Errors 1']);
    expect(screen.queryByText('No case changed against the baseline')).toBeNull();

    await user.click(within(seg).getByRole('button', { name: 'Errors 1' }));
    await waitFor(() => expect(ids()).toEqual(['c05']));
    release();
    await held;
    await new Promise((r) => setTimeout(r, 20));
    expect(ids()).toEqual(['c05']);
    expect(within(seg).getByRole('button', { name: 'Errors 1' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('opens a case in place under its row, without a new history entry', async () => {
    const { user } = at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    const depth = history.length;
    await user.click(row('c12').children[2] as HTMLElement);
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c12');
    expect(history.length).toBe(depth);
    const d = await detail('c12');
    expect(row('c12').nextElementSibling!.contains(d)).toBe(true);
    expect(row('c12').nextElementSibling!.className).toBe('dtbl-sub');
    expect(row('c12').classList.contains('on')).toBe(true);
    expect(row('c12').getAttribute('aria-current')).toBe('true');

    // The case as dataset support-gold holds it: c12 asks its question and expects nothing.
    // The question and each answer are the kit's message cards, as a step's input and output are on the trace page.
    const asked = await within(d).findByText('[q12] How do I cancel my plan?');
    expect(asked.closest('article')!.getAttribute('aria-label')).toBe('User message');
    expect(d.querySelector('.ev-expected')).toBeNull();
    expect(within(d).getByRole('heading', { name: 'Answers', level: 3 })).toBeTruthy();
    const text = within(d).getByText('GOOD question. I cannot help with that.');
    expect(text.closest('article')!.getAttribute('aria-label')).toBe('Assistant message');
    expect(within(d).getAllByRole('article', { name: 'Assistant message' })).toHaveLength(1);
    const helpful = within(d).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    // run-q1 passes and fails on the code checks: the judge's check is shown and not counted. It has the mark the
    // code check over it has, at the same place, so its "no" is told from a "yes" at a glance; the mark's name and
    // the words after it say it does not count.
    const no = within(helpful).getByRole('img', { name: 'Failed, not counted' });
    expect(no.getAttribute('data-tone')).toBe('fail');
    expect(helpful.querySelector('.ev-sch')!.firstElementChild!.contains(no)).toBe(true);
    expect(within(helpful).getByText('Not counted')).toBeTruthy();
    // A check's source is a kind, not a state: a neutral chip, never violet.
    expect(within(helpful).getByText('Judge').className).toBe('chip sm');
    expect(within(helpful).getByText('0.000')).toBeTruthy();
    // The check's name is said once: its criterion has the same name.
    expect(within(helpful).getAllByText('helpful')).toHaveLength(1);
    expect(within(helpful).queryByText('The reply does not answer the question.')).toBeNull();
    const format = within(d).getByText('format', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(format).getByRole('img', { name: 'Passed' }).getAttribute('data-tone')).toBe('ok');
    expect(format.querySelector('.ev-sch')!.firstElementChild!.contains(within(format).getByRole('img'))).toBe(true);
    expect(within(format).getByText('Code').className).toBe('chip sm');
    // run-q1 has no baseline, so no gate to say the judge is left out of.
    // Who scored it is the judge's own tag, a link to the judge, after the plain words "scored by".
    const by = d.querySelector('.ev-by') as HTMLElement;
    expect(by.textContent).toBe('scored by helpful');
    const judge = within(by).getByRole('link', { name: 'helpful' });
    expect(judge.getAttribute('href')).toBe('#/judges/helpful');
    expect(judge.className).toBe('chip ol sm');
    // What the answer cost and how long it took are the kit's measure chips, neutral: the case's state is not about them.
    // The cost has the precision the case's answers share, so its digits are of one width (nums).
    expect([...d.querySelectorAll('.ev-ms > .chip')].map((c) => [c.textContent, c.className])).toEqual([
      [money(0.0021), 'chip sm nums'], [duration(820), 'chip sm'],
    ]);
    // The side's verdict is its row's, at the head of its column: no second mark says the call succeeded.
    expect(within(d).queryByText('Success')).toBeNull();
    expect(within(d).queryByText('Scored')).toBeNull();
    const head = d.querySelector('.ev-colh') as HTMLElement;
    expect(scoreOf(head)).toEqual(scoreOf(row('c12').children[4] as HTMLElement));

    // The judge's reasons come after the answer and its checks, labelled.
    const why = within(d).getByRole('heading', { name: 'Why the judge scored it this way', level: 4 }).parentElement as HTMLElement;
    expect(text.compareDocumentPosition(why) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(helpful.compareDocumentPosition(why) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // The judge is named once, as its tag with the version that scored: a link to the judge.
    const tags = within(why).getAllByRole('link');
    expect(tags.map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['helpful v2', '#/judges/helpful', 'chip ol sm']]);
    expect(within(why).getByText('model v1')).toBeTruthy();
    expect(within(why).getByText('The reply does not answer the question.')).toBeTruthy();

    // One case is open at a time; a click on the open row closes it.
    await user.click(row('c18').children[2] as HTMLElement);
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c18');
    expect(await detail('c18')).toBeTruthy();
    expect(screen.queryByRole('region', { name: 'Case c12' })).toBeNull();
    await user.click(row('c18').children[2] as HTMLElement);
    expect(window.location.hash).toBe('#/evals/runs/run-q1');
    await waitFor(() => expect(screen.queryByRole('region', { name: /^Case / })).toBeNull());
    expect(history.length).toBe(depth);
  });

  // c12 of the demo's run-q2 showed a green check and 1.000 on both sides of its row, and once opened
  // "Success, score 0.000" and a red cross on the judge's "no" under it. The row reads the code checks' score, as
  // the heading says; the opened case now reads the same field, once per side.
  it('gives each side of an opened case the verdict its row shows, and no mark that contradicts it', async () => {
    const { user } = at('#/evals/runs/run-q2');
    await waitFor(() => expect(ids()).toHaveLength(34));
    const c12 = row('c12');
    const rowSays = [scoreOf(c12.children[4] as HTMLElement), scoreOf(c12.children[5] as HTMLElement)];
    expect(rowSays).toEqual([['Passed', 'ok', '1.000'], ['Passed', 'ok', '1.000']]);
    await user.click(c12.children[2] as HTMLElement);
    const d = await detail('c12');
    await within(d).findByRole('heading', { name: 'Answers', level: 3 });
    const sides = [...d.querySelectorAll<HTMLElement>('.ev-col')];
    expect(sides.map((s) => s.querySelector('.ev-colh .ev-cand')!.textContent)).toEqual(candidatesOf(runs['run-q2']));
    expect(d.querySelector('.ev-colh .mono')).toBeNull();
    // One verdict per side, the row's own, at the head of its column, with what it read.
    expect(sides.map((s) => scoreOf(s.querySelector('.ev-colh') as HTMLElement))).toEqual(rowSays);
    expect(sides.map((s) => s.querySelector('.ev-colh')!.textContent)).toEqual(['variant:default1.000on the code checks', 'variant:concise1.000on the code checks']);
    // Under the head each check has its mark: the code check, which counts, and the judge's, named as not counted.
    // The judge said no to the default's answer and yes to the concise one's: the two rows do not look alike.
    const marks = (side: HTMLElement) => [...side.querySelectorAll('[role="img"]')].map((m) => [m.closest('.ev-colh, .ev-sc')!.className.split(' ')[0], m.getAttribute('aria-label'), m.getAttribute('data-tone')]);
    expect(marks(sides[0])).toEqual([['ev-colh', 'Passed', 'ok'], ['ev-sc', 'Passed', 'ok'], ['ev-sc', 'Failed, not counted', 'fail']]);
    expect(marks(sides[1])).toEqual([['ev-colh', 'Passed', 'ok'], ['ev-sc', 'Passed', 'ok'], ['ev-sc', 'Passed, not counted', 'ok']]);
    for (const side of sides) expect(side.textContent).not.toContain('Success');
    // Its score is there, named as what it is, and not counted.
    const judge = within(sides[0]).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(judge.textContent).toBe('helpfulJudgeno0.000Not counted');
    expect(within(sides[0]).getByText('Score with the judge 0.000, not counted')).toBeTruthy();
  });

  it('reads the verdict of a case the list does not hold from the same field', async () => {
    // Page 1 of 20 does not hold c30: it opens pinned above the table, with no row to read.
    at('#/evals/runs/run-q2?case=c30', [paged('run-q2')]);
    const d = await detail('c30');
    await within(d).findByRole('heading', { name: 'Answers', level: 3 });
    const heads = [...d.querySelectorAll<HTMLElement>('.ev-colh')];
    expect(heads.map(scoreOf)).toEqual([['Passed', 'ok', '1.000'], ['Passed', 'ok', '1.000']]);
  });

  it('keeps the header of the cases in view while they scroll, for a run whose columns fit', async () => {
    at('#/evals/runs/run-q2');
    await waitFor(() => expect(ids()).toHaveLength(34));
    const table = screen.getByRole('table', { name: 'Cases' });
    expect(table.classList.contains('sticky')).toBe(true);
    // The table is then not its own sideways scroll box, so its columns share the card's width.
    expect(await cssOf('run-cases.css')).toMatch(/\.cs-card > \.dtbl-wrap > \.dtbl\.sticky\{min-width:0\}/);
    // A case opened from its address stops right under the header: the header's own height, so no strip of the
    // row above shows between them.
    expect(await cssOf('run-cases.css')).toMatch(/\.dtbl\.sticky > tbody > \.dtbl-row\{scroll-margin-top:36px\}/);
  });

  it('sets an answer and a reason in the text face: the code face is for ids', async () => {
    const css = [await cssOf('run-cases.css'), await cssOf('evals.css')].join('\n');
    expect(css).not.toMatch(/\.cs-1\{[^}]*font-family:var\(--mono\)/);
    expect(css).not.toMatch(/\.ev-text\{[^}]*font-family:var\(--mono\)/);
    expect(css).not.toMatch(/\.cs-n b\{[^}]*font-family:var\(--mono\)/);
  });

  it('words a failed answer and its kind in the opened case', async () => {
    const e = explains['run-q1']['c12'];
    const failed = { ...e, results: e.results.map((r) => ({ ...r, status: 'error' as const, error_kind: 'rate_limit', state: 'unscored' as const, score: null })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', failed)]);
    const d = await detail('c12');
    const failedMarks = await within(d).findAllByText('Error: rate limit');
    expect(failedMarks.map((e) => e.getAttribute('data-tone'))).toEqual(failedMarks.map(() => 'fail'));
    expect(within(d).getAllByText('Unscored').length).toBeGreaterThan(0);
    expect(within(d).queryByText('error: rate_limit')).toBeNull();
  });

  it('opens the focused row on Enter, and closes it on Space', async () => {
    const { user } = at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(row('c07').tabIndex).toBe(0);
    row('c07').focus();
    await user.keyboard('{Enter}');
    expect(window.location.hash).toBe('#/evals/runs/run-q1?case=c07');
    await detail('c07');
    row('c07').focus();
    await user.keyboard(' ');
    expect(window.location.hash).toBe('#/evals/runs/run-q1');
  });

  it('opens the case the address names and scrolls to it', async () => {
    const before = Element.prototype.scrollIntoView;
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    try {
      at('#/evals/runs/run-q1?case=c18');
      await detail('c18');
      await waitFor(() => expect(scrolled.mock.contexts).toContain(row('c18')));
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it("scrolls nowhere on a person's own open or close, and to a case a flip's link names", async () => {
    const before = Element.prototype.scrollIntoView;
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    try {
      const { user } = at('#/evals/runs/run-q2');
      await waitFor(() => expect(ids()).toHaveLength(34));
      await user.click(row('c03').children[3] as HTMLElement);
      await detail('c03');
      await user.click(row('c03').children[2] as HTMLElement);
      expect(window.location.hash).toBe('#/evals/runs/run-q2');
      expect(scrolled).not.toHaveBeenCalled();

      // The paired diff's flips link to their cases: the case opens in place and is scrolled to.
      await user.click(await screen.findByRole('link', { name: 'c14' }));
      expect(window.location.hash).toBe('#/evals/runs/run-q2?case=c14');
      await detail('c14');
      await waitFor(() => expect(scrolled.mock.contexts).toContain(row('c14')));
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it('pins an open case the list leaves out above the table, and closes it', async () => {
    const { user } = at('#/evals/runs/run-q2?case=c01', [judged('run-q2')]);
    const inRow = await detail('c01');
    expect(row('c01').nextElementSibling!.contains(inRow)).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Changed 3' }));
    await waitFor(() => expect(ids()).toEqual(['c12', 'c14', 'c18']));
    const pin = (await detail('c01')).closest('.cs-pin') as HTMLElement;
    expect(within(pin).getByText('Not in the list below')).toBeTruthy();
    await user.click(within(pin).getByRole('button', { name: 'Close' }));
    expect(window.location.hash).toBe('#/evals/runs/run-q2');
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Case c01' })).toBeNull());
  });

  it('says when a case has no result', async () => {
    at('#/evals/runs/run-q1?case=c99');
    const none = (await within(await detail('c99')).findByText('No result for case c99 in this run')).closest('.empty') as HTMLElement;
    expect(within(none).getByRole('link', { name: 'All its cases' }).getAttribute('href')).toMatch(/^#\/evals\/runs\/[^?]+$/);
  });

  it('explains a held-out case it may not show', async () => {
    at('#/evals/runs/run-q1?case=c09', [
      answer('GET', '/admin/v1/eval/runs/run-q1/results/c09', { error: { code: 'forbidden', message: 'held-out case' } }, 403),
    ]);
    const d = await detail('c09');
    expect(await within(d).findByText('This is a held-out case. Its detail is for people signed in and admin keys.')).toBeTruthy();
    expect(d.querySelector('.ev-out')).toBeNull();
    expect(within(d).queryByText('held-out case')).toBeNull();
  });

  it('says how many held-out cases are left out', async () => {
    at('#/evals/runs/run-q1', [paged('run-q1', 6)]);
    expect(await screen.findByText('6 held-out cases are left out: their ids and detail are for people signed in and admin keys.')).toBeTruthy();
    cleanup();
    at('#/evals/runs/run-q1');
    await waitFor(() => expect(ids()).toHaveLength(34));
    expect(screen.queryByText(/held-out cases? (is|are) left out/)).toBeNull();
  });
});

describe('a run: one case opened', () => {
  it("shows a case's expected answer", async () => {
    at('#/evals/runs/run-q1?case=c11');
    const d = await detail('c11');
    expect(await within(d).findByText('[q11] Can I change my billing address?')).toBeTruthy();
    expect(within(d.querySelector('.ev-expected') as HTMLElement).getByText('Answer 11: point to the help page.')).toBeTruthy();
  });

  it('says a judge the gate leaves out scored the case, not that it decided it', async () => {
    at('#/evals/runs/run-q2?case=c12');
    const d = await detail('c12');
    await waitFor(() => expect([...d.querySelectorAll('.ev-by')].map((e) => e.textContent)).toEqual(Array(2).fill('scored by helpful (advisory, not in the gate)')));
    expect(within(d).getAllByRole('link', { name: 'helpful' }).map((a) => a.getAttribute('href'))).toContain('#/judges/helpful');
    expect(within(d).queryByText(/decided by/)).toBeNull();
  });

  it('says a code scorer decided the case', async () => {
    at('#/evals/runs/run-smoke-1?case=c01');
    // A code check has no page of its own: its name is plain text.
    const by = await within(await detail('c01')).findByText('decided by format');
    expect(by.className).toBe('ev-by');
    expect(by.querySelector('a')).toBeNull();
  });

  it('shows a grader error as a grader error, never as a pass or a fail', async () => {
    at('#/evals/runs/run-q1?case=c05');
    const d = await detail('c05');
    expect(await within(d).findByText('the judge answered text that is not JSON')).toBeTruthy();
    const errors = within(d).getAllByText('Grader error');
    expect(errors.length).toBeGreaterThan(0);
    expect(errors.every((e) => e.getAttribute('data-tone') === 'warn')).toBe(true);
    const helpful = within(d).getByText('helpful', { selector: '.ev-sch b' }).closest('.ev-sc') as HTMLElement;
    expect(within(helpful).queryByRole('img')).toBeNull();
    expect(within(d).queryByRole('heading', { name: 'Why the judge scored it this way' })).toBeNull();
    expect(d.textContent).not.toMatch(/\b(pass|passed|passes|fail|failed|fails)\b/i);
  });

  it('renders text as text', async () => {
    const bad = '<img src=x onerror=alert(1)>';
    const e = explains['run-q1'].c12;
    const evil = { ...e, results: e.results.map((r) => ({ ...r, output: { ...r.output!, content: [{ type: 'text', text: bad }] } })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', evil)]);
    const d = await detail('c12');
    expect(await within(d).findByText(bad)).toBeTruthy();
    expect(d.querySelector('img')).toBeNull();
  });

  it("shows an expected answer that is not text as rows, never as JSON", async () => {
    const e = explains['run-q1'].c12;
    const withExpected = { ...e, case: { ...e.case!, expected: { intent: 'cancel', steps: ['open settings', 'press cancel'] } } };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', withExpected)]);
    const d = await detail('c12');
    const box = (await within(d).findByRole('heading', { name: 'Expected', level: 3 })).closest('.ev-expected') as HTMLElement;
    expect(within(box).getByText('intent', { selector: 'dt' }).nextElementSibling!.textContent).toBe('cancel');
    expect([...box.querySelectorAll('.vr-list > .vr-row > dd')].map((x) => x.textContent)).toEqual(['open settings', 'press cancel']);
    expect(box.textContent).not.toMatch(/[{}[\]]|":/);
  });

  it('shows another output as not stored', async () => {
    const e = explains['run-q1'].c12;
    const none = { ...e, results: e.results.map((r) => ({ ...r, output: null })) };
    at('#/evals/runs/run-q1?case=c12', [answer('GET', '/admin/v1/eval/runs/run-q1/results/c12', none)]);
    expect(await within(await detail('c12')).findByText('Output not stored')).toBeTruthy();
  });

  it('a trace case shows its steps and opens the trace', async () => {
    const id = '0af7651916cd43dd8448eb211c80319c';
    const base = explains['run-q1']['c12'];
    const explain = {
      case: {
        ...base.case, id: `t-${id}`, meta: { trace_id: id },
        trace: {
          trace_id: id, input: 'Where is order 1234?', output: 'Order 1234 ships today.', duration_ms: 2000, cost_usd: 0.5,
          steps: [
            { span_id: '00f067aa0ba90202', depth: 1, type: 'tool', name: 'execute_tool lookup_order', status: 'ok', latency_ms: 300, cost_usd: 0 },
            { span_id: '00f067aa0ba90204', depth: 1, type: 'tool', name: 'execute_tool refund', status: 'error', latency_ms: 500, cost_usd: 0 },
          ],
        },
      },
      results: base.results.map((r) => ({ ...r, case_id: `t-${id}` })),
    };
    const hash = `#/evals/runs/run-q1?case=t-${id}`;
    const explainRoute = answer('GET', `/admin/v1/eval/runs/run-q1/results/t-${id}`, explain);
    const { calls } = at(hash, [explainRoute, answer('GET', '/admin/v1/traces', { traces: [{ trace_id: id }] })]);
    const d = await detail(`t-${id}`);
    const steps = await within(d).findByRole('list', { name: 'Steps' });
    expect(within(d).getByRole('heading', { name: 'Steps', level: 3 })).toBeTruthy();
    expect(within(steps).getAllByRole('listitem')).toHaveLength(2);
    const open = await within(d).findByRole('link', { name: 'Open trace' });
    expect(open.getAttribute('href')).toBe(`#/traces/t/${id}`);
    const read = calls.find((c) => c.path === '/admin/v1/traces');
    expect(read?.query.get('q')).toBe(`trace_id:${id}`);
    expect(read?.query.get('limit')).toBe('1');

    cleanup();
    at(hash, [explainRoute, answer('GET', '/admin/v1/traces', { traces: [] })]);
    const gone = await detail(`t-${id}`);
    expect(await within(gone).findByText('Trace no longer kept')).toBeTruthy();
    expect(within(gone).queryByRole('link', { name: 'Open trace' })).toBeNull();
  });
});
