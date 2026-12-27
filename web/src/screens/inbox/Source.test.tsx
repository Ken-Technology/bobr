// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { inboxItems } from './fixtures';
import { Source, sourceOf } from './Source';
import type { InboxItem } from './types';

const item = (over: Partial<InboxItem>) => ({ ...inboxItems(new Date())[0], ...over }) as InboxItem;
const ref = (kind: string, name: string) => ({ kind, name });

describe('sourceOf', () => {
  it('names the upstream rule of a change found upstream, with the page that sets it', () => {
    expect(sourceOf(item({ kind: 'price_change' }))).toEqual({ label: 'Rule', name: 'Price changes', to: '#/upstream' });
    expect(sourceOf(item({ kind: 'new_version' }))).toEqual({ label: 'Rule', name: 'New versions', to: '#/upstream' });
    expect(sourceOf(item({ kind: 'new_model' }))).toEqual({ label: 'Rule', name: 'New models', to: '#/upstream' });
    expect(sourceOf(item({ kind: 'limits_change' }))).toEqual({ label: 'Rule', name: 'Limit changes', to: '#/upstream' });
    // A retirement has no rule to pick: it always shows.
    for (const kind of ['retiring', 'gone'] as const) expect(sourceOf(item({ kind }))).toEqual({ label: 'Rule', name: 'Retirements always show', to: '#/upstream' });
  });

  it('names the record that asked where the item is one of its own: an alert, a budget, a judge, an eval run', () => {
    expect(sourceOf(item({ kind: 'alert', subject: ref('alert', 'support-errors') }))).toEqual({ label: 'Alert', entity: 'alert', name: 'support-errors' });
    expect(sourceOf(item({ kind: 'budget', subject: ref('budget', 'monthly') }))).toEqual({ label: 'Budget', entity: 'budget', name: 'monthly' });
    expect(sourceOf(item({ kind: 'judge_labels', subject: ref('judge', 'tone') }))).toEqual({ label: 'Judge', entity: 'judge', name: 'tone' });
    expect(sourceOf(item({ kind: 'eval_gate', subject: ref('eval_run', 'run-12') }))).toEqual({ label: 'Eval gate', entity: 'run', name: 'run-12' });
  });

  it('names the check behind the rest, and where it is looked at when it has a page', () => {
    expect(sourceOf(item({ kind: 'vendor_key' }))).toEqual({ label: 'Check', name: 'Vendor keys' });
    expect(sourceOf(item({ kind: 'price_drift' }))).toEqual({ label: 'Check', name: 'Price drift' });
    expect(sourceOf(item({ kind: 'thinking_level' }))).toEqual({ label: 'Check', name: 'Thinking levels' });
    expect(sourceOf(item({ kind: 'source_failing' }))).toEqual({ label: 'Check', name: 'Upstream sources', to: '#/upstream' });
    expect(sourceOf(item({ kind: 'family_move' }))).toEqual({ label: 'Source', name: 'Catalog families', to: '#/families' });
    expect(sourceOf(item({ id: 'catalog_review:14', kind: 'catalog_review' }))).toEqual({ label: 'Source', name: 'Catalog review queue', to: '#/review' });
    // A held catalog source's item stands for that source's guard items.
    expect(sourceOf(item({ id: 'catalog_review:source:demo:1', kind: 'catalog_review', subject: ref('source', 'demo') })))
      .toEqual({ label: 'Source', name: 'Catalog review queue', to: '#/review?source=demo' });
  });

  it('says nothing for a kind it does not know', () => {
    expect(sourceOf(item({ kind: 'later_kind' as InboxItem['kind'] }))).toBeUndefined();
  });
});

describe('Source', () => {
  it('writes the label as words and the name as a link in the color of its line', () => {
    const { container } = render(<Source item={item({ kind: 'price_change' })} />);
    expect(container.textContent).toBe('Rule: Price changes');
    const link = container.querySelector('a')!;
    expect([link.textContent, link.getAttribute('href'), link.className]).toEqual(['Price changes', '#/upstream', 'ent']);
  });

  it("links a record with the kit's entity link, and leaves a check with no page as words", () => {
    const alert = render(<Source item={item({ kind: 'alert', subject: ref('alert', 'support-errors') })} />).container;
    expect(alert.textContent).toBe('Alert: support-errors');
    expect(alert.querySelector('a')!.getAttribute('href')).toBe('#/alerts/support-errors');
    const check = render(<Source item={item({ kind: 'vendor_key' })} />).container;
    expect(check.textContent).toBe('Check: Vendor keys');
    expect(check.querySelector('a')).toBeNull();
  });

  it('draws nothing for a kind it does not know', () => {
    expect(render(<Source item={item({ kind: 'later_kind' as InboxItem['kind'] })} />).container.textContent).toBe('');
  });
});
