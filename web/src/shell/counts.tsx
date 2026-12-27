// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The count on a section's tabs, one rule for every section. A tab whose page lists things people set up
// (operations, budgets, judges) says how many there are; a tab over a stream (calls, runs, a dashboard, an
// overview) says none, and neither does Tenants, whose number no one bounded request holds. TAB_COUNTS names every
// tab of the sidebar's sections with one or the other, and counts.test.tsx fails for a tab it leaves out, so a new
// section cannot skip the rule.
//
// Every tab of a section shows its count on every tab of that section. A page that reads a tab's list tells the
// header that tab's number (SectionHeader counts): its own list's, and any other it reads anyway. The numbers no
// page on screen tells are read here, once for the section, with the request each of those lists makes, through
// the cache the screens share (lib/objects useSharedGet), and only while a header draws the section's tabs.
// SectionCounts, which the shell puts around the page, keeps the last number each tab had while the person stays
// in the section, so a number does not blink on the way from one tab to the next; a tab whose number the shell
// read before reads it again then. A number that is not known yet is not drawn, and neither is 0.
//
// A page whose list is read below its header (the review queue, under a switch the page draws first) tells its
// tab's number from there with useTabCount.
import { createContext, type ReactNode, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { Query } from '../api/client';
import type { components } from '../api/schema';
import type { ApiObject, ObjectKind } from '../api/types';
import { useSharedGet } from '../lib/objects';
import { type Session, useSession } from '../session/session';
import { type Section, SECTIONS, visibleTabs } from './sections';

type S = components['schemas'];

// A tab's count as a hook: n is how many things the tab's page lists, undefined while that is not known (not
// read yet, or the read failed); reload reads it again.
export type UseCount = () => { n: number | undefined; reload(): void };

// listed counts with one GET: of reads the number from the answer, undefined when the answer does not say.
function listed<T>(path: string, of: (answer: T) => number | undefined, query?: Query): UseCount {
  return () => {
    const { data, reload } = useSharedGet<T>(path, query);
    return { n: data === undefined || data === null ? undefined : of(data), reload };
  };
}

const size = (rows: unknown): number | undefined => (Array.isArray(rows) ? rows.length : undefined);
// objects counts a kind's objects, the list every picker of the kind shares.
const objects = (kind: ObjectKind): UseCount => listed<ApiObject[]>(`/admin/v1/objects/${kind}`, size);

// PAGE says the tab's own page counts it, on every tab of its section: Agents, API keys and People are one list
// (screens/keys), which splits its rows by kind and tells the header all three.
export const PAGE = 'page';
// STREAM is a tab over a stream, or a page that lists nothing: it has no count. Neither has a tab whose list no
// one bounded request counts (Tenants).
export const STREAM = null;

// TAB_COUNTS is every tab of the sidebar's sections, by its path, in the sections' order: how its count is read,
// PAGE, or STREAM. A task that adds a tab adds its line.
export const TAB_COUNTS: Record<string, UseCount | typeof PAGE | typeof STREAM> = {
  home: STREAM,
  inbox: STREAM, // the sidebar has its number; its header's tabs are the page's own
  agents: PAGE,
  keys: PAGE,
  people: PAGE,
  operations: objects('operation'),
  prompts: listed<{ prompts?: unknown }>('/admin/v1/prompts', (a) => size(a.prompts)),
  experiments: listed<S['ExperimentList']>('/admin/v1/experiments', (a) => size(a.experiments)),
  models: objects('model'),
  vendors: objects('vendor'),
  // The catalog is read a page at a time, so its list never holds the number; the catalog's status does.
  catalog: listed<S['CatalogStatus']>('/admin/v1/catalog/status', (a) => (typeof a.models === 'number' ? a.models : undefined)),
  families: objects('family'),
  // The review queue is what waits for a decision: its tab counts the open items, as the Inbox's badge counts its
  // own. The request is the queue's own for its Open list, which the server bounds: it lists at most 500 items, and
  // the number is how many it lists, as the queue's own switch says it. The queue tells the number while it is on
  // screen (useTabCount). The inbox's read the shell makes anyway does not hold it: the inbox leaves out the ids
  // no route sends and draws a held source's items as one.
  review: listed<S['ReviewList']>('/admin/v1/catalog/review', (a) => size(a.items), { status: 'open' }),
  calls: STREAM,
  traces: STREAM,
  batch: STREAM,
  cache: STREAM,
  dashboards: STREAM,
  // How many alerts there are, not how many are firing: the list's own lines say what fires.
  alerts: listed<S['AlertList']>('/admin/v1/alerts', (a) => size(a.alerts)),
  evals: STREAM,
  suites: objects('suite'),
  judges: objects('judge'),
  labels: listed<{ queues?: unknown }>('/admin/v1/eval/labels', (a) => size(a.queues)),
  datasets: listed<S['DatasetList']>('/admin/v1/eval/datasets', (a) => size(a.datasets)),
  spend: STREAM,
  budgets: listed<S['BudgetList']>('/admin/v1/budgets', (a) => size(a.budgets)),
  // A list of things, with no number: the tenants are every tenant with spend, a live key, a pick or a quota, and
  // no request the server bounds holds that. The spend report and the quotas leave out a tenant with only a key
  // or a pick, and the keys and the picks come a page at a time (screens/tenants readAll: up to 20 pages of 500
  // each), which is too much to read on every tab of Spend for one figure. Its list says how many at its foot.
  tenants: STREAM,
};

// Counts is what a header gets from the shell: the last number each tab of the open section had, a way to tell
// the numbers the page knows, and shown, which a header calls while it draws the section's tabs with the tabs
// its page tells the number of (it answers what ends that). All three are stable while the numbers are.
interface Counts {
  counts: Readonly<Record<string, number | undefined>>;
  tell(counts: Record<string, number | undefined>): void;
  shown(told: string[]): () => void;
  // claimed says a part of the page tells this tab's number (useTabCount), so the shell does not read it; it
  // answers what ends that.
  claimed(tab: string): () => void;
}
const Context = createContext<Counts | null>(null);

// Load reads one tab's count while it is mounted and tells each number it gets. A new round (the person opened
// another tab of the section) reads it again, keeping the number it has until the answer comes.
function Load({ tab, use, round, tell }: { tab: string; use: UseCount; round: string; tell: Counts['tell'] }) {
  const { n, reload } = use();
  const first = useRef(round);
  useEffect(() => {
    if (first.current !== round) reload();
    first.current = round;
  }, [round, reload]);
  useEffect(() => {
    if (n !== undefined) tell({ [tab]: n });
  }, [tab, n, tell]);
  return null;
}

// counted are the section's tabs the person sees whose count this file reads.
function counted(section: Section | undefined, s: Session): { path: string; use: UseCount }[] {
  if (!section || !SECTIONS.includes(section)) return [];
  return visibleTabs(section, s).flatMap((t) => {
    const use = TAB_COUNTS[t.path];
    return typeof use === 'function' ? [{ path: t.path, use }] : [];
  });
}

const NONE: Record<string, number | undefined> = {};
const NO_HEADERS: string[][] = [];
const NO_PARTS: { tab: string }[] = [];

// SectionCounts stands around the page: section is the open one and open the address's first word. While a header
// shows the section's tabs, it reads the count of each tab whose number the page does not tell.
export function SectionCounts({ section, open, children }: { section?: Section; open: string; children: ReactNode }) {
  const s = useSession();
  const key = section?.key ?? '';
  const [known, setKnown] = useState<{ key: string; counts: Record<string, number | undefined> }>({ key, counts: NONE });
  // headers holds, for each header that shows the tabs, the tabs its page tells.
  const [headers, setHeaders] = useState(NO_HEADERS);
  // Another section starts with no numbers.
  const counts = known.key === key ? known.counts : NONE;
  const tell = useCallback((got: Record<string, number | undefined>) => {
    setKnown((k) => {
      const was = k.key === key ? k.counts : NONE;
      const news = Object.entries(got).filter(([tab, n]) => n !== undefined && was[tab] !== n);
      return news.length || k.key !== key ? { key, counts: { ...was, ...Object.fromEntries(news) } } : k;
    });
  }, [key]);
  const shown = useCallback((told: string[]) => {
    setHeaders((h) => [...h, told]);
    return () => setHeaders((h) => h.filter((x) => x !== told));
  }, []);
  // parts holds the tabs a part of the page tells, one entry for each part that does.
  const [parts, setParts] = useState(NO_PARTS);
  const claimed = useCallback((tab: string) => {
    const part = { tab };
    setParts((p) => [...p, part]);
    return () => setParts((p) => p.filter((x) => x !== part));
  }, []);
  const value = useMemo(() => ({ counts, tell, shown, claimed }), [counts, tell, shown, claimed]);
  const told = new Set([...headers.flat(), ...parts.map((p) => p.tab)]);
  return (
    <Context.Provider value={value}>
      {headers.length > 0 && counted(section, s).filter((t) => !told.has(t.path)).map((t) => <Load key={`${key} ${t.path}`} tab={t.path} use={t.use} round={open} tell={tell} />)}
      {children}
    </Context.Provider>
  );
}

// useTabCounts is the numbers a header draws on its section's tabs. page is what the header's page passed: a
// number by the tab's path, for each tab whose list the page reads, undefined while it reads. The page's numbers
// win, and a tab the page names is the page's to tell: the shell reads the others, once tabs says the header
// draws the section's tabs. With no shell around the header (a page drawn alone), it is the page's numbers.
export function useTabCounts(page: Record<string, number | undefined> | undefined, tabs: boolean): Record<string, number | undefined> {
  const ctx = useContext(Context);
  const shown = ctx?.shown;
  // The page's tabs and numbers are compared as values, so a page that passes a new object on each draw tells once.
  const names = Object.keys(page ?? {}).sort().join(' ');
  useEffect(() => (tabs && shown ? shown(names ? names.split(' ') : []) : undefined), [tabs, shown, names]);
  const told = JSON.stringify(page ?? {});
  const tell = ctx?.tell;
  useEffect(() => tell?.(JSON.parse(told) as Record<string, number>), [told, tell]);
  const known = ctx?.counts;
  return useMemo(() => ({ ...known, ...(JSON.parse(told) as Record<string, number>) }), [known, told]);
}

// useTabCount tells the number of tab, the page's own, from a part of the page below its header: a list the page
// reads under a switch or a toolbar of its own, where the header cannot be passed the number (SectionHeader counts
// is for a page that reads its list above its header). While the part is on screen the tab is its to tell, and the
// shell reads nothing for it; n is undefined while the part does not know the number, and the tab then keeps the
// one it had. With no shell around the page it does nothing.
export function useTabCount(tab: string, n: number | undefined): void {
  const ctx = useContext(Context);
  const claimed = ctx?.claimed;
  const tell = ctx?.tell;
  useEffect(() => claimed?.(tab), [claimed, tab]);
  useEffect(() => {
    if (n !== undefined) tell?.({ [tab]: n });
  }, [tell, tab, n]);
}
