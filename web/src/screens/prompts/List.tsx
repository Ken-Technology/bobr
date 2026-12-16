// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts: the Prompts part of Operations > Prompts, every prompt in folders by name, with its labels, newest version, last change, the
// operations that bind it and its calls in the last 7 days. The search takes label:, type: and
// tag: filters and free text. A row's calls come from its prompt's stats route, asked for once the
// row comes into view.
import { type CSSProperties, useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, filtersFrom } from '../../ui/filter';
import { Card, EmptyState, ErrorState, Icon } from '../../ui/kit';
import { bindingText, LabelPills } from './Detail';
import type { PromptStats, PromptSummary, Summaries } from './shared/types';
import { PROMPT_TABS } from './tabs';

interface Folder { name: string; path: string; folders: Folder[]; prompts: PromptSummary[] }

// tree groups prompts by every segment of their names but the last: folders first, by name, then prompts.
function tree(prompts: PromptSummary[]): Folder {
  const root: Folder = { name: '', path: '', folders: [], prompts: [] };
  for (const p of prompts) {
    let f = root;
    for (const seg of p.name.split('/').slice(0, -1)) {
      let next = f.folders.find((x) => x.name === seg);
      if (!next) f.folders.push((next = { name: seg, path: f.path + seg + '/', folders: [], prompts: [] }));
      f = next;
    }
    f.prompts.push(p);
  }
  const sort = (f: Folder) => {
    f.folders.sort((a, b) => a.name.localeCompare(b.name)).forEach(sort);
    f.prompts.sort((a, b) => a.name.localeCompare(b.name));
  };
  sort(root);
  return root;
}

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

// visibleNames are the prompts in open folders.
function visibleNames(f: Folder, closed: Set<string>): string[] {
  if (f.path && closed.has(f.path)) return [];
  return [...f.folders.flatMap((x) => visibleNames(x, closed)), ...f.prompts.map((p) => p.name)];
}

function Row({ p, depth, calls }: { p: PromptSummary; depth: number; calls: number | null | undefined }) {
  const bound = [...new Set(p.bindings.map(bindingText))];
  return (
    <div className="pr-tr pr-row" data-prompt={p.name} style={{ '--d': depth } as CSSProperties}>
      <span className="pr-cell-name">
        <Icon name="prompt" size={14} className="faint" />
        <a className="pr-name mono" href={href('prompts', p.name)} title={p.name}>{p.name.split('/').at(-1)}</a>
      </span>
      <span className="pr-badges"><LabelPills labels={p.labels} /></span>
      <span className="mono">v{p.newest_version}</span>
      <span className="pr-ell">
        {ago(p.updated_at)} <span className="muted">by {p.updated_by}</span>
      </span>
      <span className="pr-ell mono" title={bound.join(', ')}>{bound.length ? bound.join(', ') : <span className="faint">-</span>}</span>
      <span className="pr-num" title={`Calls of ${p.name} in the last 7 days`}>
        {calls === undefined ? '' : calls === null ? '-' : count(calls)}
      </span>
    </div>
  );
}

function FolderRows({ f, depth, closed, toggle, calls }: {
  f: Folder;
  depth: number;
  closed: Set<string>;
  toggle(path: string): void;
  calls: Record<string, number | null>;
}) {
  return (
    <>
      {f.folders.map((x) => {
        const open = !closed.has(x.path);
        return (
          <div key={x.path} role="group" aria-label={`Folder ${x.path.slice(0, -1)}`}>
            <button
              type="button"
              className="pr-tr pr-folder"
              style={{ '--d': depth } as CSSProperties}
              aria-expanded={open}
              onClick={() => toggle(x.path)}
            >
              <Icon name={open ? 'chev' : 'chevr'} size={12} />
              <span className="mono">{x.name}</span>
            </button>
            {open && <FolderRows f={x} depth={depth + 1} closed={closed} toggle={toggle} calls={calls} />}
          </div>
        );
      })}
      {f.prompts.map((p) => <Row key={p.name} p={p} depth={depth} calls={calls[p.name]} />)}
    </>
  );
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
  const [closed, setClosed] = useState<Set<string>>(new Set());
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
  const root = tree(shown);
  const visible = visibleNames(root, closed);
  const [scroller, setScroller] = useState<HTMLDivElement | null>(null);
  const seen = useSeen(scroller, visible.join('\n'));
  const calls = useCalls(seen ? visible.filter((n) => seen.has(n)) : visible);
  const toggle = (path: string) =>
    setClosed((c) => {
      const next = new Set(c);
      if (!next.delete(path)) next.add(path);
      return next;
    });
  const searching = Object.keys(filters).length > 0 || q !== '';

  let body;
  if (list.error) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (!data) body = null;
  else if (!data.prompts.length && !searching) {
    body = (
      <EmptyState title="No prompts yet.">
        Write one with <code className="mono">bobr prompt set</code>, or push a folder with <code className="mono">bobr prompt push</code>.
      </EmptyState>
    );
  } else {
    body = (
      <div className="scroll" ref={setScroller}>
        <div className="content pr-stack">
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
              <div className="pr-tr pr-row th">
                <span>Name</span>
                <span>Labels</span>
                <span>Newest</span>
                <span>Last change</span>
                <span>Bound by</span>
                <span className="pr-num">Calls, 7 days</span>
              </div>
              <FolderRows f={root} depth={0} closed={closed} toggle={toggle} calls={calls} />
            </Card>
          )}
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader tab="prompts" />
      <SubTabs label="Prompts" value="prompts" tabs={PROMPT_TABS} />
      {body}
    </>
  );
}
