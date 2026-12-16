// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, GroupSpec, ModelSpec, OperationSpec, SettingsSpec } from '../../api/types';
import { asked, lacking, lackText, levelWrite, modelWrite, runModel, runsText } from './opsThinking';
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
  });
});

describe('modelWrite', () => {
  it("writes the model, drops an order the new route lacks, and moves a lacking level to the nearest", () => {
    expect(modelWrite(REPLY, { model: 'small-2', spec: SMALL2, levels: ['none', 'low'], picks: {} })).toEqual({
      kind: 'operation', name: 'support.reply', expected_version: 3,
      patch: { settings: { model: 'small-2', vendors: null, thinking: 'low' } },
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
});
