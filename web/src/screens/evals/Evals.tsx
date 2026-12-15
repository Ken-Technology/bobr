// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Runs tab at #/evals: the recent runs of every kind. The suites have a tab of their own (#/suites,
// Suites.tsx). It reads and writes nothing else: runs start, stop and gate from the CLI and MCP.
import { ago } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
import { type EvalRun, fmtScore, headline, importOf, type RunList, runStatus } from './evals';
import { RunState, runHref } from './RunState';

function RecentRun({ run }: { run: EvalRun }) {
  const imp = importOf(run);
  const c = headline(run);
  return (
    <div className="ev-rr">
      <a className="mono ev-rid" href={runHref(run.id)}>{run.id}</a>
      <span className="ev-rk">
        {imp ? <>imported {imp.format && <span className="muted">{imp.format}</span>}</> : run.kind}
      </span>
      <span className="mono ev-ell ev-rs">{imp ? imp.source : run.suite}</span>
      <span className="ev-rst" title={runStatus(run).text}><RunState run={run} /></span>
      <span className="ev-rsc">{c ? <><b>{fmtScore(c.score)}</b> <span className="muted ev-ell">{c.candidate}</span></> : <span className="muted">-</span>}</span>
      <span className="muted ev-ra">{ago(run.created_at)}</span>
    </div>
  );
}

function RecentRuns({ runs, error, onRetry }: { runs?: EvalRun[]; error?: unknown; onRetry(): void }) {
  return (
    <Card className="ev-card ev-recent">
      <CardHeader title="Recent runs" />
      {error ? (
        <ErrorState error={error} onRetry={onRetry} />
      ) : runs && !runs.length ? (
        <p className="ev-none muted">No runs yet.</p>
      ) : (
        runs && (
          <>
            <div className="ev-rr th">
              <span>Run</span><span>Kind</span><span>Suite</span><span>State</span><span>Score</span><span className="ev-ra">When</span>
            </div>
            {runs.map((r) => <RecentRun key={r.id} run={r} />)}
          </>
        )
      )}
    </Card>
  );
}

export function Evals() {
  const recent = useApi<RunList>('/admin/v1/eval/runs', { limit: 20 });

  let body;
  if (recent.data && !recent.data.runs.length) {
    body = (
      <EmptyState title="No runs yet">
        <p>Run a suite from the CLI:</p>
        <div className="ev-cmd"><code>bobr eval run --suite &lt;name&gt; --candidate variant:default</code></div>
      </EmptyState>
    );
  } else if (recent.loading && !recent.data) {
    body = null;
  } else {
    body = <RecentRuns runs={recent.data?.runs} error={recent.error} onRetry={recent.reload} />;
  }

  return (
    <div className="ev-page">
      <SectionHeader tab="evals" actions={<a className="btn out sm" href={href('drift')}>Verdict drift</a>} />
      <div className="scroll">
        <div className="content ev-content">{body}</div>
      </div>
    </div>
  );
}
