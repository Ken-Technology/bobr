// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The frame every screen lives in: the sidebar on the canvas, one main card, and on a phone the
// bottom bar with its More sheet.
import { type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { can, type Session, useSession } from '../session/session';
import { EmptyState, Icon, type IconName, Mark, PageHeader, Segmented } from '../ui/kit';
import { href, useRoute } from './route';
import { findScreen, type NavEntry, navEntries } from './screens';
import { type Theme, useTheme } from './theme';

interface Entry { path: string; label: string; icon: IconName }

// The sidebar lists navEntries, which each screen folder adds to (docs/web.md); Settings stays
// the footer link. The phone bar holds the entries with bar, and its More sheet the rest.
const SETTINGS: Entry = { path: 'settings', label: 'Settings', icon: 'settings' };
const ENTRIES: Entry[] = [...navEntries, SETTINGS];

// shown is the entries the signed-in role sees: an entry with a role needs it or higher.
function shown(s: Session): NavEntry[] {
  return navEntries.filter((e) => !e.role || can(s, e.role));
}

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
          <small>{ROLES[p.role]}</small>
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

// MoreSheet is the phone's list of the entries off the bar. Only the list scrolls, fading at the
// bottom while more of it is below; the theme switch and Sign out stay pinned under it. Escape closes
// it through onEscape, which puts the focus back on the button that opened it.
function MoreSheet({ entries, onClose, onEscape }: { entries: Entry[]; onClose(): void; onEscape(): void }) {
  const s = useSession();
  const list = useRef<HTMLDivElement>(null);
  const [below, setBelow] = useState(false);
  const measure = () => {
    const el = list.current;
    if (el) setBelow(el.scrollHeight - el.scrollTop - el.clientHeight > 1);
  };
  useLayoutEffect(() => {
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, []);
  // The sheet hears Escape wherever the focus is, and first: it listens on window in the capture
  // phase and stops the key there, so a panel open under the sheet (a call, a trace) stays open.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      onEscape();
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onEscape]);
  return (
    <>
      <div className="scrim on" onClick={onClose} />
      <div className="sheet on" role="dialog" aria-label="More">
        <div ref={list} className={below ? 'sheet-list fade' : 'sheet-list'} onScroll={measure}>
          {entries.map((e) => (
            <a key={e.path} href={href(e.path)} onClick={onClose}>
              <Icon name={e.icon} />
              {e.label}
            </a>
          ))}
        </div>
        <div className="sheet-foot">
          <ThemeSwitch />
          <span className="sp" />
          <button type="button" className="row" onClick={() => void s.signOut()}>
            <Icon name="logout" />
            Sign out
          </button>
        </div>
      </div>
    </>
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
  const moreButton = useRef<HTMLButtonElement>(null);
  const screen = findScreen(route.path);
  const active = screen?.nav ?? route.path;
  const entries = shown(s);
  const phoneBar = entries.filter((e) => e.bar);
  const phoneMore: Entry[] = [...entries.filter((e) => !e.bar), SETTINGS];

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
          {entries.map((e) => <NavLink key={e.path} e={e} on={active === e.path} />)}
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
        {phoneBar.map((e) => (
          <a key={e.path} href={href(e.path)} className={active === e.path ? 'on' : undefined} aria-current={active === e.path ? 'page' : undefined}>
            <Icon name={e.icon} size={20} />
            {e.label}
          </a>
        ))}
        <button
          ref={moreButton}
          type="button"
          className={more || phoneMore.some((e) => e.path === active) ? 'on' : undefined}
          aria-expanded={more}
          onClick={() => setMore(!more)}
        >
          <Icon name="more" size={20} />
          More
        </button>
      </nav>
      {more && (
        <MoreSheet
          entries={phoneMore}
          onClose={() => setMore(false)}
          onEscape={() => {
            setMore(false);
            moreButton.current?.focus();
          }}
        />
      )}
    </div>
  );
}
