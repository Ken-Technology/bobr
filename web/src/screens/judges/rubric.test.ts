// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { judgeObjects, rubricObjects } from './fixtures';
import type { RubricSpec } from './judges';
import { choicesChanged, describeRubric, rubricMissing, rubricNotice, rubricProblem, rubricWarnings, usedBy } from './rubric';

const yesNo = () => [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }];
const helpful = (): RubricSpec => ({ criteria: [{ name: 'helpful', question: 'Does the reply answer what the customer asked?', choices: yesNo() }] });
const tone = (): RubricSpec => structuredClone(rubricObjects[1].spec);

describe('rubricMissing', () => {
  it('names what a new rubric still needs: a question, or the name of each question without one', () => {
    expect(rubricMissing({ criteria: [] })).toEqual(['a question']);
    expect(rubricMissing({ criteria: [{ name: 'helpful', question: '', choices: [] }] })).toEqual([]);
    expect(rubricMissing({ criteria: [{ name: 'helpful', question: '', choices: [] }, { name: '', question: '', choices: [] }] })).toEqual(['a name for question 2']);
  });
});

describe('usedBy', () => {
  it("lists the judges of a rubric by name", () => {
    expect(usedBy('helpful', judgeObjects)).toEqual(['helpful', 'helpful-pair']);
    expect(usedBy('tone', judgeObjects)).toEqual(['tone']);
    expect(usedBy('nobody', judgeObjects)).toEqual([]);
  });
});

describe('rubricProblem', () => {
  const at = (change: (s: RubricSpec) => void) => {
    const s = helpful();
    s.criteria.push({ name: 'on_topic', question: 'Does it stay on topic?', choices: yesNo() });
    change(s);
    return rubricProblem(s);
  };
  // first is the only problem of a rubric with one thing wrong.
  const first = (change: (s: RubricSpec) => void) => {
    const all = at(change);
    expect(all).toHaveLength(1);
    return all![0];
  };

  it('passes a rubric the server takes', () => {
    expect(rubricProblem(helpful())).toBeUndefined();
    expect(rubricProblem(tone())).toBeUndefined();
  });

  it('names each problem and its field', () => {
    expect(first((s) => (s.criteria = []))).toEqual({ field: 'criteria', message: 'Add at least one question.' });
    expect(first((s) => (s.criteria[1].name = ''))).toEqual({ field: 'criteria.1.name', message: 'Question 2 has no name.' });
    expect(first((s) => (s.criteria[1].name = 'On topic'))).toEqual({
      field: 'criteria.1.name', message: "Question 2's name: use lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit.",
    });
    expect(first((s) => (s.criteria[1].name = 'helpful'))).toEqual({ field: 'criteria.1.name', message: 'Two questions are named helpful.' });
    expect(first((s) => s.criteria[1].choices.pop())).toEqual({ field: 'criteria.1.choices', message: 'on_topic: give it at least two choices.' });
    expect(first((s) => (s.criteria[1].choices[1].key = ''))).toEqual({ field: 'criteria.1.choices.1.key', message: 'on_topic: choice 2 has no answer.' });
    expect(first((s) => (s.criteria[1].choices[1].key = 'No'))).toEqual({
      field: 'criteria.1.choices.1.key', message: 'on_topic, choice 2: use lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit.',
    });
    expect(first((s) => (s.criteria[1].choices[1].key = 'yes'))).toEqual({ field: 'criteria.1.choices.1.key', message: 'on_topic: two choices are both yes.' });
    expect(first((s) => (s.criteria[1].choices[0].score = 1.5))).toEqual({ field: 'criteria.1.choices.0.score', message: 'on_topic: a score must be from 0 to 1.' });
    expect(first((s) => delete (s.criteria[1].choices[0] as { score?: number }).score)).toEqual({
      field: 'criteria.1.choices.0.score', message: 'on_topic: a score must be from 0 to 1.',
    });
    expect(first((s) => (s.criteria[1].weight = -1))).toEqual({ field: 'criteria.1.weight', message: 'on_topic: a weight must be 0 or more.' });
    expect(first((s) => (s.codes = [{ key: 'x' }, { key: '' }]))).toEqual({ field: 'codes.1.key', message: 'Code 2 has no name.' });
    expect(first((s) => (s.codes = [{ key: 'Too formal' }]))).toEqual({
      field: 'codes.0.key', message: 'Code 1: use lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit.',
    });
    expect(first((s) => (s.codes = [{ key: 'x' }, { key: 'x' }]))).toEqual({ field: 'codes.1.key', message: 'Two codes are both x.' });
    expect(first((s) => (s.calibration = { min_labels: 2.5 }))).toEqual({ field: 'calibration.min_labels', message: 'Labels needed: use a whole number, 0 or more.' });
    expect(first((s) => (s.calibration = { min_kappa: 1.2 }))).toEqual({ field: 'calibration.min_kappa', message: 'Agreement needed: use a number from -1 to 1.' });
    expect(first((s) => (s.calibration = { double_label_share: 1.5 }))).toEqual({
      field: 'calibration.double_label_share', message: 'Labelled twice: use a share from 0 to 100%.',
    });
  });

  it('takes a question with no text, as the server does, and warns about it instead', () => {
    // A rubric the CLI wrote with an empty question stays editable in the app.
    expect(at((s) => (s.criteria[1].question = '  '))).toBeUndefined();
    expect(at((s) => delete (s.criteria[1] as { question?: string }).question)).toBeUndefined();
    const s = helpful();
    s.criteria.push({ name: '', question: '', choices: yesNo() }, { name: 'on_topic', question: ' ', choices: yesNo() });
    expect(rubricWarnings(s)).toEqual([
      'Question 2 has no question text: the judge and the people who label see only its name.',
      'on_topic has no question text: the judge and the people who label see only its name.',
    ]);
    expect(rubricWarnings(helpful())).toEqual([]);
    expect(rubricWarnings({} as RubricSpec)).toEqual([]);
  });

  it('takes a bar field of null, as a file may write it', () => {
    expect(at((s) => (s.calibration = { min_kappa: null }))).toBeUndefined();
    expect(at((s) => (s.calibration = { min_labels: null, double_label_share: null } as unknown as RubricSpec['calibration']))).toBeUndefined();
  });

  it("lists every problem at once, in the form's order", () => {
    expect(at((s) => {
      s.criteria[0].question = '';
      s.criteria[1].name = '';
      s.criteria[1].choices[0].score = 2;
      s.criteria[1].choices[1].score = -1;
      s.codes = [{ key: 'x' }, { key: 'x' }];
      s.calibration = { min_kappa: 3 };
    })).toEqual([
      { field: 'criteria.1.name', message: 'Question 2 has no name.' },
      { field: 'criteria.1.choices.0.score', message: 'Question 2: a score must be from 0 to 1.' },
      { field: 'criteria.1.choices.1.score', message: 'Question 2: a score must be from 0 to 1.' },
      { field: 'codes.1.key', message: 'Two codes are both x.' },
      { field: 'calibration.min_kappa', message: 'Agreement needed: use a number from -1 to 1.' },
    ]);
  });

  it('takes the name new, which this app keeps for nothing', () => {
    expect(rubricProblem({ criteria: [{ name: 'helpful', question: 'Q?', choices: [{ key: 'yes', score: 1 }, { key: 'no', score: 0 }] }] }, 'new')).toBeUndefined();
  });
});

describe('describeRubric', () => {
  it('lists every field of a new rubric, the defaults too', () => {
    const s = helpful();
    s.codes = [{ key: 'invented_fact', description: 'States something the input does not support' }, { key: 'too_formal' }];
    expect(describeRubric(undefined, s)).toEqual([
      'Creates the rubric.',
      'It grades: Calls',
      'Adds the question helpful with 2 choices: yes scores 1, no scores 0',
      'helpful asks: Does the reply answer what the customer asked?',
      'Adds the code invented_fact: States something the input does not support',
      'Adds the code too_formal',
      'Labels needed: 30',
      'Agreement needed: 0.60',
      'Labelled twice: 0%',
    ]);
  });

  it("says a new rubric's own settings", () => {
    const s = helpful();
    s.subject = 'trace';
    s.instructions = 'Judge the last reply.';
    s.criteria[0].ordinal = true;
    s.criteria[0].weight = 2;
    s.calibration = { min_labels: 50, min_kappa: 0.7, double_label_share: 0.1 };
    expect(describeRubric(undefined, s)).toEqual([
      'Creates the rubric.',
      'It grades: Agent traces',
      'Instructions: added',
      'Adds the question helpful with 2 choices: yes scores 1, no scores 0',
      'helpful asks: Does the reply answer what the customer asked?',
      'helpful: the choices are in order',
      'helpful: weight 2',
      'Labels needed: 50',
      'Agreement needed: 0.70',
      'Labelled twice: 10%',
    ]);
  });

  it("says each change in the form's order and words", () => {
    const before = tone();
    const after = tone();
    after.subject = 'session';
    after.instructions = 'Only the tone.';
    after.criteria[0].choices[1].score = 0.4;
    after.criteria[0].choices.push({ key: 'glowing', score: 1 });
    after.criteria[0].ordinal = undefined;
    after.criteria[0].weight = 3;
    after.criteria.push({ name: 'on_topic', question: 'Does it stay on topic?', choices: yesNo() });
    after.codes = [{ key: 'too_casual' }];
    after.calibration = { min_labels: 50 };
    expect(describeRubric(before, after)).toEqual([
      'It grades: Calls to Sessions',
      'Instructions: added',
      'warmth: the choice neutral scores 0.4 (was 0.5)',
      'warmth: adds the choice glowing, scoring 1',
      'warmth: the choices are no longer in order',
      'warmth: weight 1 to 3',
      'Adds the question on_topic with 2 choices: yes scores 1, no scores 0',
      'on_topic asks: Does it stay on topic?',
      'Renames the code too_formal to too_casual',
      'Code too_casual: what it means is removed',
      'Labels needed: 30 to 50',
    ]);
  });

  it('says a choice score, a removed code and the bar as the task names them', () => {
    const before = helpful();
    before.criteria[0].choices.splice(1, 0, { key: 'maybe', score: 0.4 });
    before.codes = [{ key: 'too_formal' }];
    before.calibration = { min_labels: 30 };
    const after = structuredClone(before);
    after.criteria[0].choices[1].score = 0.5;
    after.codes = [];
    after.calibration = { min_labels: 50 };
    expect(describeRubric(before, after)).toEqual([
      'helpful: the choice maybe scores 0.5 (was 0.4)',
      'Removes the code too_formal',
      'Labels needed: 30 to 50',
    ]);
  });

  it('writes a tiny score and a huge weight as plain decimals, never with an exponent', () => {
    const before = helpful();
    const after = structuredClone(before);
    after.criteria[0].choices[1].score = 0.0000001;
    after.criteria[0].weight = 1e21;
    expect(describeRubric(before, after)).toEqual([
      'helpful: the choice no scores 0.0000001 (was 0)',
      'helpful: weight 1 to 1000000000000000000000',
    ]);
    const added = { ...after.criteria[0], name: 'tiny' };
    expect(describeRubric(undefined, { criteria: [added] })).toEqual(expect.arrayContaining([
      'Adds the question tiny with 2 choices: yes scores 1, no scores 0.0000001',
      'tiny: weight 1000000000000000000000',
    ]));
  });

  it('says renames, removals and a new order', () => {
    const before = helpful();
    before.criteria.push({ name: 'on_topic', question: 'Does it stay on topic?', choices: yesNo() });
    const moved = structuredClone(before);
    moved.criteria.reverse();
    expect(describeRubric(before, moved)).toEqual(['The questions are in a new order']);
    const renamed = structuredClone(before);
    renamed.criteria[1].name = 'stays_on_topic';
    renamed.criteria[0].choices[0].key = 'sure';
    renamed.criteria[0].question = 'Is the question answered?';
    expect(describeRubric(before, renamed)).toEqual([
      'helpful: the question changed',
      'helpful: the choice yes is now sure',
      'Renames the question on_topic to stays_on_topic',
    ]);
    const fewer = structuredClone(before);
    fewer.criteria.shift();
    fewer.criteria[0].choices.reverse();
    expect(describeRubric(before, fewer)).toEqual(['on_topic: the choices are in a new order', 'Removes the question helpful']);
  });

  it('says a field the form does not show', () => {
    const before = { ...helpful(), calibration: { min_kappa: null } } as RubricSpec;
    const after = { ...before, calibration: { min_kappa: null, min_labels: 40 }, colour: 'blue' } as RubricSpec;
    expect(describeRubric(before, after)).toEqual(['Labels needed: 30 to 40', 'colour: set to blue']);
  });

  it('says a bar value cleared back to its default', () => {
    const before = { ...helpful(), calibration: { min_labels: 30, min_kappa: 0.7 } };
    const after = { ...helpful(), calibration: { min_labels: 30 } };
    expect(describeRubric(before, after)).toEqual(['Agreement needed: 0.70 to 0.60, the default']);
    expect(describeRubric(after, helpful())).toEqual(['Labels needed: 30, the default']);
  });
});

describe('the notice', () => {
  it('drops judges to advisory when the choices change, as the server compares them', () => {
    const before = helpful();
    const score = structuredClone(before);
    score.criteria[0].choices[0].score = 0.9;
    expect(choicesChanged(before, score)).toBe(false);
    const added = structuredClone(before);
    added.criteria[0].choices.push({ key: 'maybe', score: 0.5 });
    expect(choicesChanged(before, added)).toBe(true);
    const moved = structuredClone(before);
    moved.criteria[0].choices.reverse();
    expect(choicesChanged(before, moved)).toBe(true);
    const question = structuredClone(before);
    question.criteria.push({ name: 'on_topic', question: 'q', choices: yesNo() });
    expect(choicesChanged(before, question)).toBe(true);
  });

  it('names the judges that use the rubric', () => {
    const before = helpful();
    const score = structuredClone(before);
    score.criteria[0].choices[0].score = 0.9;
    const added = structuredClone(before);
    added.criteria[0].choices.push({ key: 'maybe', score: 0.5 });
    expect(rubricNotice(before, score, ['helpful', 'helpful-pair'])).toBe(
      '2 judges use this rubric: helpful, helpful-pair. They grade with it from their next answer.',
    );
    expect(rubricNotice(before, added, ['helpful', 'helpful-pair'])).toBe(
      '2 judges use this rubric: helpful, helpful-pair. A change to the choices drops any of them that is at gate to advisory until it is calibrated again.',
    );
    expect(rubricNotice(before, added, ['tone'])).toBe(
      '1 judge uses this rubric: tone. A change to the choices drops it to advisory, if it is at gate, until it is calibrated again.',
    );
    expect(rubricNotice(before, added, [])).toBeUndefined();
    expect(rubricNotice(undefined, added, [])).toBeUndefined();
  });
});
