// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderSettled, renderWithApp } from '../../test/render';
import { checkName, differenceWords, KIND_WORDS, passedText, type RunCheckRow, type RunCheckSide } from './checks';
import type { EvalRunDetail, RunTested } from './evals';
import { fixtures, runs } from './fixtures';
import { runTested } from './fixtures.tested';

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures] });
const checksAnswer = (id: string, reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'GET', path: `/admin/v1/eval/runs/${id}/checks`, reply });
const rowsAnswer = (id: string, checks: RunCheckRow[]) => checksAnswer(id, () => ({ body: { run: id, item_pass: 0.5, checks } }));
const runAnswer = (run: EvalRunDetail): FixtureRoute => ({ method: 'GET', path: `/admin/v1/eval/runs/${run.id}`, reply: () => ({ body: run }) });
const side = (candidate: string, cases: number, passed: number, errors = 0, mean: number | null = cases ? passed / cases : null): RunCheckSide =>
  ({ candidate, cases, passed, errors, mean });
const D = 'variant:default';
const C = 'variant:concise';

const table = () => screen.findByRole('table', { name: 'Results by check' });
// The table is the kit's: the row of column names, each side's its candidate, under a row of the roles.
const heads = (t: HTMLElement) => [...t.querySelectorAll('thead .dtbl-hd th')].map((th) => th.querySelector('.rc-col')?.textContent ?? th.textContent);
// roles are the words over the sides, each with how many columns it stands over.
const roles = (t: HTMLElement) => [...t.querySelectorAll<HTMLTableCellElement>('thead .dtbl-grp th')].map((th) => [th.textContent, th.colSpan]);
const body = (t: HTMLElement) => [...t.querySelectorAll<HTMLTableRowElement>('tbody tr.dtbl-row:not(.rc-tot)')];
const nameOf = (tr: HTMLTableRowElement) => tr.querySelector('.rc-name')!.textContent;
// A cell's value is its .dtbl-v, without the label a phone card shows.
const valueOf = (el: Element) => (el.querySelector('.dtbl-v') ?? el).textContent;
const kindOf = (tr: HTMLTableRowElement) => valueOf(tr.children[1]);
// A row's cells are the check, its kind, a cell per side, then the difference when the run has two sides.
const sideCount = (tr: HTMLTableRowElement) => tr.closest('table')!.querySelectorAll('thead .rc-col').length;
const sidesOf = (tr: HTMLTableRowElement) => [...tr.children].slice(2, 2 + sideCount(tr)) as HTMLElement[];
const counts = (tr: HTMLTableRowElement) => sidesOf(tr).map((td) => td.querySelector('.rc-n')?.textContent ?? valueOf(td));
const diffCell = (tr: HTMLTableRowElement) => tr.children[2 + sideCount(tr)] as HTMLElement | undefined;
const diffOf = (tr: HTMLTableRowElement) => { const d = diffCell(tr); return d ? valueOf(d) : undefined; };

describe('a run: results by check', () => {
  it('shows each check with each side, under its heading', async () => {
    at('#/evals/runs/run-q2');
    const t = await table();
    const heading = screen.getByRole('heading', { level: 2, name: 'Results by check' });
    expect(heading.parentElement!.className).toBe('card-h');
    expect(heading.closest('.card')).toBe(t.closest('.card'));
    expect(heads(t)).toEqual(['Check', 'Kind', D, C, 'Difference']);
    expect(roles(t)).toEqual([['Baseline', 1], ['Candidate', 1]]);
    // A side is headed by its candidate's name, in the text face.
    expect([...t.querySelectorAll('thead .rc-col')].map((e) => e.textContent)).toEqual([D, C]);
    expect(t.querySelector('thead .mono')).toBeNull();

    const [format, judge, people] = body(t);
    expect(body(t)).toHaveLength(3);
    expect([nameOf(format), kindOf(format), ...counts(format), diffOf(format)]).toEqual(['format', 'Code', '34 of 34', '34 of 34', 'Same']);
    expect([nameOf(judge), kindOf(judge), ...counts(judge), diffOf(judge)]).toEqual(['helpful', 'Judge', '31 of 33', '32 of 33', 'not counted']);
    // helpful is not trusted yet: its row is the kit's dimmed row, and "not counted" opens the judge.
    expect([judge.classList.contains('dtbl-dim'), format.classList.contains('dtbl-dim'), people.classList.contains('dtbl-dim')]).toEqual([true, false, false]);
    expect(within(judge).getByRole('link', { name: 'Not counted: open judge helpful' }).getAttribute('href')).toBe('#/judges/helpful');
    expect([...judge.querySelectorAll('.rc-mean')].map((e) => e.textContent)).toEqual(['mean 0.939', 'mean 0.970']);
    expect(within(judge).getAllByText('1 grader error').map((e) => [e.className, e.getAttribute('data-tone')])).toEqual([['si-w', 'warn'], ['si-w', 'warn']]);
    expect([nameOf(people), kindOf(people), ...counts(people), diffOf(people)]).toEqual(['helpful', 'People', '4 of 5', NONE, NONE]);
    expect(people.querySelector('.rc-mean')).toBeNull();
    // jsdom keeps four decimals of an inline width, so the bar's share is compared as a number.
    const bar = (judge.querySelector('.rc-trk i') as HTMLElement).style.width;
    expect(bar.endsWith('%')).toBe(true);
    expect(parseFloat(bar)).toBeCloseTo((31 / 33) * 100, 3);
  });

  it('ends with the score of all checks and its paired diff, and says what passing means', async () => {
    at('#/evals/runs/run-q2');
    const t = await table();
    const tot = t.querySelector<HTMLTableRowElement>('tr.rc-tot')!;
    expect([...tot.children].map(valueOf)).toEqual(['Score all checks', '', '0.939', '0.970', '+0.030']);
    expect(screen.getByText('Cases that passed, of the cases each check scored. A case passes a check when its value is 0.5 or more.')).toBeTruthy();
  });

  it('words every kind and every difference', async () => {
    at('#/evals/runs/run-q2', [rowsAnswer('run-q2', [
      { name: 'format', kind: 'code', sides: [side(D, 34, 30), side(C, 34, 32)] },
      { name: 'helpful', criterion: 'helpful', kind: 'judge', sides: [side(D, 33, 31), side(C, 33, 30)] },
      { name: 'tone', criterion: 'warmth', kind: 'people', sides: [side(D, 5, 4), side(C, 5, 4)] },
      { name: 'thumbs', kind: 'feedback', sides: [side(D, 10, 6), side(C, 10, 7)] },
      { name: 'pass', kind: 'imported', sides: [side(D, 5, 4), side(C, 5, 3)] },
    ])]);
    const t = await table();
    expect(body(t).map(kindOf)).toEqual(['Code', 'Judge', 'People', 'App feedback', 'Imported']);
    expect(body(t).map(diffOf)).toEqual(['+2 cases', 'not counted', 'Same', '+1 case', '\u22121 case']);
    expect(body(t)[0].querySelector('.rc-d')!.className).toBe('rc-d rc-up');
    expect(body(t).map(nameOf)).toEqual(['format', 'helpful', 'tone/warmth', 'thumbs', 'pass']);
  });

  it("puts a check's sentence under its name, from what was tested", async () => {
    const tested: RunTested = {
      split: 'dev', cases: 34, repeats: 1, item_pass: 0.5,
      checks: [
        { name: 'format', type: 'regex', kind: 'code', says: 'The reply starts with GOOD.', required: false, sufficient: false, counts: true },
        { name: 'helpful', type: 'judge', kind: 'judge', says: 'A judge asks whether the reply answers the question.', required: false, sufficient: false, counts: false, judge: 'helpful', judge_version: 2 },
      ],
      sides: [{ candidate: D, role: 'baseline', kind: 'variant' }, { candidate: C, role: 'candidate', kind: 'variant' }],
    };
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], tested })]);
    const [format, judge, people] = body(await table());
    expect(format.querySelector('.rc-says')!.textContent).toBe('The reply starts with GOOD.');
    expect(judge.querySelector('.rc-says')!.textContent).toBe('A judge asks whether the reply answers the question.');
    expect(people.querySelector('.rc-says')).toBeNull();
  });

  it('has no difference column for a run of one side', async () => {
    at('#/evals/runs/run-q1', [rowsAnswer('run-q1', [{ name: 'format', kind: 'code', sides: [side(D, 34, 34)] }])]);
    const t = await table();
    expect(heads(t)).toEqual(['Check', 'Kind', D]);
    expect(t.querySelector('.rc-d')).toBeNull();
    expect(heads(t)).not.toContain('Difference');
    expect(t.querySelector('thead .dtbl-grp')).toBeNull();
    expect(t.querySelector('.rc-role')).toBeNull();
  });

  it('puts "not counted" beside the judge name when the run has no Difference column', async () => {
    const one = { ...runs['run-q2'], id: 'run-one', candidates: [runs['run-q2'].candidates[0]], baseline: undefined } as EvalRunDetail;
    at('#/evals/runs/run-one', [
      runAnswer({ ...one, tested: runTested['run-q2'] }),
      rowsAnswer('run-one', [{ kind: 'judge', name: 'helpful', sides: [side(D, 33, 31)] } as RunCheckRow]),
    ]);
    const t = await table();
    const [row] = body(t);
    expect(row.querySelector('th')!.querySelector('.pill')!.textContent).toBe('not counted');
  });

  it('draws nothing when the run has no check', async () => {
    // Every demo run with results has checks, so this run answers none.
    const { calls } = await renderSettled({ hash: '#/evals/runs/run-q1', routes: [rowsAnswer('run-q1', []), ...fixtures] });
    expect(calls.some((c) => c.path === '/admin/v1/eval/runs/run-q1/checks')).toBe(true);
    expect(screen.queryByText('Results by check')).toBeNull();
  });

  it('draws nothing while the answer loads', async () => {
    at('#/evals/runs/run-q2', [checksAnswer('run-q2', () => new Promise<{ body: unknown }>(() => {}))]);
    await screen.findByRole('heading', { name: 'Candidates' });
    expect(screen.queryByText('Results by check')).toBeNull();
  });

  it('draws nothing for a server without the route', async () => {
    const { calls } = await renderSettled({
      hash: '#/evals/runs/run-q2',
      routes: [checksAnswer('run-q2', () => ({ status: 404, body: { error: { code: 'not_found', message: 'no route' } } })), ...fixtures],
    });
    expect(calls.some((c) => c.path === '/admin/v1/eval/runs/run-q2/checks')).toBe(true);
    expect(screen.queryByText('Results by check')).toBeNull();
  });

  it('says when the results could not be read, and tries again', async () => {
    const { calls, user } = at('#/evals/runs/run-q2', [
      checksAnswer('run-q2', () => ({ status: 500, body: { error: { code: 'internal', message: 'The store did not answer.' } } })),
    ]);
    const heading = await screen.findByRole('heading', { level: 2, name: 'Results by check' });
    expect(within(heading.closest('.card') as HTMLElement).getByRole('button', { name: 'Try again' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/eval/runs/run-q2/checks')).toHaveLength(2));
  });
});

describe('a run: results by check, the rarer cases', () => {
  it('has no score row while a run has no summary', async () => {
    at('#/evals/runs/run-q3');
    const t = await table();
    expect(body(t).map((tr) => [nameOf(tr), ...counts(tr), diffOf(tr)])).toEqual([
      ['format', '9 of 9', '9 of 9', 'Same'],
      ['helpful', '8 of 8', '8 of 8', 'not counted'],
    ]);
    expect(t.querySelector('tr.rc-tot')).toBeNull();
  });

  it('compares against the baseline when the server lists it second', async () => {
    at('#/evals/runs/run-q2', [runAnswer({ ...runs['run-q2'], baseline: C })]);
    const t = await table();
    expect(heads(t)).toEqual(['Check', 'Kind', D, C, 'Difference']);
    expect(roles(t)).toEqual([['Candidate', 1], ['Baseline', 1]]);
    // This answer has no tested, so nothing says the judge does not count: its difference is worded.
    expect(body(t).map(diffOf)).toEqual(['Same', '\u22121 case', NONE]);
    // The stored diff is concise against default, the other way round: it is not shown with its sign flipped.
    const tot = t.querySelector<HTMLTableRowElement>('tr.rc-tot')!;
    expect([...tot.children].map(valueOf)).toEqual(['Score all checks', '', '0.939', '0.970', NONE]);
  });

  it('compares against the first side, with no role words, when the run has no baseline', async () => {
    at('#/evals/runs/run-imp-1', [rowsAnswer('run-imp-1', [
      { name: 'contains', kind: 'imported', sides: [side('bobr:small-1', 5, 4), side('bobr:small-2', 5, 3)] },
    ])]);
    const t = await table();
    expect(heads(t)).toEqual(['Check', 'Kind', 'bobr:small-1', 'bobr:small-2', 'Difference']);
    expect(t.querySelector('thead .dtbl-grp')).toBeNull();
    expect(t.querySelector('.rc-role')).toBeNull();
    expect(body(t).map(diffOf)).toEqual(['\u22121 case']);
    const tot = t.querySelector<HTMLTableRowElement>('tr.rc-tot')!;
    expect([...tot.children].map(valueOf)).toEqual(['Score all checks', '', '0.800', '0.600', NONE]);
  });

  it('shows the grader errors of a side that scored no case, without a count or a dash', async () => {
    at('#/evals/runs/run-q2', [rowsAnswer('run-q2', [
      { name: 'helpful', criterion: 'helpful', kind: 'judge', sides: [side(D, 33, 31, 1), side(C, 0, 0, 2)] },
    ])]);
    const [judge] = body(await table());
    const [, concise] = sidesOf(judge);
    expect(concise.querySelector('.rc-n')).toBeNull();
    expect(concise.querySelector('.rc-mean')).toBeNull();
    expect(valueOf(concise)).toBe('2 grader errors');
    expect(diffOf(judge)).toBe('not counted');
  });

  it('has role words and no difference column for a run of three sides', async () => {
    const third = 'variant:short';
    at('#/evals/runs/run-q2', [rowsAnswer('run-q2', [
      { name: 'format', kind: 'code', sides: [side(D, 34, 34), side(C, 34, 33), side(third, 34, 30)] },
    ])]);
    const t = await table();
    expect(heads(t)).toEqual(['Check', 'Kind', D, C, third]);
    // The two candidates stand side by side under one "Candidate".
    expect(roles(t)).toEqual([['Baseline', 1], ['Candidate', 2]]);
    expect(t.querySelector('.rc-d')).toBeNull();
    expect(heads(t)).not.toContain('Difference');
    expect(counts(body(t)[0])).toEqual(['34 of 34', '33 of 34', '30 of 34']);
  });

  it('leaves the rest of the run page as it was', async () => {
    await renderSettled({ hash: '#/evals/runs/run-q2', routes: fixtures });
    const headings = screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent);
    expect(headings.indexOf('Results by check')).toBeLessThan(headings.indexOf('The numbers'));
    expect(screen.getByText('Cases')).toBeTruthy();
    expect(screen.getAllByRole('table', { name: 'Results by check' })).toHaveLength(1);
  });
});

describe('the words of a check', () => {
  it('names, counts and compares', () => {
    expect(KIND_WORDS).toEqual({ code: 'Code', judge: 'Judge', people: 'People', feedback: 'App feedback', imported: 'Imported' });
    expect(checkName({ name: 'helpful', criterion: 'helpful', kind: 'judge', sides: [] })).toBe('helpful');
    expect(checkName({ name: 'tone', criterion: 'warmth', kind: 'people', sides: [] })).toBe('tone/warmth');
    expect(passedText(side(D, 1200, 1187))).toBe('1,187 of 1,200');
    expect(passedText(side(D, 0, 0))).toBeUndefined();
    expect(differenceWords(side(D, 33, 31), side(C, 33, 29))).toBe('\u22122 cases');
    expect(differenceWords(side(D, 33, 31), side(C, 0, 0))).toBeUndefined();
    expect(differenceWords(undefined, side(C, 33, 29))).toBeUndefined();
  });

  it('is the app\'s cards on a phone: each check a card, each side and the difference a labelled line', async () => {
    at('#/evals/runs/run-q2');
    const t = await table();
    expect(t.classList.contains('nohd')).toBe(true);
    const rows = [...t.querySelectorAll<HTMLTableRowElement>('tbody tr')];
    expect(rows.every((tr) => tr.classList.contains('dtbl-row'))).toBe(true);
    const [format, judge] = body(t);
    expect(format.children[0].classList.contains('dtbl-title')).toBe(true);
    // Its tones are its own classes: the upstream screen styles a bare .up as a flex column. The judge does not
    // count, so its difference cell holds "not counted" and no tone.
    expect([format, judge].map((tr) => diffCell(tr)!.querySelector('.rc-d')?.className)).toEqual(['rc-d rc-same', undefined]);
    expect([...format.querySelectorAll('.dtbl-lbl')].map((l) => l.textContent)).toEqual(['Kind', `Baseline ${D}`, `Candidate ${C}`, 'Difference']);
    // Every value of the second line has its label before it on a phone.
    expect([...format.querySelectorAll(':scope > td')].every((td) => td.classList.contains('dtbl-named'))).toBe(true);
    const tot = t.querySelector<HTMLTableRowElement>('tr.rc-tot')!;
    expect(tot.children[0].classList.contains('dtbl-title')).toBe(true);
    expect(tot.children[0].textContent).toBe('Score all checks');
    // The score has no kind: its cell holds nothing, not a dash, so a phone card can leave it out.
    expect(tot.children[1].querySelector('.dtbl-v')!.childNodes).toHaveLength(0);
    expect([...tot.querySelectorAll('.dtbl-lbl')].map((l) => l.textContent)).toEqual(['Kind', `Baseline ${D}`, `Candidate ${C}`, 'Difference']);
    // The role is a word and the candidate a name: both in the text face.
    const sides = sidesOf(format).map((td) => td.querySelector('.dtbl-lbl')!);
    expect(sides.map((l) => l.classList.contains('mono'))).toEqual([false, false]);
    expect(sides.map((l) => l.querySelector('.rc-col')?.textContent)).toEqual([D, C]);
    expect(sides.map((l) => l.querySelector('.mono'))).toEqual([null, null]);
  });

  it('labels a side by its candidate alone when the run has no baseline', async () => {
    at('#/evals/runs/run-q1', [rowsAnswer('run-q1', [{ name: 'format', kind: 'code', sides: [side(D, 34, 34)] }])]);
    const [format] = body(await table());
    expect([...format.querySelectorAll('.dtbl-lbl')].map((l) => l.textContent)).toEqual(['Kind', D]);
  });
});
