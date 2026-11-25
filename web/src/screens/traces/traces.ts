// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The trace view's pure parts: reading a trace and placing its spans in the tree.
import { api } from '../../api/client';
import type { components } from '../../api/schema';

export type TraceDetail = components['schemas']['TraceDetail'];
export type TraceSpan = components['schemas']['TraceSpan'];

export const TRACE_ID = /^(?!0{32}$)[0-9a-f]{32}$/;

export function getTrace(id: string): Promise<TraceDetail> {
  return api.get<TraceDetail>(`/admin/v1/traces/${encodeURIComponent(id)}`);
}

export interface TreeRow { span: TraceSpan; depth: number }

// treeRows is each span with its depth, from the parent_span_id links, in the order the API sends
// them (parents before children, the root first at depth 0). A span whose parent is not in the
// list hangs under the root, at depth 1.
export function treeRows(spans: TraceSpan[]): TreeRow[] {
  const depth = new Map<string, number>();
  return spans.map((span, i) => {
    const parent = span.parent_span_id ? depth.get(span.parent_span_id) : undefined;
    const d = i === 0 ? 0 : parent === undefined ? 1 : parent + 1;
    depth.set(span.span_id, d);
    return { span, depth: d };
  });
}
