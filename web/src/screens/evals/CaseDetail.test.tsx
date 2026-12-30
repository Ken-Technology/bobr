// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import { setTransport } from '../../api/client';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { CaseDetail } from './CaseDetail';
import type { CaseAnswer, CaseExplain } from './evals';
import { explains, runs } from './fixtures';

const RUN = { ...runs['run-q2'], status: 'running' as const };
const SCORED = explains['run-q2'].c12;
// The case before its judge and its checks have scored it: the answers are there, with no score yet.
const UNSCORED: CaseExplain = {
  ...SCORED, results: SCORED.results.map((r) => ({ ...r, score: null, code_score: null, state: 'unscored' as const, scores: [] })),
};
const answer = (candidate: string, score: number | null): CaseAnswer => ({ candidate, status: 'ok', first_line: 'GOOD reply', score, passed: score === null ? null : score >= 0.5 });
const head = (side: HTMLElement) => {
  const mark = side.querySelector('.ev-colh [role="img"]');
  return [mark?.getAttribute('aria-label') ?? null, side.querySelector('.ev-colh .cs-n')?.textContent ?? null];
};

describe('a case opened while its run is going', () => {
  it('reads its body again when the answers of its row change, so the head and the checks say the same', async () => {
    // The server answers the case as it is at each read: unscored first, scored once the run got to it.
    let reads = 0;
    const route: FixtureRoute = {
      method: 'GET', path: `/admin/v1/eval/runs/${RUN.id}/results/c12`, reply: () => ({ body: reads++ === 0 ? UNSCORED : SCORED }),
    };
    setTransport(fixtureTransport([route]));
    const cands = [...new Set(SCORED.results.map((r) => r.candidate))];
    const { rerender } = render(<CaseDetail run={RUN} caseId="c12" measure="code_score" answers={cands.map((c) => answer(c, null))} />);
    const d = await screen.findByRole('region', { name: 'Case c12' });
    await within(d).findByRole('heading', { name: 'Answers', level: 3 });
    const sides = () => [...d.querySelectorAll<HTMLElement>('.ev-col')];
    expect(sides().map((s) => s.querySelector('.cs-checks'))).toEqual([null, null]);
    // The same answers again, as each poll of a run that has not moved gives them, read nothing.
    rerender(<CaseDetail run={RUN} caseId="c12" measure="code_score" answers={cands.map((c) => answer(c, null))} />);
    await waitFor(() => expect(reads).toBe(1));

    // The next poll of the rows finds the case scored: the head follows the row, and the body is read again.
    rerender(<CaseDetail run={RUN} caseId="c12" measure="code_score" answers={cands.map((c) => answer(c, 1))} />);
    expect(sides().map(head)).toEqual([['Passed', '1.000'], ['Passed', '1.000']]);
    await waitFor(() => expect(sides().map((s) => s.querySelectorAll('.cs-checks > li').length)).toEqual(SCORED.results.map((r) => r.scores!.length)));
    expect(reads).toBe(2);
    expect(SCORED.results.every((r) => r.scores!.length > 0)).toBe(true);
    // The body it had stays while the new one is read: the panel is the same element, never emptied.
    expect(screen.getByRole('region', { name: 'Case c12' })).toBe(d);
  });
});

describe("a case's answers", () => {
  it('writes what each answer cost with one precision, so the sides read against each other', async () => {
    const costs = [0.03, 0.0042];
    const data: CaseExplain = { ...SCORED, results: SCORED.results.map((r, i) => ({ ...r, cost_usd: costs[i % costs.length] })) };
    setTransport(fixtureTransport([{ method: 'GET', path: `/admin/v1/eval/runs/${RUN.id}/results/c12`, reply: () => ({ body: data }) }]));
    render(<CaseDetail run={RUN} caseId="c12" measure="code_score" />);
    const d = await screen.findByRole('region', { name: 'Case c12' });
    await within(d).findByRole('heading', { name: 'Answers', level: 3 });
    const chips = [...d.querySelectorAll<HTMLElement>('.ev-ms > .chip:first-child')];
    expect(chips).toHaveLength(data.results.length);
    expect([...new Set(chips.map((c) => c.textContent))].sort()).toEqual(['$0.0042', '$0.0300']);
    // A chip that shares its precision has digits of one width.
    expect(chips.every((c) => c.classList.contains('nums'))).toBe(true);
  });

  it('links an answer to the call that gave it, and an answer with no call to nothing', async () => {
    const data: CaseExplain = { ...SCORED, results: SCORED.results.map((r, i) => ({ ...r, gen_call_id: i === 0 ? 'call-gen-1' : undefined })) };
    setTransport(fixtureTransport([{ method: 'GET', path: `/admin/v1/eval/runs/${RUN.id}/results/c12`, reply: () => ({ body: data }) }]));
    render(<CaseDetail run={RUN} caseId="c12" measure="code_score" />);
    const d = await screen.findByRole('region', { name: 'Case c12' });
    await within(d).findByRole('heading', { name: 'Answers', level: 3 });
    const links = within(d).getAllByRole('link', { name: 'Open call' });
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['#/calls/call-gen-1']);
    expect(links[0].closest('.ev-of')).toBeTruthy();
  });
});
