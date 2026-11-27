// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// TraceView draws one trace: its totals, tabs over its spans and gateway call nodes (the tree, the
// timeline, the steps table and, with two steps or more, the agent graph), and the panel of the
// selected row: a span's own, or the calls screen's for a call node. The tab is ?tab= in the hash;
// switching keeps the selection. ?span=<id> selects the step whose span id, call node id or call id
// is <id> and shows the tree: the graph's runs open the tree that way.
import { useEffect, useMemo, useState } from 'react';
import type { ApiObject, SettingsSpec } from '../../api/types';
import { count, duration, money, tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, useRoute } from '../../shell/route';
import { EmptyState, ErrorState, PageHeader, Pill, Status, Tabs } from '../../ui/kit';
import { CallPanel } from '../calls/CallPanel';
import '../calls/calls.css';
import { EvalActions } from './evalActions';
import { Graph } from './Graph';
import { traceTokens } from './list';
import { SpanPanel } from './SpanPanel';
import { Steps } from './Steps';
import { Timeline } from './Timeline';
import { buildTree, getTrace, type TraceDetail, type TreeItem } from './traces';
import { TreeRow } from './TreeRow';
import './traces.css';

const CRUMBS = [{ label: 'Traces', href: '#/traces' }];
const SETTINGS = '/admin/v1/objects/settings/project';

type Selection = { kind: 'span'; spanId: string } | { kind: 'call'; callId: string } | null;
type Tab = 'tree' | 'timeline' | 'steps' | 'graph';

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

// selectionOf is what pressing a row selects: a call node, and a span merged with one, open the call.
function selectionOf(item: TreeItem): Selection {
  if (item.kind === 'more') return null;
  if (item.kind === 'call') return { kind: 'call', callId: item.node.call_id };
  return item.call ? { kind: 'call', callId: item.call.call_id } : { kind: 'span', spanId: item.span.span_id };
}
const keyOf = (s: Selection) => s && (s.kind === 'call' ? `c:${s.callId}` : `s:${s.spanId}`);

// stepOf is what ?span=<id> selects, as pressing its row would: the span with that id, else the call
// node with that node id or call id; null when none matches. Every fold is open, so a folded step is found.
function stepOf(detail: TraceDetail, id: string): Selection {
  const rows = buildTree(detail, new Set(['', ...detail.spans.map((s) => s.span_id)]));
  const node = (n?: { node_id: string; call_id: string }) => !!n && (n.node_id === id || n.call_id === id);
  const item = rows.find((i) => i.kind === 'span' && i.span.span_id === id)
    ?? rows.find((i) => (i.kind === 'call' ? node(i.node) : i.kind === 'span' && node(i.call)));
  return item ? selectionOf(item) : null;
}

function Meta({ t }: { t: TraceDetail['trace'] }) {
  return (
    <>
      <div className="tv-meta">
        <Status tone={t.status === 'error' ? 'fail' : 'ok'}>{t.status}</Status>
        <span>{duration(t.duration_ms)}</span>
        <span>{count(t.spans)} {t.spans === 1 ? 'span' : 'spans'}</span>
        <span>{money(t.cost_usd)}</span>
        <span>{`${tokens(traceTokens(t))} tokens`}</span>
        {t.user_id && <span>User <a href={href('traces', 'users', t.user_id)}>{t.user_id}</a></span>}
        {t.session_id && <span>Session <a href={href('traces', 'sessions', t.session_id)}>{t.session_id}</a></span>}
        {t.tags?.map((tag) => <Pill key={tag}>{tag}</Pill>)}
      </div>
      {(t.stale || t.truncated) && (
        <p className="tv-notes">
          {t.stale && <span>Summary not built yet; numbers may still change</span>}
          {t.truncated && <span>{`Only the first ${count(t.spans)} spans are kept`}</span>}
        </p>
      )}
    </>
  );
}

// Tree holds the open folds and the selection of one trace, which every tab shares, and draws the tab.
function Tree({ traceId, detail, tab, focus }: { traceId: string; detail: TraceDetail; tab: Tab; focus: string }) {
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const [sel, setSel] = useState<Selection>(() => (focus ? stepOf(detail, focus) : null));
  useEffect(() => {
    const step = focus ? stepOf(detail, focus) : null;
    if (step) setSel(step);
  }, [focus, detail]);
  const openStep = (id: string) => navigate(`${href('traces', 't', traceId)}?span=${encodeURIComponent(id)}`);
  const rows = useMemo(() => buildTree(detail, open), [detail, open]);
  const span = sel?.kind === 'span' ? detail.spans.find((s) => s.span_id === sel.spanId) : undefined;
  // The call panel's trace line reads the project's trace_url, as the calls screen does; a failed
  // read only leaves the external link out.
  const settings = useApi<ApiObject>(sel?.kind === 'call' ? SETTINGS : null);
  const traceUrl = (settings.data?.spec as SettingsSpec | undefined)?.observability?.trace_url;
  const close = () => setSel(null);
  const isSel = (item: TreeItem) => !!sel && keyOf(selectionOf(item)) === keyOf(sel);
  return (
    <div className="tv-body">
      {tab === 'timeline' && <Timeline detail={detail} selected={isSel} onSelect={(item) => setSel(selectionOf(item))} />}
      {tab === 'steps' && <Steps steps={detail.steps} />}
      {tab === 'tree' && <ul className="tv-tree" aria-label="Spans">
        {rows.map((item) => (
          <TreeRow
            key={item.kind === 'more' ? `more:${item.parent}` : item.kind === 'call' ? item.node.node_id : item.span.span_id}
            item={item}
            selected={isSel(item)}
            onSelect={() => setSel(selectionOf(item))}
            onMore={(parent) => setOpen((o) => new Set(o).add(parent))}
          />
        ))}
      </ul>}
      {tab === 'graph' && <Graph traceId={traceId} onOpenStep={openStep} />}
      {/* The graph tab has a panel of its own; the selection waits for the other tabs. */}
      {tab !== 'graph' && span && <SpanPanel key={span.span_id} traceId={traceId} trace={detail.trace} span={span} onClose={close} />}
      {/* The calls screen's styles sit under .calls-page; tv-cp is display: contents. */}
      {tab !== 'graph' && sel?.kind === 'call' && <div className="calls-page tv-cp"><CallPanel key={sel.callId} id={sel.callId} traceUrl={traceUrl} onClose={close} /></div>}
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
  const query = useRoute().query;
  const graph = !!current?.data && current.data.spans.length + current.data.calls.length >= 2;
  const asked = tabOf(query);
  const tab = asked === 'graph' && !graph ? 'tree' : asked;

  let body;
  if (current?.error) {
    body = <ErrorState error={current.error} onRetry={() => setTick((t) => t + 1)} />;
  } else if (!current?.data) {
    body = <div className="tv-wait" aria-busy="true" aria-label="Loading" />;
  } else if (!current.data.spans.length && !current.data.calls.length) {
    body = <EmptyState title="This trace has no spans." />;
  } else {
    body = (
      <>
        <Tabs className="tv-tabs" value={tab} tabs={tabsOf(traceId, graph)} />
        <Tree key={traceId} traceId={traceId} detail={current.data} tab={tab} focus={query.get('span') ?? ''} />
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
