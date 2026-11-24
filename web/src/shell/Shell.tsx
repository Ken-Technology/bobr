// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The frame every screen lives in: the sidebar on the canvas, one main card, and on a phone the
// bottom bar with its More sheet.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { useSession } from '../session/session';
import { EmptyState, Icon, type IconName, Mark, PageHeader, Segmented } from '../ui/kit';
import { href, useRoute } from './route';
import { findScreen } from './screens';
import { type Theme, useTheme } from './theme';

interface Entry { path: string; label: string; icon: IconName }

const NAV: Entry[] = [
  { path: 'spend', label: 'Spend', icon: 'spend' },
  { path: 'operations', label: 'Operations', icon: 'ops' },
  { path: 'models', label: 'Models', icon: 'model' },
  { path: 'vendors', label: 'Vendors', icon: 'vendor' },
  { path: 'calls', label: 'Calls', icon: 'calls' },
];
const SETTINGS: Entry = { path: 'settings', label: 'Settings', icon: 'settings' };
const ENTRIES = [...NAV, SETTINGS];
const entry = (path: string) => ENTRIES.find((e) => e.path === path)!;
const PHONE_BAR = ['spend', 'operations', 'models', 'calls'].map(entry);
const PHONE_MORE = ['vendors', 'settings'].map(entry);

const ROLES = { call: 'Call', read: 'Read', change: 'Change', admin: 'Admin' } as const;

// initials are two letters for the avatar: "Ana Moss" is AM, "ana@example.com" is AN.
export function initials(name: string): string {
  const words = name.split('@')[0].split(/[^\p{L}\p{N}]+/u).filter(Boolean);
  const two = words.length > 1 ? words[0][0] + words[1][0] : (words[0] ?? '?').slice(0, 2);
  return two.toUpperCase();
}

function ThemeSwitch({ iconOnly }: { iconOnly?: boolean }) {
  const [theme, setTheme] = useTheme();
  return (
    <Segmented<Theme>
      label="Theme"
      iconOnly={iconOnly}
      value={theme}
      onChange={setTheme}
      options={[
        { value: 'light', title: 'Light theme', label: <><Icon name="sun" size={14} />{!iconOnly && 'Light'}</> },
        { value: 'dark', title: 'Dark theme', label: <><Icon name="moon" size={14} />{!iconOnly && 'Dark'}</> },
      ]}
    />
  );
}

// Person is the footer's avatar, name and role; a click opens the menu with Sign out.
function Person() {
  const s = useSession();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const p = s.principal!;

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  return (
    <div className="me" ref={box}>
      <button type="button" className="me-btn" aria-label="Account" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="avatar" aria-hidden="true">{initials(p.name)}</span>
        <span className="who">
          <b>{p.name}</b>
          {s.roleKnown && <small>{ROLES[p.role]}</small>}
        </span>
      </button>
      <ThemeSwitch iconOnly />
      {open && (
        <div className="menu" role="menu" aria-label="Account">
          <div className="menu-info">
            <span className="proj"><span className="dot" />{p.project}</span>
            <span className="name">{p.name}</span>
          </div>
          <div className="menu-sep" />
          <button type="button" role="menuitem" className="menu-row" onClick={() => void s.signOut()}>
            <Icon name="logout" />Sign out
          </button>
        </div>
      )}
    </div>
  );
}

function NavLink({ e, on }: { e: Entry; on: boolean }) {
  return (
    <a className={on ? 'nv on' : 'nv'} href={href(e.path)} aria-current={on ? 'page' : undefined}>
      <Icon name={e.icon} />
      <span>{e.label}</span>
    </a>
  );
}

// Placeholder is the page for a path no screen claims.
function Placeholder({ path }: { path: string }) {
  const e = ENTRIES.find((x) => x.path === path);
  if (e) {
    return (
      <>
        <PageHeader icon={e.icon} title={e.label} />
        <EmptyState title="Not in this build yet" />
      </>
    );
  }
  return (
    <>
      <PageHeader title="Not found" />
      <EmptyState title="Nothing here" action={<a className="link" href={href('spend')}>Go to Spend</a>} />
    </>
  );
}

export function Shell() {
  const s = useSession();
  const route = useRoute();
  const [more, setMore] = useState(false);
  const screen = findScreen(route.path);
  const active = screen?.nav ?? route.path;

  // A new page closes the More sheet.
  useEffect(() => setMore(false), [route.path]);

  let page: ReactNode;
  if (screen) page = screen.render(route.rest, route.query);
  else page = <Placeholder path={route.path} />;

  return (
    <div className="app">
      <aside className="side">
        <div className="brand">
          <Mark size={20} />
          <span className="word">bobr</span>
          <span className="proj" title="Project"><span className="dot" />{s.principal!.project}</span>
        </div>
        <nav className="nav" aria-label="Sections">
          {NAV.map((e) => <NavLink key={e.path} e={e} on={active === e.path} />)}
        </nav>
        <div className="side-foot">
          <NavLink e={SETTINGS} on={active === SETTINGS.path} />
          <Person />
        </div>
      </aside>

      <main className="main">
        <section className="view" key={route.path}>{page}</section>
      </main>

      <nav className="tabbar" aria-label="Sections on phone">
        {PHONE_BAR.map((e) => (
          <a key={e.path} href={href(e.path)} className={active === e.path ? 'on' : undefined} aria-current={active === e.path ? 'page' : undefined}>
            <Icon name={e.icon} size={20} />
            {e.label}
          </a>
        ))}
        <button
          type="button"
          className={more || PHONE_MORE.some((e) => e.path === active) ? 'on' : undefined}
          aria-expanded={more}
          onClick={() => setMore(!more)}
        >
          <Icon name="more" size={20} />
          More
        </button>
      </nav>
      {more && (
        <>
          <div className="scrim on" onClick={() => setMore(false)} />
          <div className="sheet on" role="dialog" aria-label="More">
            {PHONE_MORE.map((e) => (
              <a key={e.path} href={href(e.path)} onClick={() => setMore(false)}>
                <Icon name={e.icon} />
                {e.label}
              </a>
            ))}
            <div className="thm">
              <span>Theme</span>
              <ThemeSwitch />
            </div>
            <button type="button" className="row" onClick={() => void s.signOut()}>
              <Icon name="logout" />
              Sign out
            </button>
          </div>
        </>
      )}
    </div>
  );
}
