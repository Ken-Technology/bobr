// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type FixtureObjects, findReferences } from './references';

const objects = (o: Record<string, Record<string, unknown>>): FixtureObjects =>
  new Map(Object.entries(o).map(([k, v]) => [k, new Map(Object.entries(v))]));

// One project with every kind of field that can name small-1, as internal/refs's own test has it.
const OBJS = objects({
  settings: { project: { defaults: { model: 'small-1' } } },
  group: { support: { settings: { model: 'small-1' } }, billing: {} },
  operation: {
    'support.reply': {
      group: 'support', budget_model: 'small-1', settings: { model: 'large-1', picks: { models: [{ model: 'small-1' }] } },
      variants: [{ name: 'a', weight: 50 }, { name: 'b', weight: 50, settings: { model: 'small-1' } }],
    },
    'support.classify': { group: 'support' },
    'search.embed': { group: 'billing' },
    'agents.plan': { group: 'gone' },
  },
  override: { t0: { tenant: 't0', operation: 'support.reply', settings: { model: 'small-1' } } },
  budget: { 'team-cap': { match: { model: ['large-1', 'small-1'] }, exclude: { model: ['small-1'] }, switch_to: 'small-1', exempt: [{ models: ['x-1', 'small-1'] }] } },
  family: { small: { current: 'small-1' } },
  judge: { helpful: { model: 'small-1', panel: ['large-1', 'small-1'] } },
});

const line = (r: { id: string; role: string; field: string }) => `${r.id} ${r.role} ${r.field}`;

describe('findReferences', () => {
  it('finds every field that names a model, sorted by id, with the server words', () => {
    expect(findReferences(OBJS, 'model', 'small-1').map(line)).toEqual([
      'budget/team-cap#/exclude/model/0 budget_exclude exclude models',
      'budget/team-cap#/exempt/0/models/1 budget_exempt exempt models',
      'budget/team-cap#/match/model/1 budget_match match models',
      'budget/team-cap#/switch_to budget_switch_to switch to',
      'family/small#/current family_current current model',
      'group/support#/settings/model model model',
      'judge/helpful#/model judge_model judge model',
      'judge/helpful#/panel/1 judge_model panel',
      'operation/support.reply#/budget_model budget_model budget model',
      'operation/support.reply#/settings/picks/models/0/model pick picks',
      'operation/support.reply#/variants/1/settings/model model variant b model',
      'override/t0#/settings/model model model',
      'settings/project#/defaults/model model default model',
    ]);
  });

  it('gives each reference its holder, path and id as the server does', () => {
    const r = findReferences(OBJS, 'model', 'small-1').find((x) => x.role === 'budget_switch_to');
    expect(r).toEqual({ id: 'budget/team-cap#/switch_to', kind: 'budget', name: 'team-cap', path: '/switch_to', field: 'switch to', role: 'budget_switch_to' });
  });

  it('names the operations that take each default', () => {
    const refs = findReferences(OBJS, 'model', 'small-1');
    expect(refs.find((r) => r.id === 'group/support#/settings/model')?.follows).toEqual(['operation/support.classify']);
    // search.embed's group sets no model, and agents.plan's group does not exist: both take the project's.
    expect(refs.find((r) => r.id === 'settings/project#/defaults/model')?.follows).toEqual(['operation/agents.plan', 'operation/search.embed']);
    expect(refs.find((r) => r.id === 'override/t0#/settings/model')?.follows).toBeUndefined();
  });

  it("counts a model-name field for a family of that name too, but not a family's current model", () => {
    const roles = findReferences(OBJS, 'family', 'small-1').map((r) => r.role);
    expect(roles).toContain('budget_switch_to');
    expect(roles).not.toContain('family_current');
  });

  it('finds nothing for a name nothing holds', () => {
    expect(findReferences(OBJS, 'model', 'nobody-1')).toEqual([]);
  });
});

// One project where every field that can name a vendor, an operation, a prompt or a judge does.
const MORE = objects({
  settings: { project: { admin_only: ['support.reply'] } },
  group: { support: { settings: { vendors: ['fake-a'] } } },
  operation: {
    'support.reply': {
      group: 'support', settings: { vendors: ['fake-b', 'fake-a'], prompt: { name: 'support/reply-system', label: 'production' } },
      variants: [{ name: 'a', weight: 1, settings: { prompt: { name: 'support/reply-system', label: 'latest' } } }],
    },
  },
  model: { 'large-1': { route: [{ vendors: [{ vendor: 'fake-b' }] }, { vendors: [{ vendor: 'fake-c' }, { vendor: 'fake-a' }] }] } },
  override: { t0: { tenant: 't0', operation: 'support.reply', settings: {} } },
  budget: { cap: { match: { vendor: ['fake-a'], operation: ['support.reply'] }, exclude: { operation: ['support.reply'] } } },
  suite: { smoke: { operation: 'support.reply', scorers: [{ name: 'format', type: 'regex' }, { name: 'helpful', type: 'judge', judge: 'helpful' }] } },
  experiment: { trial: { operation: 'support.reply' } },
});

describe('findReferences for the other kinds', () => {
  it('finds the vendor orders, routes and budgets that name a vendor', () => {
    expect(findReferences(MORE, 'vendor', 'fake-a').map(line)).toEqual([
      'budget/cap#/match/vendor/0 budget_match match vendors',
      'group/support#/settings/vendors/0 vendor_order vendor order',
      'model/large-1#/route/1/vendors/1/vendor route route tier 2',
      'operation/support.reply#/settings/vendors/1 vendor_order vendor order',
    ]);
  });

  it('finds what names an operation', () => {
    expect(findReferences(MORE, 'operation', 'support.reply').map(line)).toEqual([
      'budget/cap#/exclude/operation/0 budget_exclude exclude operations',
      'budget/cap#/match/operation/0 budget_match match operations',
      'experiment/trial#/operation experiment_operation operation',
      'override/t0#/operation override_operation operation',
      'settings/project#/admin_only/0 admin_only admin only',
      'suite/smoke#/operation suite_operation operation',
    ]);
  });

  it("finds a prompt's bindings, and a pinned label for the prompt's labels", () => {
    expect(findReferences(MORE, 'prompt', 'support/reply-system').map(line)).toEqual([
      'operation/support.reply#/settings/prompt/name prompt_binding prompt',
      'operation/support.reply#/variants/0/settings/prompt/name prompt_binding variant a prompt',
    ]);
    // The variant asks for latest, which names no label.
    expect(findReferences(MORE, 'prompt_labels', 'support/reply-system').map(line)).toEqual([
      'operation/support.reply#/settings/prompt/label prompt_binding prompt label',
    ]);
  });

  it('finds the suites that score with a judge', () => {
    expect(findReferences(MORE, 'judge', 'helpful').map(line)).toEqual(['suite/smoke#/scorers/1/judge suite_judge scorer helpful judge']);
    expect(findReferences(MORE, 'judge', 'tone')).toEqual([]);
  });
});

// internal/refs's TestFindEveryRole project, less what the demo leaves out (rate limits, alerts, a judge's rubric,
// a suite's dataset and a spec that does not decode): every answer below is the server's, less those rows.
const EVERY = objects({
  model: { 'small-1': { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-1' }] }, { vendors: [{ vendor: 'fake-b', vendor_model: 'b-1', rate_limit: 'entry-cap' }] }] } },
  settings: {
    project: {
      defaults: { model: 'swift', vendors: ['fake-b'], prompt: { name: 'support/reply', label: 'production' }, picks: { models: [{ model: 'large-1' }, { model: 'swift' }] } },
      admin_only: ['support', 'support.reply'],
    },
  },
  group: { support: { settings: { prompt: { name: 'support/reply', label: 'latest' } } } },
  operation: {
    'support.reply': {
      group: 'support', budget_model: 'swift',
      variants: [{ name: 'b', weight: 1, settings: { vendors: ['fake-a'], prompt: { name: 'support/reply' }, picks: { models: [{ model: 'swift' }] } } }],
    },
  },
  override: { t1: { tenant: 't1', group: 'support', settings: { max_tokens: 10 } } },
  experiment: { 'reply-ab': { operation: 'support.reply', state: 'stopped' } },
  budget: {
    'team-cap': { match: { group: ['support'], operation: ['support.reply'] }, exclude: { model: ['swift'] }, switch_to: 'swift', exempt: [{ models: ['large-1', 'swift'] }] },
    'vendor-cap': { match: { vendor: ['fake-a'] }, exclude: { vendor: ['fake-b'] } },
  },
  judge: { helpful: { rubric: 'helpful', panel: ['large-1', 'swift'] }, single: { rubric: 'helpful', model: 'swift' } },
  suite: { 'reply-gold': { operation: 'support.reply', dataset: 'support-gold', scorers: [{ name: 'helpful', type: 'judge', judge: 'helpful' }] } },
});

describe('findReferences as the server answers', () => {
  it.each([
    ['group', 'support', [
      'budget/team-cap#/match/group/0 budget_match match groups',
      'operation/support.reply#/group group group',
      'override/t1#/group override_group group',
      'settings/project#/admin_only/0 admin_only admin only',
    ]],
    ['operation', 'support.reply', [
      'budget/team-cap#/match/operation/0 budget_match match operations',
      'experiment/reply-ab#/operation experiment_operation operation',
      'settings/project#/admin_only/1 admin_only admin only',
      'suite/reply-gold#/operation suite_operation operation',
    ]],
    ['vendor', 'fake-a', [
      'budget/vendor-cap#/match/vendor/0 budget_match match vendors',
      'model/small-1#/route/0/vendors/0/vendor route route tier 1',
      'operation/support.reply#/variants/0/settings/vendors/0 vendor_order variant b vendor order',
    ]],
    ['vendor', 'fake-b', [
      'budget/vendor-cap#/exclude/vendor/0 budget_exclude exclude vendors',
      'model/small-1#/route/1/vendors/0/vendor route route tier 2',
      'settings/project#/defaults/vendors/0 vendor_order default vendor order',
    ]],
    ['prompt', 'support/reply', [
      'group/support#/settings/prompt/name prompt_binding prompt',
      'operation/support.reply#/variants/0/settings/prompt/name prompt_binding variant b prompt',
      'settings/project#/defaults/prompt/name prompt_binding default prompt',
    ]],
    ['prompt_labels', 'support/reply', ['settings/project#/defaults/prompt/label prompt_binding default prompt label']],
    ['judge', 'helpful', ['suite/reply-gold#/scorers/0/judge suite_judge scorer helpful judge']],
    // What names a model or a family reads as it did before the other kinds came.
    ['family', 'swift', [
      'budget/team-cap#/exclude/model/0 budget_exclude exclude models',
      'budget/team-cap#/exempt/0/models/1 budget_exempt exempt models',
      'budget/team-cap#/switch_to budget_switch_to switch to',
      'judge/helpful#/panel/1 judge_model panel',
      'judge/single#/model judge_model judge model',
      'operation/support.reply#/budget_model budget_model budget model',
      'operation/support.reply#/variants/0/settings/picks/models/0/model pick variant b picks',
      'settings/project#/defaults/model model default model',
      'settings/project#/defaults/picks/models/1/model pick default picks',
    ]],
    ['model', 'large-1', [
      'budget/team-cap#/exempt/0/models/0 budget_exempt exempt models',
      'judge/helpful#/panel/0 judge_model panel',
      'settings/project#/defaults/picks/models/0/model pick default picks',
    ]],
  ])('finds what names %s %s', (kind, name, want) => {
    expect(findReferences(EVERY, kind, name).map(line)).toEqual(want);
  });

  it('counts a value only for the kind its field names', () => {
    // support is a group and support.reply an operation: a field that names one never names the other, or a vendor.
    // Only admin_only, a list of operations and groups alike, counts for both, as the server reads it.
    expect(findReferences(EVERY, 'operation', 'support').map(line)).toEqual(['settings/project#/admin_only/0 admin_only admin only']);
    expect(findReferences(EVERY, 'group', 'support.reply').map(line)).toEqual(['settings/project#/admin_only/1 admin_only admin only']);
    expect(findReferences(EVERY, 'vendor', 'support')).toEqual([]);
    // A vendor's name names no model; a prompt's names no judge; a judge's names no operation.
    expect(findReferences(EVERY, 'model', 'fake-a')).toEqual([]);
    expect(findReferences(EVERY, 'judge', 'support/reply')).toEqual([]);
    expect(findReferences(EVERY, 'operation', 'helpful')).toEqual([]);
  });
});
