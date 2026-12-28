// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import type { ApiObject, GroupSpec, OperationSpec } from '../../api/types';
import {
  claimBadges, effectivePicks, effectivePrivacy, effectiveUse, isNotBuilt, narrow, type OpView, type PickPolicy, privacyText, reasonWords,
  unmetHeadline,
} from './registry';

// view is an operation's OpView with its own settings and its group's.
function view(op: OperationSpec['settings'], group?: GroupSpec['settings']): OpView {
  const spec: OperationSpec = { group: 'support', type: 'chat', settings: op };
  const object = { project: 'demo', kind: 'operation', name: 'support.private', version: 1, spec } as unknown as ApiObject;
  return { object, name: 'support.private', spec, group: group ? { settings: group } : undefined, settings: {} };
}

describe('claimBadges', () => {
  it('spells out zero retention, no training and each region, with the stored word and an account claim\'s evidence in the title', () => {
    expect(claimBadges({ zdr: 'account', no_training: 'account', regions: ['eu-west-1'], evidence: 'test DPA' })).toEqual([
      { text: 'Zero retention', title: 'zdr: account. Evidence: test DPA' },
      { text: 'No training', title: 'no_training: account. Evidence: test DPA' },
      { text: 'Region eu-west-1', short: 'eu-west-1', title: 'regions: eu-west-1' },
    ]);
  });

  // A claim asked for on each call has a short form too, the claim without "on request", for a cell of a list
  // too narrow for the whole of it.
  it('says on request for a request claim, with the claim alone as its short form, and nothing for none', () => {
    expect(claimBadges({ zdr: 'request' }))
      .toEqual([{ text: 'Zero retention on request', short: 'Zero retention', title: 'zdr: request. Asked for on each call that needs it' }]);
    expect(claimBadges({ no_training: 'request', zdr: '' }))
      .toEqual([{ text: 'No training on request', short: 'No training', title: 'no_training: request. Asked for on each call that needs it' }]);
    expect(claimBadges({ zdr: 'account' }).map((b) => b.short)).toEqual([undefined]);
    expect(claimBadges({})).toEqual([]);
    expect(claimBadges(undefined)).toEqual([]);
  });

  it('titles an account claim without evidence with its stored word alone', () => {
    expect(claimBadges({ zdr: 'account' })).toEqual([{ text: 'Zero retention', title: 'zdr: account' }]);
  });
});

describe('narrow', () => {
  it('only narrows', () => {
    expect(narrow({ zdr: true }, { regions: ['eu'] })).toEqual({ zdr: true, regions: ['eu'] });
    expect(narrow({ regions: ['eu', 'us'] }, { regions: ['eu'] })).toEqual({ regions: ['eu'] });
    expect(narrow({ regions: ['eu'] }, { regions: ['eu-west-1'] })).toEqual({ regions: ['eu-west-1'] });
    expect(narrow({ regions: ['us'] }, { regions: ['eu'] })).toEqual({ regions: ['none'] });
    expect(narrow(undefined, undefined)).toEqual({});
  });

  it('ORs the booleans and drops what is false or empty', () => {
    expect(narrow({ zdr: false, no_training: true, regions: [] }, { zdr: true })).toEqual({ zdr: true, no_training: true });
  });

  it('copies one side\'s regions, and keeps a sorted list without duplicates', () => {
    const a = { regions: ['us'] };
    const out = narrow(a, {});
    expect(out).toEqual({ regions: ['us'] });
    expect(out.regions).not.toBe(a.regions);
    expect(narrow({ regions: ['eu-west-1', 'eu'] }, { regions: ['eu'] })).toEqual({ regions: ['eu', 'eu-west-1'] });
  });

  it('sorts and dedupes one side\'s regions, as the server and the ledger write them', () => {
    expect(narrow({ regions: ['us', 'eu', 'us'] }, undefined)).toEqual({ regions: ['eu', 'us'] });
    expect(narrow(undefined, { regions: ['us', 'eu'] })).toEqual({ regions: ['eu', 'us'] });
    expect(privacyText(effectivePrivacy(view({ privacy: { regions: ['us', 'eu'] } })).need)).toBe('region=eu, region=us');
  });

  it('does not take a label that only starts with the other without a dash', () => {
    expect(narrow({ regions: ['eu'] }, { regions: ['europe'] })).toEqual({ regions: ['none'] });
  });
});

describe('privacyText', () => {
  it('writes a requirement as the header does', () => {
    expect(privacyText({ regions: ['eu'], no_training: true, zdr: true })).toBe('zdr, no-training, region=eu');
    expect(privacyText({ regions: ['eu', 'us'] })).toBe('region=eu, region=us');
    expect(privacyText({})).toBe('');
    expect(privacyText(undefined)).toBe('');
  });
});

describe('effectivePrivacy', () => {
  it('narrows over the levels and names each level that sets something', () => {
    const got = effectivePrivacy(view({ privacy: { regions: ['eu'] } }, { privacy: { zdr: true } }));
    expect(got.need).toEqual({ zdr: true, regions: ['eu'] });
    expect(got.levels).toEqual([
      { source: 'group', need: { zdr: true } },
      { source: 'operation', need: { regions: ['eu'] } },
    ]);
  });

  it('skips a level whose privacy sets nothing, and adds the variant', () => {
    const got = effectivePrivacy(view({ privacy: { zdr: false, regions: [] } }), { name: 'a', weight: 1, settings: { privacy: { no_training: true } } });
    expect(got.need).toEqual({ no_training: true });
    expect(got.levels.map((l) => l.source)).toEqual(['variant']);
  });
});

describe('effectivePicks', () => {
  it('takes the narrowest level that sets a list, an empty one included', () => {
    const got = effectivePicks(view({ picks: { models: [] } }, { picks: { models: [{ model: 'alt-1' }] } }));
    expect(got).toEqual({ policy: { models: [] }, source: 'operation' });
  });

  it('is undefined when no level sets one', () => {
    expect(effectivePicks(view({}))).toBeUndefined();
  });

  it('reads a stored picks: {} (models null) as an empty list', () => {
    const stored = { models: null } as unknown as PickPolicy;
    expect(effectivePicks(view({ picks: stored }))).toEqual({ policy: { models: [] }, source: 'operation' });
    expect(effectivePicks(view({}, { picks: stored }))).toEqual({ policy: { models: [] }, source: 'group' });
  });
});

describe('effectiveUse', () => {
  it('is use with no source when no level sets it', () => {
    expect(effectiveUse(view({}))).toEqual({ use: 'use' });
    expect(effectiveUse(view({ tenant_keys: '' }))).toEqual({ use: 'use' });
  });

  it('takes the narrowest level that sets it', () => {
    expect(effectiveUse(view({ tenant_keys: 'required' }, { tenant_keys: 'off' }))).toEqual({ use: 'required', source: 'operation' });
  });
});

describe('isNotBuilt', () => {
  it('tells a stub route from a real error', () => {
    expect(isNotBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/privacy/check is not built yet'))).toBe(true);
    expect(isNotBuilt(new ApiError(404, 'not_found', 'operation x does not exist'))).toBe(false);
    expect(isNotBuilt(new ApiError(500, 'not_found', 'GET /admin/v1/privacy/check is not built yet'))).toBe(false);
    expect(isNotBuilt(new ApiError(500, 'internal', 'GET /admin/v1/privacy/check is not built yet'))).toBe(false);
    expect(isNotBuilt(new Error('GET /admin/v1/privacy/check is not built yet'))).toBe(false);
  });
});

describe('the privacy check in words', () => {
  it('says each reason the server gives as a sentence about the vendor', () => {
    expect(reasonWords('fake-a (zdr: not declared)')).toBe('`fake-a` has not declared zero data retention.');
    expect(reasonWords('fake-a (no-training: not declared)')).toBe('`fake-a` has not declared no training.');
    expect(reasonWords('fake-r (zdr: on request, but adapter openai does not send request fields)'))
      .toBe('`fake-r` declares zero data retention only on request, and its adapter `openai` does not send request fields.');
    expect(reasonWords('fake-r (no-training: on request, but no request fields are declared)'))
      .toBe('`fake-r` declares no training only on request, and names no request fields to ask for it.');
    expect(reasonWords('fake-a (region: none declared)')).toBe('`fake-a` declares no region.');
    expect(reasonWords('fake-z (region: eu-west-1 is not in ap or us)')).toBe('`fake-z` is in eu-west-1, outside ap or us.');
    expect(reasonWords('fake-a (something new)')).toBe('`fake-a`: something new.');
    expect(reasonWords('no vendor at all')).toBe('no vendor at all');
  });

  it("heads an unmet pair with who asks, what happens to the calls, and what is asked", () => {
    expect(unmetHeadline({ override: 'tenant-ap', operation: 'support.private', need: 'zdr, region=ap' }))
      .toBe('No vendor on the route meets override `tenant-ap`, so the calls it covers are refused. It asks for zero data retention, region ap.');
    expect(unmetHeadline({ override: '', operation: 'support.private', need: 'zdr' }))
      .toBe('No vendor on the route meets what `support.private` asks for, so its calls are refused. It asks for zero data retention.');
  });
});
