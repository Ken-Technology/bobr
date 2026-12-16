// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, GroupSpec, OperationSpec, Settings, SettingsSpec } from '../../api/types';
import { type Candidate, type DefaultPlan, defaultWrite, promotable, variantOf } from './makeDefault';

const op = (spec: Partial<OperationSpec>): ApiObject => ({
  project: 'demo', kind: 'operation', name: 'support.reply', version: 7,
  spec: { group: 'support', type: 'chat', ...spec } as unknown as ApiObject['spec'],
  updated_at: '2026-12-01T10:00:00Z', updated_by: 'ci',
} as ApiObject);
const variant = (name: string): Candidate => ({ kind: 'variant', raw: `variant:${name}` });
const settings = (raw: string, override: Settings): Candidate => ({ kind: 'settings', raw, override });
// settingsOf is the settings a plan writes on the operation, undefined when it writes nothing.
const settingsOf = (p: DefaultPlan) => (p.kind === 'write' ? (p.write.spec as unknown as { settings: Settings }).settings : undefined);

describe('defaultWrite: a variant', () => {
  const split = op({ settings: { model: 'small-1' }, variants: [{ name: 'default', weight: 80 }, { name: 'concise', weight: 20, settings: { model: 'large-1' } }] });

  it('gives the variant every call, pinned to the version read', () => {
    expect(defaultWrite(split, variant('concise'), [])).toEqual({
      kind: 'write',
      says: "Every call of `support.reply` then runs variant `concise`: its weight becomes 100 and every other variant's 0.",
      write: {
        kind: 'operation', name: 'support.reply', expected_version: 7,
        spec: { group: 'support', type: 'chat', settings: { model: 'small-1' },
          variants: [{ name: 'default', weight: 0 }, { name: 'concise', weight: 100, settings: { model: 'large-1' } }] },
      },
    });
  });

  it('reads the name from raw when the candidate has no variant field', () => {
    expect(variantOf(variant('concise'))).toBe('concise');
    expect(variantOf({ kind: 'variant', raw: 'variant:x', variant: 'default' })).toBe('default');
    expect(defaultWrite(split, { kind: 'variant', raw: 'variant:default', variant: 'default' }, []).kind).toBe('write');
  });

  it('refuses while an experiment runs on the operation', () => {
    expect(defaultWrite(split, variant('concise'), ['reply-split'])).toEqual({
      kind: 'none', says: "`support.reply` has a running experiment, `reply-split`, whose split is its variants' weights. Conclude or stop it first.",
    });
  });

  it('has nothing to write when the variant already has every call, or is gone', () => {
    const shipped = op({ variants: [{ name: 'default', weight: 0 }, { name: 'concise', weight: 5 }] });
    expect(defaultWrite(shipped, variant('concise'), [])).toEqual({ kind: 'none', says: 'Variant `concise` already serves every call of `support.reply`.' });
    expect(defaultWrite(op({}), variant('default'), [])).toEqual({ kind: 'none', says: 'Variant `default` already serves every call of `support.reply`.' });
    expect(defaultWrite(split, variant('terse'), [])).toEqual({ kind: 'none', says: '`support.reply` has no variant `terse` now: it was removed after the run.' });
    expect(defaultWrite(op({}), variant('terse'), [])).toEqual({ kind: 'none', says: '`support.reply` has no variant `terse` now: it was removed after the run.' });
  });

  it('writes when the variant holds weight beside another that also does', () => {
    const shared = op({ variants: [{ name: 'default', weight: 50 }, { name: 'concise', weight: 50 }, { name: 'off', weight: 0 }] });
    expect(defaultWrite(shared, variant('concise'), [])).toMatchObject({
      kind: 'write', write: { spec: { variants: [{ name: 'default', weight: 0 }, { name: 'concise', weight: 100 }, { name: 'off', weight: 0 }] } },
    });
  });
});

describe('defaultWrite: a settings candidate', () => {
  const base = { model: 'large-1', vendors: ['fake-a'], thinking: 'medium', max_tokens: 1024 } as Settings;

  it("lays its settings over the operation's, dropping the vendors of another model", () => {
    const plan = defaultWrite(op({ settings: base }), settings('model:small-2,thinking=low', { model: 'small-2', thinking: 'low' }), []);
    expect(plan).toEqual({
      kind: 'write',
      says: "Every call of `support.reply` then runs `model:small-2,thinking=low`: the operation's `model`, `thinking` become the candidate's.",
      write: { kind: 'operation', name: 'support.reply', expected_version: 7,
        spec: { group: 'support', type: 'chat', settings: { model: 'small-2', thinking: 'low', max_tokens: 1024 } } },
    });
  });

  it('keeps the vendors when the model stays', () => {
    const plan = defaultWrite(op({ settings: base }), settings('model:large-1,max_tokens=2048', { model: 'large-1', max_tokens: 2048 }), []);
    expect(settingsOf(plan)).toEqual({ ...base, max_tokens: 2048 });
  });

  it('keeps the vendors the candidate sets with another model', () => {
    const plan = defaultWrite(op({ settings: base }), settings('settings:{...}', { model: 'small-2', vendors: ['fake-b'] }), []);
    expect(settingsOf(plan)).toEqual({ ...base, model: 'small-2', vendors: ['fake-b'] });
  });

  it('lays a settings file over the operation, as the run kept it, and skips the fields it leaves unset', () => {
    const file: Candidate = { kind: 'settings', raw: 'settings:tuned.json', file: 'tuned.json', override: { temperature: null, max_tokens: 512 } };
    expect(promotable(file)).toBe(true);
    const plan = defaultWrite(op({ settings: base }), file, []);
    expect(plan).toMatchObject({ kind: 'write', says: "Every call of `support.reply` then runs `settings:tuned.json`: the operation's `max_tokens` becomes the candidate's." });
    expect(settingsOf(plan)).toEqual({ ...base, max_tokens: 512 });
  });

  it('leaves out the eval gate, which a call never merges, so the run did not test it', () => {
    const gated = op({ settings: { ...base, eval_gate: 'required' } });
    const plan = defaultWrite(gated, settings('settings:{...}', { eval_gate: 'off', max_tokens: 512 }), []);
    expect(plan).toMatchObject({ kind: 'write', says: "Every call of `support.reply` then runs `settings:{...}`: the operation's `max_tokens` becomes the candidate's." });
    expect(settingsOf(plan)).toEqual({ ...base, eval_gate: 'required', max_tokens: 512 });
    expect(promotable(settings('settings:{...}', { eval_gate: 'off' }))).toBe(false);
  });

  it('lays its settings over an operation that sets none, keeping its variants', () => {
    const plain = op({ variants: [{ name: 'default', weight: 100 }] });
    expect(defaultWrite(plain, settings('model:small-2', { model: 'small-2' }), [])).toMatchObject({
      kind: 'write', write: { spec: { group: 'support', type: 'chat', settings: { model: 'small-2' }, variants: [{ name: 'default', weight: 100 }] } },
    });
  });

  it('keeps a serving variant that sets only fields the candidate leaves alone', () => {
    const plan = defaultWrite(op({ settings: base, variants: [{ name: 'default', weight: 100, settings: { max_tokens: 512 } }] }), settings('model:small-2', { model: 'small-2' }), []);
    expect(plan.kind === 'write' && (plan.write.spec as unknown as OperationSpec).variants).toEqual([{ name: 'default', weight: 100, settings: { max_tokens: 512 } }]);
  });

  it('has nothing to write when the operation already runs it', () => {
    expect(defaultWrite(op({ settings: base }), settings('model:large-1', { model: 'large-1' }), [])).toEqual({
      kind: 'none', says: '`support.reply` already runs `model:large-1`.',
    });
  });

  it('refuses a field a serving variant sets, since the variant wins', () => {
    const shadowed = op({ settings: base, variants: [{ name: 'default', weight: 100, settings: { thinking: 'high' } }, { name: 'off', weight: 0 }] });
    expect(defaultWrite(shadowed, settings('model:small-2,thinking=low', { model: 'small-2', thinking: 'low' }), [])).toEqual({
      kind: 'none',
      says: "Variant `default` of `support.reply` sets `thinking`, which wins over the operation's settings, so its calls would not run `model:small-2,thinking=low`. Change the variant instead.",
    });
  });

  it("refuses another model while a serving variant sets its own vendors, which the model's would not drop", () => {
    const routed = op({ settings: base, variants: [{ name: 'default', weight: 100, settings: { vendors: ['fake-c'] } }] });
    expect(defaultWrite(routed, settings('model:small-2', { model: 'small-2' }), [])).toEqual({
      kind: 'none',
      says: "Variant `default` of `support.reply` sets `vendors`, which wins over the operation's settings, so its calls would not run `model:small-2`. Change the variant instead.",
    });
    expect(defaultWrite(routed, settings('model:large-1,max_tokens=2048', { model: 'large-1', max_tokens: 2048 }), []).kind).toBe('write');
  });

  it('writes past a variant that sets the field but serves no call', () => {
    const idle = op({ settings: base, variants: [{ name: 'default', weight: 100 }, { name: 'off', weight: 0, settings: { thinking: 'high' } }] });
    expect(defaultWrite(idle, settings('model:large-1,thinking=low', { model: 'large-1', thinking: 'low' }), []).kind).toBe('write');
  });

  it("refuses privacy over the operation's own, which narrows it rather than replacing it", () => {
    const zdr = op({ settings: { ...base, privacy: { zdr: true } } });
    expect(defaultWrite(zdr, settings('settings:{...}', { privacy: { no_training: true } }), [])).toEqual({
      kind: 'none',
      says: "`settings:{...}` sets `privacy`, which narrows the operation's own rather than replacing it, so a write cannot keep what the run tested. Change the operation's privacy instead.",
    });
    expect(defaultWrite(op({ settings: base }), settings('settings:{...}', { privacy: { no_training: true } }), []).kind).toBe('write');
  });

  it('refuses while an experiment runs on the operation', () => {
    expect(defaultWrite(op({ settings: base }), settings('model:small-2', { model: 'small-2' }), ['reply-split'])).toEqual({
      kind: 'none', says: "`support.reply` has a running experiment, `reply-split`, whose split is its variants' weights. Conclude or stop it first.",
    });
  });
});

describe('promotable', () => {
  it('is a variant, or a settings candidate with settings of its own', () => {
    expect(promotable(variant('concise'))).toBe(true);
    expect(promotable(settings('model:small-2', { model: 'small-2' }))).toBe(true);
    expect(promotable(settings('settings:{"temperature":null}', { temperature: null }))).toBe(false);
    expect(promotable({ kind: 'settings', raw: 'settings:tuned.json', file: 'tuned.json', override: null })).toBe(false);
    expect(promotable({ kind: 'settings', raw: 'settings:tuned.json', file: 'tuned.json' })).toBe(false);
    for (const raw of ['stable', 'recorded']) expect(promotable({ kind: raw as Candidate['kind'], raw })).toBe(false);
    expect(promotable({ kind: 'recorded_run', raw: 'recorded:run-q2/variant:default', recorded_run: 'run-q2', recorded_candidate: 'variant:default' })).toBe(false);
    expect(promotable({ kind: 'file', raw: 'file:p.yaml#support.reply', file: 'p.yaml', operation: 'support.reply' })).toBe(false);
    expect(promotable({ kind: 'runner', raw: 'runner:claude/large-1', runner: 'claude', model: 'large-1' })).toBe(false);
  });
});

describe('defaultWrite: the model in force', () => {
  const group: GroupSpec = { settings: { model: 'small-1' } } as GroupSpec;

  it("keeps the operation's vendors when the candidate's model is the one it inherits", () => {
    const inherits = op({ settings: { vendors: ['fake-b'] } });
    expect(settingsOf(defaultWrite(inherits, settings('model:small-1,temperature:0', { model: 'small-1', temperature: 0 }), [], { group })))
      .toEqual({ vendors: ['fake-b'], model: 'small-1', temperature: 0 });
  });

  it('drops them for another model, as a call would', () => {
    const inherits = op({ settings: { vendors: ['fake-b'] } });
    expect(settingsOf(defaultWrite(inherits, settings('model:large-1', { model: 'large-1' }), [], { group }))).toEqual({ model: 'large-1' });
  });

  it('reads the project default when the group sets no model', () => {
    const project: SettingsSpec = { defaults: { model: 'small-1' } } as SettingsSpec;
    const inherits = op({ settings: { vendors: ['fake-b'] } });
    expect(settingsOf(defaultWrite(inherits, settings('model:small-1,temperature:0', { model: 'small-1', temperature: 0 }), [], { project })))
      .toEqual({ vendors: ['fake-b'], model: 'small-1', temperature: 0 });
  });
});
