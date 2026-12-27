// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { labelItems } from './fixtures';
import { agreement, blind, choiceForKey, isTyping, NO_TALLY, progress, reasonText, rubricSpec, scoreTone, tally } from './labels';

const warmth = { choices: [{ key: 'cold', score: 0 }, { key: 'neutral', score: 0.5 }, { key: 'warm', score: 1 }] };

describe('labels helpers', () => {
  it('counts a criterion once when the judge answered it, and not when it did not', () => {
    const one = tally(NO_TALLY, { warmth: 'cold', clarity: 'clear' }, { warmth: 'cold' });
    expect(one).toEqual({ agreed: 1, compared: 1 });
    const two = tally(one, { warmth: 'warm', clarity: 'clear' }, { warmth: 'cold', clarity: 'clear' });
    expect(two).toEqual({ agreed: 2, compared: 3 });
    expect(tally(two, { warmth: 'warm' }, null)).toEqual(two);
    expect(tally(two, { warmth: 'warm' }, undefined)).toEqual(two);
    expect(tally(two, { warmth: 'warm' }, { warmth: '' })).toEqual(two);
    // A criterion named like an object property is not answered by an empty judge.
    expect(tally(NO_TALLY, { constructor: 'yes', toString: 'no' }, {})).toEqual(NO_TALLY);
  });

  it("shows the agreement as a whole percent, and the table's dash before the first comparison", () => {
    expect(agreement(NO_TALLY)).toEqual({ text: '–', title: 'No marks yet' });
    expect(agreement({ agreed: 1, compared: 1 })).toEqual({ text: '100%', title: '1 of 1 marks so far' });
    expect(agreement({ agreed: 2, compared: 3 })).toEqual({ text: '67%', title: '2 of 3 marks so far' });
    expect(agreement({ agreed: 0, compared: 1 }).text).toBe('0%');
  });

  it('reads progress from the queue counts', () => {
    expect(progress({ pending: 34, done: 0 })).toEqual({ n: 1, total: 34, left: 34 });
    expect(progress({ pending: 33, done: 1 })).toEqual({ n: 2, total: 34, left: 33 });
    // The last item's answer is on screen once the queue reads it as done: still item 5 of 5, not 6.
    expect(progress({ pending: 0, done: 5 })).toEqual({ n: 5, total: 5, left: 0 });
  });

  it('maps a number key to a choice, from 1', () => {
    expect(choiceForKey(warmth, '1')).toBe('cold');
    expect(choiceForKey(warmth, '3')).toBe('warm');
    expect(choiceForKey(warmth, '4')).toBeUndefined();
    expect(choiceForKey(warmth, '0')).toBeUndefined();
    expect(choiceForKey(warmth, 's')).toBeUndefined();
    expect(choiceForKey(warmth, '12')).toBeUndefined();
  });

  it('says why an item came in, in words', () => {
    expect(reasonText('panel_split')).toBe("The judge's panel split");
    expect(reasonText('position_flip')).toBe('The pairwise judge flipped');
    expect(reasonText('feedback_disagrees')).toBe('The judge disagrees with app feedback');
    expect(reasonText('sample')).toBe('Random sample');
    expect(reasonText('new_reason')).toBe('new_reason');
    expect(reasonText('constructor')).toBe('constructor');
  });

  it('knows a field the person types in', () => {
    expect(isTyping(document.createElement('input'))).toBe(true);
    expect(isTyping(document.createElement('textarea'))).toBe(true);
    expect(isTyping(document.createElement('select'))).toBe(true);
    expect(isTyping(document.createElement('button'))).toBe(false);
    expect(isTyping(document.body)).toBe(false);
    expect(isTyping(null)).toBe(false);
  });

  it('tones a picked choice by its score', () => {
    expect(scoreTone(1)).toBe('good');
    expect(scoreTone(0)).toBe('bad');
    expect(scoreTone(0.5)).toBe('mid');
  });

  it('drops anything judge-related from an item', () => {
    const item = { ...labelItems.helpful[0], judge: { judge: 'helpful-judge', version: 1, choices: { helpful: 'yes' } } };
    const out = blind(item);
    expect(out).not.toHaveProperty('judge');
    expect(JSON.stringify(out)).not.toContain('helpful-judge');
    expect(out.output).toBe(item.output);
    expect(out.call_id).toBe(item.call_id);
  });

  it('reads a rubric spec with missing lists as empty', () => {
    expect(rubricSpec({}).criteria).toEqual([]);
    expect(rubricSpec(undefined).codes).toEqual([]);
  });
});
