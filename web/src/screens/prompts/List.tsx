// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts: the Prompts part of Operations > Prompts, every prompt by name, with its folder, its labels,
// newest version, last change, what binds it and its calls in the last 7 days. It is built like the trace list:
// the section header, one toolbar (the All prompts / Variables switch, the search, the filters as chips, the
// columns menu and the row height), then the table in the box it scrolls in, with the count at its foot.
// One request answers every prompt, so the filter is the browser's (ui/listTools.tsx): Label, Type and Tag are
// chips, the plain words look in the name and the description, and the address holds them as it always has.
// A row's calls come from its prompt's stats route, asked for once the row comes into view. A person who may
// change prompts ticks rows to move a label, rename or delete them together, from the bar under the list.
import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { bindingText, LabelPills } from './Detail';
import { PromptParts } from './PromptParts';
import { promptActions } from './PromptsBulk';
import type { PromptBinding, PromptStats, PromptSummary, Summaries } from './shared/types';

// folderOf is the path before a prompt's last segment: "support/billing" for support/billing/refund.
const folderOf = (name: string) => name.split('/').slice(0, -1).join('/');
const nameOf = (p: PromptSummary) => p.name;

const TYPES = ['text', 'chat'];
const NOUN = ['prompt', 'prompts'] as const;
// what the plain words search, as the route's q did: the name and the description
const promptText = (p: PromptSummary) => [p.name, p.description];
const byName = (a: PromptSummary, b: PromptSummary) => a.name.localeCompare(b.name);

// TAGGED are the kinds that bind a prompt and have a page: the kit's tag links to it. Any other kind is named in a plain tag.
const TAGGED = ['operation', 'group', 'experiment'] as const;
const SHOWN = 2;

// Bound names what binds a prompt as tags: the first two, then how many more. The count is a link to the prompt's
// Used by tab, which lists them all: their names are in its tooltip too, but a phone and a keyboard have no hover.
function Bound({ name, bindings }: { name: string; bindings: PromptBinding[] }) {
  // One tag per name: a prompt one operation binds at two labels is named once.
  const own = [...new Map(bindings.map((b) => [bindingText(b), b])).values()];
  const rest = own.slice(SHOWN).map(bindingText);
  return (
    <span className="pr-used">
      {own.slice(0, SHOWN).map((b) => {
        const kind = TAGGED.find((k) => k === b.kind);
        return kind
          ? <EntityLink key={bindingText(b)} kind={kind} name={b.name} variant="tag">{b.variant ? `${b.name} (${b.variant})` : undefined}</EntityLink>
          : <Chip key={bindingText(b)} outline>{bindingText(b)}</Chip>;
      })}
      {rest.length > 0 && (
        <Chip href={`${href('prompts', name)}?tab=bindings`} title={rest.join(', ')} aria-label={`${rest.length} more: ${rest.join(', ')}. Open Used by`}>+{rest.length}</Chip>
      )}
    </span>
  );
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

// useSeen is the prompts whose rows have come into view (or within NEAR of it), so the list asks only for their
// stats: one request per prompt is fine for tens of prompts, slow for hundreds. box holds the list: its first
// element is ListBody, the box the rows scroll in. With no IntersectionObserver it is undefined: every row counts
// as seen. rows changes whenever the rows shown do. The table also draws rows by itself, without a change of the
// rows it was given: its "Show more" adds the ones past the first 200. So the list is watched for the rows drawn
// in it, and each is observed once, when it is drawn.
function useSeen(box: HTMLElement | null, rows: string): ReadonlySet<string> | undefined {
  const watching = typeof IntersectionObserver !== 'undefined';
  const [seen, setSeen] = useState<ReadonlySet<string>>(new Set());
  useEffect(() => {
    const scroller = box?.firstElementChild;
    if (!scroller || !watching) return;
    const io = new IntersectionObserver((entries) => {
      const names = entries.filter((e) => e.isIntersecting).map((e) => (e.target as HTMLElement).dataset.prompt!);
      setSeen((was) => (names.every((n) => was.has(n)) ? was : new Set([...was, ...names])));
    }, { root: scroller, rootMargin: NEAR });
    const observed = new WeakSet<Element>();
    const observe = () => scroller.querySelectorAll<HTMLElement>('[data-prompt]').forEach((row) => {
      if (observed.has(row)) return;
      observed.add(row);
      io.observe(row);
    });
    observe();
    const drawn = typeof MutationObserver === 'undefined' ? undefined : new MutationObserver(observe);
    drawn?.observe(scroller, { childList: true, subtree: true });
    return () => {
      drawn?.disconnect();
      io.disconnect();
    };
  }, [box, rows, watching]);
  return watching ? seen : undefined;
}

export function List() {
  // One answer holds every prompt, so the filter is the browser's: ui/listTools reads it from the address.
  const list = useApi<Summaries>('/admin/v1/prompts');
  const all = useMemo(() => (list.data ? [...list.data.prompts].sort(byName) : undefined), [list.data]);
  // Every label in use: what the Label filter offers, and what the bulk "Move a label" drawer lists.
  const labels = useMemo(() => [...new Set((all ?? []).flatMap((p) => Object.keys(p.labels ?? {})))].sort(), [all]);
  const fields = useMemo<ListField<PromptSummary>[]>(() => [
    { key: 'label', label: 'Label', values: labels.length ? labels : undefined, get: (p) => Object.keys(p.labels ?? {}) },
    { key: 'type', label: 'Type', values: TYPES, get: (p) => p.type },
    { key: 'tag', label: 'Tag', get: (p) => p.tags },
  ], [labels]);
  const tools = useListTools({ path: 'prompts', rows: all, fields, text: promptText, noun: NOUN });
  const rows = tools.rows;
  const names = rows.map(nameOf);
  const [box, setBox] = useState<HTMLDivElement | null>(null);
  const seen = useSeen(box, names.join('\n'));
  const calls = useCalls(seen ? names.filter((n) => seen.has(n)) : names);
  const may = can(useSession(), editRole('prompt'));
  const newHref = may && findScreen('prompt-edit') ? href('prompt-edit') : undefined;
  // The filter is the selection's scope: a new filter starts from nothing.
  const sel = useSelection(tools.scope, names);
  const picked = rows.filter((p) => sel.selected.has(p.name));
  const bulk = useBulk({ noun: 'prompts', actions: promptActions({ labels }), picked, onClear: sel.clear, reload: list.reload, dock: 'foot' });
  const [density, setDensity] = useDensity('prompts');
  // The project has no prompt at all: the filled "New prompt" is the empty state's, and the header draws none.
  const none = all !== undefined && all.length === 0;
  const columns = useMemo<Column<PromptSummary>[]>(() => [
    {
      // The row is the link (rowHref). The span carries the name the stats observer reads, and the whole name on hover.
      key: 'name', header: 'Name',
      cell: (p) => <span className="pr-cell-name" data-prompt={p.name} title={p.name}>{p.name.split('/').at(-1)}</span>,
    },
    { key: 'folder', header: 'Folder', phoneLabel: true, cell: (p) => folderOf(p.name) },
    {
      key: 'labels', header: 'Labels', phoneLabel: false,
      cell: (p) => (Object.keys(p.labels ?? {}).length ? <span className="pr-badges"><LabelPills labels={p.labels ?? {}} /></span> : null),
    },
    { key: 'newest', header: 'Newest', mono: true, phoneLabel: true, cell: (p) => `v${p.newest_version}` },
    {
      key: 'changed', header: 'Last change', phone: 'hide',
      cell: (p) => <span className="pr-ell">{ago(p.updated_at)} <span className="muted">by {p.updated_by}</span></span>,
    },
    { key: 'bound', header: 'Used by', phone: 'hide', cell: (p) => (p.bindings.length ? <Bound name={p.name} bindings={p.bindings} /> : null) },
    {
      key: 'calls', header: 'Calls, 7 days', align: 'right', phone: 'end', phoneLabel: false,
      cell: (p) => {
        const c = lookup(calls, p.name);
        if (c === null) return ''; // the stats did not load: the table draws its dash
        return <span title={`Calls of ${p.name} in the last 7 days`}>{c === undefined ? '' : count(c)}</span>;
      },
    },
  ], [calls]);
  const cols = useColumns('prompts', columns);

  return (
    <>
      <SectionHeader tab="prompts" counts={{ prompts: all?.length }}
        actions={newHref && !none && <Button variant="primary" size="sm" icon="plus" href={newHref}>New prompt</Button>} />
      <Toolbar label="Prompts" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <PromptParts value="prompts" />
        <SearchField {...tools.search} placeholder="Search prompts" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* The box gives the list its height. Its first element is ListBody, which the rows scroll in and the stats observer watches. */}
      <div className="pr-box" ref={setBox}>
        <ListBody label="Prompts" density={density} loading={!all && !list.error} error={list.error} onRetry={list.reload} {...tools.body}
          empty={{
            icon: 'prompt', title: 'No prompts yet',
            body: `A prompt is a versioned template an operation's calls start from.${may ? '' : ' A person with the change role writes one.'}`,
            action: newHref && <Button variant="primary" icon="plus" href={newHref}>New prompt</Button>,
          }}>
          <DataTable label="Prompts" rows={rows} columns={cols.columns} rowKey={nameOf} stickyHeader density={density}
            rowHref={(p) => href('prompts', p.name)}
            {...(may ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
        </ListBody>
      </div>
      {/* The bulk bar closes the page, docked under the list's count, as on the mock. */}
      {may && bulk.bar}
      {/* Always mounted: it says the toast of a bulk change and holds its undo, also after the change emptied the list. */}
      {may && bulk.banner}
      {bulk.drawer}
    </>
  );
}
