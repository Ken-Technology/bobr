// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TracePeek is one trace beside the trace list: its steps at the left, as a tree, a timeline or the
// agent graph, and the picked step at the right. The list's address holds the trace (peek), the step
// (span) and the step's tab; the peek only says what was pressed. Its header keeps what the list's row
// said about the trace (its status, its id to copy, when it started, its user and session), moves through
// the list's rows, copies a link to the trace and links to its full page.
// A step is a place in the trace, not a page: picking one replaces the address, so Back closes the trace
// and never replays every step a person looked at.
import { type ReactElement, type ReactNode, useEffect, useState } from 'react';
import { utcWhen } from '../../lib/format';
import { href, replaceHash, useRoute } from '../../shell/route';
import { EmptyState, ErrorState, Icon, IdChip, Segmented } from '../../ui/kit';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { type StepTab, stepTabOf } from '../calls/CallParts';
import { listHref, listParams } from './list';
import { TraceBody } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

type View = 'tree' | 'timeline' | 'graph';
const VIEWS: { value: View; label: ReactNode; title: string }[] = [
  { value: 'tree', label: <Icon name="tree" size={14} />, title: 'Tree' },
  { value: 'timeline', label: <Icon name="timeline" size={14} />, title: 'Timeline' },
  { value: 'graph', label: <Icon name="graph" size={14} />, title: 'Graph' },
];

// copyLink puts the address of the page on the clipboard and says so, or says it could not.
function copyLink() {
  const done = () => toast('Copied the link to this trace.');
  const failed = () => toast({ message: 'Could not copy the link. Copy it from the address bar.', tone: 'fail' });
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  if (!clipboard?.writeText) failed();
  else clipboard.writeText(location.href).then(done, failed);
}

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
  const { query } = useRoute();
  // The list's address with this step in it takes the place of the one on screen; the list is then told,
  // and its own move to the same address adds no entry.
  const pick = (id: string) => {
    replaceHash(listHref({ ...listParams(query), span: id, tab: undefined }));
    onStep(id);
  };

  let body: ReactNode;
  if (current?.error !== undefined) body = <ErrorState className="tp-state" error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!detail) body = <div className="tp-state" aria-busy="true" aria-label="Loading" />;
  else if (!steps) body = <EmptyState className="tp-state" title="This trace has no steps." />;
  else {
    body = (
      <TraceBody key={traceId} traceId={traceId} detail={detail} view={view} focus={span ?? ''} mode="peek" tab={stepTabOf(tab)} onTab={onTab} onStep={pick}
        onOpenStep={(id) => {
          // A run of the graph is a step of the tree.
          setView('tree');
          pick(id);
        }}
        head={
          <div className="trb-head">
            Steps
            <span className="sd-sp" />
            <Segmented<View> iconOnly label="View" value={view} options={steps >= 2 ? VIEWS : VIEWS.slice(0, 2)} onChange={setView} />
          </div>
        } />
    );
  }
  // The full page opens at the step the address names. A span= that names no step of this trace shows the
  // first step here, so the link does not carry it on.
  const named = !!span && (!detail || detail.spans.some((s) => s.span_id === span) || detail.calls.some((c) => c.node_id === span || c.call_id === span));
  const full = `${href('traces', 't', traceId)}${named ? `?span=${encodeURIComponent(span)}` : ''}`;
  const t = detail?.trace;
  return (
    <Peek className="flush trp" size="wide" title={t?.name || traceId} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} expandHref={full}
      status={t && <StatusMark value={t.status} ended />}
      idChip={<IdChip className="trp-id" value={traceId} label="trace id" />}
      meta={t && (
        <>
          <span title="Started, UTC">{utcWhen(t.started_at, new Date())}</span>
          {t.user_id && <a className="ent" href={href('traces', 'users', t.user_id)}>{t.user_id}</a>}
          {t.session_id && <a className="ent" href={href('traces', 'sessions', t.session_id)}>{t.session_id}</a>}
        </>
      )}
      onCopyLink={copyLink}>
      {body}
    </Peek>
  );
}
