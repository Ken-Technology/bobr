// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TracePeek is one trace beside the trace list: its steps at the left, as a tree, a timeline or the
// agent graph, and the picked step at the right. The list's address holds the trace (peek), the step
// (span) and the step's tab; the peek only says what was pressed. Its header moves through the list's
// rows and links to the trace's full page.
import { type ReactElement, type ReactNode, useEffect, useState } from 'react';
import { href } from '../../shell/route';
import { EmptyState, ErrorState, Segmented } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { type StepTab, stepTabOf } from '../calls/CallParts';
import { TraceBody } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

type View = 'tree' | 'timeline' | 'graph';
const VIEWS: { value: View; label: string }[] = [{ value: 'tree', label: 'Tree' }, { value: 'timeline', label: 'Timeline' }, { value: 'graph', label: 'Graph' }];

export function TracePeek({ traceId, span, tab, position, onPrev, onNext, onClose, onStep, onTab }: {
  traceId: string;
  span?: string; // the address's step: a span id, a call node id or a call id
  tab?: string; // the address's tab of that step
  position?: string;
  onPrev?(): void;
  onNext?(): void;
  onClose(): void;
  onStep(id: string): void;
  onTab(tab: StepTab): void;
}): ReactElement {
  const [answer, setAnswer] = useState<{ id: string; tick: number; data?: TraceDetail; error?: unknown }>();
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    getTrace(traceId).then(
      (data) => live && setAnswer({ id: traceId, tick, data }),
      (error: unknown) => live && setAnswer({ id: traceId, tick, error }),
    );
    return () => {
      live = false;
    };
  }, [traceId, tick]);
  const current = answer?.id === traceId && answer.tick === tick ? answer : undefined;
  const detail = current?.data;
  const steps = detail ? detail.spans.length + detail.calls.length : 0;
  // The view stays as the person moves through the rows. The graph needs two steps.
  const [picked, setView] = useState<View>('tree');
  const view: View = picked === 'graph' && steps < 2 ? 'tree' : picked;

  let body: ReactNode;
  if (current?.error !== undefined) body = <ErrorState className="tp-state" error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!detail) body = <div className="tp-state" aria-busy="true" aria-label="Loading" />;
  else if (!steps) body = <EmptyState className="tp-state" title="This trace has no spans." />;
  else {
    body = (
      <TraceBody key={traceId} traceId={traceId} detail={detail} view={view} focus={span ?? ''} mode="peek" tab={stepTabOf(tab)} onTab={onTab} onStep={onStep}
        onOpenStep={(id) => {
          // A run of the graph is a step of the tree.
          setView('tree');
          onStep(id);
        }}
        head={
          <div className="trb-head">
            Steps
            <span className="sd-sp" />
            <Segmented<View> label="View" value={view} options={steps >= 2 ? VIEWS : VIEWS.slice(0, 2)} onChange={setView} />
          </div>
        } />
    );
  }
  const full = `${href('traces', 't', traceId)}${span ? `?span=${encodeURIComponent(span)}` : ''}`;
  return (
    <Peek className="flush trp" size="wide" title={detail?.trace.name || traceId} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} expandHref={full}>
      {body}
    </Peek>
  );
}
