// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list: every dataset of the project with its counts of live cases by side. Counts are
// aggregates, so every reader sees them; case text is never shown here.
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Card, EmptyState, ErrorState } from '../../ui/kit';

type Dataset = components['schemas']['Dataset'];
type DatasetList = components['schemas']['DatasetList'];

const casesText = (n: number) => (n === 1 ? '1 case' : `${count(n)} cases`);

export function Datasets() {
  const { data, error, loading, reload } = useApi<DatasetList>('/admin/v1/eval/datasets');
  let body;
  if (error) body = <ErrorState error={error} onRetry={reload} />;
  else if (loading) body = null;
  else if (!data?.datasets.length) {
    body = <EmptyState title="No datasets yet">Create one with bobr dataset create &lt;name&gt; --op &lt;operation&gt;.</EmptyState>;
  } else {
    body = (
      <Card className="ds-list">
        <div className="ds-tr th">
          <span>Dataset</span>
          <span>Kind</span>
          <span>Operation</span>
          <span className="ds-r">Cases</span>
          <span className="ds-r">Dev</span>
          <span className="ds-r">Held out</span>
        </div>
        {data.datasets.map((d: Dataset) => (
          <div key={d.name} className="ds-tr">
            <span className="ds-first">
              <span className="mono ds-name"><a href={href('datasets', d.name)}>{d.name}</a></span>
              <span className="ds-sub muted">{`${count(d.dev)} dev · ${count(d.holdout)} held out`}</span>
            </span>
            <span className="muted">{d.kind}</span>
            <span className="mono ds-ell">{d.operation || (d.rubric ? <span className="muted">Rubric {d.rubric}</span> : <span className="muted">-</span>)}</span>
            <span className="ds-r">{casesText(d.cases)}</span>
            <span className="ds-r muted">{count(d.dev)} dev</span>
            <span className="ds-r muted">{count(d.holdout)} held out</span>
          </div>
        ))}
      </Card>
    );
  }
  return (
    <>
      <SectionHeader tab="datasets" />
      <div className="scroll">
        <div className="content">{body}</div>
      </div>
    </>
  );
}
