// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TracePeek is one trace beside the trace list: its steps at the left, as a tree, a timeline or the
// agent graph, and the picked step at the right. The list's address holds the trace (peek), the step
// (span) and the step's tab; the peek only says what was pressed. Its header keeps what the list's row
// said about the trace (its id to copy, when it started, its user and session), moves through the list's
// rows, copies a link to the trace and links to its full page. Its status is the trace's one status, the
// root step's (traceStatus). When it started, the user and the session are three facts of the bar: a full
// bar drops the session first, then the user, and the time last (traces.css). The user and the session are
// also rows of the bar's More menu, so the one the bar dropped is a press away. A phone draws the facts on
// lines of their own, all of them, and its More menu is the kit's.
// A step is a place in the trace, not a page: picking one replaces the address, so Back closes the trace
// and never replays every step a person looked at.
import { type FocusEvent, type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import { utcWhen } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { href, navigate, replaceHash, useRoute } from '../../shell/route';
import { EmptyState, ErrorState, IdChip } from '../../ui/kit';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { type StepTab, stepTabOf } from '../calls/CallParts';
import { listHref, listParams } from './list';
import { copyLink, TraceBody, type TraceLayout, traceStatus } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

// A fact the bar dropped is on a line of the bar that is not shown. The focus still reaches its link and brings
// that line into view; when the focus leaves, the first line is back.
const firstLine = (e: FocusEvent<HTMLElement>) => {
  const line = e.currentTarget.closest<HTMLElement>('.pk-meta');
  if (line) line.scrollTop = 0;
};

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
  const [picked, setView] = useState<TraceLayout>('tree');
  const view: TraceLayout = picked === 'graph' && steps < 2 ? 'tree' : picked;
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
      <TraceBody key={traceId} traceId={traceId} detail={detail} view={view} focus={span ?? ''} onView={setView} tab={stepTabOf(tab)} onTab={onTab} onStep={pick}
        onOpenStep={(id) => {
          // A run of the graph is a step of the tree.
          setView('tree');
          pick(id);
        }} />
    );
  }
  // The full page opens at the step the address names. A span= that names no step of this trace shows the
  // first step here, so the link does not carry it on.
  const named = !!span && (!detail || detail.spans.some((s) => s.span_id === span) || detail.calls.some((c) => c.node_id === span || c.call_id === span));
  const full = `${href('traces', 't', traceId)}${named ? `?span=${encodeURIComponent(span)}` : ''}`;
  const t = detail?.trace;
  const status = useMemo(() => detail && traceStatus(detail), [detail]);
  const phone = usePhone();
  const user = t?.user_id ? href('traces', 'users', t.user_id) : undefined;
  const session = t?.session_id ? href('traces', 'sessions', t.session_id) : undefined;
  const more: MoreItem[] = [
    ...(user ? [{ key: 'user', label: 'Open user', hint: t!.user_id, icon: 'user' as const, run: () => navigate(user) }] : []),
    ...(session ? [{ key: 'session', label: 'Open session', hint: t!.session_id, icon: 'hist' as const, run: () => navigate(session) }] : []),
  ];
  return (
    <Peek className="flush trp" size="wide" title={t?.name || traceId} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose} expandHref={full}
      status={status && <StatusMark {...status} />}
      idChip={<IdChip className="trp-id" value={traceId} label="trace id" />}
      meta={t && (
        <>
          <span className="trp-fact" title="Started, UTC">{utcWhen(t.started_at, new Date())}</span>
          {user && <a className="ent trp-fact" href={user} onBlur={firstLine}>{t.user_id}</a>}
          {session && <a className="ent trp-fact" href={session} onBlur={firstLine}>{t.session_id}</a>}
        </>
      )}
      actions={!phone && more.length > 0 && <MoreMenu items={more} />}
      onCopyLink={copyLink}>
      {body}
    </Peek>
  );
}
