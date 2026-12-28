// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SectionHeader opens every tab of a section: the section's icon and name, its tabs with this one
// on (none when the section has one), and the page's actions. A page that passes tabs draws those in
// place of the section's own, also in a one-tab section. Its breadcrumb line, under the shell, is the
// project, the section and the tab ("demo / Monitoring / Dashboards", "demo / Spend / Overview"); a tab that
// has the section's own name is not said twice ("demo / Agents", then "demo / Agents / API keys"). A Settings
// page is named by its own label: the Settings menu beside it lists the section's tabs. SubTabs is the row
// under it for a tab that has parts of its own.
// A tab can carry a count, how many things its page lists ("Alerts 7"). Which tabs do is one rule for every
// section (./counts.tsx): every tab of the section shows its number on every tab of the section. The page passes
// counts, a number by the tab's path, for what its own list knows, and the shell reads the other tabs'; a tab of
// SubTabs has its own count. The count is written after the label, muted, as the tabs of a call's peek write
// theirs, and is part of the tab's name. A number that is not known is not drawn, and neither is 0: an empty
// list's tab is its label alone. The kit's tabs write it (ui/kit.tsx Tabs count). A number that is a lower bound,
// the rows a paged list has read so far, is written "50+": the page passes atLeast for its own, by the tab's path
// as counts, and the shell knows it for the ones it reads.
import type { ReactNode } from 'react';
import { useSession } from '../session/session';
import { PageHeader, Tabs } from '../ui/kit';
import { useTabCounts, useTabsAtLeast } from './counts';
import { href } from './route';
import { sectionOf, SETTINGS, visibleTabs } from './sections';
import './sections.css';

// Tab is a tab of the row under the header: its value, its label, where it leads, and its count when it has one.
export interface Tab { value: string; label: string; href: string; count?: number }

export function SectionHeader({ tab, actions, tabs, counts, atLeast }: {
  tab: string; actions?: ReactNode; tabs?: ReactNode; counts?: Record<string, number | undefined>; atLeast?: Record<string, boolean | undefined>;
}) {
  const s = useSession();
  const section = sectionOf(tab);
  const own = section && section !== SETTINGS ? visibleTabs(section, s).map((t) => ({ value: t.path, label: t.label, href: href(t.path) })) : [];
  // The section's own row of tabs is drawn for a section the person sees more than one tab of, unless the page
  // draws tabs of its own. Only then are the other tabs' numbers read.
  const row = tabs === undefined && own.length > 1;
  const numbers = useTabCounts(counts, row, atLeast);
  const bounds = useTabsAtLeast(counts, atLeast);
  if (!section) return <PageHeader title={tab} tabs={tabs} actions={actions} />;
  // Settings is a page of its own: the menu beside the page lists its tabs, so the header names the page, and
  // the shell's crumbs, the project and "Settings", stand over it.
  if (section === SETTINGS) {
    const name = section.tabs.find((t) => t.path === tab)!.label;
    return <PageHeader icon={section.icon} title={name} tabs={tabs} actions={actions} />;
  }
  // A section the person sees one tab of is that page: its name is the title, and a lone tab under it would say it
  // twice.
  const drawn = tabs ?? (row
    ? <Tabs className="sec-tabs" role="navigation" aria-label={section.label} value={tab} tabs={own.map((t) => ({ ...t, count: numbers[t.value], atLeast: bounds[t.value] }))} />
    : undefined);
  // The page's name is the tab's, which puts the section before it in the breadcrumb line as a link; the title
  // stays the section's. A tab named as its section is the section's page: the line ends at the section.
  const here = own.find((t) => t.value === tab);
  const label = here && here.label !== section.label ? here.label : undefined;
  return <PageHeader icon={section.icon} title={section.label} label={label} tabs={drawn} actions={actions} />;
}

export function SubTabs({ label, value, tabs }: { label: string; value: string; tabs: Tab[] }) {
  return <Tabs className="subnav" role="navigation" aria-label={label} value={value} tabs={tabs.map((t) => ({ value: t.value, href: t.href, label: t.label, count: t.count }))} />;
}
