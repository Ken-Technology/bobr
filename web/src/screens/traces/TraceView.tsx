// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceView is one trace's page, #/traces/t/<trace_id>: the header that names the trace, a line of its totals
// (with what to know about the trace as chips at its end: its summary is not built yet, it was cut, it is
// sensitive; each says its sentence on hover, on focus and on a press), and under them the split the trace also
// has beside its list (TraceBody): its steps at the left, as a tree, a timeline, the step totals or the agent
// graph, and the picked step at the right. The address holds what is on screen, so a link opens the same step:
// view= is the view (the tree has none), span= the step (a span id, a call node id or a call id) and tab= that
// step's tab (Input has none). Each of them replaces the address, so
// Back leaves the trace; a run opened from the graph adds an entry, so Back returns to the graph.
// Before the split the view was tab= (timeline, steps, graph) and a span= always opened the tree: such an
// address still opens what it did.
// A trace the server does not have (404) is a page of its own: "Trace not found" as its name, the id as the
// chip that copies it, and the kit's empty state with why in the app's words and the way back to the list. Asking again would answer the
// same, so it has no "Try again"; any other error says what the server said and has one.
import { useEffect, useMemo, useState } from 'react';
import { ApiError } from '../../api/client';
import { href, navigate, replaceHash, useRoute } from '../../shell/route';
import { Chip, DurationChip, TokensChip } from '../../ui/Chip';
import { Button, EmptyState, ErrorState, IconButton, PageHeader } from '../../ui/kit';
import { countText } from '../../ui/listTools';
import { StatusMark } from '../../ui/StatusIcon';
import { CostCell } from '../calls/CallCost';
import { STEP_TABS, type StepTab, stepTabOf } from '../calls/CallParts';
import { EvalActions, EvalReason } from './evalActions';
import { at, traceTokens } from './list';
import { SessionLink, UserLink } from './scopeLinks';
import { copyLink, NO_STEPS, TraceBody, TraceFlag, type TraceLayout, TraceNotes, traceStatus } from './TraceBody';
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

// What a tag's chip says when asked: the word is the app's own, and says nothing by itself.
const TAG = 'A tag the app sent with this trace.';

// Meta is the trace's totals as chips, then when it started, its user and its session as the records' chips, and its
// tags; and at the end of the line what to know about the trace, each a chip that says its sentence when asked: what
// to know before trusting the numbers (TraceNotes), and that the trace is sensitive, which is why its header offers
// no dataset and no labels. The line is the only one between the header and the steps.
function Meta({ t }: { t: TraceDetail['trace'] }) {
  return (
    <div className="tv-meta" role="group" aria-label="Trace totals">
      <DurationChip ms={t.duration_ms} slowMs={SLOW_MS} />
      <TokensChip n={traceTokens(t)} />
      <CostCell usd={t.cost_usd} />
      <Chip icon="stack">{countText(t.spans, t.spans, 'steps')}</Chip>
      <time className="tv-meta-at" dateTime={t.started_at} title="Started">{at(t.started_at)}</time>
      {t.user_id && <UserLink id={t.user_id} variant="tag" />}
      {t.session_id && <SessionLink id={t.session_id} variant="tag" />}
      {t.tags?.map((tag) => <TraceFlag key={tag} tag label={tag} help={TAG} />)}
      <TraceNotes t={t} />
      <EvalReason subject="trace" sensitive={t.sensitive} />
    </div>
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
      <EmptyState gone icon="trace" title="This trace is not stored" action={<Button variant="primary" href={href('traces')}>Back to Traces</Button>}>
        It is older than the kept period, or the id is wrong.
      </EmptyState>
    );
  } else if (current?.error) {
    body = <ErrorState error={current.error} onRetry={again} />;
  } else if (!current?.data) {
    body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!steps) {
    body = (
      <EmptyState icon="trace" title={NO_STEPS.title} action={<Button size="sm" icon="sync" onClick={again}>Check again</Button>}>
        {NO_STEPS.body}
      </EmptyState>
    );
  } else {
    body = (
      <TraceBody key={traceId} traceId={traceId} detail={current.data} view={view} totals sections={SECTIONS} focus={span ?? ''} tab={tab}
        onView={(v) => replaceHash(addressOf(traceId, { view: v, span, tab }))}
        onStep={(id) => replaceHash(addressOf(traceId, { view, span: id, tab }))}
        onTab={(t) => replaceHash(addressOf(traceId, { view, span, tab: t }))}
        // A run of the graph is a step of the tree: a new entry, so Back returns to the graph.
        onOpenStep={(id) => navigate(addressOf(traceId, { span: id, tab }))} />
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
