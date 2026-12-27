// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { ApiObject, GroupSpec, ModelSpec, OperationSpec, SettingsSpec, Variant } from '../../api/types';
import {
  changedPaths, changeLines, editRole, effectiveRoute, effectiveSettings, headerProblem, NAME, needWords, opView, priceUsd, type Registry, routeText,
} from './registry';
import * as exported from './registry';
import * as objects from '../../lib/objects';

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

  it('reads the eval_gate from the operation, its group or the project, never a variant', () => {
    const gated: GroupSpec = { settings: { eval_gate: 'required' } };
    const op: OperationSpec = { group: 'support', type: 'chat' };
    const only: Variant = { name: 'only', weight: 1, settings: { eval_gate: 'off' } };
    expect(effectiveSettings(op, gated, project, only).eval_gate).toEqual({ value: 'required', source: 'group' });
    const own: OperationSpec = { ...op, settings: { eval_gate: 'off' } };
    expect(effectiveSettings(own, gated, project, only).eval_gate).toEqual({ value: 'off', source: 'operation' });
    expect(effectiveSettings(op, undefined, { defaults: { eval_gate: 'advisory' } }).eval_gate).toEqual({ value: 'advisory', source: 'project' });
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

describe('opView', () => {
  const opObject = (spec: OperationSpec): ApiObject => ({
    project: 'demo', kind: 'operation', name: 'support.reply', version: 1, spec: spec as never,
    updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
  });
  const registry = (): Registry => ({
    operations: [], models: [], vendors: [], groups: [], overrides: [], families: [], loading: false, reload: () => undefined,
  });

  it('reads the settings of an only variant, as every call runs it', () => {
    const op = opObject({ group: 'support', type: 'chat', settings: { model: 'a' }, variants: [{ name: 'only', weight: 1, settings: { model: 'b' } }] });
    expect(opView(registry(), op).settings.model).toEqual({ value: 'b', source: 'variant' });
  });

  it('reads the operation\'s own settings when there are two variants', () => {
    const op = opObject({
      group: 'support', type: 'chat', settings: { model: 'a' },
      variants: [{ name: 'x', weight: 50, settings: { model: 'b' } }, { name: 'y', weight: 50 }],
    });
    expect(opView(registry(), op).settings.model).toEqual({ value: 'a', source: 'operation' });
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

  it('reads a key named constructor as added or removed, by the side that holds it', () => {
    expect(changedPaths({ exporters: {} }, { exporters: { constructor: { url: 'a' } } })).toEqual([{ path: 'exporters.constructor.url', after: 'a' }]);
    expect(changedPaths({ exporters: { constructor: { url: 'a' } } }, { exporters: {} })).toEqual([{ path: 'exporters.constructor.url', before: 'a' }]);
  });

  it('compares arrays whole', () => {
    expect(changedPaths({ x: [1, 2] }, { x: [1, 3] })).toEqual([{ path: 'x', before: [1, 2], after: [1, 3] }]);
    expect(changedPaths({ x: [1, 2] }, { x: [1, 2] })).toEqual([]);
  });

  it('compares the objects in an array with no regard to key order', () => {
    // The server's dry-run before comes from Postgres, which orders keys its own way; its after keeps the written order.
    const before = { samples: [{ type: 'chat', request: { a: 1, b: { c: 1, d: 2 } }, status: 200 }] };
    const after = { samples: [{ status: 200, request: { b: { d: 2, c: 1 }, a: 1 }, type: 'chat' }] };
    expect(changedPaths(before, after)).toEqual([]);
    expect(changeLines(before, { ...after, path: '/v2' })).toEqual(['path: set to /v2']);
    expect(changedPaths({ x: [{ a: 1, b: 2 }] }, { x: [{ b: 2, a: 3 }] })).toEqual([{ path: 'x', before: [{ a: 1, b: 2 }], after: [{ b: 2, a: 3 }] }]);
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
      'max tokens: 512 to 1,024',
      'model: small-1 to large-1',
      'temperature: set to 0.2',
    ]);
  });

  it("names a model's types and prices and a setting in words, and keeps any other path as it is", () => {
    expect(changeLines({ types: ['chat'], price: { input: 2.5, output: 12 } }, { types: ['chat', 'rerank'], price: { input: 3, output: 15, cache_read: 0.3 } })).toEqual([
      'cache read price: set to $0.30',
      'input price: $2.50 to $3.00',
      'output price: $12.00 to $15.00',
      'types: chat to chat, rerank',
    ]);
    expect(changeLines({ settings: { vendors: ['fake-a'] } }, { settings: { vendors: ['fake-c', 'fake-a'], eval_gate: 'required' } })).toEqual([
      'eval gate: set to required',
      'vendors: fake-a to fake-c, fake-a',
    ]);
    expect(changeLines({ defaults: { thinking: 'medium' } }, { defaults: { thinking: 'low', max_tokens: 2048 } })).toEqual([
      'default max tokens: set to 2,048',
      'default thinking: medium to low',
    ]);
    expect(changeLines({ limit: 5, price: { unit_kind: 'second' } }, { limit: 1000, price: { unit_kind: 'image' } })).toEqual([
      'limit: 5 to 1000',
      'price.unit_kind: second to image',
    ]);
  });
});

describe('prices and routes', () => {
  it('writes a price with two decimals from a cent up, more only when it has them, and significant digits under a cent', () => {
    expect([0.2, 0.8, 1.6, 3, 15, 2.5, 0.075, 1234.5].map(priceUsd)).toEqual(['$0.20', '$0.80', '$1.60', '$3.00', '$15.00', '$2.50', '$0.075', '$1,234.50']);
    expect([0, 0.006, 0.0042, 0.000022, 0.00375].map(priceUsd)).toEqual(['$0.00', '$0.006', '$0.0042', '$0.000022', '$0.00375']);
  });

  it('lists every tier of a route in order', () => {
    expect(routeText(model.route)).toBe('fake-a, fake-b → fake-c');
    expect(routeText([{ vendors: [{ vendor: 'fake-a', vendor_model: 'a' }, { vendor: 'fake-a', vendor_model: 'a', lane: 'batch' }] }])).toBe('fake-a');
    expect(routeText(undefined)).toBe('');
  });
});

describe('editing rules', () => {
  it('asks admin for the kinds the server keeps from a change key, change for the rest', () => {
    expect(editRole('vendor')).toBe('admin');
    expect(editRole('settings')).toBe('admin');
    expect(editRole('catalog_source')).toBe('admin');
    expect(editRole('budget')).toBe('admin');
    expect(editRole('rate_limit')).toBe('admin');
    expect(editRole('operation')).toBe('change');
    expect(editRole('model')).toBe('change');
    expect(editRole('family')).toBe('change');
  });

  it('keeps no starting spec for a JSON editor', () => {
    expect(Object.keys(exported)).not.toContain('TEMPLATES');
  });

  it('still hands on the change helpers of lib/objects, and keeps the thinking ladder', () => {
    for (const n of ['changedPaths', 'changeLines', 'editRole', 'headerProblem', 'NAME', 'priceUsd', 'SETTING_KEYS', 'valueText'] as const) {
      expect(exported[n], n).toBe(objects[n]);
    }
    expect(exported.THINKING_LADDER).toEqual(['none', 'minimal', 'low', 'medium', 'high', 'max']);
  });

  it('checks names', () => {
    expect(NAME.test('support.reply')).toBe(true);
    expect(NAME.test('Support')).toBe(false);
    expect(NAME.test('.x')).toBe(false);
    expect(NAME.test('a'.repeat(129))).toBe(false);
  });

  it('takes a reason in any language, and refuses only control characters', () => {
    expect(headerProblem('longer replies, see TASK-7')).toBeUndefined();
    expect(headerProblem('café')).toBeUndefined();
    expect(headerProblem('日本語')).toBeUndefined();
    expect(headerProblem('ship it \u{1F680}')).toBeUndefined();
    // The server refuses every character below 0x20, a tab too (plainText in internal/api/call.go).
    expect(headerProblem('tab\tis not')).toContain('cannot carry');
    expect(headerProblem('a\nb')).toContain('cannot carry');
    expect(headerProblem('a\u007fb')).toContain('cannot carry');
  });

  it('refuses a reason over the server\'s 1,000 bytes, counted as UTF-8 after trimming', () => {
    expect(headerProblem('a'.repeat(1000))).toBeUndefined();
    expect(headerProblem(` ${'a'.repeat(1000)} `)).toBeUndefined(); // the client and the server trim the ends
    expect(headerProblem('a'.repeat(1001))).toBe('Too long: a request header holds at most 1,000 bytes, and this is 1,001. Shorten it.');
    // 334 Japanese characters are 1,002 bytes: three each.
    expect(headerProblem('語'.repeat(333))).toBeUndefined();
    expect(headerProblem('語'.repeat(334))).toContain('this is 1,002');
  });
});

describe('needWords', () => {
  it('says a requirement in words, as the privacy block shows it', () => {
    expect(needWords('zdr, no-training, region=eu')).toBe('zero data retention, no training, region eu');
    expect(needWords('zdr')).toBe('zero data retention');
    expect(needWords('')).toBe('');
    expect(needWords('region=eu-west-1, something-new')).toBe('region eu-west-1, something-new');
  });
});
