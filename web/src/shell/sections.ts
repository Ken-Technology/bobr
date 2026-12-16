// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The sidebar's sections and each one's tabs. A tab is a screen's path, one word: #/<path>. A screen
// that is not a tab (one budget, the prompt editor) names the tab it belongs to in its ScreenDef's
// nav. To add a tab, add a line here and a screen with that path; docs/web.md has the rules.
import type { Role4Key } from '../api/types';
import { useInboxCount } from '../screens/inbox/count';
import { can, type Session } from '../session/session';
import type { IconName } from '../ui/icons';

export interface Tab {
  path: string; // the screen it opens, #/<path>
  label: string; // the text on the tab
  role?: Role4Key; // the lowest role that sees the tab, as the API's role check for its reads; absent is every role
}

export interface Section {
  key: string;
  label: string; // the text in the sidebar and the title of the section's header
  icon: IconName;
  bar?: boolean; // also on the phone's bottom bar; at most four sections set it
  tabs: Tab[]; // in order; the sidebar link opens the first one the person sees
  useCount?: () => number | undefined; // a number on the sidebar link, such as unread items; a hook
}

export const SECTIONS: Section[] = [
  // The landing page. Not on the phone bar, which is full: on a phone it is the first line of More.
  { key: 'inbox', label: 'Inbox', icon: 'bell', tabs: [{ path: 'inbox', label: 'Inbox' }], useCount: useInboxCount },
  {
    key: 'spend', label: 'Spend', icon: 'spend', bar: true,
    tabs: [
      { path: 'spend', label: 'Overview' },
      { path: 'budgets', label: 'Budgets' },
      { path: 'keys', label: 'Keys and agents' },
      { path: 'tenants', label: 'Tenants' },
    ],
  },
  {
    key: 'operations', label: 'Operations', icon: 'ops', bar: true,
    tabs: [
      { path: 'operations', label: 'Operations' },
      { path: 'prompts', label: 'Prompts' },
      { path: 'experiments', label: 'Experiments' },
    ],
  },
  {
    key: 'models', label: 'Models', icon: 'model', bar: true,
    tabs: [
      { path: 'models', label: 'Models' },
      { path: 'vendors', label: 'Vendors' },
      { path: 'catalog', label: 'Catalog' },
      { path: 'capacity', label: 'Capacity' }, // until the model and vendor pages show load
    ],
  },
  {
    key: 'evals', label: 'Evals', icon: 'eval',
    tabs: [
      { path: 'evals', label: 'Runs' },
      { path: 'suites', label: 'Suites' },
      { path: 'judges', label: 'Judges' },
      { path: 'labels', label: 'Labels' },
      { path: 'datasets', label: 'Datasets' },
    ],
  },
  {
    key: 'calls', label: 'Calls', icon: 'calls', bar: true,
    tabs: [
      { path: 'calls', label: 'Calls' },
      { path: 'traces', label: 'Traces' },
      { path: 'analytics', label: 'Analytics' },
      { path: 'batch', label: 'Batch' },
      { path: 'cache', label: 'Cache' },
    ],
  },
];

// SETTINGS is the link at the sidebar's foot, and the last line of the phone's More sheet.
export const SETTINGS: Section = {
  key: 'settings', label: 'Settings', icon: 'settings',
  tabs: [
    { path: 'settings', label: 'Project' },
    { path: 'access', label: 'Access' },
    { path: 'upstream', label: 'Upstream changes' },
    { path: 'alerts', label: 'Notifications' },
    { path: 'observability', label: 'Integrations' },
    { path: 'export', label: 'Export' }, // last
  ],
};

export const ALL_SECTIONS: Section[] = [...SECTIONS, SETTINGS];

// sectionOf is the section that has the tab.
export function sectionOf(tab: string): Section | undefined {
  return ALL_SECTIONS.find((s) => s.tabs.some((t) => t.path === tab));
}

// visibleTabs is the section's tabs the signed-in role sees.
export function visibleTabs(section: Section, s: Session): Tab[] {
  return section.tabs.filter((t) => !t.role || can(s, t.role));
}
