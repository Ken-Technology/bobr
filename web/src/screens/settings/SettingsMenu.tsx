// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Settings is a page of its own: while one of its tabs is open the shell draws SettingsMenu where the sidebar
// is, and SettingsPicker, a row with a picker, above the page on a phone. Both list the Settings tabs the person
// sees under their group's heading, in the order of shell/sections.ts, and both start with "Back to app", which
// opens the last page the person was on outside Settings. The shell keeps that address with rememberBack, in
// sessionStorage['bobr-back'], beside who it was kept for: it is the browser tab's own, a reload in Settings
// keeps it, and the next person who signs in on the tab does not get it. This folder is no screen (it has no
// index.tsx): the shell draws these two, and the seven Settings pages are in their own folders.
import { href, navigate } from '../../shell/route';
import type { Tab } from '../../shell/sections';
import { Button, Icon } from '../../ui/kit';
import './settings.css';

const KEY = 'bobr-back';
const LANDING = '#/';

// rememberBack keeps hash, the address of a page outside Settings, for who ("<project>/<name>").
export function rememberBack(who: string, hash: string): void {
  try {
    sessionStorage.setItem(KEY, JSON.stringify({ who, to: hash.startsWith('#/') ? hash : LANDING }));
  } catch {
    // A browser that blocks storage: Back to app opens the landing page.
  }
}

// backHref is where "Back to app" goes for who: the address kept for them, or the landing page.
export function backHref(who: string): string {
  try {
    const kept = JSON.parse(sessionStorage.getItem(KEY) ?? 'null') as { who?: unknown; to?: unknown } | null;
    if (kept && typeof kept === 'object' && kept.who === who && typeof kept.to === 'string' && kept.to.startsWith('#/')) return kept.to;
  } catch {
    // Nothing kept, or not what this file wrote.
  }
  return LANDING;
}

export interface MenuGroup { label: string; tabs: Tab[] }

// menuGroups puts the tabs under their headings: a new group starts where a tab's group differs from the one
// before. A tab with no group makes a group with no heading.
export function menuGroups(tabs: Tab[]): MenuGroup[] {
  const out: MenuGroup[] = [];
  for (const t of tabs) {
    const label = t.group ?? '';
    const last = out.at(-1);
    if (last && last.label === label) last.tabs.push(t);
    else out.push({ label, tabs: [t] });
  }
  return out;
}

interface MenuProps {
  tabs: Tab[]; // the Settings tabs the person sees, in order
  current: string; // the path of the open tab
  back: string; // where "Back to app" goes
}

// SettingsMenu stands where the sidebar is while Settings is open.
export function SettingsMenu({ tabs, current, back }: MenuProps) {
  return (
    <aside className="side stg-side">
      <a className="stg-back" href={back}>
        <Icon name="arrowl" />
        Back to app
      </a>
      <nav className="stg-nav" aria-label="Settings">
        {menuGroups(tabs).map((g, i) => (
          <div key={`${i} ${g.label}`} className="stg-grp" role="group" aria-label={g.label || undefined}>
            {g.label && <div className="stg-g" aria-hidden="true">{g.label}</div>}
            {g.tabs.map((t) => (
              <a key={t.path} className={t.path === current ? 'nv on' : 'nv'} href={href(t.path)} aria-current={t.path === current ? 'page' : undefined}>
                <span>{t.label}</span>
              </a>
            ))}
          </div>
        ))}
      </nav>
    </aside>
  );
}

// SettingsPicker is the menu on a phone: one row above the page.
export function SettingsPicker({ tabs, current, back }: MenuProps) {
  return (
    <div className="stg-pick">
      <Button href={back} icon="arrowl">Back to app</Button>
      {/* The kit's Select takes no option groups, so this is the native select in its classes. */}
      <select className="input sel-in" aria-label="Settings section" value={current} onChange={(e) => navigate(href(e.target.value))}>
        {menuGroups(tabs).map((g, i) => (
          <optgroup key={`${i} ${g.label}`} label={g.label}>
            {g.tabs.map((t) => <option key={t.path} value={t.path}>{t.label}</option>)}
          </optgroup>
        ))}
      </select>
    </div>
  );
}
