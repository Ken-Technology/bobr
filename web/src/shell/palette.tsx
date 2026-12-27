// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Search and Cmd+K offer: the pages the person viewed last, the sections and tabs they see, and the
// project's operations, models, vendors, agents, prompts, dashboards, alerts and budgets by name. The lists are
// read only while the palette is open. The word beside a row says what its group's heading does not: under
// Recently viewed an object's kind ("Operation", "Agent"), under Pages the section a page is in. Under a kind's
// own heading (Operations, Dashboards) a row has no word: the heading says it.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { components } from '../api/schema';
import type { APIKey } from '../api/types';
import { lookup } from '../lib/lookup';
import { useObjects } from '../lib/objects';
import { useApi } from '../lib/useApi';
import type { SavedView, ViewList } from '../screens/analytics/analytics';
import { DEFAULT_RANGE, dashHref } from '../screens/dashboards/address';
import { PRESETS } from '../screens/dashboards/presets';
import { storedOf } from '../screens/dashboards/store';
import { kindOf } from '../screens/keys/spenders';
import { can, type Session, useSession } from '../session/session';
import { CommandPalette, type PaletteGroup, type PaletteItem } from '../ui/CommandPalette';
import { viewWords } from '../ui/ViewPicker';
import { entityHref } from '../ui/EntityLink';
import type { IconName } from '../ui/icons';
import { type Recent, remember, useRecent } from './recent';
import { href, navigate, parseHash, type Route, useRoute } from './route';
import { findScreen, navOf } from './screens';
import { ALL_SECTIONS, sectionOf, visibleTabs } from './sections';

export type { PaletteGroup, PaletteItem } from '../ui/CommandPalette';

// pageItems is one line per section, opening its first tab, then one per tab under its own name with the
// section beside it, and the tab's own icon where it has one. A tab named as its section is the section's line.
export function pageItems(s: Session): PaletteItem[] {
  return ALL_SECTIONS.flatMap((x) => {
    const tabs = visibleTabs(x, s);
    if (!tabs.length) return [];
    return [
      { key: `section:${x.key}`, label: x.label, href: href(tabs[0].path), icon: x.icon },
      ...tabs.filter((t) => t.label !== x.label).map((t) => ({ key: `tab:${t.path}`, label: t.label, href: href(t.path), hint: x.label, icon: t.icon ?? x.icon })),
    ];
  });
}

// A row of a kind's own group: kind is what it is in a word ("Operation"). The row does not draw it, as its heading
// says it; a pick keeps it, so the row says it under Recently viewed.
export interface KindItem extends PaletteItem { kind: string }

// KINDS are the registry lists read by name: the group's label, what one of its rows is, and their icon.
// ORDER is where each group stands: the agents sit after the vendors, and the dashboards and the alerts, which are
// Monitoring's, before the budgets, which are Spend's, as the sidebar has them.
const KINDS: { kind: 'operation' | 'model' | 'vendor' | 'prompt' | 'budget'; label: string; one: string; icon: IconName }[] = [
  { kind: 'operation', label: 'Operations', one: 'Operation', icon: 'ops' },
  { kind: 'model', label: 'Models', one: 'Model', icon: 'model' },
  { kind: 'vendor', label: 'Vendors', one: 'Vendor', icon: 'vendor' },
  { kind: 'prompt', label: 'Prompts', one: 'Prompt', icon: 'prompt' },
  { kind: 'budget', label: 'Budgets', one: 'Budget', icon: 'budget' },
];
const AGENT: { one: string; icon: IconName } = { one: 'Agent', icon: 'bot' };
const DASHBOARD: { one: string; icon: IconName } = { one: 'Dashboard', icon: 'chart' };
const ALERT: { one: string; icon: IconName } = { one: 'Alert', icon: 'bell' };
const ORDER = ['operation', 'model', 'vendor', 'agent', 'prompt', 'dashboard', 'alert', 'budget'];
const ICON_OF = new Map<string, IconName>([...KINDS, AGENT, DASHBOARD, ALERT].map((k) => [k.one, k.icon]));

// OBJECTS is what the page of one object is called and drawn with, by the first word of its address.
const OBJECTS: Record<string, { one: string; icon: IconName }> = {
  operations: { one: 'Operation', icon: 'ops' },
  models: { one: 'Model', icon: 'model' },
  vendors: { one: 'Vendor', icon: 'vendor' },
  prompts: { one: 'Prompt', icon: 'prompt' },
  'prompt-edit': { one: 'Prompt', icon: 'prompt' },
  budget: { one: 'Budget', icon: 'budget' },
  tenants: { one: 'Tenant', icon: 'users' },
  datasets: { one: 'Dataset', icon: 'table' },
  experiments: { one: 'Experiment', icon: 'experiment' },
  judges: { one: 'Judge', icon: 'scale' },
  alerts: { one: 'Alert', icon: 'bell' },
  dashboards: { one: 'Dashboard', icon: 'chart' },
  batch: { one: 'Batch job', icon: 'stack' },
  agents: { one: 'Agent', icon: 'bot' },
};
// Under #/traces an object is a trace, a session or a user, by the word after it.
const TRACED: Record<string, { one: string; icon: IconName }> = {
  t: { one: 'Trace', icon: 'calls' },
  sessions: { one: 'Session', icon: 'calls' },
  users: { one: 'User', icon: 'user' },
};

// objectOf is what the address of one object is the page of; a list or a tab is none.
function objectOf(r: Route): { one: string; icon: IconName } | undefined {
  if (r.path === 'traces') return r.rest.length > 1 ? lookup(TRACED, r.rest[0]) : undefined;
  return r.rest.length > 0 ? lookup(OBJECTS, r.path) : undefined;
}

// recentItems are the viewed pages as lines. An object says its kind, the one it was kept with or the one its
// address tells, and has that kind's icon. Any other page has the section it is in as its hint, and the icon
// of its tab or section; a section picked by its own name has no hint, as its line under Pages has none.
export function recentItems(list: Recent[]): PaletteItem[] {
  return list.map((r) => {
    const route = parseHash(r.href);
    const path = navOf(findScreen(route.path), route);
    const section = sectionOf(path);
    const object = objectOf(route);
    const hint = r.kind ?? object?.one ?? (section?.label === r.label ? undefined : section?.label);
    const icon = (r.kind ? ICON_OF.get(r.kind) : undefined) ?? object?.icon ?? section?.tabs.find((t) => t.path === path)?.icon ?? section?.icon;
    return { key: `recent:${r.href}`, label: r.label, href: r.href, hint, icon };
  });
}

// groupsOf puts the palette in order: recently viewed when there is any, the pages, then each list that
// has an entry or is still loading.
export function groupsOf(recent: PaletteItem[], pages: PaletteItem[], found: Record<string, PaletteGroup | undefined>): PaletteGroup[] {
  return [
    ...(recent.length ? [{ key: 'recent', label: 'Recently viewed', items: recent }] : []),
    { key: 'pages', label: 'Pages', items: pages },
    ...ORDER.flatMap((k) => {
      const g = found[k];
      return g && (g.items.length > 0 || g.loading) ? [g] : [];
    }),
  ];
}

type Report = (key: string, group: PaletteGroup) => void;

// ObjectNames reads one kind's list while it is mounted, which is while the palette is open, and reports
// it as a group. It draws nothing.
function ObjectNames({ kind, label, one, icon, report }: (typeof KINDS)[number] & { report: Report }) {
  const list = useObjects(kind);
  useEffect(() => {
    report(kind, {
      key: kind,
      label,
      loading: !!list.loading && !list.data,
      items: (list.data ?? []).map((o): KindItem => ({ key: `${kind}:${o.name}`, label: o.name, href: entityHref(kind, o.name), kind: one, icon, mono: kind === 'model' })),
    });
  }, [kind, label, one, icon, report, list.data, list.loading]);
  return null;
}

// AgentNames is the same for the agents, from the key list, which only an admin may read. An agent's line
// opens its page, #/agents/<name>.
function AgentNames({ report }: { report: Report }) {
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  useEffect(() => {
    report('agent', {
      key: 'agent',
      label: 'Agents',
      loading: keys.loading && !keys.data,
      items: (keys.data ?? []).filter((k) => kindOf(k) === 'agent' && !k.revoked_at)
        .map((k): KindItem => ({ key: `agent:${k.name}`, label: k.name, href: href('agents', k.name), kind: AGENT.one, icon: AGENT.icon })),
    });
  }, [report, keys.data, keys.loading]);
  return null;
}

// dashboardItems are the dashboards as lines: bobr's own seven by their names, then the ones stored, the project's
// and the person's own (me), named in words as their tabs are. views is every saved view, undefined while they are
// not read: bobr's own are known without it. Each opens as it does from its tab.
export function dashboardItems(views: SavedView[] | undefined, me: string): KindItem[] {
  const line = (name: string, label: string): KindItem => ({
    key: `dashboard:${name}`, label, href: dashHref({ name, range: DEFAULT_RANGE, where: '' }), kind: DASHBOARD.one, icon: DASHBOARD.icon,
  });
  return [...PRESETS.map((d) => line(d.name, d.label)), ...storedOf(views ?? [], me).map((d) => line(d.name, viewWords(d.name)))];
}

// DashboardNames is the same for the dashboards, from the saved views.
function DashboardNames({ me, report }: { me: string; report: Report }) {
  const views = useApi<ViewList>('/admin/v1/views');
  useEffect(() => {
    report('dashboard', { key: 'dashboard', label: 'Dashboards', items: dashboardItems(views.data?.views, me) });
  }, [report, me, views.data]);
  return null;
}

// AlertNames is the same for the alert rules. An alert's line opens it beside its list, #/alerts/<name>.
function AlertNames({ report }: { report: Report }) {
  const list = useApi<components['schemas']['AlertList']>('/admin/v1/alerts');
  useEffect(() => {
    report('alert', {
      key: 'alert',
      label: 'Alerts',
      loading: list.loading && !list.data,
      items: (list.data?.alerts ?? []).map((a): KindItem => ({ key: `alert:${a.name}`, label: a.name, href: entityHref('alert', a.name), kind: ALERT.one, icon: ALERT.icon })),
    });
  }, [report, list.data, list.loading]);
  return null;
}

// same reports two addresses of one page, however each is written.
function same(a: string, b: string): boolean {
  const of = (hash: string) => {
    const r = parseHash(hash);
    return JSON.stringify([r.path, r.rest, r.query.toString()]);
  };
  return of(a) === of(b);
}

// ShellPalette is the palette with the shell's groups. A pick closes the palette and opens the item's page,
// and is kept as viewed once that page is the one shown: a page with unsaved changes may hold the person
// back, and a page they did not reach is not one they viewed. returnTo is CommandPalette's.
export function ShellPalette({ open, onClose, returnTo }: { open: boolean; onClose(): void; returnTo?(): HTMLElement | null }) {
  const s = useSession();
  const { project, name: who } = s.principal!;
  const admin = can(s, 'admin');
  const viewed = useRecent(project, who);
  const [found, setFound] = useState<Record<string, PaletteGroup | undefined>>({});
  const report = useCallback<Report>((key, group) => setFound((f) => ({ ...f, [key]: group })), []);
  const groups = useMemo(() => groupsOf(recentItems(viewed), pageItems(s), found), [viewed, s, found]);
  // The pick on its way. The next page drawn settles it: kept when it is the picked one, dropped when the
  // person went elsewhere. Held back, no page is drawn, and it waits for "Leave" or for another page.
  const picked = useRef<{ href: string; label: string; kind?: string } | null>(null);
  const route = useRoute();
  useEffect(() => {
    const p = picked.current;
    if (!p) return;
    picked.current = null;
    if (same(location.hash, p.href)) remember(project, p, undefined, who);
  }, [route, project, who]);
  return (
    <>
      {open && KINDS.map((k) => <ObjectNames key={k.kind} {...k} report={report} />)}
      {open && admin && <AgentNames report={report} />}
      {open && <DashboardNames me={who} report={report} />}
      {open && <AlertNames report={report} />}
      <CommandPalette
        open={open}
        onClose={onClose}
        returnTo={returnTo}
        groups={groups}
        placeholder={admin ? 'Search pages, operations, models, agents...' : 'Search pages, operations, models...'}
        onPick={(item) => {
          // What the row is: the kind of a row under a kind's own heading, else the word beside it.
          const v = { href: item.href, label: item.label, kind: (item as Partial<KindItem>).kind ?? item.hint };
          onClose();
          // The page already shown is viewed, and its address will not change.
          if (same(location.hash, item.href)) return remember(project, v, undefined, who);
          picked.current = v;
          navigate(item.href);
        }}
      />
    </>
  );
}
