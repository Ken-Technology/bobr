// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SectionHeader opens every tab of a section: the section's icon and name, its tabs with this one
// on (none when the section has one), and the page's actions. A page that passes tabs draws those in
// place of the section's own, also in a one-tab section. Its breadcrumb line, under the shell, is the
// project and the section on the section's first tab ("demo / Calls") and the tab after them on another
// ("demo / Calls / Traces"). A Settings page is named by its own label: the Settings menu beside it lists the
// section's tabs. SubTabs is the row under it for a tab that has parts of its own.
import type { ReactNode } from 'react';
import { useSession } from '../session/session';
import { PageHeader, Tabs } from '../ui/kit';
import { href } from './route';
import { sectionOf, SETTINGS, visibleTabs } from './sections';
import './sections.css';

export function SectionHeader({ tab, actions, tabs }: { tab: string; actions?: ReactNode; tabs?: ReactNode }) {
  const s = useSession();
  const section = sectionOf(tab);
  if (!section) return <PageHeader title={tab} tabs={tabs} actions={actions} />;
  // Settings is a page of its own: the menu beside the page lists its tabs, so the header names the page, and
  // the shell's crumbs, the project and "Settings", stand over it.
  if (section === SETTINGS) {
    const name = section.tabs.find((t) => t.path === tab)!.label;
    return <PageHeader icon={section.icon} title={name} tabs={tabs} actions={actions} />;
  }
  const own = visibleTabs(section, s).map((t) => ({ value: t.path, label: t.label, href: href(t.path) }));
  // A section the person sees one tab of is that page: its name is the title, and a lone tab under it would say it
  // twice.
  const drawn = tabs ?? (own.length > 1 ? <Tabs className="sec-tabs" role="navigation" aria-label={section.label} value={tab} tabs={own} /> : undefined);
  // On the first tab the person sees, the page's name is the section's. On another it is the tab's, which
  // puts the section before it in the breadcrumb line as a link; the title stays the section's.
  const here = own.find((t) => t.value === tab);
  const label = here && here !== own[0] ? here.label : undefined;
  return <PageHeader icon={section.icon} title={section.label} label={label} tabs={drawn} actions={actions} />;
}

export function SubTabs({ label, value, tabs }: { label: string; value: string; tabs: { value: string; label: string; href: string }[] }) {
  return <Tabs className="subnav" role="navigation" aria-label={label} value={value} tabs={tabs} />;
}
