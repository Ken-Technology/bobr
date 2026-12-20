// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import {
  factRows, noteText, parseReplace, placeGroups, placesText, proposedName, replaceBody, replaceHref, type ReplaceRef, startTicked, takesLevel,
  whereText,
} from './replace';

const ref = (id: string, role: string, more: Partial<ReplaceRef> = {}): ReplaceRef => {
  const [kind, name] = id.split('#')[0].split('/');
  return { id, kind: kind as ReplaceRef['kind'], name, field: 'model', role, model: 'small-1', action: 'swap', ticked: false, ...more };
};

describe('replaceHref', () => {
  it('builds the address the inbox, the model page and Models link to', () => {
    expect(replaceHref({ from: ['small-1'] })).toBe('#/replace?from=small-1');
    expect(replaceHref({ from: ['small-1', 'small-2'], to: 'large-1' })).toBe('#/replace?from=small-1,small-2&to=large-1');
    expect(replaceHref({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'small-1-1214' })).toBe('#/replace?from=small-1&vendor=fake-b&vendor_model=small-1-1214');
    expect(replaceHref({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'acme/Small 1' })).toBe('#/replace?from=small-1&vendor=fake-b&vendor_model=acme%2FSmall%201');
    expect(replaceHref({ from: ['small-1'], vendor: 'fake-b' })).toBe('#/replace?from=small-1');
  });

  it('reads back what it built', () => {
    const q = (h: string) => new URLSearchParams(h.slice(h.indexOf('?') + 1));
    expect(parseReplace(q(replaceHref({ from: ['small-1', 'small-2'], to: 'large-1' }))))
      .toEqual({ from: ['small-1', 'small-2'], to: 'large-1', vendor: undefined, vendorModel: undefined });
    expect(parseReplace(q(replaceHref({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'acme/Small 1' }))))
      .toEqual({ from: ['small-1'], to: undefined, vendor: 'fake-b', vendorModel: 'acme/Small 1' });
    expect(parseReplace(new URLSearchParams('from=small-1,,small-1, small-2')).from).toEqual(['small-1', 'small-2']);
  });
});

describe('proposedName', () => {
  it('starts from to, else from the vendor id when it is a valid object name', () => {
    expect(proposedName({ from: ['small-1'], to: 'large-1', vendor: 'fake-b', vendorModel: 'small-1-1214' })).toBe('large-1');
    expect(proposedName({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'small-1-1214' })).toBe('small-1-1214');
    expect(proposedName({ from: ['small-1'], vendor: 'fake-b', vendorModel: 'acme/Small-1' })).toBeUndefined();
    expect(proposedName({ from: ['small-1'] })).toBeUndefined();
  });
});

describe('replaceBody', () => {
  const base = { from: ['small-1'], to: 'large-1', exists: true, levels: {} };

  it('lists every place first, ticking none', () => {
    expect(replaceBody({ ...base, ticked: undefined })).toEqual({ from: ['small-1'], to: 'large-1', refs: [] });
  });

  it('sends the ticked places in order, and a picked level only for a ticked place', () => {
    const ticked = new Set(['operation/support.reply#/settings/model', 'group/support#/settings/model']);
    const levels = { 'operation/support.reply#/settings/model': 'high', 'operation/agents.plan#/settings/model': 'low' } as const;
    expect(replaceBody({ ...base, ticked, levels })).toEqual({
      from: ['small-1'], to: 'large-1', refs: ['group/support#/settings/model', 'operation/support.reply#/settings/model'],
      thinking: { 'operation/support.reply#/settings/model': 'high' },
    });
  });

  it('asks to add the model under the vendor id only when it does not exist', () => {
    const c = { ...base, to: 'small-1-1214', vendor: 'fake-b', vendorModel: 'small-1-1214', ticked: undefined };
    expect(replaceBody({ ...c, exists: false }).create).toEqual({ vendor_models: { 'fake-b': 'small-1-1214' } });
    expect(replaceBody({ ...c, exists: true }).create).toBeUndefined();
  });
});

describe('places', () => {
  const refs = [
    ref('budget/team-cap#/match/model/0', 'budget_match', { action: 'add', field: 'match models' }),
    ref('group/support#/settings/model', 'model', { field: 'default model', follows: ['operation/support.classify'] }),
    ref('judge/panel-a#/panel/1', 'judge_model', { field: 'panel' }),
    ref('judge/tone#/model', 'judge_model', { field: 'judge model' }),
    ref('operation/support.classify#/settings/model', 'follows', { field: 'model, from group support', action: 'set' }),
    ref('operation/support.reply#/settings/model', 'model'),
    ref('operation/support.reply#/variants/1/settings/model', 'model', { field: 'variant b model' }),
    ref('override/tenant-7.support.reply#/settings/model', 'model', { problem: 'large-1 is routed to none of the vendors this setting orders: fake-c' }),
    ref('settings/project#/defaults/model', 'model', { field: 'default model' }),
  ];

  it('groups them as the page lists them, keeping the server order inside a group', () => {
    expect(placeGroups(refs).map((g) => [g.label, g.refs.map((r) => r.name)])).toEqual([
      ['Operations', ['support.classify', 'support.reply']],
      ['Variants', ['support.reply']],
      ['Overrides', ['tenant-7.support.reply']],
      ['Budgets', ['team-cap']],
      ['Judges', ['panel-a', 'tone']],
      ['Group defaults', ['support']],
      ['Project default', ['project']],
    ]);
  });

  it('ticks every place but the follows rows and the ones the new model cannot take', () => {
    expect([...startTicked(refs)].sort()).toEqual([
      'budget/team-cap#/match/model/0', 'group/support#/settings/model', 'judge/panel-a#/panel/1', 'judge/tone#/model',
      'operation/support.reply#/settings/model', 'operation/support.reply#/variants/1/settings/model', 'settings/project#/defaults/model',
    ]);
  });

  it('knows which places take a thinking level', () => {
    expect(refs.filter(takesLevel).map((r) => r.id)).toEqual([
      'group/support#/settings/model', 'judge/tone#/model', 'operation/support.classify#/settings/model',
      'operation/support.reply#/settings/model', 'operation/support.reply#/variants/1/settings/model',
      'override/tenant-7.support.reply#/settings/model', 'settings/project#/defaults/model',
    ]);
  });

  it('says where each one is', () => {
    expect(refs.map(whereText)).toEqual([
      'Counted by the budget',
      'Default for its operations',
      "In the judge's panel",
      'The model the judge runs on',
      'Takes its model from group `support`',
      'Its model',
      'Variant `b`',
      'The model it sets',
      'Default for every operation',
    ]);
  });

  it('counts the ticked ones by group', () => {
    const on = new Set(['operation/support.reply#/settings/model', 'operation/support.reply#/variants/1/settings/model',
      'group/support#/settings/model', 'budget/team-cap#/match/model/0']);
    expect(placesText(placeGroups(refs), on)).toBe('1 operation, 1 variant, 1 budget and 1 group default');
  });
});

describe('noteText', () => {
  it('capitalizes a note that starts with a level, and keeps a model name as it is', () => {
    expect(noteText('minimal is not a level of large-1: it will use low')).toBe('Minimal is not a level of large-1: it will use low');
    expect(noteText('small-2 takes no thinking level: thinking is left out here')).toBe('small-2 takes no thinking level: thinking is left out here');
  });
});

describe('factRows', () => {
  it('compares price, context, thinking and vendors, and marks what is the same', () => {
    expect(factRows({
      from: [{ name: 'small-1', exists: true, price_input: 0.2, price_output: 0.8, prices: [{ input: 0.2, output: 0.8 }], context_window: 128000,
        thinking_levels: ['low', 'medium'], vendors: ['fake-b', 'fake-a'], tiers: [['fake-b'], ['fake-a']] }],
      to: { name: 'small-1-1214', exists: false, price_input: 0.2, price_output: 0.8, prices: [{ input: 0.2, output: 0.8 }], context_window: 0,
        thinking_levels: ['low', 'medium'], vendors: ['fake-b', 'fake-a'], tiers: [['fake-b'], ['fake-a']] },
    })).toEqual([
      { label: 'Price per 1M tokens', values: ['$0.20 in, $0.80 out', '$0.20 in, $0.80 out'], same: true },
      { label: 'Context', values: ['128k tokens', 'Unknown'], same: false },
      { label: 'Thinking', values: ['Low, Medium', 'Low, Medium'], same: true },
      { label: 'Vendors', values: ['`fake-b` → `fake-a`', '`fake-b` → `fake-a`'], same: true },
    ]);
  });

  it('reads the route prices as a range, vendors by tier, and never marks two unknowns the same', () => {
    expect(factRows({
      from: [{ name: 'large-1', exists: true, price_input: 3, price_output: 15, prices: [{ input: 3, output: 15 }], context_window: 0,
        thinking_levels: [], vendors: ['fake-a', 'fake-b', 'fake-c'], tiers: [['fake-a', 'fake-b'], ['fake-c']] }],
      to: { name: 'mid-1', exists: true, price_input: 0.1113, price_output: 0.4451, context_window: 0, thinking_levels: [],
        prices: [{ input: 0.1113, output: 0.4451 }, { input: 0.2, output: 0.8 }], vendors: ['fake-a', 'fake-b', 'fake-c'], tiers: [['fake-a', 'fake-b'], ['fake-c']] },
    })).toEqual([
      // priceText, the models list's wording, keeps a price's four decimals: $0.1113, not $0.11.
      { label: 'Price per 1M tokens', values: ['$3.00 in, $15.00 out', '$0.1113 to $0.20 in, $0.4451 to $0.80 out'], same: false },
      { label: 'Context', values: ['Unknown', 'Unknown'], same: false },
      { label: 'Thinking', values: ['No thinking control', 'No thinking control'], same: true },
      { label: 'Vendors', values: ['`fake-a`, `fake-b` → `fake-c`', '`fake-a`, `fake-b` → `fake-c`'], same: true },
    ]);
  });

  it('marks two models with no price or no route as unknown, not the same', () => {
    const none = (name: string) => ({ name, exists: true, price_input: 0, price_output: 0, prices: [], context_window: 0,
      thinking_levels: [], vendors: [], tiers: [] });
    const rows = factRows({ from: [none('small-1')], to: none('small-2') });
    expect(rows.map((r) => [r.label, r.values[0], r.same])).toEqual([
      ['Price per 1M tokens', 'No price', false], ['Context', 'Unknown', false], ['Thinking', 'No thinking control', true], ['Vendors', 'No route', false],
    ]);
  });
});
