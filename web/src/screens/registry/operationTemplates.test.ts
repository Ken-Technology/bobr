// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New operation starts from: what each fills in, that it is a valid operation as it stands, which
// of them a project can pick, and that the name it suggests is free on the demo.
import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { NAME } from '../../lib/objects';
import { SUITE_TEMPLATES } from '../evals/suiteTemplates';
import { fixtures } from './fixtures';
import { operationProblems } from './OperationForm';
import { offeredTemplates, OPERATION_TEMPLATES } from './operationTemplates';

// TAKEN are names the demo's other screens and the docs' examples use.
const TAKEN = ['support.reply', 'fake-a', 'fake-j', 'large-1', 'small-2', 'support-quality', 'fake-a-monthly', 'tone', 'helpful',
  'classify-small', 'support-gold', 'search-gold'];

describe('operation templates', () => {
  it('holds the seven cards in the order of the grid, each with its own key', () => {
    expect(OPERATION_TEMPLATES.map((t) => t.title)).toEqual([
      'Chat reply', 'Classifier', 'Extraction', 'Embedding', 'Rerank', 'Agent step with thinking', 'Judge',
    ]);
    expect(new Set(OPERATION_TEMPLATES.map((t) => t.key)).size).toBe(7);
  });

  it('fills in the type and the settings of each, and never a group or a model', () => {
    expect(Object.fromEntries(OPERATION_TEMPLATES.map((t) => [t.name, t.initial]))).toEqual({
      'support.answer': { type: 'chat', settings: { max_tokens: 1024, temperature: 0.7 } },
      'tickets.classify': { type: 'chat', settings: { thinking: 'none', max_tokens: 16, temperature: 0, cache: { response: true } } },
      'docs.extract': { type: 'chat', settings: { thinking: 'low', max_tokens: 2048, temperature: 0, cache: { response: true } } },
      'docs.embed': { type: 'embedding', settings: { cache: { response: true } } },
      'docs.rerank': { type: 'rerank' },
      'agent.step': { type: 'chat', settings: { thinking: 'high', max_tokens: 8192 } },
      'evals.grade': { type: 'evaluation', settings: { thinking: 'low', max_tokens: 512, temperature: 0 } },
    });
    for (const t of OPERATION_TEMPLATES) {
      expect('group' in t.initial, t.title).toBe(false);
      expect(t.initial.settings?.model, t.title).toBeUndefined();
    }
  });

  it('is a valid operation in the group unsorted, on a project with no group and no model', () => {
    for (const t of OPERATION_TEMPLATES) expect(operationProblems({ ...t.initial, group: 'unsorted' }, undefined), t.title).toEqual([]);
  });

  it('offers all seven to every project, and Judge disabled with the reason until a model lists the type evaluation', () => {
    expect(OPERATION_TEMPLATES.filter((t) => t.needs).map((t) => [t.key, t.needs])).toEqual([['judge', 'evaluation']]);
    const off = (types: string[]) => offeredTemplates(new Set(types)).map((t) => [t.key, t.disabled ?? false, t.reason]);
    const live = OPERATION_TEMPLATES.filter((t) => t.key !== 'judge').map((t) => [t.key, false, undefined]);
    expect(off([])).toEqual([...live, ['judge', true, 'Needs a model of type evaluation.']]);
    expect(off(['chat', 'embedding'])).toEqual([...live, ['judge', true, 'Needs a model of type evaluation.']]);
    // With such a model the templates are the constants themselves, nothing marked.
    expect(offeredTemplates(new Set(['chat', 'evaluation']))).toEqual(OPERATION_TEMPLATES);
  });

  it('suggests a valid name that the demo does not use', async () => {
    setTransport(fixtureTransport(fixtures));
    const stored = (await api.get<ApiObject[]>('/admin/v1/objects/operation')).map((o) => o.name);
    expect(stored).toContain('support.reply');
    for (const t of OPERATION_TEMPLATES) {
      expect(t.name, t.title).toMatch(NAME);
      expect([...stored, ...TAKEN], t.title).not.toContain(t.name);
    }
  });

  // A card is as high as its hint, so every hint is one sentence that fits two lines of the narrowest card.
  it('says one short sentence on each card, so the cards are even in height', () => {
    for (const t of OPERATION_TEMPLATES) {
      expect(t.hint.endsWith('.'), t.title).toBe(true);
      expect(t.hint.slice(0, -1), t.title).not.toContain('.');
      expect(t.hint.length, t.title).toBeLessThanOrEqual(44);
    }
  });

  it('gives each card an icon of its own: braces for JSON, a hash for a vector, a list for an order', () => {
    expect(OPERATION_TEMPLATES.map((t) => [t.key, t.icon])).toEqual([
      ['chat', 'prompt'], ['classifier', 'label'], ['extraction', 'braces'], ['embedding', 'hash'], ['rerank', 'tree'],
      ['agent-step', 'graph'], ['judge', 'scale'],
    ]);
  });

  it('names, in the note of Extraction\'s form, the suite template that checks its shape', () => {
    const extraction = OPERATION_TEMPLATES.find((t) => t.key === 'extraction')!;
    expect(extraction.note).toContain('Structured output');
    expect(SUITE_TEMPLATES.map((t) => t.title)).toContain('Structured output');
    expect(OPERATION_TEMPLATES.filter((t) => t.note).map((t) => t.key)).toEqual(['extraction']);
  });
});
