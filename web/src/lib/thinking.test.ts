// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ModelSpec, ModelThinking, OperationSpec, OverrideSpec } from '../api/types';
import {
  forVendors, levelLabels, levelShown, levelsOf, type LevelSource, nearestLevel, operationRefusals, overrideRefusals, refusalText, sentLine,
} from './thinking';

const six = (words: Record<string, [string, string]>) =>
  ['none', 'minimal', 'low', 'medium', 'high', 'max'].map((level) => ({ level, sent: words[level][0], word: words[level][1], wire: '' }));

const OPENAI = six({ none: ['low', 'Low'], minimal: ['low', 'Low'], low: ['low', 'Low'], medium: ['medium', 'Medium'], high: ['high', 'High'], max: ['max', 'Xhigh'] });
const ANTHROPIC = six({ none: ['low', 'Low'], minimal: ['low', 'Low'], low: ['low', 'Low'], medium: ['medium', 'Medium'], high: ['high', 'High'], max: ['max', 'Max'] });
const NOTHING = six({ none: ['', ''], minimal: ['', ''], low: ['', ''], medium: ['', ''], high: ['', ''], max: ['', ''] });

const model = (vendors: { vendor: string; sends: ReturnType<typeof six> }[], levels: string[]): ModelThinking => ({
  name: 'large-1', model: 'large-1', levels,
  vendors: vendors.map((v, i) => ({ vendor: v.vendor, vendor_model: `${v.vendor}/large-1`, tier: i, lane: 'sync', sends: v.sends })),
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
  it("uses bobr's word for a level its first vendor sends as another level", () => {
    // ANTHROPIC sends minimal as low: minimal is not sent as itself, so it reads Minimal, and low keeps Low.
    expect(levelLabels(model([{ vendor: 'fake-b', sends: ANTHROPIC }], ['minimal', 'low', 'high'])))
      .toEqual({ minimal: 'Minimal', low: 'Low', high: 'High' });
  });
  it('never gives two levels the same label', () => {
    // fake-c takes low and high only: medium is sent as high, and both read High in its words.
    const narrow = six({ none: ['low', 'Low'], minimal: ['low', 'Low'], low: ['low', 'Low'], medium: ['high', 'High'], high: ['high', 'High'], max: ['high', 'High'] });
    expect(levelLabels(model([{ vendor: 'fake-c', sends: narrow }, { vendor: 'fake-a', sends: OPENAI }], ['low', 'medium', 'high'])))
      .toEqual({ low: 'Low', medium: 'Medium', high: 'High' });
    // A vendor word that is another level's own word, or that two levels share, gives way to bobr's.
    const odd = six({ none: ['none', 'Off'], minimal: ['minimal', 'Low'], low: ['low', 'Low'], medium: ['medium', 'On'], high: ['high', 'On'], max: ['max', 'Max'] });
    expect(levelLabels(model([{ vendor: 'fake-b', sends: odd }], ['none', 'minimal', 'low', 'medium', 'high', 'max'])))
      .toEqual({ none: 'Off', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' });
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

describe('levelShown', () => {
  it('words a level the model takes, with nothing after it', () => {
    expect(levelShown('medium', false, 'large-1', ['low', 'medium', 'high'])).toEqual({ word: 'Medium' });
    expect(levelShown('low', true, undefined, undefined)).toEqual({ word: 'Low' });
    expect(levelShown('low', true, 'large-1', undefined)).toEqual({ word: 'Low' }); // levels not known yet
  });
  it('says a level is not sent on a model with no thinking control, as the operation page does', () => {
    expect(levelShown('low', true, 'small-1', [])).toEqual({
      word: 'Low', note: 'not sent', title: 'small-1 has no thinking control. The level it inherits is not sent.',
    });
    expect(levelShown('high', false, 'small-1', [])).toEqual({
      word: 'High', note: 'not sent', title: 'small-1 has no thinking control. The level set here is not sent.',
    });
    expect(levelShown('none', false, 'small-1', [])).toEqual({ word: 'None' }); // what its calls get anyway
  });
  it('says what a lacked level is sent as', () => {
    expect(levelShown('max', false, 'large-1', ['low', 'medium', 'high'])).toEqual({
      word: 'Max', note: 'sent as High', title: 'large-1 does not have Max. Calls send High.',
    });
    expect(levelShown('low', false, 'embed-1', ['none'])).toEqual({
      word: 'Low', note: 'not sent', title: 'embed-1 does not have Low. No level is sent.',
    });
  });
});

describe('levelsOf: the levels a model has, as the server counts them', () => {
  it('counts every route entry, by its own capabilities when it has them', () => {
    const m = (caps: string[] | undefined, own?: string[]): ModelSpec => ({
      types: ['chat'], ...(caps && { capabilities: { thinking_levels: caps } }),
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a', ...(own && { capabilities: { thinking_levels: own } }) }, { vendor: 'fake-b', vendor_model: 'b' }] }],
    } as ModelSpec);
    expect(levelsOf(m(undefined, ['high', 'low']))).toEqual(['low', 'high']);
    expect(levelsOf(m(['max'], ['low']))).toEqual(['low', 'max']);
    expect(levelsOf(m(undefined))).toEqual([]);
    expect(levelsOf({ types: ['chat'], capabilities: { thinking_levels: ['medium'] } } as ModelSpec)).toEqual(['medium']);
  });
});

describe('forVendors: a levels row narrowed to a vendor order', () => {
  const row = (vendor: string, lane = 'sync') => ({ vendor, vendor_model: vendor, tier: 0, lane, sends: [] });
  const m: ModelThinking = { name: 'large-1', model: 'large-1', levels: ['low'], vendors: [row('fake-a'), row('fake-b'), row('fake-c', 'flex'), row('fake-c')] };
  it('keeps each named vendor\'s first sync entry, in the order given', () => {
    expect(forVendors(m, ['fake-c', 'fake-a']).vendors.map((v) => `${v.vendor}/${v.lane}`)).toEqual(['fake-c/sync', 'fake-a/sync']);
    expect(forVendors(m, undefined)).toBe(m);
    expect(forVendors(m, ['fake-z'])).toBe(m);
  });
});

describe('the server\'s refusal of a thinking level', () => {
  const LEVELS: Record<string, string[]> = { 'large-1': ['low', 'medium', 'high'], 'small-1': [], 'small-2': ['none', 'low'] };
  const src: LevelSource = {
    group: (name) => (name === 'support' ? { model: 'small-1' } : undefined),
    defaults: () => ({ thinking: 'low' }),
    levels: (name) => (name === 'swift' ? { model: 'small-2', family: 'swift', levels: LEVELS['small-2'] }
      : LEVELS[name] ? { model: name, levels: LEVELS[name] } : undefined),
  };
  const reply = (settings: OperationSpec['settings'], variants?: OperationSpec['variants']): OperationSpec =>
    ({ group: 'support', type: 'chat', settings, ...(variants && { variants }) }) as OperationSpec;
  const STORED = reply({ model: 'large-1', thinking: 'medium' }, [{ name: 'default', weight: 80 }, { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } }]);

  it('refuses an own level the new model lacks, on the operation and on a variant, in the server\'s words', () => {
    const toSmall2 = operationRefusals(src, 'support.reply', { ...STORED, settings: { model: 'small-2', thinking: 'medium' } }, STORED);
    expect(toSmall2.map((x) => [x.field, refusalText(x)])).toEqual([
      ['settings.thinking', 'operation support.reply variant default asks for thinking medium, but model small-2 has only none and low'],
    ]);
    const toSmall1 = operationRefusals(src, 'support.reply', { ...STORED, settings: { model: 'small-1', thinking: 'medium' } }, STORED);
    expect(toSmall1.map((x) => [x.field, refusalText(x)])).toEqual([
      ['settings.thinking', 'operation support.reply variant default asks for thinking medium, but model small-1 has no thinking control: leave the level unset'],
      ['variants.1.settings.thinking', 'operation support.reply variant low-thinking asks for thinking low, but model small-1 has no thinking control: leave the level unset'],
    ]);
  });

  it('refuses nothing the server only warns about', () => {
    // A stored mismatch, unchanged.
    const tag = reply({ model: 'small-1', thinking: 'low' });
    expect(operationRefusals(src, 'support.tag', tag, tag)).toEqual([]);
    // A level from the project defaults on the group's model: not the operation's own.
    expect(operationRefusals(src, 'support.classify', reply(undefined), undefined)).toEqual([]);
    // A variant that names its own model and takes the operation's level.
    expect(operationRefusals(src, 'support.reply', reply({ model: 'large-1', thinking: 'medium' }, [{ name: 'b', weight: 1, settings: { model: 'small-1' } }]), undefined)).toEqual([]);
    // None asked of a model with no thinking control is what it gets.
    expect(operationRefusals(src, 'support.tag', reply({ model: 'small-1', thinking: 'none' }), undefined)).toEqual([]);
    // A model the registry does not hold: the server decides.
    expect(operationRefusals(src, 'support.tag', reply({ model: 'gone-1', thinking: 'max' }), undefined)).toEqual([]);
    // In group unsorted the group's model is not the run's.
    expect(operationRefusals({ ...src, group: () => ({ model: 'small-1' }) }, 'shop.chat', { group: 'unsorted', type: 'chat', settings: { thinking: 'max' } } as OperationSpec, undefined)).toEqual([]);
  });

  it('names a family with the model it runs, and refuses an override only with its own model', () => {
    const [x] = operationRefusals(src, 'support.reply', reply({ model: 'swift', thinking: 'high' }), undefined);
    expect(refusalText(x)).toBe('operation support.reply asks for thinking high, but family swift (now model small-2) has only none and low');
    expect(overrideRefusals(src, 't7', { tenant: 't7', settings: { model: 'small-1', thinking: 'low' } }, undefined).map(refusalText))
      .toEqual(['override t7 asks for thinking low, but model small-1 has no thinking control: leave the level unset']);
    expect(overrideRefusals(src, 't7', { tenant: 't7', operation: 'support.reply', settings: { thinking: 'max' } }, undefined)).toEqual([]);
    const stored: OverrideSpec = { tenant: 't7', settings: { model: 'small-1', thinking: 'low' } };
    expect(overrideRefusals(src, 't7', stored, stored)).toEqual([]);
  });
});

// The server keys a stored mismatch by the model and level the override's calls ran with, wherever the chain set
// them: an override that ran small-1 at low before, and names them itself now, adds no mismatch, so it saves.
describe('overrideRefusals: a mismatch the stored override already had', () => {
  const LEVELS: Record<string, string[]> = { 'large-1': ['low', 'medium', 'high'], 'small-1': [], 'small-2': ['none', 'low'] };
  const OPS: Record<string, OperationSpec> = {
    'support.tag': { group: 'support', type: 'chat', settings: { model: 'small-1' } } as OperationSpec,
    'support.reply': { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium' } } as OperationSpec,
    'support.ab': { group: 'support', type: 'chat', settings: { model: 'small-1' }, variants: [{ name: 'a', weight: 1 }] } as OperationSpec,
  };
  const src: LevelSource = {
    group: (name) => (name === 'support' ? { thinking: 'low' } : name === 'unsorted' ? { model: 'small-1' } : undefined),
    defaults: () => ({ model: 'small-1' }),
    levels: (name) => (LEVELS[name] ? { model: name, levels: LEVELS[name] } : undefined),
    operation: (name) => OPS[name],
  };
  const ov = (settings: OverrideSpec['settings'], scope: Partial<OverrideSpec> = { operation: 'support.tag' }): OverrideSpec => ({ tenant: 't7', ...scope, settings });

  it('lets through a model and level the stored override ran with, from its own level, its operation or its group', () => {
    // Its operation's model, its own level.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-1', thinking: 'low' }), ov({ thinking: 'low' }))).toEqual([]);
    // Its own model, the level of its operation's group.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-1', thinking: 'low' }), ov({ model: 'small-1' }))).toEqual([]);
    // Its own model, its operation's level.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-2', thinking: 'medium' }, { operation: 'support.reply' }),
      ov({ model: 'small-2' }, { operation: 'support.reply' }))).toEqual([]);
  });

  it('still refuses a model or a level the stored override did not run with', () => {
    // An operation with variants: the stored override with no model of its own reached several models, so no run.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-1', thinking: 'low' }, { operation: 'support.ab' }),
      ov({ thinking: 'low' }, { operation: 'support.ab' })).map((x) => x.model)).toEqual(['small-1']);
    // Another level than the one it ran with.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-1', thinking: 'high' }), ov({ thinking: 'low' })).map((x) => x.level)).toEqual(['high']);
    // In group unsorted the group's and the project defaults' model is not the run's.
    expect(overrideRefusals(src, 't7', ov({ model: 'small-1', thinking: 'low' }, { group: 'unsorted' }),
      ov({ thinking: 'low' }, { group: 'unsorted' })).map((x) => x.model)).toEqual(['small-1']);
    // With no operation lookup, only the override's own settings count, as before.
    const { operation: _, ...bare } = src;
    expect(overrideRefusals(bare, 't7', ov({ model: 'small-1', thinking: 'low' }), ov({ thinking: 'low' })).map((x) => x.model)).toEqual(['small-1']);
  });
});
