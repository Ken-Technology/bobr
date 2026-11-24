// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { GroupSpec, ModelSpec, OperationSpec, SettingsSpec, Variant } from '../../api/types';
import { changedPaths, changeLines, editRole, effectiveRoute, effectiveSettings, headerProblem, NAME, TEMPLATES } from './registry';

const model: ModelSpec = {
  types: ['chat'],
  route: [
    { vendors: [{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3, timeout_ms: 30000 }, { vendor: 'fake-b', vendor_model: 'b-large' }] },
    { vendors: [{ vendor: 'fake-c', vendor_model: 'c-large', capabilities: { thinking_levels: ['low', 'high'] } }] },
  ],
};

describe('effectiveSettings', () => {
  const project: SettingsSpec = { defaults: { thinking: 'low', max_tokens: 256, temperature: 0.5 } };
  const group: GroupSpec = { settings: { model: 'small-1', max_tokens: 512 } };

  it('takes the operation over the group and the group over the project, naming each source', () => {
    const op: OperationSpec = { group: 'support', type: 'chat', settings: { max_tokens: 1024 } };
    const s = effectiveSettings(op, group, project);
    expect(s.max_tokens).toEqual({ value: 1024, source: 'operation' });
    expect(s.model).toEqual({ value: 'small-1', source: 'group' });
    expect(s.thinking).toEqual({ value: 'low', source: 'project' });
    expect(s.temperature).toEqual({ value: 0.5, source: 'project' });
    expect(s.prompt).toBeUndefined();
  });

  it('lets a variant win over the operation', () => {
    const op: OperationSpec = { group: 'support', type: 'chat', settings: { model: 'large-1', thinking: 'medium' } };
    const b: Variant = { name: 'b', weight: 50, settings: { model: 'small-2' } };
    const s = effectiveSettings(op, group, project, b);
    expect(s.model).toEqual({ value: 'small-2', source: 'variant' });
    expect(s.thinking).toEqual({ value: 'medium', source: 'operation' });
  });

  it('keeps a temperature of 0 and a capture of false: they are set', () => {
    const op: OperationSpec = { group: 'g', type: 'chat', settings: { temperature: 0, capture: false } };
    const s = effectiveSettings(op, undefined, project);
    expect(s.temperature).toEqual({ value: 0, source: 'operation' });
    expect(s.capture).toEqual({ value: false, source: 'operation' });
  });

  it('drops an inherited vendor order when a level sets another model and no vendors', () => {
    const withOrder: GroupSpec = { settings: { model: 'large-1', vendors: ['fake-c', 'fake-a'] } };
    const other: OperationSpec = { group: 'g', type: 'chat', settings: { model: 'small-1' } };
    expect(effectiveSettings(other, withOrder).vendors).toBeUndefined();
    const sameModel: OperationSpec = { group: 'g', type: 'chat', settings: { model: 'large-1' } };
    expect(effectiveSettings(sameModel, withOrder).vendors).toEqual({ value: ['fake-c', 'fake-a'], source: 'group' });
    const ownOrder: OperationSpec = { group: 'g', type: 'chat', settings: { model: 'small-1', vendors: ['fake-b'] } };
    expect(effectiveSettings(ownOrder, withOrder).vendors).toEqual({ value: ['fake-b'], source: 'operation' });
  });
});

describe('effectiveRoute', () => {
  it('is the model route without a vendor order', () => {
    expect(effectiveRoute(model).tiers).toBe(model.route);
    expect(effectiveRoute(undefined).tiers).toEqual([]);
  });

  it('is one tier per named vendor, in that order, with its own entry', () => {
    const r = effectiveRoute(model, ['fake-c', 'fake-a']);
    expect(r.missing).toBeUndefined();
    expect(r.tiers).toHaveLength(2);
    expect(r.tiers[0].vendors).toEqual([{ vendor: 'fake-c', vendor_model: 'c-large', capabilities: { thinking_levels: ['low', 'high'] } }]);
    expect(r.tiers[1].vendors).toEqual([{ vendor: 'fake-a', vendor_model: 'a-large', weight: 3, timeout_ms: 30000 }]);
  });

  it('names the first vendor the route does not have', () => {
    expect(effectiveRoute(model, ['fake-a', 'fake-x', 'fake-y'])).toEqual({ tiers: [], missing: 'fake-x' });
  });

  it('keeps sync entries only, as a live call does', () => {
    const a = { vendor: 'fake-a', vendor_model: 'a-large' };
    const aBatch = { vendor: 'fake-a', vendor_model: 'a-batch', lane: 'batch' as const };
    const bFlex = { vendor: 'fake-b', vendor_model: 'b-large', lane: 'flex' as const };
    const lanes: ModelSpec = { types: ['chat'], route: [{ vendors: [aBatch, a] }, { vendors: [bFlex] }] };
    expect(effectiveRoute(lanes).tiers).toEqual([{ vendors: [a] }]);
    expect(effectiveRoute(lanes, ['fake-a']).tiers).toEqual([{ vendors: [a] }]);
    expect(effectiveRoute(lanes, ['fake-b'])).toEqual({ tiers: [], missing: 'fake-b' });
    expect(effectiveRoute({ types: ['chat'], route: [{ vendors: [aBatch] }] }).tiers).toEqual([]);
  });
});

describe('changes', () => {
  it('lists changed leaves in dot form, sorted', () => {
    expect(changedPaths({ a: { b: 1, c: 2 } }, { a: { b: 1, c: 3 }, d: true })).toEqual([
      { path: 'a.c', before: 2, after: 3 },
      { path: 'd', after: true },
    ]);
  });

  it('compares arrays whole', () => {
    expect(changedPaths({ x: [1, 2] }, { x: [1, 3] })).toEqual([{ path: 'x', before: [1, 2], after: [1, 3] }]);
    expect(changedPaths({ x: [1, 2] }, { x: [1, 2] })).toEqual([]);
  });

  it('reaches the leaves of an object that appears or goes away', () => {
    expect(changedPaths({}, { settings: { max_tokens: 512 } })).toEqual([{ path: 'settings.max_tokens', after: 512 }]);
  });

  it('writes the lines a change shows', () => {
    expect(changeLines(null, { a: 1 })).toEqual(['Created']);
    expect(changeLines({ a: 1 }, null)).toEqual(['Deleted']);
    expect(changeLines({ a: 1 }, { a: 2 }, 12)[0]).toBe('Reverted change 12');
    expect(
      changeLines(
        { sensitive: true, settings: { max_tokens: 512, model: 'small-1' } },
        { settings: { max_tokens: 1024, temperature: 0.2, model: 'large-1' } },
      ),
    ).toEqual([
      'sensitive: removed (was true)',
      'settings.max_tokens: 512 to 1024',
      'settings.model: small-1 to large-1',
      'settings.temperature: set to 0.2',
    ]);
  });
});

describe('editing rules', () => {
  it('asks admin for vendors and settings, change for the rest', () => {
    expect(editRole('vendor')).toBe('admin');
    expect(editRole('settings')).toBe('admin');
    expect(editRole('operation')).toBe('change');
    expect(editRole('model')).toBe('change');
  });

  it('starts each kind from a template and checks names', () => {
    expect(TEMPLATES.operation).toEqual({ group: '', type: 'chat' });
    expect(TEMPLATES.settings).toEqual({});
    expect(NAME.test('support.reply')).toBe(true);
    expect(NAME.test('Support')).toBe(false);
    expect(NAME.test('.x')).toBe(false);
    expect(NAME.test('a'.repeat(129))).toBe(false);
  });

  it('refuses a reason a request header cannot carry', () => {
    expect(headerProblem('longer replies, see TASK-7')).toBeUndefined();
    expect(headerProblem('café')).toBeUndefined();
    expect(headerProblem('ship it \u{1F680}')).toContain('cannot carry');
  });
});
