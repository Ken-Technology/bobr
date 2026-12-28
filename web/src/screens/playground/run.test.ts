// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { PromptSpec } from '../prompts/shared/types';
import { columnProblem, type ColumnState, columnVariables, runBody, type RunRequest, variablesFromCapture, variablesOf } from './run';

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

  // The gateway counts a variable that holds "" as given, so it is a value like any other.
  it('sends an empty value as it is, and leaves out an empty message', () => {
    const body = runBody([{ ...none, operation: 'support.reply' }], { product: 'Widget', customer_name: '' }, [
      { role: 'system', text: '' },
      { role: 'user', text: 'Hi' },
      { role: 'assistant', text: '' },
    ]);
    expect(body).toEqual({
      variables: { product: 'Widget', customer_name: '' }, messages: HI_SENT, columns: [{ operation: 'support.reply' }],
    } satisfies RunRequest);
  });
});

describe('columnProblem', () => {
  const version: ColumnState = { ...none, source: 'version', prompt: NAME, version: 2, operation: 'support.reply' };

  it('passes a column that runs what it shows', () => {
    expect(columnProblem({ ...none, operation: 'support.reply' })).toBeUndefined();
    expect(columnProblem({ ...none, model: 'small-fast', maxTokens: 200 })).toBeUndefined();
    expect(columnProblem(version)).toBeUndefined();
    expect(columnProblem({ ...none, source: 'label', prompt: NAME, label: 'production', model: 'small-fast' })).toBeUndefined();
  });

  it('asks for an operation or a model on a column that names neither, whatever its source, as the server does', () => {
    const want = { field: 'target', message: 'Pick an operation or a model first' };
    expect(columnProblem(none)).toEqual(want);
    expect(columnProblem({ ...version, operation: '' })).toEqual(want);
    // What a field says itself comes first.
    expect(columnProblem({ ...version, operation: '', version: undefined })?.field).toBe('version');
    expect(columnProblem({ ...none, maxTokens: 0 })?.field).toBe('maxTokens');
  });

  it('asks for a prompt on a column with a source', () => {
    for (const source of ['version', 'label', 'draft'] as const) {
      expect(columnProblem({ ...none, source, operation: 'support.reply' })).toEqual({ field: 'prompt', message: 'Pick a prompt, or set the source to None' });
    }
  });

  it('asks for a whole version above 0', () => {
    for (const v of [undefined, 0, -1, 1.5]) expect(columnProblem({ ...version, version: v })).toEqual({ field: 'version', message: 'Set a version' });
  });

  it('asks for whole max tokens above 0', () => {
    for (const m of [0, -5, 1.5]) expect(columnProblem({ ...version, maxTokens: m })?.field).toBe('maxTokens');
  });
});

describe('columnVariables', () => {
  const spec: PromptSpec = { type: 'text', text: 'Greet {{customer_name}}. {{> support/reply-system@v1}}' };
  const resolved = { name: 'support/greeting', version: 1, type: 'text' as const, hash: '0', variables: [{ name: 'customer_name' }, { name: 'product' }] };

  it("takes a saved version's variables from its resolved template, includes and all", () => {
    expect(columnVariables({ ...none, source: 'version', prompt: 'support/greeting', version: 1 }, spec, resolved)).toEqual(resolved.variables);
    expect(columnVariables({ ...none, source: 'label', prompt: 'support/greeting', label: 'latest' }, spec, resolved)).toEqual(resolved.variables);
  });

  it("takes a draft's own variables, and a spec's before it resolves", () => {
    expect(columnVariables({ ...none, source: 'draft', prompt: 'support/greeting' }, spec, resolved)).toEqual([{ name: 'customer_name', required: true }]);
    expect(columnVariables({ ...none, source: 'version', prompt: 'support/greeting', version: 1 }, spec)).toEqual([{ name: 'customer_name', required: true }]);
    expect(columnVariables(none)).toEqual([]);
  });
});

describe('variablesOf', () => {
  it('merges the columns in order, each name once, the first one winning', () => {
    const a = [{ name: 'product', description: 'first' }, { name: 'customer_name' }];
    const b = [{ name: 'plan', required: true }, { name: 'product' }];
    expect(variablesOf([a, [], b])).toEqual([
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
