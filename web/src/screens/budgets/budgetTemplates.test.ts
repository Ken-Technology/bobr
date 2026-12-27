// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The templates New budget starts from: what each fills in, that it is a valid budget as it stands, and that the
// name it suggests is free on the demo.
import { describe, expect, it } from 'vitest';
import { NAME } from '../../lib/objects';
import { badge, budgetProblem } from './budgets';
import { BUDGET_TEMPLATES } from './budgetTemplates';
import { storedBudgets } from './fixtures';

const TAKEN = ['support.reply', 'fake-a', 'fake-j', 'large-1', 'small-2', 'support-quality', 'fake-a-monthly', 'tone', 'helpful',
  'classify-small', 'support-gold', 'search-gold'];

describe('budget templates', () => {
  it('holds the four cards in the order of the grid, each with its own key', () => {
    expect(BUDGET_TEMPLATES.map((t) => t.title)).toEqual([
      'Project cap, watch only', 'Daily cap per operation, reroute', 'Monthly limit per tenant, block', 'Daily tokens per model, block',
    ]);
    expect(new Set(BUDGET_TEMPLATES.map((t) => t.key)).size).toBe(4);
  });

  it('fills in the limit, the window, the split and what happens when it is spent', () => {
    expect(Object.fromEntries(BUDGET_TEMPLATES.map((t) => [t.name, t.initial]))).toEqual({
      'project-monthly': { limit: 500, mode: 'observe', alert_at: [0.5, 0.8, 1] },
      'operation-daily': { limit: 25, window: 'day', split_by: ['operation'] },
      'tenant-monthly': { limit: 100, split_by: ['tenant'], hard: true, alert_at: [0.8, 1] },
      'model-tokens-daily': { limit: 5000000, metric: 'tokens', window: 'day', split_by: ['model'], hard: true },
    });
  });

  it('does when spent what its title says', () => {
    expect(BUDGET_TEMPLATES.map((t) => badge(t.initial))).toEqual(['observe', 'soft', 'hard', 'hard']);
  });

  it('is a valid budget as it stands', () => {
    for (const t of BUDGET_TEMPLATES) expect(budgetProblem(t.initial), t.title).toBeUndefined();
  });

  it('suggests a valid name that the demo does not use', () => {
    const stored = Object.keys(storedBudgets());
    expect(stored).toContain('fake-a-monthly');
    for (const t of BUDGET_TEMPLATES) {
      expect(t.name, t.title).toMatch(NAME);
      expect(t.name.startsWith('quota.'), t.title).toBe(false);
      expect([...stored, ...TAKEN], t.title).not.toContain(t.name);
    }
  });

  it('says a hint without a number, in one or two short sentences', () => {
    for (const t of BUDGET_TEMPLATES) {
      expect(t.hint.endsWith('.'), t.title).toBe(true);
      expect(t.hint, t.title).not.toMatch(/\d/);
      expect(t.hint.length, t.title).toBeLessThanOrEqual(100);
    }
  });
});
