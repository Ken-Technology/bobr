// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Every operation, in one card per group, with a filter kept in the hash query.
import { useState } from 'react';
import type { OperationSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, IconButton, Pill } from '../../ui/kit';
import { byName, editRole, modelsRun, type OpView, opView, type Registry } from './registry';
import { FROM_LABEL } from './Settings';
import { type EditTarget, SpecEditor } from './SpecEditor';

export const TYPES: OperationSpec['type'][] = ['chat', 'embedding', 'rerank', 'transcription', 'speech', 'image', 'video', 'ocr', 'evaluation', 'external', 'realtime'];

const sorted = (names: Iterable<string>) => [...new Set(names)].filter(Boolean).sort();
const byNameOrder = (a: OpView, b: OpView) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

function matches(v: OpView, f: Filters, q: string): boolean {
  if (f.group && v.spec.group !== f.group) return false;
  if (f.type && v.spec.type !== f.type) return false;
  if (f.model && !modelsRun(v).has(f.model)) return false;
  return !q || v.name.toLowerCase().includes(q.toLowerCase());
}

export function Sensitive() {
  return (
    <span className="rg-lock" role="img" aria-label="Sensitive: never stored" title="Sensitive: never stored">
      <Icon name="lock" size={14} />
    </span>
  );
}

// Head labels the columns of a group's rows. A phone shows no head: the type and thinking level go on a
// line under the name.
function Head() {
  return (
    <div className="rg-tr rg-op th">
      <span>Operation</span>
      <span className="rg-type">Type</span>
      <span>Model</span>
      <span className="rg-think">Thinking</span>
      <span />
    </div>
  );
}

function Row({ v }: { v: OpView }) {
  const model = v.settings.model;
  const thinking = v.settings.thinking;
  return (
    <div className="rg-tr rg-op">
      <a className="mono rg-name" href={href('operations', v.name)}>{v.name}</a>
      <span className="muted rg-type">{v.spec.type}</span>
      <span className="rg-ell">
        {model ? (
          <>
            <span className="mono">{String(model.value)}</span>
            {model.source !== 'operation' && <span className="muted rg-src">{FROM_LABEL[model.source]}</span>}
          </>
        ) : (
          <span className="faint">No model</span>
        )}
      </span>
      <span className={thinking && thinking.source !== 'operation' ? 'rg-think muted' : 'rg-think'} title={thinking && thinking.source !== 'operation' ? FROM_LABEL[thinking.source] : undefined}>
        {thinking ? String(thinking.value) : ''}
      </span>
      <span className="rg-flags">
        {(v.spec.variants?.length ?? 0) > 1 && <Pill tone="violet" title="Runs an A/B test">A/B</Pill>}
        {v.spec.sensitive && <Sensitive />}
      </span>
      <span className="muted rg-sub">{thinking ? `${v.spec.type} · thinking ${String(thinking.value)}` : v.spec.type}</span>
    </div>
  );
}

export function OperationList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const [edit, setEdit] = useState<EditTarget | null>(null);
  const views = r.operations.map((o) => opView(r, o));
  const groups = sorted([...r.groups.map((g) => g.name), ...views.map((v) => v.spec.group)]);
  const facets: Facet[] = [
    { key: 'group', label: 'group', values: groups },
    { key: 'type', label: 'type', values: TYPES },
    { key: 'model', label: 'model', values: sorted([...r.models.map((m) => m.name), ...views.flatMap((v) => [...modelsRun(v)])]) },
  ];
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  const filtering = Object.keys(filters).length > 0 || q !== '';
  const shown = views.filter((v) => matches(v, filters, q)).sort(byNameOrder);
  const cards = groups
    .map((g) => ({ name: g, object: byName(r.groups, g), ops: shown.filter((v) => v.spec.group === g) }))
    .filter((c) => c.ops.length > 0 || !filtering);

  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!views.length && !groups.length) {
    body = <EmptyState title="No operations yet.">The gateway registers an operation on its first call.</EmptyState>;
  } else {
    body = (
      <div className="scroll">
        <div className="content rg-stack">
          <FilterBar
            facets={facets}
            value={filters}
            free={q}
            placeholder="Filter operations"
            onChange={(f, free) => navigate(filterHref('operations', { ...f, q: free }))}
          />
          {cards.length === 0 ? (
            <EmptyState title="No operations match." action={<a className="link" href={href('operations')}>Clear the filter</a>} />
          ) : (
            cards.map((c) => (
              <Card key={c.name} className="rg-list">
                <CardHeader title={<span className="mono">{c.name}</span>}>
                  {!c.object && <span className="faint rg-hint">No group object</span>}
                  {can(session, editRole('group')) && (
                    <IconButton
                      icon="settings"
                      label="Edit group"
                      onClick={() => setEdit(c.object ? { kind: 'group', object: c.object } : { kind: 'group', name: c.name })}
                    />
                  )}
                </CardHeader>
                {c.ops.length
                  ? <><Head />{c.ops.map((v) => <Row key={v.name} v={v} />)}</>
                  : <p className="rg-note">No operations in this group yet.</p>}
              </Card>
            ))
          )}
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="operations"
        actions={can(session, editRole('operation')) && (
          <Button size="sm" onClick={() => setEdit({ kind: 'operation' })}>New operation</Button>
        )}
      />
      {body}
      {edit && <SpecEditor {...edit} onClose={() => setEdit(null)} onSaved={r.reload} />}
    </>
  );
}
