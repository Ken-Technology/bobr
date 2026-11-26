// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { PromptSpec } from '../prompts/shared/types';
import { type ColumnState, runBody, type RunRequest, variablesFromCapture, variablesOf } from './run';

const NAME = 'support/reply-system';
const none: ColumnState = { source: 'none', prompt: '', operation: '', model: '', thinking: '' };
const HI = [{ role: 'user' as const, text: 'Hi' }];
const HI_SENT = [{ role: 'user', content: [{ type: 'text', text: 'Hi' }] }] satisfies RunRequest['messages'];

describe('runBody', () => {
  it('sends a version column with its operation', () => {
    const body = runBody([{ ...none, source: 'version', prompt: NAME, version: 2, operation: 'support.reply' }], { product: 'Widget' }, HI);
    expect(body).toEqual({
      variables: { product: 'Widget' },
      messages: HI_SENT,
      columns: [{ operation: 'support.reply', prompt: { name: NAME, version: 2 } }],
    } satisfies RunRequest);
  });

  it('sends a label column with its overrides', () => {
    const col: ColumnState = { ...none, source: 'label', prompt: NAME, label: 'production', operation: 'support.reply', model: 'small-fast', thinking: 'low', maxTokens: 200, temperature: 0 };
    expect(runBody([col], {}, HI)).toEqual({
      variables: {},
      messages: HI_SENT,
      columns: [{ operation: 'support.reply', model: 'small-fast', prompt: { name: NAME, label: 'production' }, thinking: 'low', max_tokens: 200, temperature: 0 }],
    } satisfies RunRequest);
  });

  it('sends a draft column as the prompt name and the spec', () => {
    const draft: PromptSpec = { type: 'text', text: 'You write back for {{product}}.' };
    const body = runBody([{ ...none, source: 'draft', prompt: NAME, draft, baseVersion: 2, operation: 'support.reply' }], {}, HI);
    expect(body.columns).toEqual([{ operation: 'support.reply', prompt: { name: NAME }, draft }] satisfies RunRequest['columns']);
  });

  it('sends a model-only column with no prompt', () => {
    const body = runBody([{ ...none, model: 'small-fast' }], {}, HI);
    expect(body.columns).toEqual([{ model: 'small-fast' }] satisfies RunRequest['columns']);
  });

  it('leaves out an empty value and an empty message', () => {
    const body = runBody([{ ...none, operation: 'support.reply' }], { product: 'Widget', customer_name: '' }, [
      { role: 'system', text: '' },
      { role: 'user', text: 'Hi' },
      { role: 'assistant', text: '' },
    ]);
    expect(body).toEqual({ variables: { product: 'Widget' }, messages: HI_SENT, columns: [{ operation: 'support.reply' }] } satisfies RunRequest);
  });
});

describe('variablesOf', () => {
  it('merges the columns in order, each name once, the first one winning', () => {
    const a: PromptSpec = { type: 'text', text: '', variables: [{ name: 'product', description: 'first' }, { name: 'customer_name' }] };
    const b: PromptSpec = { type: 'text', text: 'Plan {{plan}} for {{product}}' };
    expect(variablesOf([a, undefined, b])).toEqual([
      { name: 'product', description: 'first' },
      { name: 'customer_name' },
      { name: 'plan', required: true },
    ]);
  });
});

describe('variablesFromCapture', () => {
  it('reads the variables of a captured request', () => {
    const request = JSON.stringify({ format: 'native', messages: [], variables: { customer_name: 'Ana', product: 'Widget' } });
    expect(variablesFromCapture(request)).toEqual({ customer_name: 'Ana', product: 'Widget' });
  });

  it('writes numbers and booleans as text', () => {
    expect(variablesFromCapture('{"variables": {"seats": 3, "ratio": 1.5, "trial": true}}')).toEqual({ seats: '3', ratio: '1.5', trial: 'true' });
  });

  it('answers null when there are none, or the text is not JSON', () => {
    expect(variablesFromCapture('{"format": "native", "messages": []}')).toBeNull();
    expect(variablesFromCapture('{"variables": {}}')).toBeNull();
    expect(variablesFromCapture('{"variables": ["a"]}')).toBeNull();
    expect(variablesFromCapture('{"variables": {"a": {"b": 1}}}')).toBeNull();
    expect(variablesFromCapture('{"format": "native", "messa')).toBeNull();
  });
});
