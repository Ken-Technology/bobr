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
  group?: string; // the heading the tab sits under in the Settings menu (../screens/settings/SettingsMenu.tsx)
  icon?: IconName; // the tab's own icon where it is listed apart from its section (the palette); absent is the section's
}

export interface Section {
  key: string;
  label: string; // the text in the sidebar and the title of the section's header
  icon: IconName;
  group?: 1 | 2 | 3; // the sidebar draws a divider where the group changes
  bar?: number; // the rank on the phone's bottom bar: the four lowest ranks the person sees are on it, in rank order
  tabs: Tab[]; // in order; the sidebar link opens the first one the person sees
  // a number on the sidebar link and the More sheet's row, such as unread items, with a dot on its phone bar link
  // or on More; a hook
  useCount?: () => number | undefined;
}

// One section per block, in the sidebar's order. A task that adds a section or a tab adds its own lines.
export const SECTIONS: Section[] = [
  // group 1
  { key: 'home', label: 'Home', icon: 'home', group: 1, bar: 1, tabs: [{ path: 'home', label: 'Home' }] },
  { key: 'inbox', label: 'Inbox', icon: 'inbox', group: 1, bar: 2, tabs: [{ path: 'inbox', label: 'Inbox' }], useCount: useInboxCount },
  // group 2: what the project is made of
  {
    key: 'agents', label: 'Agents', icon: 'bot', group: 2, bar: 4,
    tabs: [
      { path: 'agents', label: 'Agents' },
      { path: 'keys', label: 'API keys', role: 'admin', icon: 'key' },
      { path: 'people', label: 'People', role: 'admin', icon: 'users' },
    ],
  },
  {
    // rank 5 is on the bar only while fewer than four lower ranks are seen
    key: 'operations', label: 'Operations', icon: 'ops', group: 2, bar: 5,
    tabs: [
      { path: 'operations', label: 'Operations' },
      { path: 'prompts', label: 'Prompts' },
      { path: 'experiments', label: 'Experiments' },
    ],
  },
  {
    key: 'models', label: 'Models', icon: 'model', group: 2,
    tabs: [
      { path: 'models', label: 'Models' },
      { path: 'vendors', label: 'Vendors' },
      { path: 'catalog', label: 'Catalog' },
      // What follows the catalog for the project: its families, and what the catalog would not decide alone.
      { path: 'families', label: 'Families' },
      { path: 'review', label: 'Review' },
    ],
  },
  // group 3: what it does
  {
    key: 'calls', label: 'Calls', icon: 'calls', group: 3, bar: 3,
    tabs: [
      { path: 'calls', label: 'Calls' },
      { path: 'traces', label: 'Traces', icon: 'trace' },
      { path: 'batch', label: 'Batch' },
      { path: 'cache', label: 'Cache' },
    ],
  },
  {
    key: 'monitoring', label: 'Monitoring', icon: 'chart', group: 3,
    tabs: [
      { path: 'dashboards', label: 'Dashboards' },
      { path: 'alerts', label: 'Alerts', icon: 'bell' },
    ],
  },
  {
    key: 'evals', label: 'Evals', icon: 'eval', group: 3,
    tabs: [
      { path: 'evals', label: 'Runs' },
      { path: 'suites', label: 'Suites' },
      { path: 'judges', label: 'Judges' },
      { path: 'labels', label: 'Label queues' },
      { path: 'datasets', label: 'Datasets' },
    ],
  },
  {
    key: 'spend', label: 'Spend', icon: 'dollar', group: 3,
    tabs: [
      { path: 'spend', label: 'Overview' },
      { path: 'budgets', label: 'Budgets' },
      { path: 'tenants', label: 'Tenants' },
    ],
  },
];

// SETTINGS is the link at the sidebar's foot, and the last line of the phone's More sheet. It opens as a page of
// its own: the sidebar gives way to these tabs as a menu, a heading over each group (../screens/settings). The tabs
// are in the menu's order, a group's tabs together. Channels is where notices are sent; the alert rules that send
// to them are Monitoring > Alerts.
export const SETTINGS: Section = {
  key: 'settings', label: 'Settings', icon: 'settings',
  tabs: [
    { path: 'settings', label: 'General', group: 'Project' },
    { path: 'upstream', label: 'Upstream changes', group: 'Project' },
    { path: 'export', label: 'Export', group: 'Project' },
    { path: 'history', label: 'History', group: 'Project' },
    { path: 'access', label: 'Members and roles', group: 'Access' },
    { path: 'channels', label: 'Channels', group: 'Notifications' },
    { path: 'observability', label: 'Observability', group: 'Integrations' },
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

// phoneBar is the sections on the phone's bottom bar: the four lowest ranks, in rank order.
export function phoneBar(sections: Section[]): Section[] {
  return sections.filter((x) => x.bar !== undefined).sort((a, b) => a.bar! - b.bar!).slice(0, 4);
}
