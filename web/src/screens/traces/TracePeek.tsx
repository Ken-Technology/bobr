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
// Under the bar the peek says, as the trace's page does, when the trace is cut at the most steps the project keeps
// or its summary is not built yet (TraceNotes): the row that opened it said neither.
// A step is a place in the trace, not a page: picking one replaces the address, so Back closes the trace
// and never replays every step a person looked at.
// How the steps are drawn (the tree, the timeline, the graph) is the list's to keep, in its address: view says
// it and onView hears the switch, so a reload and a link open the same view. A caller that passes neither gets
// a peek that keeps the view itself.
// A trace the server does not have (404) is a state of its own: the bar says "Trace not found" and keeps the id
// as its chip, the body is the kit's empty state with why in the app's words, and its one action goes back to
// the list. Asking again
// would answer the same, and the trace has no page and no link worth copying, so the bar offers neither. Any
// other error says what the server said and offers "Try again".
import { type FocusEvent, type ReactElement, type ReactNode, useEffect, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import { utcWhen } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { href, navigate, replaceHash, useRoute } from '../../shell/route';
import { Button, EmptyState, ErrorState, IdChip } from '../../ui/kit';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { Peek } from '../../ui/Peek';
import { StatusMark } from '../../ui/StatusIcon';
import { type StepTab, stepTabOf } from '../calls/CallParts';
import { listHref, listParams } from './list';
import { NO_STEPS, TraceBody, type TraceLayout, TraceNotes, traceStatus } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

// A fact the bar dropped is on a line of the bar that is not shown. The focus still reaches its link and brings
// that line into view; when the focus leaves, the first line is back.
const firstLine = (e: FocusEvent<HTMLElement>) => {
  const line = e.currentTarget.closest<HTMLElement>('.pk-meta');
  if (line) line.scrollTop = 0;
};

const LAYOUTS: TraceLayout[] = ['tree', 'timeline', 'graph'];

// copyPeekLink puts the page's address, which holds the open trace and its step, on the clipboard and answers
// the clipboard's promise: the peek says "Copied the link." or that it could not (ui/Peek.tsx, onCopyLink). The
// trace's own page has a button of its own for it (TraceBody's copyLink), which says so itself.
const copyPeekLink = () => navigator.clipboard.writeText(location.href);

export function TracePeek({ traceId, span, tab, view: asked, position, onPrev, onNext, onClose, onStep, onTab, onView, onOpenStep }: {
  traceId: string;
  span?: string; // the address's step: a span id, a call node id or a call id
  tab?: string; // the address's tab of that step
  view?: string; // the address's view of the steps: timeline or graph; anything else is the tree
  onView?(view: TraceLayout): void; // the view switch was pressed: the caller keeps the view
  onOpenStep?(id: string): void; // the graph opened a run: the caller shows the tree at that step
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
  // The view stays as the person moves through the rows: the caller's when it keeps one, else the peek's own.
  // The graph needs two steps.
  const [own, setOwn] = useState<TraceLayout>('tree');
  const picked = onView ? LAYOUTS.find((v) => v === asked) ?? 'tree' : own;
  const setView = onView ?? setOwn;
  const view: TraceLayout = picked === 'graph' && steps < 2 ? 'tree' : picked;
  const { query } = useRoute();
  // The list's address with this step in it takes the place of the one on screen; the list is then told,
  // and its own move to the same address adds no entry.
  const pick = (id: string) => {
    replaceHash(listHref({ ...listParams(query), span: id, tab: undefined }));
    onStep(id);
  };

  // Not stored: it is older than the project keeps traces, or the address has a wrong id.
  const missing = current?.error instanceof ApiError && current.error.status === 404;
  let body: ReactNode;
  if (missing) {
    body = (
      // The list's header keeps the page's one filled button, so the way back is outlined.
      <EmptyState className="tp-state" icon="trace" title="This trace is not stored" action={<Button size="sm" onClick={onClose}>Back to Traces</Button>}>
        It is older than the kept period, or the id is wrong.
      </EmptyState>
    );
  } else if (current?.error !== undefined) body = <ErrorState className="tp-state" error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  else if (!detail) body = <div className="tp-state" aria-busy="true" aria-label="Loading" />;
  else if (!steps) {
    body = (
      <EmptyState className="tp-state" icon="trace" title={NO_STEPS.title} action={<Button size="sm" icon="sync" onClick={() => setTick((n) => n + 1)}>Check again</Button>}>
        {NO_STEPS.body}
      </EmptyState>
    );
  }
  else {
    body = (
      <TraceBody key={traceId} traceId={traceId} detail={detail} view={view} focus={span ?? ''} onView={setView} tab={stepTabOf(tab)} onTab={onTab} onStep={pick}
        onOpenStep={(id) => {
          // A run of the graph is a step of the tree.
          if (onOpenStep) return onOpenStep(id);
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
    <Peek className="flush trp" size="wide" title={missing ? 'Trace not found' : t?.name || traceId} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose}
      expandHref={missing ? undefined : full}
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
      onCopyLink={missing ? undefined : copyPeekLink}>
      {/* The body is one column: what to know before trusting the trace's numbers, then its steps and the step. */}
      <div className="trp-col">
        {t && <TraceNotes t={t} />}
        {body}
      </div>
    </Peek>
  );
}
