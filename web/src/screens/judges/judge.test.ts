// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, ModelThinking } from '../../api/types';
import { canGrade, describeJudge, gradeProblem, judgeMissing, judgeNotice, judgeProblem, kindText, panelLevels, rubricLine, runsWith, templateVars } from './judge';
import { missingLine } from './Missing';
import type { JudgeSpec } from './judges';

const judge = (s: Partial<JudgeSpec> & Record<string, unknown> = {}): JudgeSpec => ({ rubric: 'helpful', kind: 'classify', model: 'large-1', ...s }) as JudgeSpec;

describe('runsWith', () => {
  it('names a model, a panel and a runner', () => {
    expect(runsWith(judge())).toBe('large-1');
    expect(runsWith(judge({ model: undefined, panel: ['large-1', 'small-1'] }))).toBe('a panel of large-1, small-1');
    expect(runsWith(judge({ model: undefined, runner: 'cli/large-1' }))).toBe('the CLI runner cli/large-1');
  });

  it('says no model when the spec names none', () => {
    expect(runsWith(judge({ model: undefined }))).toBe('no model');
    expect(runsWith(judge({ model: undefined, panel: [] }))).toBe('no model');
  });
});

describe('kindText', () => {
  it('says what the judge does', () => {
    expect(kindText('classify')).toBe('classifies one answer');
    expect(kindText('pairwise')).toBe('compares two answers');
  });
});

describe('templateVars', () => {
  it('lists the variables of a classify judge', () => {
    expect(templateVars('classify')).toEqual(['{{instructions}}', '{{input}}', '{{output}}', '{{expected}}', '{{criteria}}', '{{nonce}}']);
    expect(templateVars('classify', 'call')).toEqual(templateVars('classify'));
  });

  it('puts the two answers of a pairwise judge in place of the one', () => {
    expect(templateVars('pairwise')).toEqual(['{{instructions}}', '{{input}}', '{{output_a}}', '{{output_b}}', '{{expected}}', '{{criteria}}', '{{nonce}}']);
  });

  it('adds the steps and turns for a trace or session rubric', () => {
    const whole = ['{{instructions}}', '{{input}}', '{{steps}}', '{{turns}}', '{{output}}', '{{expected}}', '{{criteria}}', '{{nonce}}'];
    expect(templateVars('classify', 'trace')).toEqual(whole);
    expect(templateVars('classify', 'session')).toEqual(whole);
  });

  it('adds no steps or turns to a pairwise judge, which the server does not fill', () => {
    expect(templateVars('pairwise', 'trace')).toEqual(templateVars('pairwise'));
  });
});

describe('judgeProblem', () => {
  it('asks for a rubric', () => {
    expect(judgeProblem(judge({ rubric: '' }))).toEqual([{ field: 'rubric', message: 'Pick a rubric.' }]);
  });

  it('asks for a model', () => {
    expect(judgeProblem(judge({ model: undefined }))).toEqual([{ field: 'model', message: 'Pick a model.' }]);
    expect(judgeProblem(judge({ model: '' }))).toEqual([{ field: 'model', message: 'Pick a model.' }]);
  });

  it('asks for 2 to 5 different models in a panel', () => {
    const panel = (p: string[]) => judgeProblem(judge({ model: undefined, panel: p }));
    const want = [{ field: 'panel', message: 'Pick 2 to 5 different models for the panel.' }];
    expect(panel([])).toEqual(want);
    expect(panel(['large-1'])).toEqual(want);
    expect(panel(['a', 'b', 'c', 'd', 'e', 'f'])).toEqual(want);
    expect(panel(['large-1', 'large-1'])).toEqual(want);
    expect(panel(['large-1', 'small-1'])).toBeUndefined();
  });

  it('takes a runner judge as it is stored', () => {
    expect(judgeProblem(judge({ model: undefined, runner: 'cli/large-1' }))).toBeUndefined();
  });

  it('checks the temperature and the longest reply', () => {
    expect(judgeProblem(judge({ temperature: 2.5 }))).toEqual([{ field: 'temperature', message: 'Temperature: use a number from 0 to 2.' }]);
    expect(judgeProblem(judge({ temperature: -1 }))).toEqual([{ field: 'temperature', message: 'Temperature: use a number from 0 to 2.' }]);
    expect(judgeProblem(judge({ temperature: null }))).toBeUndefined();
    expect(judgeProblem(judge({ max_tokens: -5 }))).toEqual([{ field: 'max_tokens', message: 'Longest reply: use a whole number, 0 or more.' }]);
    expect(judgeProblem(judge({ max_tokens: 1.5 }))).toEqual([{ field: 'max_tokens', message: 'Longest reply: use a whole number, 0 or more.' }]);
  });

  it('asks for the text of a custom template', () => {
    expect(judgeProblem(judge({ template: '  ' }))).toEqual([{ field: 'template', message: 'Write the template, or pick Built-in.' }]);
    expect(judgeProblem(judge({ template: 'Grade {{output}}' }))).toBeUndefined();
  });

  it('says every problem at once, in the form order', () => {
    expect(judgeProblem({ kind: 'classify', template: '', temperature: 3, max_tokens: -1 } as JudgeSpec)).toEqual([
      { field: 'rubric', message: 'Pick a rubric.' },
      { field: 'model', message: 'Pick a model.' },
      { field: 'temperature', message: 'Temperature: use a number from 0 to 2.' },
      { field: 'max_tokens', message: 'Longest reply: use a whole number, 0 or more.' },
      { field: 'template', message: 'Write the template, or pick Built-in.' },
    ]);
  });
});

describe('judgeMissing', () => {
  it("names what a new judge still needs, in the form's order", () => {
    expect(judgeMissing({ kind: 'classify' } as JudgeSpec)).toEqual(['a rubric', 'a model']);
    expect(judgeMissing({ kind: 'classify', rubric: 'helpful' } as JudgeSpec)).toEqual(['a model']);
    expect(judgeMissing({ kind: 'classify', rubric: 'helpful', panel: [] } as JudgeSpec)).toEqual(["the panel's models"]);
    expect(judgeMissing(judge())).toEqual([]);
    expect(judgeMissing(judge({ model: undefined, panel: ['large-1'] }))).toEqual([]);
    // A runner judge needs no model.
    expect(judgeMissing(judge({ model: undefined, runner: 'cli/large-1' }))).toEqual([]);
  });

  it('says them in one sentence', () => {
    expect(missingLine(['a name'])).toBe('Review and create waits for a name.');
    expect(missingLine(['a name', 'a rubric'])).toBe('Review and create waits for a name and a rubric.');
    expect(missingLine(['a name', 'a rubric', 'a model'])).toBe('Review and create waits for a name, a rubric and a model.');
  });
});

describe('describeJudge', () => {
  it('says every field of a new judge, with the defaults it relies on', () => {
    expect(describeJudge(undefined, judge({ rubric: 'demo-quality', model: 'small-2' }))).toEqual([
      'Creates the judge.',
      'Rubric: demo-quality',
      'Classifies one answer',
      'Grades with small-2',
      'Thinking: the model default',
      'Temperature: the model default',
      "Longest reply: the model's own limit",
      'Does not explain each choice',
      'Uses the built-in template',
    ]);
  });

  it('says a new judge with every field set', () => {
    const spec = judge({ kind: 'pairwise', model: undefined, panel: ['large-1', 'small-1'], thinking: 'none', temperature: 0, max_tokens: 1200, reasoning: true, template: 'x' });
    expect(describeJudge(undefined, spec).slice(2)).toEqual([
      'Compares two answers',
      'Grades with a panel of large-1, small-1',
      'Thinking: none',
      'Temperature: 0',
      'Longest reply: 1,200 tokens',
      'Explains each choice',
      'Uses a custom template',
    ]);
  });

  it('says only what changed, in the form order', () => {
    const before = judge({ thinking: 'low', max_tokens: 300 });
    expect(describeJudge(before, judge({ model: 'small-1', thinking: 'medium', max_tokens: 300 }))).toEqual(['Model: large-1 to small-1', 'Thinking: low to medium']);
    expect(describeJudge(before, judge({ thinking: 'low' }))).toEqual(["Longest reply: 300 tokens to the model's own limit"]);
  });

  it('says a switch between a model, a panel and a runner', () => {
    const panel = judge({ model: undefined, panel: ['large-1', 'small-1'] });
    expect(describeJudge(judge(), panel)).toEqual(['Grades with a panel of large-1, small-1 (was large-1)']);
    expect(describeJudge(panel, judge({ model: 'small-1' }))).toEqual(['Grades with small-1 (was a panel of large-1, small-1)']);
    expect(describeJudge(judge({ model: undefined, runner: 'cli/large-1' }), judge())).toEqual(['Grades with large-1 (was the CLI runner cli/large-1)']);
  });

  it('says the rubric, the kind, the temperature, the reason and the template', () => {
    expect(describeJudge(judge(), judge({ rubric: 'tone', kind: 'pairwise', temperature: 0.2, reasoning: true, template: 'x' }))).toEqual([
      'Rubric: helpful to tone',
      'Compares two answers instead of classifying one',
      'Temperature: the model default to 0.2',
      'Explains each choice',
      'Uses a custom template',
    ]);
    expect(describeJudge(judge({ kind: 'pairwise', reasoning: true, template: 'x' }), judge({ template: 'y' }))).toEqual([
      'Classifies one answer instead of comparing two',
      'No longer explains each choice',
      'The custom template changed',
    ]);
    expect(describeJudge(judge({ template: 'x' }), judge())).toEqual(['Uses the built-in template']);
  });

  it('reads a temperature of null as the model default', () => {
    expect(describeJudge(judge({ temperature: null }), judge())).toEqual([]);
  });

  it('says a field the form does not know as the registry words it', () => {
    expect(describeJudge(judge({ labels: 'a' }), judge({ labels: 'b', notes: 'n' }))).toEqual(['labels: a to b', 'notes: set to n']);
  });
});

describe('judgeNotice', () => {
  it('says a new version starts uncalibrated', () => {
    expect(judgeNotice(false, 3)).toBe(
      'Saving makes version 3 of this judge. A new version starts uncalibrated: its scores count in a gate again only after you calibrate it.',
    );
    expect(judgeNotice(false)).toBe(
      'Saving makes a new version of this judge. A new version starts uncalibrated: its scores count in a gate again only after you calibrate it.',
    );
    expect(judgeNotice(true)).toBe('A new judge starts uncalibrated: its scores show on runs, and count in a gate only after you calibrate it.');
  });
});

describe('the models that can grade', () => {
  const model = (name: string, types?: string[]) => ({ name, spec: types ? { types } : {} }) as unknown as ApiObject;
  const models = [model('large-1', ['chat', 'ocr']), model('embed-1', ['embedding']), model('bare')];

  it('takes a model that lists chat, and no other', () => {
    expect(models.map(canGrade)).toEqual([true, false, false]);
  });

  it('names a model it knows cannot grade, and leaves the rest to the server', () => {
    expect(gradeProblem(judge({ model: 'embed-1' }), models)?.field).toBe('model');
    expect(gradeProblem(judge({ model: 'large-1' }), models)).toBeUndefined();
    expect(gradeProblem(judge({ model: 'gone-1' }), models)).toBeUndefined(); // not in the list: the server says
    expect(gradeProblem(judge({ model: 'embed-1' }), undefined)).toBeUndefined(); // the list is not read yet
    expect(gradeProblem(judge({ model: undefined, runner: 'cli/large-1' }), models)).toBeUndefined();
    expect(gradeProblem(judge({ model: undefined, panel: ['large-1', 'embed-1'] }), models)).toEqual({
      field: 'panel', message: 'embed-1 is not a chat model, so it cannot grade answers. Take it out of the panel.',
    });
  });
});

const levels = (name: string, l: string[]): ModelThinking => ({ name, model: name, levels: l as ModelThinking['levels'], vendors: [] });

describe('rubricLine', () => {
  it('counts the questions and the codes', () => {
    expect(rubricLine({ criteria: [{ name: 'a', question: 'A?', choices: [] }] } as never)).toBe('1 question · no codes');
    expect(rubricLine({ criteria: [{}, {}], codes: [{}, {}, {}] } as never)).toBe('2 questions · 3 codes');
  });
});

describe('panelLevels', () => {
  const models = [levels('large-1', ['low', 'medium', 'high']), levels('small-2', ['none', 'low']), levels('small-1', [])];
  it('keeps the levels every model of the panel has, lowest first', () => {
    expect(panelLevels(models, ['large-1', 'small-2'])).toEqual(['low']);
    expect(panelLevels(models, ['large-1'])).toEqual(['low', 'medium', 'high']);
  });
  it('is empty when a model has no thinking control', () => {
    expect(panelLevels(models, ['large-1', 'small-1'])).toEqual([]);
  });
  it('is undefined while loading, for an empty panel and for a model the server does not know', () => {
    expect(panelLevels(undefined, ['large-1'])).toBeUndefined();
    expect(panelLevels(models, [])).toBeUndefined();
    expect(panelLevels(models, ['large-1', 'new-model'])).toBeUndefined();
  });
});
