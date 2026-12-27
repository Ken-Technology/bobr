// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The side panel of one span: the step detail (StepDetail.tsx) under the span's name, every section open.
import { Kbd, Panel } from '../../ui/kit';
import type { StepTab } from '../calls/CallParts';
import { SpanStep } from './StepDetail';
import type { TraceDetail, TraceSpan } from './traces';

const ALL: StepTab[] = ['input', 'output', 'attributes', 'feedback'];

export function SpanPanel({ traceId, trace, span, onClose }: { traceId: string; trace: TraceDetail['trace']; span: TraceSpan; onClose(): void }) {
  return (
    <Panel className="tv-panel" title={span.name} onClose={onClose} actions={<Kbd className="hide-phone">Esc</Kbd>}>
      <SpanStep traceId={traceId} trace={trace} span={span} header={false} open={ALL} />
    </Panel>
  );
}
