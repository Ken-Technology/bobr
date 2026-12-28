// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures, overviews, rubricObjects } from './fixtures';
import { disagreements } from './fixtures.disagreements';
import { caseHref, disagreementLines, leftOutLines } from './JudgeDisagreements';

const route = (name: string, reply: { status?: number; body?: unknown }): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/eval/judges/${name}/disagreements`, reply: () => reply,
});

// section is the section's card, which its heading is the header of.
async function section(): Promise<HTMLElement> {
  const h = await screen.findByRole('heading', { name: 'Where it disagreed with people' });
  return h.closest('.card') as HTMLElement;
}

const rows = (card: HTMLElement) => [...card.querySelectorAll('tbody tr')] as HTMLElement[];

describe('where a judge disagreed with people', () => {
  it('lists each disagreement with both choices, the reason and a link to the case', async () => {
    const { calls } = renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const card = await section();
    expect(card.textContent).toContain('On the 22 answers people labelled (12 held out, 10 dev), it agreed on 16. Of the 6 it missed, 3 are held out and count against trust, and 3 are dev answers.');
    within(card).getByRole('table', { name: 'Where it disagreed with people' });
    const all = rows(card);
    expect(all).toHaveLength(6);
    const first = all[0];
    for (const text of ['Bank transfer is not offered.', 'Asked: Can I pay by bank transfer?', 'cold', 'neutral', 'Short and factual, with nothing unkind in it.']) {
      expect(first.textContent).toContain(text);
    }
    expect(within(first).getByRole('link', { name: 'x-t02' }).getAttribute('href')).toBe('#/evals/runs/run-cal-t4?case=x-t02');
    // The case is the kit's tag of a linked record, as the run in the card over it.
    expect(within(first).getByRole('link', { name: 'x-t02' }).className).toBe('chip ol');
    // What the judge said is its choice in plain words, as the people's beside it: people said cold, it said neutral.
    const said = [...first.querySelectorAll('td')].find((td) => td.querySelector('.dtbl-lbl')?.textContent === 'Judge said')!;
    expect(said.querySelector('.jdg-v')!.textContent).toBe('neutral');
    // Every row here is a disagreement: no failing mark stands beside a choice, which may be a "yes".
    expect(said.querySelector('[role="img"], .si, .si-w')).toBeNull();
    expect(within(first).queryByText('held out')).toBeNull();
    // The held-out examples carry a pill: rows 2, 3 and 5.
    expect(all.map((r) => within(r).queryByText('held out') !== null)).toEqual([false, true, true, false, true, false]);
    // One criterion: no Question column.
    expect(within(card).queryByRole('columnheader', { name: 'Question' })).toBeNull();
    for (const name of ['Answer', 'People said', 'Judge said', 'Why', 'Case']) {
      within(card).getByRole('columnheader', { name });
    }
    // Nothing is left out, so no line under the table.
    expect(card.textContent).not.toContain('left out');
    expect(card.textContent).not.toContain('not listed');
    const read = calls.find((c) => c.path === '/admin/v1/eval/judges/tone/disagreements');
    expect(read?.query.get('limit')).toBe('10');
  });

  it("has its title in its card's header, where What it judges has its own", async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const h = await screen.findByRole('heading', { name: 'Where it disagreed with people' });
    const what = screen.getByRole('heading', { name: 'What it judges' });
    for (const title of [h, what]) {
      expect(title.parentElement!.className).toBe('card-h');
      expect(title.parentElement!.parentElement!.classList.contains('card')).toBe(true);
    }
    expect(h.closest('.card')!.firstElementChild).toBe(h.parentElement);
  });

  it('sits after what it judges and before the numbers', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    const h = await screen.findByRole('heading', { name: 'Where it disagreed with people' });
    const what = screen.getByRole('heading', { name: 'What it judges' });
    const numbers = screen.getByRole('heading', { name: 'The numbers' });
    expect(what.compareDocumentPosition(h) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(h.compareDocumentPosition(numbers) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('names the question of each row when the rubric has several', async () => {
    const tone = overviews.tone;
    const criteria = [...tone.what.criteria, { name: 'clarity', question: 'Is the reply clear?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }];
    const answer = {
      ...disagreements.tone,
      examples: [
        ...disagreements.tone.examples.slice(0, 1),
        { ...disagreements.tone.examples[0], criterion: 'clarity', people_choice: 'yes', judge_choice: 'no', reason: 'It hedges.' },
      ],
    };
    renderWithApp({
      routes: [
        { method: 'GET', path: '/admin/v1/eval/judges/tone', reply: () => ({ body: { ...tone, what: { ...tone.what, criteria } } }) },
        route('tone', { body: answer }),
        ...fixtures,
      ],
      hash: '#/judges/tone',
    });
    const card = await section();
    within(card).getByRole('columnheader', { name: 'Question' });
    // The Question column comes right after the answer.
    expect(rows(card).map((r) => r.querySelector('td .dtbl-v')?.textContent)).toEqual(['warmth', 'clarity']);
  });

  it('says when it agreed with people on every labelled answer, with no table', async () => {
    renderWithApp({ routes: [route('helpful', { body: { ...disagreements.helpful, agreed: 34, examples: [] } }), ...fixtures], hash: '#/judges/helpful' });
    const card = await section();
    expect(card.textContent).toContain('It agreed with people on every labelled answer, dev and held out.');
    expect(card.textContent).not.toContain('Compared on');
    expect(within(card).queryByRole('table')).toBeNull();
  });

  it('says what is left out: held-out answers this key may not see, and those past the limit', async () => {
    const many = { ...disagreements.tone, compared: 40, agreed: 20, hidden: 3 };
    renderWithApp({ routes: [route('tone', { body: many }), ...fixtures], hash: '#/judges/tone' });
    const card = await section();
    expect(card.textContent).toContain('3 more held-out answers are left out: your key may not see held-out answers.');
    // 20 disagreements: 6 listed, 3 hidden, 11 not listed.
    expect(card.textContent).toContain('11 more disagreements are not listed.');
  });

  it('says when the examples come from an older version than the one shown', async () => {
    renderWithApp({ routes: [route('helpful', { body: { ...disagreements.helpful, version: 1 } }), ...fixtures], hash: '#/judges/helpful' });
    const card = await section();
    expect(card.textContent).toContain('These are from version 1, its newest calibration: version 2 has not been calibrated yet.');
  });

  it('draws nothing for a judge never calibrated', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/helpful-pair' });
    await screen.findByRole('heading', { name: 'What it judges' });
    await screen.findByRole('heading', { name: 'The numbers' });
    expect(screen.queryByRole('heading', { name: 'Where it disagreed with people' })).toBeNull();
  });

  it('draws nothing while it reads, then the section once the answer comes', async () => {
    let answer: (r: { body: unknown }) => void = () => {};
    const held = new Promise<{ body: unknown }>((resolve) => { answer = resolve; });
    renderWithApp({
      routes: [{ method: 'GET', path: '/admin/v1/eval/judges/tone/disagreements', reply: () => held }, ...fixtures],
      hash: '#/judges/tone',
    });
    await screen.findByRole('heading', { name: 'The numbers' });
    expect(screen.queryByRole('heading', { name: 'Where it disagreed with people' })).toBeNull();
    answer({ body: disagreements.tone });
    expect((await section()).textContent).toContain('On the 22 answers people labelled (12 held out, 10 dev), it agreed on 16. Of the 6 it missed, 3 are held out and count against trust, and 3 are dev answers.');
  });

  it('keeps the rest of the page when its read fails', async () => {
    renderWithApp({
      routes: [route('tone', { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }), ...fixtures],
      hash: '#/judges/tone',
    });
    const card = await section();
    expect(await within(card).findByText('the store is down')).toBeTruthy();
    // Only this section shows the error: the trust card, what it judges and the numbers still draw.
    for (const name of ['What it judges', 'The numbers', 'Versions']) screen.getByRole('heading', { name });
    expect(screen.getAllByText('the store is down')).toHaveLength(1);
  });

  it('shows a failed read with a retry', async () => {
    let fail = true;
    const { user } = renderWithApp({
      routes: [
        {
          method: 'GET', path: '/admin/v1/eval/judges/tone/disagreements',
          reply: () => (fail ? { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } } : { body: disagreements.tone }),
        },
        ...fixtures,
      ],
      hash: '#/judges/tone',
    });
    const card = await section();
    expect(await within(card).findByText('the store is down')).toBeTruthy();
    fail = false;
    await user.click(within(card).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('On the 22 answers people labelled (12 held out, 10 dev), it agreed on 16. Of the 6 it missed, 3 are held out and count against trust, and 3 are dev answers.')).toBeTruthy();
    expect(screen.queryByText('the store is down')).toBeNull();
  });
});

describe('opening at the section', () => {
  const was = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollIntoView');
  const seen: Element[] = [];
  beforeEach(() => {
    seen.length = 0;
    Object.defineProperty(Element.prototype, 'scrollIntoView', { configurable: true, writable: true, value(this: Element) { seen.push(this); } });
  });
  afterEach(() => {
    if (was) Object.defineProperty(Element.prototype, 'scrollIntoView', was);
    else delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
  });

  it('scrolls to where it disagreed with people when the address asks for it', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone?show=disagreements' });
    const h = await screen.findByRole('heading', { name: 'Where it disagreed with people' });
    const card = h.closest('.card') as HTMLElement;
    expect(card.id).toBe('disagreements');
    await waitFor(() => expect(seen).toContain(card));
  });

  it('stays at the top otherwise', async () => {
    renderWithApp({ routes: fixtures, hash: '#/judges/tone' });
    await screen.findByRole('heading', { name: 'Where it disagreed with people' });
    expect(seen).toEqual([]);
  });
});

describe('the words around the table', () => {
  const base = disagreements.tone;

  it('writes the compared line and the older version note', () => {
    expect(disagreementLines(base, 1)).toEqual(['Compared on 22 labelled answers, dev and held out, it agreed on 16.']);
    expect(disagreementLines({ ...base, compared: 1, agreed: 0 }, 1)).toEqual(['Compared on 1 labelled answer, dev and held out, it agreed on 0.']);
    expect(disagreementLines({ ...base, compared: 5, agreed: 5 }, 1)).toEqual(['It agreed with people on every labelled answer, dev and held out.']);
    expect(disagreementLines({ ...base, compared: 0, agreed: 0 }, 1)).toEqual(['Compared on 0 labelled answers, dev and held out, it agreed on 0.']);
    expect(disagreementLines({ ...base, compared: 1234, agreed: 1200 }, 1)).toEqual(['Compared on 1,234 labelled answers, dev and held out, it agreed on 1,200.']);
    expect(disagreementLines(base, 2)).toEqual([
      'Compared on 22 labelled answers, dev and held out, it agreed on 16.',
      'These are from version 1, its newest calibration: version 2 has not been calibrated yet.',
    ]);
  });

  it('ties the compared answers to the trust card when both read one calibration of one question', () => {
    const trust = overviews.tone.trust;
    expect(disagreementLines(base, 1, trust)).toEqual([
      'On the 22 answers people labelled (12 held out, 10 dev), it agreed on 16. Of the 6 it missed, 3 are held out and count against trust, and 3 are dev answers.',
    ]);
    expect(disagreementLines(disagreements.helpful, 2, overviews.helpful.trust)).toEqual([
      'On the 34 answers people labelled (19 held out, 15 dev), it agreed on 33. The one it missed is a dev answer, so it does not count against trust.',
    ]);
    expect(disagreementLines({ ...base, compared: 15, agreed: 12 }, 1, trust)).toEqual([
      'On the 15 answers people labelled (12 held out, 3 dev), it agreed on 12. The 3 it missed are held out, so they count against trust.',
    ]);
    expect(disagreementLines({ ...base, compared: 22, agreed: 18 }, 1, { ...trust, agreed: 11 })).toEqual([
      'On the 22 answers people labelled (12 held out, 10 dev), it agreed on 18. Of the 4 it missed, 1 is held out and counts against trust, and 3 are dev answers.',
    ]);
    // Several questions, another calibration, or numbers that do not fit: the line as before.
    const before = 'Compared on 22 labelled answers, dev and held out, it agreed on 16.';
    expect(disagreementLines(base, 1, trust, 2)).toEqual([before]);
    expect(disagreementLines({ ...base, run: 'run-cal-t3' }, 1, trust)).toEqual([before]);
    expect(disagreementLines({ ...base, compared: 10, agreed: 8 }, 1, trust)).toEqual(['Compared on 10 labelled answers, dev and held out, it agreed on 8.']);
  });

  it('writes what is left out, singular and plural', () => {
    expect(leftOutLines(base)).toEqual([]);
    expect(leftOutLines({ ...base, hidden: 1, compared: 23, agreed: 16 })).toEqual(['1 more held-out answer is left out: your key may not see held-out answers.']);
    expect(leftOutLines({ ...base, compared: 23, agreed: 16 })).toEqual(['1 more disagreement is not listed.']);
  });

  it('links a case on its run', () => {
    expect(caseHref('run-cal-t4', 'x-t02')).toBe('#/evals/runs/run-cal-t4?case=x-t02');
    expect(caseHref('run 1', 'a/b')).toBe('#/evals/runs/run%201?case=a%2Fb');
  });

  it('keeps the tone fixture to the rubric it judges', () => {
    // Every fixture choice is one of the criterion's choices, so the demo never shows a choice the rubric lacks.
    const keys = rubricObjects.find((r) => r.name === 'tone')!.spec.criteria[0].choices.map((c) => c.key);
    for (const d of base.examples) {
      expect(keys).toContain(d.people_choice);
      expect(keys).toContain(d.judge_choice);
    }
  });
});
