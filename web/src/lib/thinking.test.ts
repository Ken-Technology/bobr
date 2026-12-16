// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ModelThinking } from '../api/types';
import { levelLabels, nearestLevel, sentLine } from './thinking';

const six = (words: Record<string, [string, string]>) =>
  ['none', 'minimal', 'low', 'medium', 'high', 'max'].map((level) => ({ level, sent: words[level][0], word: words[level][1], wire: '' }));

const OPENAI = six({ none: ['low', 'Low'], minimal: ['low', 'Low'], low: ['low', 'Low'], medium: ['medium', 'Medium'], high: ['high', 'High'], max: ['max', 'Xhigh'] });
const ANTHROPIC = six({ none: ['low', 'Low'], minimal: ['low', 'Low'], low: ['low', 'Low'], medium: ['medium', 'Medium'], high: ['high', 'High'], max: ['max', 'Max'] });
const NOTHING = six({ none: ['', ''], minimal: ['', ''], low: ['', ''], medium: ['', ''], high: ['', ''], max: ['', ''] });

const model = (vendors: { vendor: string; sends: ReturnType<typeof six> }[], levels: string[]): ModelThinking => ({
  name: 'large-1', model: 'large-1', levels,
  vendors: vendors.map((v, i) => ({ vendor: v.vendor, vendor_model: `${v.vendor}/large-1`, tier: i + 1, lane: 'sync', sends: v.sends })),
} as ModelThinking);

describe('nearestLevel', () => {
  it('keeps a level the model has, rounds up, else down to the highest, and never turns thinking off', () => {
    expect(nearestLevel(['low', 'high'], 'high')).toBe('high');
    expect(nearestLevel(['low', 'high'], 'medium')).toBe('high');
    expect(nearestLevel(['low', 'high'], 'max')).toBe('high');
    expect(nearestLevel(['low', 'high'], 'none')).toBe('low');
    expect(nearestLevel(['none', 'low'], 'none')).toBe('none');
    expect(nearestLevel(['none', 'low'], 'high')).toBe('low');
    expect(nearestLevel(['none'], 'low')).toBeUndefined();
    expect(nearestLevel([], 'low')).toBeUndefined();
    expect(nearestLevel(['low'], 'xhigh')).toBeUndefined();
  });
});

describe('levelLabels', () => {
  it('labels each level with the first vendor\'s word', () => {
    expect(levelLabels(model([{ vendor: 'fake-a', sends: OPENAI }], ['low', 'medium', 'high', 'max'])))
      .toEqual({ low: 'Low', medium: 'Medium', high: 'High', max: 'Xhigh' });
  });
  it('adds bobr\'s word when two levels share a vendor word', () => {
    expect(levelLabels(model([{ vendor: 'fake-b', sends: ANTHROPIC }], ['minimal', 'low', 'high'])))
      .toEqual({ minimal: 'Low (minimal)', low: 'Low (low)', high: 'High' });
  });
  it('falls back to bobr\'s word where the first vendor has none', () => {
    expect(levelLabels(model([{ vendor: 'fake-c', sends: NOTHING }], ['low', 'high']))).toEqual({ low: 'Low', high: 'High' });
  });
});

describe('sentLine', () => {
  it('gives one word when every vendor gets it', () => {
    expect(sentLine(model([{ vendor: 'fake-a', sends: OPENAI }, { vendor: 'fake-b', sends: ANTHROPIC }], ['low', 'high']), 'high')).toBe('Sent as High');
  });
  it('names each vendor when their words differ', () => {
    expect(sentLine(model([{ vendor: 'fake-a', sends: OPENAI }, { vendor: 'fake-b', sends: ANTHROPIC }], ['low', 'max']), 'max'))
      .toBe('fake-a gets Xhigh, fake-b gets Max');
  });
  it('names each vendor once, at its first entry, and says nothing where nothing is sent', () => {
    const m = model([{ vendor: 'fake-a', sends: OPENAI }, { vendor: 'fake-c', sends: NOTHING }, { vendor: 'fake-a', sends: ANTHROPIC }], ['max']);
    expect(sentLine(m, 'max')).toBe('fake-a gets Xhigh, fake-c gets nothing');
  });
  it('says nothing for no level', () => {
    expect(sentLine(model([{ vendor: 'fake-a', sends: OPENAI }], ['low']), '')).toBe('');
  });
});
