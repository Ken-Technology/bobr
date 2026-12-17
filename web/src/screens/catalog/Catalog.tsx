// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog list: what changed in the last week, then every identity, searched and filtered from
// the hash query, fifty at a time.
import { type ReactNode, useState } from 'react';
import { api, ApiError, type Query } from '../../api/client';
import { tokens } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Status } from '../../ui/kit';
import { CATALOG_TABS, changeText, identityHref, notBuilt, retryable, statusTone, statusWord, subjectText } from './catalog';
import type { CatalogDiff, CatalogModel, CatalogModelList } from './types';

const PATH = '/admin/v1/catalog/models';
const PAGE = 50;
const SHOWN = 6; // lines of the week's changes before "and N more"
const WEEK = 7 * 86400 * 1000;
const FACETS: Facet[] = [
  { key: 'lab', label: 'lab' },
  { key: 'family', label: 'family' },
  { key: 'provider', label: 'provider' },
  { key: 'status', label: 'status' },
];

// StatusText is a catalog status in words with its dot and the status as stored on hover, or "-" with none.
export function StatusText({ status }: { status?: string }) {
  const tone = statusTone(status);
  return tone === 'none' || !status ? <span className="muted">-</span> : <Status tone={tone} title={status}>{statusWord(status)}</Status>;
}

// WeekChanges is the catalog diff of the last seven days. A server without the diff route shows nothing.
function WeekChanges() {
  // Once per mount: a new time on each render would be a new query, and useApi would ask forever.
  const [since] = useState(() => new Date(Date.now() - WEEK).toISOString());
  const diff = useApi<CatalogDiff>('/admin/v1/catalog/diff', { since, limit: 500 });
  if (diff.loading || notBuilt(diff.error)) return null;
  const changes = diff.data?.changes ?? [];
  let body: ReactNode;
  if (diff.error) {
    body = <p className="ct-note ct-err">{diff.error instanceof ApiError ? diff.error.message : 'Something went wrong.'}</p>;
  } else if (!changes.length) {
    body = <p className="ct-note">Nothing changed in the catalog this week.</p>;
  } else {
    body = (
      <>
        <ul className="ct-lines">
          {changes.slice(0, SHOWN).map((c, i) => {
            const { identity } = subjectText(c.subject);
            const text = changeText(c);
            return <li key={i}>{identity ? <a className="ct-link" href={identityHref(identity)}>{text}</a> : text}</li>;
          })}
        </ul>
        {changes.length > SHOWN && <p className="ct-note">and {changes.length - SHOWN} more</p>}
      </>
    );
  }
  return (
    <Card className="ct-week" role="region" aria-label="Changed since last week">
      <CardHeader title="Changed since last week" />
      {body}
    </Card>
  );
}

interface More { key: string; models: CatalogModel[]; next: string; error?: unknown }

export function CatalogList({ query }: { query: URLSearchParams }) {
  const filters = filtersFrom(query, FACETS);
  const q = query.get('q') ?? '';
  const ask: Query = { ...(q ? { q } : {}), ...filters, limit: PAGE };
  const key = JSON.stringify(ask);
  const first = useApi<CatalogModelList>(PATH, ask);
  const [more, setMore] = useState<More | null>(null);
  const [busy, setBusy] = useState(false);

  // The pages Load more added, while the search they belong to is the current one.
  const added = more?.key === key ? more : null;
  const models = [...(first.data?.models ?? []), ...(added?.models ?? [])];
  const next = added ? added.next : (first.data?.next_cursor ?? '');

  // go writes changes to the hash query; an empty value removes a parameter.
  const go = (changes: Record<string, string | undefined>) => {
    const out = new URLSearchParams(query);
    for (const [k, v] of Object.entries(changes)) {
      if (v === undefined || v === '') out.delete(k);
      else out.set(k, v);
    }
    const s = out.toString();
    navigate('#/catalog' + (s ? `?${s}` : ''));
  };
  const onFilter = (f: Filters, free: string) => go({ ...Object.fromEntries(FACETS.map((x) => [x.key, f[x.key]])), q: free.trim() });

  const loadMore = async () => {
    setBusy(true);
    const have = added?.models ?? [];
    try {
      const l = await api.get<CatalogModelList>(PATH, { ...ask, cursor: next });
      setMore({ key, models: [...have, ...(l.models ?? [])], next: l.next_cursor ?? '' });
    } catch (error) {
      setMore({ key, models: have, next, error });
    } finally {
      setBusy(false);
    }
  };

  let body: ReactNode = null;
  if (first.error) {
    const retry = () => {
      setMore(null);
      first.reload();
    };
    body = <ErrorState error={first.error} onRetry={retryable(first.error) ? retry : undefined} />;
  } else if (first.data && !models.length) {
    body = q || Object.keys(filters).length
      ? <EmptyState title="Nothing in the catalog matches." action={<a className="link" href={href('catalog')}>Clear search</a>} />
      : (
        <EmptyState title="The catalog is empty.">
          The catalog fills when bobr checks its sources. Someone with the change role checks them now with Check everything now
          under <a className="link" href={href('upstream')}>Settings &gt; Upstream changes</a>.
        </EmptyState>
      );
  } else if (first.data) {
    body = (
      <Card className="ct-list">
        <div className="ct-tr ct-model th">
          <span>Identity</span>
          <span>Family</span>
          <span>Released</span>
          <span>Status</span>
          <span className="ct-r">Context</span>
        </div>
        {models.map((m) => (
          <div key={m.id} className="ct-tr ct-model">
            <a className="ent mono ct-name" href={identityHref(m.id)}>{m.id}</a>
            <span className="mono muted ct-ell ct-fam">{m.family || '-'}</span>
            <span className="muted ct-rel">{m.release_date || '-'}</span>
            <span className="ct-st"><StatusText status={m.status} /></span>
            <span className="ct-r ct-ctx">{m.context_window ? tokens(m.context_window) : '-'}</span>
          </div>
        ))}
        {next && (
          <div className="ct-more">
            <Button size="sm" variant="ghost" disabled={busy} onClick={() => void loadMore()}>Load more</Button>
            {added?.error !== undefined && <span className="ct-err">Could not load more models.</span>}
          </div>
        )}
      </Card>
    );
  }

  return (
    <>
      <SectionHeader tab="catalog" />
      <SubTabs label="Catalog" value="catalog" tabs={CATALOG_TABS} />
      <div className="scroll">
        <div className="content">
          <WeekChanges />
          <div className="ct-filter">
            <FilterBar facets={FACETS} value={filters} free={q} onChange={onFilter} placeholder="Search the catalog" />
          </div>
          {body}
        </div>
      </div>
    </>
  );
}
