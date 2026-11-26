// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { AGENT_SPANS } from './fixtures';
import { TRACE_ID, treeRows } from './traces';

describe('treeRows', () => {
  it('puts the root at depth 0 and its children at 1', () => {
    expect(treeRows(AGENT_SPANS).map((r) => [r.span.name, r.depth])).toEqual([
      ['invoke_agent support-bot', 0],
      ['chat', 1],
      ['execute_tool lookup_order', 1],
      ['retrieval', 1],
      ['execute_tool refund', 1],
      ['chat', 1],
    ]);
  });

  it('nests a grandchild, and hangs a span whose parent is missing under the root', () => {
    const [root, child] = AGENT_SPANS;
    const grandchild = { ...AGENT_SPANS[2], span_id: '00f067aa0ba90299', parent_span_id: child.span_id };
    const orphan = { ...AGENT_SPANS[3], parent_span_id: 'ffffffffffffffff' };
    expect(treeRows([root, child, grandchild, orphan]).map((r) => r.depth)).toEqual([0, 1, 2, 1]);
    expect(treeRows([])).toEqual([]);
  });

  it('knows a trace id', () => {
    expect(TRACE_ID.test('0af7651916cd43dd8448eb211c80319c')).toBe(true);
    expect(TRACE_ID.test('0AF7651916CD43DD8448EB211C80319C')).toBe(false);
    expect(TRACE_ID.test('0'.repeat(32))).toBe(false);
    expect(TRACE_ID.test('0af7651916cd43dd')).toBe(false);
  });
});
