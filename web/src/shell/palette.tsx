// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Search and Cmd+K offer: the pages the person viewed last, the sections and tabs they see, and the
// project's operations, models, vendors, agents, prompts and budgets by name. The lists are read only
// while the palette is open.
import { useCallback, useEffect, useMemo, useState } from 'react';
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
import { href, navigate, parseHash } from './route';
import { findScreen } from './screens';
import { ALL_SECTIONS, sectionOf, visibleTabs } from './sections';

export type { PaletteGroup, PaletteItem } from '../ui/CommandPalette';

// pageItems is one line per section, opening its first tab, then one per tab under its own name with the
// section beside it. A tab named as its section is the section's line.
export function pageItems(s: Session): PaletteItem[] {
  return ALL_SECTIONS.flatMap((x) => {
    const tabs = visibleTabs(x, s);
    if (!tabs.length) return [];
    return [
      { key: `section:${x.key}`, label: x.label, href: href(tabs[0].path), icon: x.icon },
      ...tabs.filter((t) => t.label !== x.label).map((t) => ({ key: `tab:${t.path}`, label: t.label, href: href(t.path), hint: x.label, icon: x.icon })),
    ];
  });
}

// KINDS are the lists read by name. ORDER is where each group stands: the agents sit after the vendors.
const KINDS: { kind: 'operation' | 'model' | 'vendor' | 'prompt' | 'budget'; label: string; icon: IconName }[] = [
  { kind: 'operation', label: 'Operations', icon: 'ops' },
  { kind: 'model', label: 'Models', icon: 'model' },
  { kind: 'vendor', label: 'Vendors', icon: 'vendor' },
  { kind: 'prompt', label: 'Prompts', icon: 'prompt' },
  { kind: 'budget', label: 'Budgets', icon: 'budget' },
];
const ORDER = ['operation', 'model', 'vendor', 'agent', 'prompt', 'budget'];

// recentItems are the viewed pages as lines, each with the section it is in as its hint and icon. A section
// picked by its own name has no hint, as its line under Pages has none.
export function recentItems(list: Recent[]): PaletteItem[] {
  return list.map((r) => {
    const path = parseHash(r.href).path;
    const section = sectionOf(findScreen(path)?.nav ?? path);
    return { key: `recent:${r.href}`, label: r.label, href: r.href, hint: section?.label === r.label ? undefined : section?.label, icon: section?.icon };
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
function ObjectNames({ kind, label, icon, report }: (typeof KINDS)[number] & { report: Report }) {
  const list = useObjects(kind);
  useEffect(() => {
    report(kind, {
      key: kind,
      label,
      loading: !!list.loading && !list.data,
      items: (list.data ?? []).map((o) => ({ key: `${kind}:${o.name}`, label: o.name, href: entityHref(kind, o.name), icon, mono: kind === 'model' })),
    });
  }, [kind, label, icon, report, list.data, list.loading]);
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
        .map((k) => ({ key: `agent:${k.name}`, label: k.name, href: callerLink(k.name, now), hint: 'Calls this month', icon: 'bot' as const })),
    });
  }, [report, keys.data, keys.loading]);
  return null;
}

// ShellPalette is the palette with the shell's groups. A pick is kept as viewed, closes the palette and
// opens the item's page.
export function ShellPalette({ open, onClose }: { open: boolean; onClose(): void }) {
  const s = useSession();
  const project = s.principal!.project;
  const admin = can(s, 'admin');
  const viewed = useRecent(project);
  const [found, setFound] = useState<Record<string, PaletteGroup | undefined>>({});
  const report = useCallback<Report>((key, group) => setFound((f) => ({ ...f, [key]: group })), []);
  const groups = useMemo(() => groupsOf(recentItems(viewed), pageItems(s), found), [viewed, s, found]);
  return (
    <>
      {open && KINDS.map((k) => <ObjectNames key={k.kind} {...k} report={report} />)}
      {open && admin && <AgentNames report={report} />}
      <CommandPalette
        open={open}
        onClose={onClose}
        groups={groups}
        placeholder={admin ? 'Search pages, operations, models, agents...' : 'Search pages, operations, models...'}
        onPick={(item) => {
          remember(project, { href: item.href, label: item.label });
          onClose();
          navigate(item.href);
        }}
      />
    </>
  );
}
