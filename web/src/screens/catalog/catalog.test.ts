// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import { changeText, fromWord, identityHref, notBuilt, priceCell, statusTone, statusWord, subjectText } from './catalog';

describe('subjectText', () => {
  it('reads a model, an offer and anything else', () => {
    expect(subjectText('model:acme/swift-3')).toEqual({ text: 'acme/swift-3', identity: 'acme/swift-3' });
    expect(subjectText('offer:demo-a/swift-3')).toEqual({ text: 'demo-a/swift-3' });
    expect(subjectText('family:acme/swift')).toEqual({ text: 'family:acme/swift' });
  });
});

describe('changeText', () => {
  it('says a created row was added', () => {
    expect(changeText({ subject: 'model:acme/swift-4', field: '*', before: null, after: { id: 'acme/swift-4' } })).toBe('acme/swift-4 added');
  });

  it('writes a changed field from before to after', () => {
    expect(changeText({ subject: 'model:acme/swift-3', field: 'status', before: 'preview', after: 'ga' })).toBe('acme/swift-3 status: preview to ga');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'family', before: null, after: 'acme/swift' })).toBe('acme/swift-3 family: none to acme/swift');
    // A list or an object reads in words, never as JSON.
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'capabilities', before: { tools: false }, after: ['low', 'high'] }))
      .toBe('demo-a/swift-3 capabilities: tools: no to low, high');
  });

  it('writes a field in words and a price in dollars', () => {
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.input', before: 3, after: 2.4 })).toBe('demo-a/swift-3 input price: $3.00 to $2.40');
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.cache_read', before: null, after: 0.24 }))
      .toBe('demo-a/swift-3 cache read price: none to $0.24');
    // A price keeps the decimals it was set with.
    expect(changeText({ subject: 'offer:demo/small-1', field: 'price.input', before: 0.1113, after: 0.2 }))
      .toBe('demo/small-1 input price: $0.1113 to $0.20');
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.source_url', before: 'a', after: 'b' })).toBe('demo-a/swift-3 price source url: a to b');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'context_window', before: 128000, after: 200000 }))
      .toBe('acme/swift-3 context window: 128,000 to 200,000');
  });

  it('cuts a long value to 60 characters', () => {
    const long = 'x'.repeat(100);
    const text = changeText({ subject: 'model:acme/swift-3', field: 'facts.note', before: 'short', after: long });
    const after = text.slice(text.indexOf(' to ') + 4);
    expect(after).toHaveLength(60);
    expect(after).toBe('x'.repeat(57) + '...');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'n', before: 'y'.repeat(60), after: 1 })).toContain('y'.repeat(60) + ' to 1');
  });
});

describe('priceCell', () => {
  it('is the price, or "-" with none', () => {
    expect(priceCell(2.4)).toBe('$2.40');
    expect(priceCell(0.24)).toBe('$0.24');
    // A price keeps the decimals it was set with, as the models list writes it; money would round it to the cent.
    expect(priceCell(0.1113)).toBe('$0.1113');
    expect(priceCell(0)).toBe('-');
    expect(priceCell(undefined)).toBe('-');
  });
});

describe('identityHref', () => {
  it('links an identity, split at the first slash only', () => {
    expect(identityHref('acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(identityHref('acme/team/swift')).toBe('#/catalog/acme/team%2Fswift');
  });
});

describe('notBuilt', () => {
  it('is a 404 for a route the server does not have yet', () => {
    expect(notBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/catalog/diff is not built yet'))).toBe(true);
    expect(notBuilt(new ApiError(404, 'not_found', 'catalog model acme/nope does not exist'))).toBe(false);
    expect(notBuilt(new ApiError(500, 'internal', 'GET /admin/v1/catalog/diff is not built yet'))).toBe(false);
    expect(notBuilt(new Error('is not built yet'))).toBe(false);
  });
});

describe('statusTone', () => {
  it('is ok for ga, a warning for another status, nothing with none', () => {
    expect(statusTone('ga')).toBe('ok');
    expect(statusTone('preview')).toBe('warn');
    expect(statusTone('')).toBe('none');
  });
});

describe('statusWord and fromWord', () => {
  it('says a status and who wrote or linked a row in words, anything else as given', () => {
    expect(['ga', 'preview', 'deprecated', 'retired', 'beta'].map(statusWord)).toEqual(['Available', 'Preview', 'Deprecated', 'Retired', 'beta']);
    expect(['file', 'modelsdev', 'seed', 'litellm', 'openrouter', 'person', 'vendor', 'other'].map(fromWord)).toEqual(
      ['A catalog file', 'models.dev', 'Built-in snapshot', 'LiteLLM', 'OpenRouter', 'A person', "The vendor's list", 'other']);
  });
});
