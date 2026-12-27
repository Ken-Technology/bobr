// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The address "Back to app" opens from Settings: the last page the person was on outside it. The shell keeps it
// with rememberBack, in sessionStorage['bobr-back'], beside who it was kept for: it is the browser tab's own, a
// reload in Settings keeps it, and the next person who signs in on the tab does not get it. Signing out removes
// it (forgetBack, which the session calls): the tab outlives the session. It lives here, not with the Settings
// menu that draws the link (../screens/settings/SettingsMenu.tsx), so the session reaches it without a screen.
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

// forgetBack drops the kept address, whoever it was kept for: the tab holds one.
export function forgetBack(): void {
  try {
    sessionStorage.removeItem(KEY);
  } catch {
    // A browser that blocks storage kept nothing.
  }
}
