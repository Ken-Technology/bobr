// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Search and Cmd+K offer: the pages the person viewed last, the sections and tabs they see, and the
// project's operations, models, vendors, agents, prompts and budgets by name. The lists are read only
// while the palette is open. The word beside a row says what it is: an object's kind ("Operation",
// "Agent"), or the section a page is in.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { APIKey } from '../api/types';
import { useObjects } from '../lib/objects';
import { useApi } from '../lib/useApi';
import { kindOf } from '../screens/keys/spenders';
import { callerLink } from '../screens/spend/data';
import { can, type Session, useSession } from '../session/session';
import { CommandPalette, type PaletteGroup, type PaletteItem } from '../ui/CommandPalette';
import { entityHref } from '../ui/EntityLink';
import type { IconName } from '../ui/icons';
import { type Recent, remember, useRecent } from './recent';
import { href, navigate, parseHash, type Route, useRoute } from './route';
import { findScreen } from './screens';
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

// KINDS are the lists read by name: the group's label, the word beside each of its rows, and their icon.
// ORDER is where each group stands: the agents sit after the vendors.
const KINDS: { kind: 'operation' | 'model' | 'vendor' | 'prompt' | 'budget'; label: string; one: string; icon: IconName }[] = [
  { kind: 'operation', label: 'Operations', one: 'Operation', icon: 'ops' },
  { kind: 'model', label: 'Models', one: 'Model', icon: 'model' },
  { kind: 'vendor', label: 'Vendors', one: 'Vendor', icon: 'vendor' },
  { kind: 'prompt', label: 'Prompts', one: 'Prompt', icon: 'prompt' },
  { kind: 'budget', label: 'Budgets', one: 'Budget', icon: 'budget' },
];
const AGENT: { one: string; icon: IconName } = { one: 'Agent', icon: 'bot' };
const ORDER = ['operation', 'model', 'vendor', 'agent', 'prompt', 'budget'];
const ICON_OF = new Map<string, IconName>([...KINDS, AGENT].map((k) => [k.one, k.icon]));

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
  experiments: { one: 'Experiment', icon: 'flask' },
  judges: { one: 'Judge', icon: 'scale' },
  alerts: { one: 'Alert', icon: 'bell' },
  batch: { one: 'Batch job', icon: 'stack' },
};
// Under #/traces an object is a trace, a session or a user, by the word after it.
const TRACED: Record<string, { one: string; icon: IconName }> = {
  t: { one: 'Trace', icon: 'calls' },
  sessions: { one: 'Session', icon: 'calls' },
  users: { one: 'User', icon: 'user' },
};

// objectOf is what the address of one object is the page of; a list or a tab is none.
function objectOf(r: Route): { one: string; icon: IconName } | undefined {
  if (r.path === 'traces') return r.rest.length > 1 ? TRACED[r.rest[0]] : undefined;
  return r.rest.length > 0 ? OBJECTS[r.path] : undefined;
}

// recentItems are the viewed pages as lines. An object says its kind, the one it was kept with or the one its
// address tells, and has that kind's icon. Any other page has the section it is in as its hint, and the icon
// of its tab or section; a section picked by its own name has no hint, as its line under Pages has none.
export function recentItems(list: Recent[]): PaletteItem[] {
  return list.map((r) => {
    const route = parseHash(r.href);
    const path = findScreen(route.path)?.nav ?? route.path;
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
      items: (list.data ?? []).map((o) => ({ key: `${kind}:${o.name}`, label: o.name, href: entityHref(kind, o.name), hint: one, icon, mono: kind === 'model' })),
    });
  }, [kind, label, one, icon, report, list.data, list.loading]);
  return null;
}

// AgentNames is the same for the agents, from the key list, which only an admin may read. An agent has no
// page of its own yet, so its line opens its calls of this month.
function AgentNames({ report }: { report: Report }) {
  const keys = useApi<APIKey[]>('/admin/v1/keys');
  useEffect(() => {
    const now = new Date();
    report('agent', {
      key: 'agent',
      label: 'Agents',
      loading: keys.loading && !keys.data,
      items: (keys.data ?? []).filter((k) => kindOf(k) === 'agent' && !k.revoked_at)
        .map((k) => ({ key: `agent:${k.name}`, label: k.name, href: callerLink(k.name, now), hint: AGENT.one, icon: AGENT.icon })),
    });
  }, [report, keys.data, keys.loading]);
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
      <CommandPalette
        open={open}
        onClose={onClose}
        returnTo={returnTo}
        groups={groups}
        placeholder={admin ? 'Search pages, operations, models, agents...' : 'Search pages, operations, models...'}
        onPick={(item) => {
          const v = { href: item.href, label: item.label, kind: item.hint };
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
