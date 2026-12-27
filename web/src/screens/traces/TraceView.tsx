// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceView is one trace's page, #/traces/t/<trace_id>: the header that names the trace, a line of its totals,
// and under them the split the trace also has beside its list (TraceBody): its steps at the left, as a tree, a
// timeline, the step totals or the agent graph, and the picked step at the right. The address holds what is on
// screen, so a link opens the same step: view= is the view (the tree has none), span= the step (a span id, a
// call node id or a call id) and tab= that step's tab (Input has none). Each of them replaces the address, so
// Back leaves the trace; a run opened from the graph adds an entry, so Back returns to the graph.
// Before the split the view was tab= (timeline, steps, graph) and a span= always opened the tree: such an
// address still opens what it did.
// A trace the server does not have (404) is a page of its own: "Trace not found" as its name, the id as the
// chip that copies it, why in the app's words, and the way back to the list. Asking again would answer the
// same, so it has no "Try again"; any other error says what the server said and has one.
import { useEffect, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import { count } from '../../lib/format';
import { href, navigate, replaceHash, useRoute } from '../../shell/route';
import { Chip, CostChip, DurationChip, TokensChip } from '../../ui/Chip';
import { Button, EmptyState, ErrorState, Icon, IconButton, PageHeader } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import { STEP_TABS, type StepTab, stepTabOf } from '../calls/CallParts';
import { EvalActions } from './evalActions';
import { at, traceTokens } from './list';
import { copyLink, TraceBody, type TraceLayout, traceStatus } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

const CRUMBS = [{ label: 'Traces', href: '#/traces' }];
// A trace slower than this draws its duration as slow, as the trace list does.
const SLOW_MS = 5000;
const VIEWS = ['timeline', 'steps', 'graph'] as const;
// On its own page a step shows every section open, as its panel did.
const SECTIONS: StepTab[] = STEP_TABS.map((t) => t.value);

// viewOf is the view an address names: view=, else what an address from before the split said, where tab= was
// the view and a step in it always opened the tree.
function viewOf(q: URLSearchParams): TraceLayout {
  const named = VIEWS.find((v) => v === q.get('view'));
  if (named) return named;
  return q.get('span') ? 'tree' : VIEWS.find((v) => v === q.get('tab')) ?? 'tree';
}

// addressOf is the page's address for a view, a step and that step's tab. What is the default is left out.
function addressOf(traceId: string, p: { view?: TraceLayout; span?: string; tab?: StepTab }): string {
  const q = new URLSearchParams();
  if (p.view && p.view !== 'tree') q.set('view', p.view);
  if (p.span) q.set('span', p.span);
  if (p.tab && p.tab !== 'input') q.set('tab', p.tab);
  const text = q.toString();
  return href('traces', 't', traceId) + (text ? `?${text}` : '');
}

// Meta is the trace's totals as chips, then when it started, whose it is and its tags; and under them what to
// know before trusting the numbers.
function Meta({ t }: { t: TraceDetail['trace'] }) {
  return (
    <>
      <div className="tv-meta" role="group" aria-label="Trace totals">
        <DurationChip ms={t.duration_ms} slowMs={SLOW_MS} />
        <TokensChip n={traceTokens(t)} />
        <CostChip usd={t.cost_usd} />
        <Chip icon="stack">{`${count(t.spans)} ${t.spans === 1 ? 'step' : 'steps'}`}</Chip>
        <time className="tv-meta-at" dateTime={t.started_at} title="Started">{at(t.started_at)}</time>
        {t.user_id && <span className="tv-meta-k">User <a className="ent" href={href('traces', 'users', t.user_id)}>{t.user_id}</a></span>}
        {t.session_id && <span className="tv-meta-k">Session <a className="ent" href={href('traces', 'sessions', t.session_id)}>{t.session_id}</a></span>}
        {t.tags?.map((tag) => <Chip key={tag} size="sm" outline>{tag}</Chip>)}
      </div>
      {(t.stale || t.truncated) && (
        <p className="tv-notes">
          <span className="tv-notes-i"><Icon name="warn" size={14} /></span>
          {t.stale && <span>Summary not built yet; numbers may still change</span>}
          {t.truncated && <span>{`Only the first ${count(t.spans)} steps are kept`}</span>}
        </p>
      )}
    </>
  );
}

export function TraceView({ traceId }: { traceId: string }) {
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
  const trace = current?.data?.trace;
  // The trace's one status, its root step's: the word in the header, and what the root's row says as its tooltip.
  const status = useMemo(() => current?.data && traceStatus(current.data), [current?.data]);
  const { query } = useRoute();
  const steps = current?.data ? current.data.spans.length + current.data.calls.length : 0;
  // The graph needs two steps.
  const asked = viewOf(query);
  const view = asked === 'graph' && steps < 2 ? 'tree' : asked;
  const span = query.get('span') || undefined;
  const tab = stepTabOf(query.get('tab'));
  const again = () => setTick((t) => t + 1);

  // Not stored: it is older than the project keeps traces, or the address has a wrong id.
  const missing = current?.error instanceof ApiError && current.error.status === 404;
  let body;
  if (missing) {
    body = (
      <EmptyState icon="trace" title="This trace is not stored." action={<Button size="sm" href={href('traces')}>Back to traces</Button>}>
        It is older than the kept period, or the id is wrong.
      </EmptyState>
    );
  } else if (current?.error) {
    body = <ErrorState error={current.error} onRetry={again} />;
  } else if (!current?.data) {
    body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!steps) {
    body = (
      <EmptyState icon="trace" title="No steps yet" action={<Button size="sm" icon="sync" onClick={again}>Check again</Button>}>
        Steps are stored as they arrive, so a trace that just started can be empty for a moment.
      </EmptyState>
    );
  } else {
    body = (
      <TraceBody key={traceId} traceId={traceId} detail={current.data} view={view} totals sections={SECTIONS} focus={span ?? ''} tab={tab}
        onView={(v) => replaceHash(addressOf(traceId, { view: v, span, tab }))}
        onStep={(id) => replaceHash(addressOf(traceId, { view, span: id }))}
        onTab={(t) => replaceHash(addressOf(traceId, { view, span, tab: t }))}
        // A run of the graph is a step of the tree: a new entry, so Back returns to the graph.
        onOpenStep={(id) => navigate(addressOf(traceId, { span: id }))} />
    );
  }
  return (
    <div className="traces-page tv-page">
      <PageHeader className="tv-hdr" icon="trace" title={missing ? 'Trace not found' : trace?.name || traceId} crumbs={CRUMBS}
        idChip={missing ? traceId : trace?.name ? trace.trace_id : undefined}
        status={status && <StatusMark value={status.value} ended={status.ended} word title={status.label} />}
        actions={trace && (
          <>
            <IconButton icon="link" label="Copy link" onClick={copyLink} />
            <EvalActions subject="trace" traceIds={[trace.trace_id]} sensitive={trace.sensitive} name={trace.name} />
          </>
        )} />
      {trace && <Meta t={trace} />}
      {body}
    </div>
  );
}
