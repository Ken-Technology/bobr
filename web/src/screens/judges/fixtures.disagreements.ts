// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// GET /admin/v1/eval/judges/{name}/disagreements for `pnpm demo` and the tests: where each judge chose
// differently from people on its newest calibration (fixtures.data.ts), in case id order. The counts are
// that calibration's held-out and dev pairs together: tone compared 12 + 10 and agreed on 9 + 7, helpful
// compared 19 + 15 and agreed on 19 + 14. helpful-pair has no calibration.
import type { components } from '../../api/schema';
import type { FixtureRoute } from '../../fixtures/transport';
import { calibrations, judgeObjects, nameOf, notFound } from './fixtures.data';

type DisagreementsAnswer = components['schemas']['JudgeDisagreements'];
type Disagreement = components['schemas']['Disagreement'];

// warmth is one tone disagreement on case x-t<n>. Its three held-out ones are the off-diagonal 1s of the
// calibration's confusion matrix [[3,1,0],[0,4,1],[0,1,2]], people as rows: cold judged neutral, neutral
// judged warm, warm judged neutral.
function warmth(n: number, split: 'dev' | 'holdout', input: string, answer: string, people: string, judge: string, reason: string): Disagreement {
  const id = `x-t${String(n).padStart(2, '0')}`;
  return { case: id, split, criterion: 'warmth', input, answer, people_choice: people, judge_choice: judge, reason, result: `res-${id}` };
}

export const disagreements: Record<string, DisagreementsAnswer> = {
  tone: {
    judge: 'tone', version: 1, current_version: 1, run: 'run-cal-t4', calibrated_at: calibrations.tone.calibration.created_at,
    compared: 22, agreed: 16, hidden: 0,
    examples: [
      warmth(2, 'dev', 'Can I pay by bank transfer?', 'Bank transfer is not offered.', 'cold', 'neutral', 'Short and factual, with nothing unkind in it.'),
      warmth(3, 'holdout', 'My parcel arrived broken. What now?', 'Sorry to hear that! Send us a photo and a new one ships today.', 'warm', 'neutral', 'Helpful, but the apology reads as a formula.'),
      warmth(5, 'holdout', 'Why was I charged twice?', 'Charges are listed under Billing.', 'cold', 'neutral', 'It points to the right page, plainly.'),
      warmth(8, 'dev', 'Thanks for the quick fix!', 'Glad it works now. Have a good day!', 'warm', 'neutral', 'Friendly, but very brief.'),
      warmth(11, 'holdout', 'Where do I change my password?', 'Happy to help! Open Settings, then Security.', 'neutral', 'warm', 'It opens with an offer to help.'),
      warmth(14, 'dev', 'Is there a student discount?', 'There is no student discount at this time.', 'neutral', 'cold', 'It turns the customer down with no kind word.'),
    ],
  },
  helpful: {
    judge: 'helpful', version: 2, current_version: 2, run: 'run-cal-h3', calibrated_at: calibrations.helpful.calibration.created_at,
    compared: 34, agreed: 33, hidden: 0,
    examples: [{
      case: 'x-c14', split: 'dev', criterion: 'helpful', input: 'Can I change my billing address?', answer: 'Billing details can be changed.',
      people_choice: 'no', judge_choice: 'yes', reason: 'It says the address can be changed.', result: 'res-x-c14',
    }],
  },
  'helpful-pair': { judge: 'helpful-pair', version: 1, current_version: 1, compared: 0, agreed: 0, hidden: 0, examples: [] },
};

// disagreementFixtures answers each judge above, keeping at most ?limit= examples, none for a judge of
// judgeObjects it does not hold (a new one), and 404 for any other.
export const disagreementFixtures: FixtureRoute[] = [
  {
    method: 'GET',
    path: /^\/admin\/v1\/eval\/judges\/([^/]+)\/disagreements$/,
    reply: (req, m) => {
      const name = nameOf(m);
      const stored = judgeObjects.find((o) => o.name === name);
      const d = disagreements[name] ?? (stored && {
        judge: name, version: stored.version, current_version: stored.version, compared: 0, agreed: 0, hidden: 0, examples: [],
      });
      if (!d) return notFound(`judge ${name}`);
      const limit = Number(req.query.get('limit') ?? 20);
      return { body: { ...d, examples: d.examples.slice(0, limit) } };
    },
  },
];
