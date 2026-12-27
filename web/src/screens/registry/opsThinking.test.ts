// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, GroupSpec, ModelSpec, OperationSpec, SettingsSpec } from '../../api/types';
import { asked, blankLevel, keptLevels, lacking, lackText, levelWrite, modelWrite, noLevelToSend, runModel, runsText } from './opsThinking';
import { effectiveSettings, type OpView } from './registry';

function view(name: string, spec: OperationSpec, group?: GroupSpec, project?: SettingsSpec): OpView {
  const object = { kind: 'operation', name, version: 3, spec } as unknown as ApiObject;
  return { object, name, spec, group, project, settings: effectiveSettings(spec, group, project) };
}

const REPLY = view('support.reply', {
  group: 'support', type: 'chat',
  settings: { model: 'large-1', thinking: 'medium', vendors: ['fake-c', 'fake-a'] },
  variants: [
    { name: 'default', weight: 60 },
    { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } },
    { name: 'fast', weight: 20, settings: { model: 'small-1', thinking: 'max' } },
  ],
} as OperationSpec);

// INHERITS is support.reply in a group that sets low, with a variant on a model of its own that sets no level.
const INHERITS = view('support.reply', {
  group: 'support', type: 'chat',
  settings: { model: 'large-1', thinking: 'medium' },
  variants: [
    { name: 'default', weight: 60 },
    { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } },
    { name: 'own', weight: 20, settings: { model: 'small-1' } },
  ],
} as OperationSpec, { settings: { thinking: 'low' } } as GroupSpec);
const CLASSIFY = view('support.classify', { group: 'support', type: 'chat' } as OperationSpec, undefined, { defaults: { thinking: 'low' } } as SettingsSpec);

const route = (...vendors: string[]) => [{ vendors: vendors.map((vendor) => ({ vendor, vendor_model: `${vendor}/m` })) }];
const SMALL2 = { types: ['chat'], route: route('fake-a', 'fake-b') } as ModelSpec;
const MID1 = { types: ['chat'], route: route('fake-a', 'fake-b', 'fake-c') } as ModelSpec;

describe('asked and lacking', () => {
  it("lists the operation's own level and each variant's that runs the operation's model", () => {
    expect(asked(REPLY)).toEqual([
      { key: 'support.reply', op: 'support.reply', level: 'medium' },
      { key: 'support.reply/low-thinking', op: 'support.reply', variant: 'low-thinking', level: 'low' },
    ]);
  });

  it('keeps the levels the model has and proposes the nearest for the rest', () => {
    expect(lacking(asked(REPLY), ['none', 'low'])).toEqual([{ key: 'support.reply', op: 'support.reply', level: 'medium', nearest: 'low' }]);
    expect(lacking(asked(REPLY), []).map((l) => [l.key, l.nearest])).toEqual([['support.reply', undefined], ['support.reply/low-thinking', undefined]]);
    // None on a model with no thinking control is what its calls get: not lacked.
    expect(lacking([{ key: 'x', op: 'x', level: 'none' }], [])).toEqual([]);
  });
});

describe('modelWrite', () => {
  it("writes the model, drops an order the new route lacks, and moves a lacking level to the nearest", () => {
    expect(modelWrite(REPLY, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: {} })).toEqual({
      kind: 'operation', name: 'support.reply', expected_version: 3,
      patch: { settings: { model: 'small-2', vendors: null, thinking: 'low' } },
    });
  });

  it('moves an operation named constructor to the nearest level when no level was picked for it', () => {
    // The picks are kept by operation name: with none picked, the name must not read what every object answers for it.
    const odd = view('constructor', REPLY.spec);
    expect(modelWrite(odd, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: {} }).patch).toEqual({
      settings: { model: 'small-2', vendors: null, thinking: 'low' },
    });
  });

  it('takes the level picked in a row, or one level for every operation', () => {
    const picked = modelWrite(REPLY, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: { 'support.reply': 'none' } });
    expect(picked.patch).toEqual({ settings: { model: 'small-2', vendors: null, thinking: 'none' } });
    const all = modelWrite(REPLY, { model: 'small-2', spec: SMALL2, level: 'none', levels: ['none', 'low'], picks: {} });
    expect(all.patch).toEqual({ settings: { model: 'small-2', vendors: null, thinking: 'none' } });
  });

  it('clears every own level on a model with no thinking control, keeps an order the route has, and leaves a variant with its own model alone', () => {
    expect(modelWrite(REPLY, { model: 'mid-1', spec: MID1, levels: [], picks: {} }).patch).toEqual({
      settings: { model: 'mid-1', thinking: null },
      variants: [
        { name: 'default', weight: 60 },
        { name: 'low-thinking', weight: 20, settings: {} },
        { name: 'fast', weight: 20, settings: { model: 'small-1', thinking: 'max' } },
      ],
    });
  });

  it('leaves out a level the model has, a variant level it has, and an order its route has', () => {
    const LARGE1 = { types: ['chat'], route: route('fake-a', 'fake-b', 'fake-c') } as ModelSpec;
    expect(modelWrite(REPLY, { model: 'large-1', spec: LARGE1, levels: ['low', 'medium', 'high'], picks: {} }).patch).toEqual({ settings: { model: 'large-1' } });
  });

  it('changes no level while the levels are not known: the server checks the write', () => {
    expect(modelWrite(REPLY, { model: 'small-2', spec: SMALL2, picks: {} }).patch).toEqual({ settings: { model: 'small-2', vendors: null } });
  });
});

describe('a model with no thinking control', () => {
  it('sets none where the operation would take a level from its group or the project, and keeps a variant on its own model at its level', () => {
    expect(blankLevel(INHERITS)).toBe('none');
    expect(blankLevel(REPLY)).toBeNull();
    expect(modelWrite(INHERITS, { model: 'mid-1', spec: MID1, levels: [], picks: {} }).patch).toEqual({
      settings: { model: 'mid-1', thinking: 'none' },
      variants: [
        { name: 'default', weight: 60 },
        { name: 'low-thinking', weight: 20, settings: {} },
        // It ran medium from the operation; the operation now passes none down, so it keeps medium as its own.
        { name: 'own', weight: 20, settings: { model: 'small-1', thinking: 'medium' } },
      ],
    });
  });

  it('sets none on an operation that sets no level and takes one from the project', () => {
    expect(modelWrite(CLASSIFY, { model: 'mid-1', spec: MID1, levels: [], picks: {} }).patch).toEqual({ settings: { model: 'mid-1', thinking: 'none' } });
  });

  it('keeps an own none, which is what the model takes', () => {
    const none = view('support.reply', { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'none' } } as OperationSpec);
    expect(lacking(asked(none), [])).toEqual([]);
    expect(modelWrite(none, { model: 'mid-1', spec: MID1, levels: [], picks: {} }).patch).toEqual({ settings: { model: 'mid-1' } });
  });

  it('pins no variant for a level the person picked for every operation', () => {
    const all = modelWrite(INHERITS, { model: 'small-2', spec: SMALL2, level: 'low', levels: ['none', 'low'], picks: {} });
    expect(all.patch).toEqual({ settings: { model: 'small-2', thinking: 'low' } });
  });

  it('pins no level on a variant that runs the new model itself: it takes the none passed down, as Replace leaves it', () => {
    // Variant own runs small-1 already. Pinned at medium it would ask small-1, which has no thinking control, for medium.
    expect(modelWrite(INHERITS, { model: 'small-1', spec: MID1, levels: [], picks: {} }).patch).toEqual({
      settings: { model: 'small-1', thinking: 'none' },
      variants: [
        { name: 'default', weight: 60 },
        { name: 'low-thinking', weight: 20, settings: {} },
        { name: 'own', weight: 20, settings: { model: 'small-1' } },
      ],
    });
    expect(keptLevels(INHERITS, 'none', 'small-1')).toEqual({});
    expect(keptLevels(INHERITS, 'none', 'mid-1')).toEqual({ own: 'medium' });
  });

  it('keeps a variant on its own model at its level when a row moves the operation to the nearest', () => {
    expect(modelWrite(INHERITS, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: {} }).patch).toEqual({
      settings: { model: 'small-2', thinking: 'low' },
      variants: [
        { name: 'default', weight: 60 },
        { name: 'low-thinking', weight: 20, settings: { thinking: 'low' } },
        { name: 'own', weight: 20, settings: { model: 'small-1', thinking: 'medium' } },
      ],
    });
  });

  it('keptLevels: the level each variant on a model of its own ran, when the next level differs', () => {
    expect(keptLevels(INHERITS, 'none')).toEqual({ own: 'medium' });
    expect(keptLevels(INHERITS, 'medium')).toEqual({});
    expect(keptLevels(INHERITS, undefined)).toEqual({});
    expect(keptLevels(INHERITS, null)).toEqual({ own: 'medium' }); // cleared: it would take the group's low
  });
});

// OFF1 is a model whose only level is none: no other level is ever sent to it, as on a model with no thinking
// control, and none is sent as asked.
const OFF1 = { types: ['chat'], route: route('fake-a') } as ModelSpec;

describe('a model whose only level is none', () => {
  it('sets none where the operation would take a level from above, as Replace does', () => {
    expect(modelWrite(INHERITS, { model: 'off-1', spec: OFF1, levels: ['none'], picks: {} }).patch).toEqual({
      settings: { model: 'off-1', thinking: 'none' },
      variants: [
        { name: 'default', weight: 60 },
        { name: 'low-thinking', weight: 20, settings: {} },
        { name: 'own', weight: 20, settings: { model: 'small-1', thinking: 'medium' } },
      ],
    });
    expect(modelWrite(CLASSIFY, { model: 'off-1', spec: OFF1, levels: ['none'], picks: {} }).patch).toEqual({ settings: { model: 'off-1', thinking: 'none' } });
    expect(levelWrite(CLASSIFY, 'high', ['none']).patch).toEqual({ settings: { thinking: 'none' } });
    expect(levelWrite(REPLY, 'high', ['none']).patch).toEqual({ settings: { thinking: null } }); // nothing above: cleared
    expect(levelWrite(REPLY, 'none', ['none']).patch).toEqual({ settings: { thinking: 'none' } });
  });

  it('says what is written, and never that none is what its calls get', () => {
    expect(lackText({ key: 'support.reply', op: 'support.reply', level: 'medium' }, 'off-1', { none: 'None' }, ['none'], 'none'))
      .toBe('`support.reply` asks for Medium: `off-1` has only None, so its level is set to None.');
    expect(lackText({ key: 'support.reply', op: 'support.reply', level: 'medium' }, 'off-1', { none: 'None' }, ['none'], null))
      .toBe('`support.reply` asks for Medium: `off-1` has only None, so the level is cleared.');
    expect(lackText({ key: 'support.reply/low-thinking', op: 'support.reply', variant: 'low-thinking', level: 'low' }, 'off-1', {}, ['none'], 'none'))
      .toBe('Variant `low-thinking` of `support.reply` asks for Low: `off-1` has only None, so the level is cleared.');
    expect(runsText('agents.plan', 'off-1', { none: 'None' }, ['none'], 'none')).toBe('`agents.plan` runs `off-1`, which has only None, so its level is set to None.');
    expect(runsText('agents.plan', 'off-1', {}, ['none'], null)).toBe('`agents.plan` runs `off-1`, which has only None, so its level is cleared.');
  });
});

describe('noLevelToSend', () => {
  it('is true for no levels or only none, and false once the model has another level', () => {
    expect([[], ['none'], ['none', 'low'], ['low']].map(noLevelToSend)).toEqual([true, true, false, false]);
  });

  it('leaves a model with none and another level as it was: the level from above rounds to the other one', () => {
    expect(modelWrite(CLASSIFY, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: {} }).patch).toEqual({ settings: { model: 'small-2' } });
    expect(levelWrite(CLASSIFY, 'high', ['none', 'low']).patch).toEqual({ settings: { thinking: 'low' } });
    expect(lackText({ key: 'support.reply', op: 'support.reply', level: 'medium' }, 'small-2', { none: 'None', low: 'Low' }, ['none', 'low'], 'none'))
      .toBe('`support.reply` asks for Medium: `small-2` has only None and Low.');
    expect(runsText('agents.plan', 'small-2', { none: 'None', low: 'Low' }, ['none', 'low'], 'none')).toBe('`agents.plan` runs `small-2`, which has only None and Low.');
  });
});

describe('levelWrite', () => {
  const LARGE = ['low', 'medium', 'high'];
  it('sends a level the model has, the pick or the nearest for one it lacks, and null to clear', () => {
    expect(levelWrite(REPLY, 'high', LARGE).patch).toEqual({ settings: { thinking: 'high' } });
    expect(levelWrite(REPLY, 'max', LARGE).patch).toEqual({ settings: { thinking: 'high' } });
    expect(levelWrite(REPLY, 'max', LARGE, 'medium').patch).toEqual({ settings: { thinking: 'medium' } });
    expect(levelWrite(REPLY, 'high', []).patch).toEqual({ settings: { thinking: null } });
    expect(levelWrite(REPLY, 'max', undefined).patch).toEqual({ settings: { thinking: 'max' } });
    expect(levelWrite(REPLY, null, undefined)).toEqual({ kind: 'operation', name: 'support.reply', expected_version: 3, patch: { settings: { thinking: null } } });
  });

  it('writes none on a model with no thinking control where the operation would take a level from above, and keeps an asked none', () => {
    expect(levelWrite(CLASSIFY, 'high', []).patch).toEqual({ settings: { thinking: 'none' } });
    expect(levelWrite(REPLY, 'high', []).patch).toEqual({ settings: { thinking: null } }); // nothing above: cleared
    expect(levelWrite(REPLY, 'none', []).patch).toEqual({ settings: { thinking: 'none' } });
    expect(levelWrite(CLASSIFY, null, []).patch).toEqual({ settings: { thinking: null } }); // Clear stays a clear
  });
});

describe('runModel', () => {
  it("is the operation's own model, else the one it inherits, and none in group unsorted", () => {
    const project = { defaults: { model: 'mid-1' } } as SettingsSpec;
    expect(runModel(REPLY)).toBe('large-1');
    expect(runModel(view('support.classify', { group: 'support', type: 'chat' } as OperationSpec, { settings: { model: 'small-1' } } as GroupSpec, project))).toBe('small-1');
    expect(runModel(view('lead.fit', { group: 'leads', type: 'chat' } as OperationSpec, undefined, project))).toBe('mid-1');
    expect(runModel(view('agents.plan', { group: 'unsorted', type: 'chat' } as OperationSpec, undefined, project))).toBeUndefined();
  });
});

describe('the sentences of a row', () => {
  it('names what is asked and what the model has, in its vendor words', () => {
    expect(lackText({ key: 'support.reply', op: 'support.reply', level: 'medium', nearest: 'low' }, 'small-2', { none: 'None', low: 'Low' }, ['none', 'low']))
      .toBe('`support.reply` asks for Medium: `small-2` has only None and Low.');
    expect(lackText({ key: 'support.reply/low-thinking', op: 'support.reply', variant: 'low-thinking', level: 'low' }, 'mid-1', {}, []))
      .toBe('Variant `low-thinking` of `support.reply` asks for Low: `mid-1` has no thinking control, so the level is cleared.');
    expect(runsText('agents.plan', 'large-1', { low: 'Low', medium: 'Medium', high: 'High' }, ['low', 'medium', 'high']))
      .toBe('`agents.plan` runs `large-1`, which has only Low, Medium and High.');
    expect(runsText('support.classify', 'small-1', {}, [])).toBe('`support.classify` runs `small-1`, which has no thinking control: its level is cleared.');
  });

  it('says none is set where the operation would take a level from above', () => {
    expect(lackText({ key: 'support.reply', op: 'support.reply', level: 'medium' }, 'mid-1', {}, [], 'none'))
      .toBe('`support.reply` asks for Medium: `mid-1` has no thinking control, so its level is set to None, which is what its calls get.');
    // A variant's level is cleared: it takes the operation's.
    expect(lackText({ key: 'support.reply/low-thinking', op: 'support.reply', variant: 'low-thinking', level: 'low' }, 'mid-1', {}, [], 'none'))
      .toBe('Variant `low-thinking` of `support.reply` asks for Low: `mid-1` has no thinking control, so the level is cleared.');
    expect(runsText('support.classify', 'small-1', {}, [], 'none'))
      .toBe('`support.classify` runs `small-1`, which has no thinking control: its level is set to None, which is what its calls get.');
  });
});
