// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts: the Prompts part of Operations > Prompts, every prompt by name, with its folder, its labels,
// newest version, last change, the operations that bind it and its calls in the last 7 days. The search
// takes label:, type: and tag: filters and free text. A row's calls come from its prompt's stats route,
// asked for once the row comes into view. A person who may change prompts ticks rows to move a label,
// rename or delete them together.
import { useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, filtersFrom } from '../../ui/filter';
import { Card, EmptyState, ErrorState, Icon } from '../../ui/kit';
import { bindingText, LabelPills } from './Detail';
import { promptActions } from './PromptsBulk';
import type { PromptStats, PromptSummary, Summaries } from './shared/types';
import { PROMPT_TABS } from './tabs';

// folderOf is the path before a prompt's last segment: "support/billing" for support/billing/refund.
const folderOf = (name: string) => name.split('/').slice(0, -1).join('/');
const nameOf = (p: PromptSummary) => p.name;

// callsOf sums a prompt's calls over its versions in the stats' default window, the last 7 days;
// null when the request fails.
async function callsOf(name: string): Promise<number | null> {
  try {
    const s = await api.get<PromptStats>(`/admin/v1/prompts/${encodeURIComponent(name)}/stats`);
    return s.versions.reduce((n, v) => n + v.calls, 0);
  } catch {
    return null;
  }
}

const AT_ONCE = 6;

// useCalls fetches the calls of each prompt in names once, at most AT_ONCE requests at a time.
function useCalls(names: string[]): Record<string, number | null> {
  const [calls, setCalls] = useState<Record<string, number | null>>({});
  const pool = useRef({ queue: [] as string[], running: 0, asked: new Set<string>() });
  const key = names.join('\n');
  useEffect(() => {
    const s = pool.current;
    s.queue = names.filter((n) => !s.asked.has(n));
    const pump = () => {
      while (s.running < AT_ONCE && s.queue.length) {
        const n = s.queue.shift()!;
        s.asked.add(n);
        s.running++;
        void callsOf(n).then((v) => {
          s.running--;
          setCalls((c) => ({ ...c, [n]: v }));
          pump();
        });
      }
    };
    pump();
    return () => {
      s.queue = [];
    };
    // key holds names.
  }, [key]);
  return calls;
}

// NEAR is how far past the scrolled view a row counts as seen, so its calls are there when it
// scrolls in.
const NEAR = '400px 0px';

// useSeen is the prompts whose rows have come into view in scroller (or within NEAR of it), so the
// list asks only for their stats: one request per prompt is fine for tens of prompts, slow for
// hundreds. With no IntersectionObserver it is undefined: every row counts as seen. rows changes
// whenever the rows shown do.
function useSeen(scroller: HTMLElement | null, rows: string): ReadonlySet<string> | undefined {
  const watching = typeof IntersectionObserver !== 'undefined';
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    if (!scroller || !watching) return;
    const io = new IntersectionObserver((entries) => {
      const names = entries.filter((e) => e.isIntersecting).map((e) => (e.target as HTMLElement).dataset.prompt!);
      setSeen((was) => (names.every((n) => was.has(n)) ? was : new Set([...was, ...names])));
    }, { root: scroller, rootMargin: NEAR });
    scroller.querySelectorAll<HTMLElement>('[data-prompt]').forEach((row) => io.observe(row));
    return () => io.disconnect();
  }, [scroller, rows, watching]);
  return watching ? seen : undefined;
}

export function List({ query }: { query: URLSearchParams }) {
  // Every label seen so far, which the search offers after "label:".
  const [labels, setLabels] = useState<string[]>([]);
  const facets: Facet[] = [
    { key: 'label', label: 'label', values: labels },
    { key: 'type', label: 'type', values: ['text', 'chat'] },
    { key: 'tag', label: 'tag' },
  ];
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  // The route filters by label, tag and text; the type is filtered here.
  const list = useApi<Summaries>('/admin/v1/prompts', { label: filters.label, tag: filters.tag, q: q || undefined });
  // While a new search loads, the list shows the last answer.
  const kept = useRef<Summaries | undefined>(undefined);
  const data = list.data ?? kept.current;

  useEffect(() => {
    if (!list.data) return;
    kept.current = list.data;
    const seen = list.data.prompts.flatMap((p) => Object.keys(p.labels));
    setLabels((was) => {
      const all = [...new Set([...was, ...seen])].sort();
      return all.length === was.length ? was : all;
    });
  }, [list.data]);

  const shown = (data?.prompts ?? []).filter((p) => !filters.type || p.type === filters.type);
  const rows = [...shown].sort((a, b) => a.name.localeCompare(b.name));
  const names = rows.map((p) => p.name);
  const [scroller, setScroller] = useState<HTMLDivElement | null>(null);
  const seen = useSeen(scroller, names.join('\n'));
  const calls = useCalls(seen ? names.filter((n) => seen.has(n)) : names);
  const may = can(useSession(), editRole('prompt'));
  const newPrompt = may && findScreen('prompt-edit') ? <a className="btn pri sm" href={href('prompt-edit')}>New prompt</a> : null;
  // The search is the selection's scope: a new search starts from nothing.
  const sel = useSelection(query.toString(), names);
  const picked = rows.filter((p) => sel.selected.has(p.name));
  const bulk = useBulk({ noun: 'prompts', actions: promptActions({ labels }), picked, onClear: sel.clear, reload: list.reload });
  const columns: Column<PromptSummary>[] = [
    {
      key: 'name', header: 'Name', cell: (p) => (
        <span className="pr-cell-name" data-prompt={p.name}>
          <Icon name="prompt" size={14} className="faint" />
          <a className="ent mono pr-name" href={href('prompts', p.name)} title={p.name}>{p.name.split('/').at(-1)}</a>
        </span>
      ),
    },
    { key: 'folder', header: 'Folder', mono: true, cell: (p) => folderOf(p.name) },
    { key: 'labels', header: 'Labels', cell: (p) => <span className="pr-badges"><LabelPills labels={p.labels ?? {}} /></span> },
    { key: 'newest', header: 'Newest', mono: true, cell: (p) => `v${p.newest_version}` },
    {
      key: 'changed', header: 'Last change', hidePhone: true, cell: (p) => (
        <span className="pr-ell">{ago(p.updated_at)} <span className="muted">by {p.updated_by}</span></span>
      ),
    },
    {
      key: 'bound', header: 'Used by', hidePhone: true, cell: (p) => {
        const bound = [...new Set(p.bindings.map(bindingText))];
        return bound.length ? <span className="pr-ell mono" title={bound.join(', ')}>{bound.join(', ')}</span> : '';
      },
    },
    {
      key: 'calls', header: 'Calls, 7 days', align: 'right', phoneAside: true, cell: (p) => {
        const c = calls[p.name];
        return <span className="pr-num" title={`Calls of ${p.name} in the last 7 days`}>{c === undefined ? '' : c === null ? '-' : count(c)}</span>;
      },
    },
  ];
  const searching = Object.keys(filters).length > 0 || q !== '';

  let body;
  if (list.error) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (!data) body = null;
  else if (!data.prompts.length && !searching) {
    body = (
      <EmptyState title="No prompts yet." action={newPrompt}>
        A prompt is a versioned template an operation's calls start from. {may ? 'Write one with New prompt.' : 'A person with the change role writes one with New prompt.'}
      </EmptyState>
    );
  } else {
    body = (
      <div className="scroll" ref={setScroller}>
        <div className="content pr-stack">
          {may && bulk.banner}
          <FilterBar
            facets={facets}
            value={filters}
            free={q}
            placeholder="Search prompts"
            onChange={(f, free) => navigate(filterHref('prompts', { ...f, q: free }))}
          />
          {shown.length === 0 ? (
            <EmptyState title="No prompts match this search." action={<a className="link" href={href('prompts')}>Clear the search</a>} />
          ) : (
            <Card className="pr-list">
              {may && bulk.bar}
              <DataTable rows={rows} columns={columns} rowKey={nameOf} label="Prompts"
                {...(may ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
            </Card>
          )}
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader tab="prompts" actions={newPrompt} />
      <SubTabs label="Prompts" value="prompts" tabs={PROMPT_TABS} />
      {body}
      {bulk.drawer}
    </>
  );
}
