// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings > Export: what the project's registry holds, kind by kind, and the header's button that saves it as
// the YAML file bobr export writes and bobr apply reads. Both read GET /admin/v1/export: the counts as
// JSON, the file as YAML.
import { type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import type { ExportDocument, ObjectKind } from '../../api/types';
import { downloadText } from '../../lib/download';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon } from '../../ui/kit';

// KIND_WORDS names each kind in a person's words, plural, in the order the server writes kinds
// (core.AllKinds). A new kind fails the typecheck until it has its words here.
export const KIND_WORDS: Record<ObjectKind, string> = {
  settings: 'Project settings',
  vendor: 'Vendors',
  model: 'Models',
  family: 'Followed families',
  prompt: 'Prompts',
  prompt_labels: 'Prompt labels',
  group: 'Groups',
  operation: 'Operations',
  override: 'Overrides',
  experiment: 'Experiments',
  rubric: 'Rubrics',
  judge: 'Judges',
  suite: 'Eval suites',
  budget: 'Budgets',
  alert: 'Alerts',
  rate_limit: 'Rate limits',
  catalog_source: 'Catalog sources',
};

// kindCounts counts the documents of each kind, the kinds in the order they first come: the server's.
export function kindCounts(docs: ExportDocument[]): [ObjectKind, number][] {
  const out = new Map<ObjectKind, number>();
  for (const d of docs) out.set(d.kind, (out.get(d.kind) ?? 0) + 1);
  return [...out];
}

// ExportPage is #/export. extra is cards under the Registry card.
export function ExportPage({ extra }: { extra?: ReactNode }) {
  const project = useSession().principal?.project ?? 'project';
  const docs = useApi<ExportDocument[]>('/admin/v1/export');
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();

  const download = () => {
    setBusy(true);
    setFailed(undefined);
    api.getText('/admin/v1/export', 'application/yaml')
      .then(
        (text) => downloadText(`${project}-registry.yaml`, text, 'application/yaml'),
        (e: unknown) => setFailed(e instanceof Error ? e.message : String(e)),
      )
      .finally(() => setBusy(false));
  };

  let body: ReactNode = null;
  if (docs.error) body = <ErrorState error={docs.error} onRetry={docs.reload} />;
  else if (docs.loading || !docs.data) body = null;
  else if (!docs.data.length) {
    body = (
      <EmptyState icon="layers" title="No objects yet" action={<Button variant="primary" href={href('operations')}>Open Operations</Button>}>
        The file holds every vendor, model, operation and budget once the project has one.
      </EmptyState>
    );
  }
  else {
    body = (
      <>
        {/* What the file holds, as a grid of labelled numbers across the card: a kind in words over its count. */}
        <dl className="ex-kinds" aria-label="What the file holds">
          {kindCounts(docs.data).map(([kind, n]) => (
            <div key={kind} className="ex-kind">
              <dt>{KIND_WORDS[kind] ?? kind}</dt>
              <dd>{count(n)}</dd>
            </div>
          ))}
        </dl>
        {failed && <p className="note fail ex-failed" role="alert"><Icon name="x-circle" size={14} /><span><b>Could not download the registry:</b> {failed}</span></p>}
        <p className="ex-foot">API keys and secret values are never in it, and neither are calls, traces, datasets or eval results.</p>
      </>
    );
  }

  return (
    <div className="ex">
      <SectionHeader
        tab="export"
        actions={docs.data?.length ? <Button variant="primary" disabled={busy} onClick={download}>{busy ? 'Downloading...' : 'Download registry'}</Button> : undefined}
      />
      <div className="scroll">
        <div className="content ex-stack">
          <Card>
            <CardHeader title="Registry" />
            <div className="ex-body">
              <p className="ex-lead">
                Every object of this project as one YAML file: the file <code className="mono">bobr export</code> writes
                and <code className="mono">bobr apply</code> reads. Keep it in git, or apply it to another project.
              </p>
              {body}
            </div>
          </Card>
          {extra}
        </div>
      </div>
    </div>
  );
}
