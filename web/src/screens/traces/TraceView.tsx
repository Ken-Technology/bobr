// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceView is one trace's page: its totals, and tabs over its spans and gateway call nodes (the tree,
// the timeline, the steps table and, with two steps or more, the agent graph), drawn by TraceBody, which
// also opens the panel of the picked row. The tab is ?tab= in the hash; switching keeps the pick.
// ?span=<id> picks the step whose span id, call node id or call id is <id> and shows the tree: the
// graph's runs open the tree that way.
import { useEffect, useState } from 'react';
import { count, duration, money, tokens } from '../../lib/format';
import { href, navigate, useRoute } from '../../shell/route';
import { EmptyState, ErrorState, PageHeader, Pill, Tabs } from '../../ui/kit';
import { StatusMark } from '../../ui/StatusIcon';
import { EvalActions } from './evalActions';
import { traceTokens } from './list';
import { TraceBody, type TraceLayout } from './TraceBody';
import { getTrace, type TraceDetail } from './traces';
import './traces.css';

const CRUMBS = [{ label: 'Traces', href: '#/traces' }];

type Tab = TraceLayout;

const tabOf = (q: URLSearchParams): Tab => (['timeline', 'steps', 'graph'] as const).find((t) => t === q.get('tab')) ?? 'tree';
const tabsOf = (id: string, graph: boolean) => {
  const base = href('traces', 't', id);
  return [
    { value: 'tree' as const, label: 'Tree', href: base },
    { value: 'timeline' as const, label: 'Timeline', href: `${base}?tab=timeline` },
    { value: 'steps' as const, label: 'Steps', href: `${base}?tab=steps` },
    ...(graph ? [{ value: 'graph' as const, label: 'Graph', href: `${base}?tab=graph` }] : []),
  ];
};

function Meta({ t }: { t: TraceDetail['trace'] }) {
  return (
    <>
      <div className="tv-meta">
        <StatusMark value={t.status} ended word />
        <span>{duration(t.duration_ms)}</span>
        <span>{count(t.spans)} {t.spans === 1 ? 'step' : 'steps'}</span>
        <span>{money(t.cost_usd)}</span>
        <span>{`${tokens(traceTokens(t))} tokens`}</span>
        {t.user_id && <span>User <a className="ent" href={href('traces', 'users', t.user_id)}>{t.user_id}</a></span>}
        {t.session_id && <span>Session <a className="ent" href={href('traces', 'sessions', t.session_id)}>{t.session_id}</a></span>}
        {t.tags?.map((tag) => <Pill key={tag}>{tag}</Pill>)}
      </div>
      {(t.stale || t.truncated) && (
        <p className="tv-notes">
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
  const query = useRoute().query;
  const graph = !!current?.data && current.data.spans.length + current.data.calls.length >= 2;
  // ?span= shows the Tree, whatever tab= says.
  const asked = query.get('span') ? 'tree' : tabOf(query);
  const tab = asked === 'graph' && !graph ? 'tree' : asked;

  let body;
  if (current?.error) {
    body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  } else if (!current?.data) {
    body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!current.data.spans.length && !current.data.calls.length) {
    body = <EmptyState title="This trace has no steps." />;
  } else {
    body = (
      <>
        <Tabs className="tv-tabs" value={tab} tabs={tabsOf(traceId, graph)} />
        <TraceBody key={traceId} traceId={traceId} detail={current.data} view={tab} focus={query.get('span') ?? ''} mode="page"
          onOpenStep={(id) => navigate(`${href('traces', 't', traceId)}?span=${encodeURIComponent(id)}`)} />
      </>
    );
  }
  return (
    <div className="traces-page">
      <PageHeader icon="hist" title={trace?.name || traceId} crumbs={CRUMBS} actions={trace && (
        <EvalActions subject="trace" traceIds={[trace.trace_id]} sensitive={trace.sensitive} name={trace.name} />
      )} />
      {trace && <Meta t={trace} />}
      {body}
    </div>
  );
}
