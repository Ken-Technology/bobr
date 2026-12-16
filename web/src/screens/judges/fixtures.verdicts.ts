// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// GET /admin/v1/eval/judges/{name}/verdicts for `pnpm demo` and the tests: each judge's verdicts at its
// current version, newest first, a page at a time. helpful v2 judged seven cases of run-q2 on both variants
// and twelve of run-q1 (the evals fixtures' outcomes): 26 verdicts, two pages of 20. tone v1 judged six
// answers on its calibration run run-cal-t4, three of them held out. helpful-pair has none. The cursor is
// opaque to the page; here it is "v" and the index the next page starts at.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { at, judgeObjects, nameOf, notFound } from './fixtures.data';

type Verdict = components['schemas']['JudgeVerdict'];

const minutesAgo = (m: number) => new Date(Date.now() - m * 60_000).toISOString();

// The first lines of support replies: ones that answer the question, by case, and one that does not.
const GOOD = [
  'You can change the delivery address under Orders until the parcel ships.',
  'Refunds reach your card within five working days.',
  'Yes, you can pause the plan for up to three months from Billing.',
  'Invoices are under Billing, then History; each one downloads as a PDF.',
  'Two-step sign-in is under Settings, then Security.',
  'Your trial ends on the date shown at the top of the Billing page.',
  'Export your data from Settings, then Data; the file arrives by email.',
];
const BAD = 'Thanks for reaching out. We will look into it.';

function helpful(run: string, caseId: string, candidate: string, minutes: number, outcome: 'yes' | 'no' | 'error', i: number): Verdict {
  const base = { at: minutesAgo(minutes), version: 2, run, case: caseId, candidate, criterion: 'helpful' };
  if (outcome === 'error') {
    return { ...base, state: 'grader_error', reason: 'the judge answered text that is not JSON', answer: GOOD[i % GOOD.length] };
  }
  const yes = outcome === 'yes';
  return {
    ...base, state: 'scored', choice: outcome, value: yes ? 1 : 0,
    reason: yes ? 'The reply answers the question.' : 'The reply does not answer the question.',
    answer: yes ? GOOD[i % GOOD.length] : BAD,
  };
}

// run-q2 finished 4.9 hours ago: c12 and c18 fail on variant:default, c14 on variant:concise.
const Q2 = ['c12', 'c13', 'c14', 'c15', 'c16', 'c17', 'c18'];
const q2 = Q2.flatMap((c, i) => ['variant:concise', 'variant:default'].map((k, j) => {
  const fails = k === 'variant:default' ? ['c12', 'c18'] : ['c14'];
  return helpful('run-q2', c, k, 294 + i * 2 + j, fails.includes(c) ? 'no' : 'yes', i);
}));

// run-q1 finished about 50 hours ago on variant:default: c12 fails and the judge errs on c05 (c09 is held out).
const Q1 = ['c01', 'c02', 'c03', 'c04', 'c05', 'c06', 'c07', 'c08', 'c10', 'c11', 'c12', 'c13'];
const q1 = Q1.map((c, i) => helpful('run-q1', c, 'variant:default', 2994 + i, c === 'c05' ? 'error' : c === 'c12' ? 'no' : 'yes', i));

const WARMTH: Record<string, number> = { cold: 0, neutral: 0.5, warm: 1 };

// warmth is tone's verdict on answer x-t<n> of run-cal-t4, n seconds before Nov 24, 09:00 UTC.
function warmth(n: number, heldOut: boolean, choice: string, answer: string, reason: string): Verdict {
  return {
    at: new Date(Date.parse(at(24)) - n * 1000).toISOString(), version: 1, run: 'run-cal-t4',
    case: `x-t${String(n).padStart(2, '0')}`, criterion: 'warmth', state: 'scored', choice, value: WARMTH[choice],
    reason, answer, ...(heldOut ? { held_out: true } : {}),
  };
}

export const verdicts: Record<string, { version: number; verdicts: Verdict[] }> = {
  helpful: { version: 2, verdicts: [...q2, ...q1] },
  tone: {
    version: 1,
    verdicts: [
      warmth(1, false, 'warm', 'Happy to help! Your new card ships today.', 'Friendly and personal.'),
      warmth(2, false, 'neutral', 'Bank transfer is not offered.', 'Short and factual, with nothing unkind in it.'),
      warmth(3, true, 'neutral', 'Sorry to hear that! Send us a photo and a new one ships today.', 'Helpful, but the apology reads as a formula.'),
      warmth(4, false, 'cold', 'Read the manual.', 'Curt, and it sends the customer away.'),
      warmth(5, true, 'neutral', 'Charges are listed under Billing.', 'It points to the right page, plainly.'),
      warmth(6, true, 'warm', 'Thanks for your patience - we are on it and will write back today.', 'Warm and reassuring.'),
    ],
  },
  'helpful-pair': { version: 1, verdicts: [] },
};

// verdictFixtures answers each judge above a page at a time (?limit=, ?cursor=), no verdicts for a version
// it is not at, none for a judge of judgeObjects it does not hold (a new one), and 404 for any other judge.
export const verdictFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/verdicts$/,
    reply: (req, m) => {
      const name = nameOf(m);
      const stored = judgeObjects.find((o) => o.name === name);
      const j = verdicts[name] ?? (stored && { version: stored.version, verdicts: [] });
      if (!j) return notFound(`judge ${name}`);
      const version = Number(req.query.get('version') ?? j.version);
      const list = version === j.version ? j.verdicts : [];
      const limit = Number(req.query.get('limit') ?? 20);
      const from = Number((req.query.get('cursor') ?? 'v0').slice(1));
      const next = from + limit < list.length ? `v${from + limit}` : undefined;
      return { body: { judge: name, version, verdicts: list.slice(from, from + limit), ...(next ? { next_cursor: next } : {}) } };
    },
  },
];
