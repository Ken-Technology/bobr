// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts: the Prompts part of Operations > Prompts, every prompt by its whole name (its folder stands back
// before its last part, and has no column of its own: a prompt has one name), with its labels, newest version,
// last change, what binds it and its calls in the last 24 hours, the range every list of stored things counts its
// traffic in. A row starts as a row of Operations does: its box (for a person who may change
// prompts, who has the bulk actions), the status of those calls, the name. It is built like the trace list:
// the section header, one toolbar (the All prompts / Variables switch, the search, the filters as chips, the
// columns menu and the row height), then the table in the box it scrolls in, with the count at its foot.
// One request answers every prompt, so the filter is the browser's (ui/listTools.tsx): Label, Type and Tag are
// chips, the plain words look in the name and the description, and the address holds them as it always has.
// A row's calls come from its prompt's stats route, asked for once the row comes into view. A person who may
// change prompts ticks rows to move a label, rename or delete them together, from the bar under the list.
// Every row is one line: a row's labels are the first two (one where the window is narrower) and then how many more.
// A phone card has one shape (prompts.css): the name with its calls, then Newest, Labels, Used by.
import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { ago, count } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { useMedia } from '../../lib/useMedia';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreChip } from '../../ui/MoreChip';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { health, type OpUse, RANGE } from '../registry/opsUse';
import { Bound } from './Bound';
import { detailHref, labelNames, LabelPills } from './Detail';
import { PromptParts } from './PromptParts';
import { promptActions } from './PromptsBulk';
import type { PromptStats, PromptSummary, Summaries } from './shared/types';

// lastPart is where a prompt's last segment starts in its name: after "support/billing/" in support/billing/refund.
const lastPart = (name: string) => name.lastIndexOf('/') + 1;
const nameOf = (p: PromptSummary) => p.name;

// RowLabels is a row's labels on its one line: the first few (most), production first, then how many more, as the
// count the Used by cell ends in. The count is a link to the prompt's Labels tab, which lists them all: the rest are
// in its tooltip too, but a phone and a keyboard have no hover.
function RowLabels({ p, most }: { p: PromptSummary; most: number }) {
  const labels = p.labels ?? {};
  const all = labelNames(labels).map((l) => [l, labels[l]] as const);
  if (!all.length) return null;
  return (
    <span className="pr-badges">
      <LabelPills labels={Object.fromEntries(all.slice(0, most))} />
      <MoreChip hidden={all.slice(most).map(([l, v]) => `${l} v${v}`)} href={detailHref(p.name, { tab: 'labels' })} opens="Labels" />
    </span>
  );
}

// NARROW is the window that has no room for two labels on a row's line: under it a row draws one and the count.
const NARROW = '(max-width: 1279px)';

const TYPES = ['text', 'chat'];
const NOUN = ['prompt', 'prompts'] as const;
// what the plain words search, as the route's q did: the name and the description
const promptText = (p: PromptSummary) => [p.name, p.description];
const byName = (a: PromptSummary, b: PromptSummary) => a.name.localeCompare(b.name);

// SINCE is the range the list asks the stats route for: RANGE, the last 24 hours, as the route writes it.
const SINCE = '24h';

// useOf is a prompt's calls of the last 24 hours, summed over its versions, with the share that failed: what an
// operation's row knows of its calls (OpUse), so the two lists read a status the same way. null when the request
// fails.
async function useOf(name: string): Promise<OpUse | null> {
  try {
    const s = await api.get<PromptStats>(`/admin/v1/prompts/${encodeURIComponent(name)}/stats`, { since: SINCE });
    const calls = s.versions.reduce((n, v) => n + v.calls, 0);
    const errors = s.versions.reduce((n, v) => n + v.errors, 0);
    return { calls, errorRate: calls > 0 ? errors / calls : undefined };
  } catch {
    return null;
  }
}

const AT_ONCE = 6;

// useCalls fetches the calls of each prompt in names once, at most AT_ONCE requests at a time.
function useCalls(names: string[]): Record<string, OpUse | null> {
  const [calls, setCalls] = useState<Record<string, OpUse | null>>({});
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
        void useOf(n).then((v) => {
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
  // How many labels a row's line holds: two, one in a narrow window, and all of them on a phone, whose card wraps.
  const phone = usePhone();
  const narrow = useMedia(NARROW);
  const most = phone ? Infinity : narrow ? 1 : 2;
  // The project has no prompt at all: the filled "New prompt" is the empty state's, and the header draws none.
  const none = all !== undefined && all.length === 0;
  const columns = useMemo<Column<PromptSummary>[]>(() => [
    {
      // The row's one status, as narrow as its icon: its calls of the last 24 hours read as an operation's are
      // (serving, failing from 5% of failed calls, the empty ring with none). Its header is for a screen reader
      // and the columns menu.
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (p) => {
        const u = lookup(calls, p.name);
        return <StatusMark {...health(u ?? {}, u === null)} />;
      },
    },
    {
      // The row is the link (rowHref). The name is the whole one, as everywhere a prompt is named: the folder in
      // the quiet tone, its last part in the text's. The span carries the name the stats observer reads, and the
      // name on hover, for one an ellipsis cut.
      key: 'name', header: 'Name',
      cell: (p) => (
        <span className="pr-cell-name" data-prompt={p.name} title={p.name}>
          {lastPart(p.name) > 0 && <span className="pr-dir">{p.name.slice(0, lastPart(p.name))}</span>}
          {p.name.slice(lastPart(p.name))}
        </span>
      ),
    },
    {
      // A phone card's line of labels says what it is, as its other lines do.
      key: 'labels', header: 'Labels', phoneLabel: true,
      cell: (p) => <RowLabels p={p} most={most} />,
    },
    { key: 'newest', header: 'Newest', mono: true, phoneLabel: true, cell: (p) => `v${p.newest_version}` },
    {
      key: 'changed', header: 'Last change', phone: 'hide',
      cell: (p) => <span className="pr-ell">{ago(p.updated_at)} <span className="muted">by {p.updated_by}</span></span>,
    },
    // One line whatever binds the prompt: as many of its first two tags as the cell has room for, then the count.
    // A window under 1152px, where the list would else scroll sideways beside the sidebar, leaves the column out
    // (the kit's Column.from): the prompt's Used by tab lists them all.
    { key: 'bound', header: 'Used by', from: 1152, phoneLabel: true, cell: (p) => (p.bindings.length ? <Bound name={p.name} bindings={p.bindings} fit /> : null) },
    {
      // The header names the range in the words every list of stored things does ("Calls, 24 hours"), in one piece:
      // a right-aligned header draws its pieces in reverse.
      key: 'calls', header: <span>Calls, {RANGE}</span>, label: `Calls, ${RANGE}`, align: 'right', nowrap: true, phone: 'end', phoneLabel: false,
      cell: (p) => {
        const c = lookup(calls, p.name);
        if (c === null) return ''; // the stats did not load: the table draws its dash
        if (c?.calls === undefined) return <span title={`Calls of ${p.name} in the last ${RANGE}`} />;
        // A phone row has no column header to say what the number is: the words stand beside it there.
        return <span title={`Calls of ${p.name} in the last ${RANGE}`}>{count(c.calls)}<span className="only-phone pr-unit">{c.calls === 1 ? ' call' : ' calls'}, {RANGE}</span></span>;
      },
    },
  ], [calls, most]);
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
