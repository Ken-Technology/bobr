// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { OVER } from '../screens/alerts/alerts';
import { andList, asReview, code, describeChange, namesIn, ordinal, timeSpan } from './describeChange';
import source from './describeChange.ts?raw';

// withTZ runs f in time zone tz: the tests run on Node, which reads TZ again when it is set.
function withTZ<T>(tz: string, f: () => T): T {
  const env = (globalThis as unknown as { process: { env: Record<string, string | undefined> } }).process.env;
  const was = env.TZ;
  env.TZ = tz;
  try {
    return f();
  } finally {
    if (was === undefined) delete env.TZ;
    else env.TZ = was;
  }
}

describe('describeChange', () => {
  it('says a family', () => {
    expect(describeChange('family', null, { catalog_family: 'acme/swift', current: 'small-1', follow: 'latest' })).toEqual([
      'Created the family.',
      'Set the catalog family to `acme/swift`.',
      'Set the model it runs to `small-1`.',
      'Now follows each new release that passes the checks.',
    ]);
    const before = { catalog_family: 'acme/swift', current: 'small-1', follow: 'latest' };
    expect(describeChange('family', before, { ...before, follow: 'off', locked: true })).toEqual([
      'Does not follow new releases: it moves only when someone moves it.',
      'Locked it: only an admin changes, moves or reverts it now.',
    ]);
    expect(describeChange('family', before, { ...before, current: 'large-1' })).toEqual(['Changed the model it runs to `large-1` (was `small-1`).']);
  });

  it('does not say following changed when a family goes between an empty follow and off', () => {
    const base = { catalog_family: 'acme/swift', current: 'small-1' };
    expect(describeChange('family', { ...base, follow: '' }, { ...base, follow: 'off' })).toEqual(['Saved the family with no change in effect.']);
    expect(describeChange('family', { ...base, follow: 'off' }, { ...base, follow: '' })).toEqual(['Saved the family with no change in effect.']);
    expect(describeChange('family', { ...base, follow: '' }, { ...base, follow: 'latest' })).toEqual(['Now follows each new release that passes the checks.']);
    expect(describeChange('family', { ...base, locked: true }, base)).toEqual(['Unlocked it.']);
  });

  it('says an operation that was created', () => {
    expect(describeChange('operation', null, {group: 'support', type: 'chat'})).toEqual([
      'Created the operation.',
      'Set the group to `support`.',
      'Set the type to chat.',
    ]);
  });

  it('says an operation that was deleted', () => {
    expect(describeChange('operation', {group: 'support', type: 'chat'}, null)).toEqual([
      'Deleted the operation.',
    ]);
  });

  it("says an operation's model", () => {
    expect(describeChange('operation', {group: 'support', type: 'chat', settings: {model: 'small-1'}}, {group: 'support', type: 'chat', settings: {model: 'large-1'}})).toEqual([
      'Changed the model to `large-1` (was `small-1`).',
    ]);
  });

  it('says a number raised', () => {
    expect(describeChange('operation', {group: 'support', type: 'chat', settings: {max_tokens: 256}}, {group: 'support', type: 'chat', settings: {max_tokens: 512}})).toEqual([
      'Raised the max tokens to 512 (was 256).',
    ]);
  });

  it("says an operation's other fields and settings", () => {
    expect(describeChange('operation', {group: 'support', type: 'chat', settings: {temperature: 0.7, thinking: 'low', vendors: ['fake-a']}}, {group: 'search', type: 'chat', sensitive: true, settings: {thinking: 'high', vendors: ['fake-c', 'fake-a'], eval_gate: 'required', capture: true, cache: {response: true, ttl_seconds: 3600}, prompt: {name: 'support-reply', label: 'production'}}})).toEqual([
      'Changed the group to `search` (was `support`).',
      'Marked the operation sensitive: bobr stores none of its text.',
      'Changed the vendor order to `fake-c`, then `fake-a` (was `fake-a`).',
      'Changed the thinking level to high (was low).',
      'Cleared the temperature (was 0.7).',
      'Set the prompt to `support-reply` at label `production`.',
      'Turned on the response cache.',
      'Set the time a cached response is kept to 1\u00a0h.',
      'Turned on the capture of request and response text.',
      'Set the eval gate to required.',
    ]);
  });

  it("says an operation's variants", () => {
    expect(describeChange('operation', {group: 'g', type: 'chat', variants: [{name: 'a', weight: 1}, {name: 'b', weight: 1, settings: {model: 'small-1'}}]}, {group: 'g', type: 'chat', variants: [{name: 'a', weight: 3}, {name: 'c', settings: {model: 'large-1'}}]})).toEqual([
      'Raised the weight of variant `a` to 3 (was 1).',
      'Added variant `c`.',
      'Set the model of variant `c` to `large-1`.',
      'Removed variant `b`.',
    ]);
  });

  it('says a group', () => {
    expect(describeChange('group', {owners: ['ana@example.com']}, {owners: ['ana@example.com', 'bo@example.com'], settings: {privacy: {zdr: true, regions: ['eu']}}})).toEqual([
      'Turned on the zero data retention requirement.',
      'Set the allowed regions to `eu`.',
      'Changed the owners to `ana@example.com` and `bo@example.com` (was `ana@example.com`).',
    ]);
  });

  it('says an override', () => {
    expect(describeChange('override', {tenant: 'acme', operation: 'support.reply', settings: {model: 'small-1'}}, {tenant: 'acme', operation: 'support.reply', settings: {model: 'large-1', tenant_keys: 'required'}})).toEqual([
      'Changed the model to `large-1` (was `small-1`).',
      'Set the use of tenant keys to required.',
    ]);
  });

  it('says the project settings', () => {
    expect(describeChange('settings', {defaults: {thinking: 'medium'}}, {defaults: {thinking: 'low', max_tokens: 2048}, capture_days: 14, members: {'ana@example.com':'change'}, observability: {trace_url: 'https://traces.example.com/t/{trace_id}'}})).toEqual([
      'Changed the default thinking level to low (was medium).',
      'Set the default max tokens to 2,048.',
      'Set the role of `ana@example.com` to change.',
      'Set how long captures are kept to 14 days.',
      'Set the observability trace url to "https://traces.example.com/t/{trace_id}".',
    ]);
  });

  it("says a route's tiers", () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}, {vendor: 'fake-b', vendor_model: 'b-large', limits: {concurrency: 16}}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}]}, {vendors: [{vendor: 'fake-b', vendor_model: 'b-large', limits: {concurrency: 32, rpm: 1200}}, {vendor: 'fake-c', vendor_model: 'c-large', timeout_ms: 30000}]}]})).toEqual([
      'Moved `fake-b` to the second tier.',
      'Raised the concurrency limit of `fake-b` to 32 at once (was 16 at once).',
      'Set the request limit of `fake-b` to 1,200 a minute.',
      'Added `fake-c` to the second tier, as `c-large`.',
      'Set the timeout of `fake-c` to 30\u00a0s.',
    ]);
  });

  it('says a vendor removed from a route', () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}]}, {vendors: [{vendor: 'fake-b', vendor_model: 'b-large', limits: {concurrency: 32, rpm: 1200}}, {vendor: 'fake-c', vendor_model: 'c-large', timeout_ms: 30000}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}]}, {vendors: [{vendor: 'fake-c', vendor_model: 'c-large', timeout_ms: 30000}]}]})).toEqual([
      'Removed `fake-b` from the second tier.',
    ]);
  });

  it("says an entry's rules", () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x', on: {timeout: 'retry'}}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x', on: {timeout: 'stop', rate_limit: 'next_tier'}}]}]})).toEqual([
      "Set the rule for the vendor's rate limit at `fake-a` to go to the next tier.",
      'Changed the rule for a timeout at `fake-a` to stop the call (was retry the same vendor).',
    ]);
  });

  it('says a tier made a pool', () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}], pool: {initial: 8, queue_ms: 2000}}]})).toEqual([
      'Made the first tier a pool: its vendors share the load by the limits bobr learns.',
      'Set the limit a new vendor starts at in the first tier to 8 at once.',
      'Set the longest wait for a free vendor in the first tier to 2.0\u00a0s.',
    ]);
  });

  it('says a pool turned off', () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}], pool: {initial: 8}}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}]}]})).toEqual([
      'The first tier is no longer a pool: each call picks its vendor by weight.',
    ]);
  });

  it("says a model's price, types and capabilities", () => {
    expect(describeChange('model', {types: ['chat'], price: {input: 2.5, output: 12}, route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}, {vendor: 'fake-b', vendor_model: 'b-large', limits: {concurrency: 16}}]}]}, {types: ['chat', 'rerank'], price: {input: 3, output: 15, cache_read: 0.3}, capabilities: {tools: true, thinking_levels: ['low', 'high']}, reserve_ms: 5000, route: [{vendors: [{vendor: 'fake-a', vendor_model: 'a-large', weight: 3}, {vendor: 'fake-b', vendor_model: 'b-large', limits: {concurrency: 16}}]}]})).toEqual([
      'Changed the types to chat and rerank (was chat).',
      'Raised the input price to $3.00 (was $2.50).',
      'Raised the output price to $15.00 (was $12.00).',
      'Set the cache read price to $0.30.',
      'Set the thinking levels to low and high.',
      'Now declares tool calls.',
      'Set the time kept for the last tier to 5.0\u00a0s.',
    ]);
  });

  it('says an entry on another lane', () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}, {vendor: 'fake-a', vendor_model: 'x-flex', lane: 'flex', price: {input: 1}}]}]})).toEqual([
      'Added `fake-a` in the flex lane to the first tier, as `x-flex`.',
      'Set the input price at `fake-a` in the flex lane to $1.00.',
    ]);
  });

  it("says an entry's own fields", () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x', price: {input: 1, output: 2}}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x2', price: {input: 1.2, output: 2}, capabilities: {tools: true}, dialect: {thinking: 'reasoning'}, privacy: {zdr: 'account'}, reasoning: 'low', no_temperature: true}]}]})).toEqual([
      'Changed the vendor model at `fake-a` to `x2` (was `x`).',
      'Set the thinking level sent to `fake-a` to low.',
      "`fake-a` no longer gets the call's temperature.",
      'Raised the input price at `fake-a` to $1.20 (was $1.00).',
      'Now declares tool calls at `fake-a`.',
      "Set the zero data retention claim at `fake-a` to every call on the operator's account.",
      'Set the thinking dialect at `fake-a` to `reasoning`.',
    ]);
  });

  it('says a model that was created', () => {
    expect(describeChange('model', undefined, {types: ['chat'], price: {input: 1}, route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x', weight: 2}]}]})).toEqual([
      'Created the model.',
      'Added `fake-a` to the first tier, as `x`.',
      'Set the weight of `fake-a` to 2.',
      'Set the types to chat.',
      'Set the input price to $1.00.',
    ]);
  });

  it('says vendors reordered inside a tier', () => {
    expect(describeChange('model', {types: ['chat'], route: [{vendors: [{vendor: 'fake-a', vendor_model: 'x'}, {vendor: 'fake-b', vendor_model: 'y'}]}]}, {types: ['chat'], route: [{vendors: [{vendor: 'fake-b', vendor_model: 'y'}, {vendor: 'fake-a', vendor_model: 'x'}]}]})).toEqual([
      'Reordered the vendors inside a tier.',
    ]);
  });

  it('says a vendor', () => {
    expect(describeChange('vendor', {adapter: 'openai', base_url: 'https://api.fake-a.example/v1'}, {adapter: 'openai', base_url: 'https://api.fake-a.example/v2', key_ref: 'fake-a-key', headers: {'X-Org':'acme'}, privacy: {zdr: 'account', evidence: 'Demo DPA, section 4'}, mapping: {chat: {method: 'POST'}}})).toEqual([
      'Changed the address to `https://api.fake-a.example/v2` (was `https://api.fake-a.example/v1`).',
      'Set the secret that holds the key to `fake-a-key`.',
      'Set the header `X-Org` to `acme`.',
      "Set the zero data retention claim to every call on the operator's account.",
      'Set the evidence for the claims to "Demo DPA, section 4".',
      'Set the mapping for `chat` calls.',
    ]);
  });

  it("says a vendor's batch jobs turned on, even with an empty batch block, and turned off in one line", () => {
    const v = { adapter: 'openai', base_url: 'https://api.fake-a.example/v1' };
    // The block's presence is what takes batch jobs: an empty one has no field to say it by.
    expect(describeChange('vendor', v, { ...v, batch: {} })).toEqual(['Turned on batch jobs.']);
    expect(describeChange('vendor', v, { ...v, batch: {}, dialect: { speed: 'provider_options' } })).toEqual([
      'Set the speed dialect to `provider_options`.',
      'Turned on batch jobs.',
    ]);
    expect(describeChange('vendor', v, { ...v, batch: { max_rows: 100 } })).toEqual(['Turned on batch jobs.', 'Set the batch max rows to 100.']);
    expect(describeChange('vendor', { ...v, batch: { max_rows: 100, api: 'openai' } }, v)).toEqual(['Turned off batch jobs.']);
    expect(describeChange('vendor', undefined, { ...v, batch: {} })).toEqual([
      'Created the vendor.', 'Set the adapter to `openai`.', 'Set the address to `https://api.fake-a.example/v1`.', 'Turned on batch jobs.',
    ]);
    // A block that stays says its fields, as before.
    expect(describeChange('vendor', { ...v, batch: { max_rows: 100 } }, { ...v, batch: { max_rows: 200 } })).toEqual([
      'Raised the batch max rows to 200 (was 100).',
    ]);
  });

  it('says a budget', () => {
    expect(describeChange('budget', {limit: 100, alert_at: [0.8]}, {limit: 150, alert_at: [0.5, 0.8], hard: true, match: {model: ['small-1']}, split_by: ['tenant'], bucket_limits: {acme: 50}, window: 'week', mode: 'observe', note: 'Cap the trial tenants'})).toEqual([
      'Set the models it counts to `small-1`.',
      'Set what it splits the limit by to tenants.',
      'Raised the limit to $150.00 (was $100.00).',
      'Set the limit for `acme` to $50.00.',
      'Set the window to one week.',
      'Changed the alert points to 50% and 80% of the limit (was 80% of the limit).',
      'The budget now only counts and alerts.',
      'Made the budget hard: it refuses a call that would spend past its limit.',
      'Set the note to "Cap the trial tenants".',
    ]);
  });

  it("says a budget's metric and limit together", () => {
    expect(describeChange('budget', {limit: 100}, {limit: 1000000, metric: 'tokens'})).toEqual([
      'Set what it counts to tokens.',
      'Raised the limit to 1,000,000 tokens (was $100.00).',
    ]);
  });

  it('says an alert', () => {
    withTZ('Europe/Berlin', () => {
      expect(describeChange('alert', {measure: 'error_rate', window: '5m', condition: {op: '>', value: 0.05}}, {measure: 'error_rate', window: '15m', condition: {op: '>=', value: 0.1}, severity: 'critical', disabled: true, muted_until: '2026-12-20T00:00:00Z'})).toEqual([
        'Muted until Dec 20, 01:00.',
        'Changed the window to 15 minutes (was 5 minutes).',
        'Changed the condition to at or over 10% (was over 5.0%).',
        'Set the severity to critical.',
        'Turned the alert off.',
      ]);
    });
  });

  it('says a rate limit', () => {
    expect(describeChange('rate_limit', {rpm: 60}, {rpm: 600, split_by: ['tenant'], bucket_limits: {acme: 1200}, at: 'entry', no_tenant: 'count', match: {operation: ['support.reply']}})).toEqual([
      'Set the operations it counts to `support.reply`.',
      'Set what it splits by to tenants.',
      'Raised the limit to 600 a minute (was 60 a minute).',
      'Set the limit for `acme` to 1,200 a minute.',
      'Calls that name no tenant now count, in one bucket.',
      'The rate limit now counts each try at the route entries that name it.',
    ]);
  });

  it('says a kind with no words of its own', () => {
    expect(describeChange('judge', {rubric: 'tone', kind: 'classify', model: 'small-1'}, {rubric: 'tone', kind: 'score', model: 'large-1', criteria: [{a: 1}]})).toEqual([
      'Set the criteria.',
      'Changed the kind to `score` (was `classify`).',
      'Changed the model to `large-1` (was `small-1`).',
    ]);
  });

  it('says a spec that changed only in how it is stored', () => {
    expect(describeChange('operation', {group: 'g', type: 'chat', settings: {capture: false}}, {group: 'g', type: 'chat'})).toEqual([
      'Saved the operation with no change in effect.',
    ]);
  });

  it('says nothing for a spec that did not change', () => {
    expect(describeChange('operation', { group: 'g' }, { group: 'g' })).toEqual([]);
  });

  it('quotes free text and cuts it at 60 characters, and never writes JSON', () => {
    expect(describeChange('budget', null, { limit: 100, window: 'month', note: 'x'.repeat(80) })).toEqual([
      'Created the budget.',
      'Set the limit to $100.00.',
      'Set the window to one month.',
      `Set the note to "${'x'.repeat(60)}...".`,
    ]);
    expect(describeChange('vendor', { adapter: 'openai' }, { adapter: 'openai', mapping: { chat: { a: { b: 1 } } }, samples: [{ x: 1 }] })).toEqual([
      'Set the mapping for `chat` calls.',
      'Set the sample requests.',
    ]);
    expect(describeChange('operation', { settings: { model: 'a`b' } }, { settings: { model: 'c d' } })).toEqual([
      'Changed the model to "c d" (was "a\'b").',
    ]);
  });

  it('says a deleted model in one line', () => {
    expect(describeChange('model', { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x' }] }] }, null)).toEqual(['Deleted the model.']);
  });
});

describe('the words describeChange shares', () => {
  it('names a tier by its place, counted from 0', () => {
    expect([0, 1, 2, 9, 10, 11, 12, 20, 21, 22, 100, 110].map(ordinal)).toEqual(
      ['first', 'second', 'third', 'tenth', '11th', '12th', '13th', '21st', '22nd', '23rd', '101st', '111th'],
    );
  });

  it('joins a list as a sentence does', () => {
    expect([[], ['a'], ['a', 'b'], ['a', 'b', 'c']].map(andList)).toEqual(['', 'a', 'a and b', 'a, b and c']);
  });

  it('puts a name in backticks, and a backtick inside it becomes a quote', () => {
    expect(code('fake-a')).toBe('`fake-a`');
    expect(code('a`b')).toBe("`a'b`");
  });

  it('says a time in its largest whole unit', () => {
    expect([500, 1500, 30000, 90000, 120000, 3600000, 86400000, 172800000].map(timeSpan)).toEqual(
      ['500\u00a0ms', '1.5\u00a0s', '30\u00a0s', '1\u00a0min 30\u00a0s', '2\u00a0min', '1\u00a0h', '1 day', '2 days'],
    );
    // A number never parts from its unit at the end of a line: the no-break space format.ts writes, also for the
    // minutes and hours duration would write another way ("90 min", not "1 h 30 min").
    expect([300_000, 5_400_000, 7_200_000, 3_600_000_000].map(timeSpan)).toEqual(['5\u00a0min', '90\u00a0min', '2\u00a0h', '1,000\u00a0h']);
  });
});

describe('describeChange on a route', () => {
  const two = (a: object, b: object = {}) => ({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x', ...a }, { vendor: 'fake-b', vendor_model: 'y', ...b }] }] });
  const swapped = (a: object) => ({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-b', vendor_model: 'y' }, { vendor: 'fake-a', vendor_model: 'x', ...a }] }] });

  it('says a reorder only when vendors changed places in a tier', () => {
    // No lane and "sync" are the same lane: the spec is stored another way and nothing moved.
    expect(describeChange('model', two({}), two({ lane: 'sync' }))).toEqual(['Saved the model with no change in effect.']);
    expect(describeChange('model', { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x' }] }, { vendors: [] }] }, { route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x' }] }] }))
      .toEqual(['Saved the model with no change in effect.']);
  });

  it('says a reorder next to the other lines of the change', () => {
    expect(describeChange('model', two({ timeout_ms: 1000 }), swapped({ timeout_ms: 2000 }))).toEqual([
      'Raised the timeout of `fake-a` to 2.0\u00a0s (was 1.0\u00a0s).',
      'Reordered the vendors inside a tier.',
    ]);
  });
});

describe('describeChange on names from the spec', () => {
  it('writes a key as it is: no replacement pattern, no stray backtick', () => {
    expect(describeChange('vendor', { headers: { 'X-$&': 'v' } }, { headers: { 'X-$&': 'w' } })).toEqual(['Changed the header `X-$&` to `w` (was `v`).']);
    expect(describeChange('settings', {}, { members: { "o'$&n@example.com": 'read' } })).toEqual(["Set the role of `o'$&n@example.com` to read."]);
    expect(describeChange('operation', { variants: [{ name: 'v$&' }] }, { variants: [{ name: 'v$&', settings: { capture: true } }] })).toEqual([
      'Turned on the capture of request and response text of variant `v$&`.',
    ]);
    expect(describeChange('judge', { 'a`b': 1 }, { 'a`b': 2 })).toEqual(["Raised the a'b to 2 (was 1)."]);
  });
});

describe('describeChange on the prompt cache rules of a route entry', () => {
  it('says when the prompt cache can be read, in words, with no "at at"', () => {
    const r = (at: string) => ({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-c', vendor_model: 'x', prompt_cache_rules: { readable_at: at } }] }] });
    const lines = describeChange('model', r('end'), r('first_byte'));
    expect(lines).toHaveLength(1);
    expect(lines[0]).toContain('when the prompt cache can be read');
    expect(lines[0]).toContain('from the first byte');
    expect(lines[0]).toContain('once the answer ends');
    expect(lines[0]).not.toMatch(/\bat at\b/);
  });
});

describe('describeChange on a value written as its default', () => {
  it('says nothing for a field moved to or from what its absence means', () => {
    const r = (w?: number) => ({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x', ...(w === undefined ? {} : { weight: w }) }] }] });
    expect(describeChange('model', r(), r(1))).toEqual(['Saved the model with no change in effect.']);
    expect(describeChange('model', r(1), r())).toEqual(['Saved the model with no change in effect.']);
    expect(describeChange('model', r(0), r(1))).toEqual(['Saved the model with no change in effect.']);
    expect(describeChange('alert', { measure: 'm' }, { measure: 'm', severity: 'warning' })).toEqual(['Saved the alert with no change in effect.']);
    expect(describeChange('budget', { limit: 1, metric: 'usd' }, { limit: 1 })).toEqual(['Saved the budget with no change in effect.']);
    expect(describeChange('settings', { members: {} }, { members: {}, defaults: { cache: {} } }))
      .toEqual(['Saved the project settings with no change in effect.']);
  });

  it('still says a field that left its default', () => {
    const r = (w?: number) => ({ types: ['chat'], route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'x', ...(w === undefined ? {} : { weight: w }) }] }] });
    expect(describeChange('model', r(1), r(3))).toEqual(['Raised the weight of `fake-a` to 3 (was 1).']);
    expect(describeChange('model', r(3), r())).toEqual(['Cleared the weight of `fake-a` (was 3).']);
    expect(describeChange('alert', { measure: 'm', severity: 'warning' }, { measure: 'm', severity: 'critical' })).toEqual(['Changed the severity to critical (was warning).']);
  });
});

describe('describeChange on an empty vendor order', () => {
  it('reads an empty vendor order as none set, as the server does', () => {
    expect(describeChange('operation', { settings: { vendors: [] } }, { settings: { vendors: ['fake-a'] } })).toEqual(['Set the vendor order to `fake-a`.']);
    expect(describeChange('operation', { settings: { vendors: ['fake-a', 'fake-b'] } }, { settings: { vendors: [] } })).toEqual(['Cleared the vendor order (was `fake-a`, then `fake-b`).']);
  });
});

describe('describeChange in the words of the forms', () => {
  const A = {measure: 'error_rate', window: '10m', condition: {op: '>', value: 0.05}};

  it("says an alert's times in words and its mute's end in the person's time", () => {
    withTZ('Europe/Berlin', () => {
      expect(describeChange('alert', A, {...A, for: '2m', repeat: '1h', muted_until: '2026-12-18T23:00:00Z', mute_reason: 'planned backfill'})).toEqual([
        'Muted until Dec 19, 00:00.',
        'Set how long the condition must hold to 2 minutes.',
        'Set how often it notifies again to 1 hour.',
        'Set the mute note to "planned backfill".',
      ]);
      expect(describeChange('alert', {...A, muted_until: '2026-12-18T23:00:00Z'}, {...A, muted_until: '2026-12-20T23:00:00Z'})).toEqual([
        'Muted until Dec 21, 00:00 (was until Dec 19, 00:00).',
      ]);
      expect(describeChange('alert', {...A, muted_until: '2026-12-18T23:00:00Z'}, A)).toEqual(['Unmuted.']);
    });
  });

  it("says a compare alert's threshold as a change, and a window it cannot read as written", () => {
    expect(describeChange('alert', null, {measure: 'cost_usd', window: '1h30m', compare: 'previous', condition: {op: '>', value: 50}})).toEqual([
      'Created the alert.',
      'Set the measure to `cost_usd`.',
      'Set the window to `1h30m`.',
      'Set the condition to over 50%.',
      'Set what it compares with to the window before.',
    ]);
  });

  it("says an alert's comparison in the alert form's words: over and under, never above and below", () => {
    const alert = (op: string) => ({measure: 'error_rate', window: '5m', condition: {op, value: 0.05}});
    const said = (from: string, to: string) => describeChange('alert', alert(from), alert(to));
    expect(said('>', '<')).toEqual(['Changed the condition to under 5.0% (was over 5.0%).']);
    expect(said('>=', '<=')).toEqual(['Changed the condition to at or under 5.0% (was at or over 5.0%).']);
    // The words are the form's own table, so the review of a change and the sentence it was written in agree.
    for (const op of ['>', '>=', '<', '<=']) expect(said(op === '>' ? '<' : '>', op)[0]).toContain(`to ${OVER[op]} 5.0%`);
  });

  it("says a vendor's and the project's upstream rules as the forms offer them", () => {
    const v = {adapter: 'openai', base_url: 'https://api.fake-a.example/v1'};
    expect(describeChange('vendor', v, {...v, upstream: {new_model: 'ignore', price_change: 'auto'}})).toEqual([
      'Set its own rule for price changes to apply automatically.',
      'Set its own rule for new models to ignore.',
    ]);
    expect(describeChange('vendor', {...v, upstream: {price_change: 'auto'}}, v)).toEqual([
      "Now follows the project's rule for price changes.",
    ]);
    expect(describeChange('settings', {catalog: {upstream: {price_change: 'ask'}}}, {catalog: {upstream: {price_change: 'auto', limits_change: 'ignore'}}})).toEqual([
      'Changed the rule for price changes to apply automatically (was ask me in the inbox).',
      'Set the rule for limit changes to ignore.',
    ]);
  });

  it("says binding a vendor to the catalog and where its prices come from", () => {
    const v = {adapter: 'openai', base_url: 'https://api.fake-a.example/v1'};
    const bound = {...v, catalog: {provider: 'fake-a'}};
    const manual = {...v, catalog: {provider: 'fake-a', prices: 'manual'}};
    expect(describeChange('vendor', v, bound)).toEqual(['Set the catalog provider to `fake-a`.']);
    expect(describeChange('vendor', bound, manual)).toEqual(['Set its prices by hand: bobr never writes a catalog price for this vendor.']);
    expect(describeChange('vendor', manual, {...v, catalog: {provider: 'fake-a', prices: 'catalog'}})).toEqual(['Its prices may come from the catalog again.']);
    expect(describeChange('vendor', manual, bound)).toEqual(['Its prices may come from the catalog again.']);
  });

  it("says once that the catalog block is gone, never that its prices may come from the catalog again", () => {
    const v = {adapter: 'openai', base_url: 'https://api.fake-a.example/v1'};
    const GONE = 'Removed its catalog settings: bobr never writes a price for a vendor with none.';
    expect(describeChange('vendor', {...v, catalog: {provider: 'fake-a', prices: 'manual'}}, v)).toEqual([GONE]);
    expect(describeChange('vendor', {...v, catalog: {provider: 'fake-a'}}, v)).toEqual([GONE]);
    expect(describeChange('vendor', {...v, key_ref: 'k1', catalog: {provider: 'fake-a'}}, {...v, key_ref: 'k2'}))
      .toEqual(['Changed the secret that holds the key to `k2` (was `k1`).', GONE]);
  });

  it("says a suite's checks and runs as the suite editor names them", () => {
    const s = {operation: 'support.reply', dataset: 'support-gold', scorers: [{name: 'exact', type: 'exact'}]};
    expect(describeChange('suite', s, {...s, scorers: [...s.scorers, {name: 'tone', type: 'judge', judge: 'helpful'}], repeats: 3, cap_usd: 5})).toEqual([
      'Changed the checks.',
      'Set how many times each case runs to 3.',
      'Set the spend cap to $5.00.',
    ]);
    expect(describeChange('suite', null, s)).toEqual([
      'Created the suite.', 'Set the operation to `support.reply`.', 'Set the dataset to `support-gold`.', 'Set the checks.',
    ]);
  });

  it('says the field a vendor sends max tokens in, and where an entry takes its price from, as sentences', () => {
    const v = { adapter: 'openai', base_url: 'https://api.fake-a.example/v1' };
    expect(describeChange('vendor', { ...v, max_tokens_field: 'max_completion_tokens' }, v)).toEqual(['Now sends max tokens as `max_tokens`.']);
    expect(describeChange('vendor', v, { ...v, max_tokens_field: 'max_completion_tokens' })).toEqual(['Now sends max tokens as `max_completion_tokens`.']);
    expect(describeChange('vendor', v, { ...v, max_tokens_field: 'max_tokens' })).toEqual(['Saved the vendor with no change in effect.']);
    const route = (price: Record<string, unknown>) => [{ vendors: [{ vendor: 'fake-b', vendor_model: 'x', price }] }];
    expect(describeChange('model', { route: route({ input: 1 }) }, { route: route({ input: 1, source: 'catalog' }) }))
      .toEqual(['`fake-b` now takes its price from the catalog.']);
    expect(describeChange('model', { route: route({ input: 1, source: 'catalog' }) }, { route: route({ input: 1, source: 'listing' }) }))
      .toEqual(["`fake-b` now takes its price from the vendor's listing."]);
    expect(describeChange('model', { route: route({ input: 1, source: 'catalog' }) }, { route: route({ input: 1 }) }))
      .toEqual(['`fake-b` now has its price set by hand.']);
    // The model's own price keeps its words.
    expect(describeChange('model', { price: { input: 1 } }, { price: { input: 1, source: 'catalog' } }))
      .toEqual(['Set where the price comes from to the catalog.']);
  });
});

describe('namesIn', () => {
  it('finds the vendors and the models a change names, by the keys that hold them', () => {
    const before = { model: 'small-1', route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-small' }] }] };
    const after = {
      model: 'large-1', vendors: ['fake-c'],
      route: [{ vendors: [{ vendor: 'fake-a', vendor_model: 'a-small' }, { vendor: 'fake-b', vendor_model: 'b-large' }] }],
    };
    expect([...namesIn(before, after)]).toEqual([
      ['small-1', 'model'], ['fake-a', 'vendor'], ['large-1', 'model'], ['fake-c', 'vendor'], ['fake-b', 'vendor'],
    ]);
  });

  it("leaves out a catalog identity and a vendor's own id", () => {
    expect([...namesIn({ model: 'acme/swift-4' }, { vendor_model: 'b-large' })]).toEqual([]);
  });

  it('reads no name out of a map whose keys are free, so a query parameter named model links nothing', () => {
    const before = { adapter: 'openai', query: { model: 'v2' }, headers: { vendor: 'team-a' } };
    const after = { adapter: 'openai', query: { model: 'v3' }, headers: { vendor: 'team-b' } };
    expect(describeChange('vendor', before, after)).toContain('Changed the query parameter `model` to `v3` (was `v2`).');
    expect([...namesIn(before, after)]).toEqual([]);
    const members = { members: { vendor: 'admin' }, labels: { model: 3 } };
    expect([...namesIn(members, members)]).toEqual([]);
  });
});

describe('namesIn: every kind a sentence can name', () => {
  // kindsOf is the kind of each part a change's sentences write in backticks: undefined is a part namesIn does
  // not hold, which ChangeLine sets in the code font.
  const kindsOf = (kind: string, before: unknown, after: unknown) => {
    const names = namesIn(before, after);
    const parts = describeChange(kind, before, after).flatMap((l) => l.split('`').filter((_, i) => i % 2 === 1));
    return Object.fromEntries(parts.map((p) => [p, names.get(p)]));
  };

  it("an operation's group, model, prompt and vendors, and the model it switches to", () => {
    const after = { group: 'support', type: 'chat', budget_model: 'small-1', settings: { model: 'large-1', vendors: ['fake-a', 'fake-b'], prompt: { name: 'reply', label: 'production' } } };
    expect(kindsOf('operation', null, after)).toEqual({
      support: 'group', 'large-1': 'model', 'fake-a': 'vendor', 'fake-b': 'vendor', reply: 'prompt', 'small-1': 'model',
      production: undefined,     // a prompt's label is no object of the project
    });
  });

  it("an override's tenant, operation and group; its entity is an id", () => {
    expect(kindsOf('override', null, { tenant: 'tenant-a', entity: 'ticket-7', operation: 'support.reply' })).toEqual({ 'tenant-a': 'tenant', 'ticket-7': undefined, 'support.reply': 'operation' });
    expect(kindsOf('override', null, { group: 'support' })).toEqual({ support: 'group' });
  });

  it("a suite's operation and dataset, a judge's rubric and models, a family's model, a model's family", () => {
    expect(kindsOf('suite', null, { operation: 'support.reply', dataset: 'refunds' })).toEqual({ 'support.reply': 'operation', refunds: 'dataset' });
    expect(kindsOf('judge', null, { rubric: 'helpful', model: 'large-1', panel: ['small-1', 'large-1'] })).toEqual({ helpful: 'label', 'large-1': 'model', 'small-1': 'model' });
    expect(kindsOf('family', { current: 'small-1' }, { current: 'large-1' })).toEqual({ 'large-1': 'model', 'small-1': 'model' });
    expect(kindsOf('model', { family: 'swift' }, { family: 'brisk' })).toEqual({ brisk: 'family', swift: 'family' });
    expect([...namesIn(null, { scorers: [{ name: 'tone', type: 'judge', judge: 'tone-judge' }], suite: 'nightly' })]).toEqual([['tone-judge', 'judge'], ['nightly', 'suite']]);
  });

  it("what a budget, a rate limit and an alert count, leave out and notify", () => {
    const budget = {
      match: { operation: ['support.reply'], group: ['support'], model: ['large-1'], vendor: ['fake-a'], tenant: ['tenant-a'], caller: ['support-bot'], payer: ['operator'] },
      exclude: { operation: ['support.tag'] }, notify: ['ops-slack'], switch_to: 'small-1', exempt: [{ models: ['large-1'], until: '2027-01-01' }],
    };
    expect(kindsOf('budget', null, budget)).toEqual({
      'support.reply': 'operation', support: 'group', 'large-1': 'model', 'fake-a': 'vendor', 'tenant-a': 'tenant', 'support-bot': 'caller',
      operator: undefined,     // who paid is a word of the ledger, not a name
      'support.tag': 'operation', 'ops-slack': 'channel', 'small-1': 'model', '2027-01-01': undefined,
    });
    expect(kindsOf('rate_limit', null, { match: { group: ['support'] }, rpm: 60 })).toEqual({ support: 'group' });
    expect(kindsOf('alert', null, { measure: 'cost_usd', notify: ['ops-slack'] })).toEqual({ cost_usd: undefined, 'ops-slack': 'channel' });
    expect(kindsOf('settings', {}, { cache_notify: ['ops-slack'], ab: { notify: ['ab-room'] } })).toEqual({ 'ops-slack': 'channel', 'ab-room': 'channel' });
  });

  it("the object's own name, when the caller says its kind: a key, a budget, an alert, a judge, a suite", () => {
    for (const kind of ['key', 'budget', 'alert', 'judge', 'suite', 'dataset', 'prompt', 'group', 'operation'] as const) {
      expect([...namesIn({ name: 'old-name' }, { name: 'new-name' }, kind)], kind).toEqual([['old-name', kind], ['new-name', kind]]);
    }
    expect(describeChange('key', { name: 'helper-old', role: 'change' }, { name: 'support-bot', role: 'change' })).toEqual(['Changed the name to `support-bot` (was `helper-old`).']);
    // With no kind, or one that is no object with a page (the project's settings), a name field names nothing.
    expect([...namesIn({ name: 'old-name' }, { name: 'new-name' })]).toEqual([]);
    expect([...namesIn({ name: 'old-name' }, { name: 'new-name' }, 'settings')]).toEqual([]);
    // Only the object's own: a variant's name, a scorer's name and a prompt's label are not.
    expect([...namesIn(null, { variants: [{ name: 'b' }], scorers: [{ name: 'tone' }] }, 'operation')]).toEqual([]);
  });

  it('leaves a path, an id, a pattern and a catalog identity in the code font', () => {
    expect([...namesIn(null, { operation: 'support.*', model: 'acme/swift-4', vendor_model: 'b-large', base_url: 'https://example.com/v1', key_ref: 'env:FAKE_KEY' })]).toEqual([]);
  });
});

describe('asReview', () => {
  it('says a change that is not made yet in the present, whatever its verb', () => {
    expect(asReview(describeChange('alert', null, { measure: 'cost_usd', window: '60m', condition: { op: '>', value: 5 }, disabled: true }))).toEqual([
      'Creates the alert.', 'Sets the measure to `cost_usd`.', 'Sets the window to 60 minutes.', 'Sets the condition to over $5.00.', 'Turns the alert off.',
    ]);
    expect(asReview(describeChange('budget', { limit: 10, hard: true, note: 'a' }, { limit: 20 }))).toEqual([
      'Raises the limit to $20.00 (was $10.00).', 'Makes the budget soft: it never blocks a call.', 'Clears the note (was "a").',
    ]);
    expect(asReview(describeChange('operation', { group: 'support' }, null))).toEqual(['Deletes the operation.']);
  });

  it('knows the verbs only a bulk sheet writes: a label put on a version, a cap taken from the project', () => {
    expect(asReview(['Put `staging` on v1.', "Took the project's spend cap again (was $10.00)."])).toEqual([
      'Puts `staging` on v1.', "Takes the project's spend cap again (was $10.00).",
    ]);
  });

  it('gives a verb that names no object the word it', () => {
    expect(asReview(['Deleted.', 'Revoked.', 'Unmuted.', 'Muted until Dec 19, 00:00.', 'Renamed from `a`.', 'Locked it: only an admin changes it now.'])).toEqual([
      'Deletes it.', 'Revokes it.', 'Unmutes it.', 'Mutes it until Dec 19, 00:00.', 'Renames it from `a`.', 'Locks it: only an admin changes it now.',
    ]);
  });

  it('leaves a sentence that says what is so after the change, and names that look like a verb', () => {
    const said = ['Now declares streaming.', 'The operation now refuses batch jobs.', '`Set` is no longer a pool.', 'Role read → change.', 'Settings stay.'];
    expect(asReview(said)).toEqual(said);
  });

  it('has a present for every verb describeChange starts a sentence with', () => {
    // The verbs are read from the file itself, so a new sentence in a past tense this table lacks fails here.
    const starts = new Set([...source.matchAll(/[`'"]([A-Z][a-z]+(?:ed|t|de)) (?:\$|the |its |it|variant |\{)/g)].map((m) => m[1]));
    expect([...starts].filter((v) => asReview([`${v} the limit.`])[0] === `${v} the limit.`)).toEqual([]);
    expect(starts.size).toBeGreaterThan(10);
  });
});
