// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SectionHeader opens every tab of a section: the section's icon and name, its tabs with this one
// on (none when the section has one), and the page's actions. SubTabs is the row under it for a tab
// that has parts of its own.
import type { ReactNode } from 'react';
import { useSession } from '../session/session';
import { PageHeader, Tabs } from '../ui/kit';
import { href } from './route';
import { sectionOf, visibleTabs } from './sections';
import './sections.css';

export function SectionHeader({ tab, actions }: { tab: string; actions?: ReactNode }) {
  const s = useSession();
  const section = sectionOf(tab);
  if (!section) return <PageHeader title={tab} actions={actions} />;
  const tabs = visibleTabs(section, s).map((t) => ({ value: t.path, label: t.label, href: href(t.path) }));
  // A section the person sees one tab of is that page: its name is the title, and a lone tab under it would say it
  // twice.
  return (
    <PageHeader
      icon={section.icon}
      title={section.label}
      tabs={tabs.length > 1 ? <Tabs className="sec-tabs" role="navigation" aria-label={section.label} value={tab} tabs={tabs} /> : undefined}
      actions={actions}
    />
  );
}

export function SubTabs({ label, value, tabs }: { label: string; value: string; tabs: { value: string; label: string; href: string }[] }) {
  return <Tabs className="subnav" role="navigation" aria-label={label} value={value} tabs={tabs} />;
}
