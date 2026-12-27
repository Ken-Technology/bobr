// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The frame every screen lives in: the sidebar on the canvas, one main card, and on a phone the
// bottom bar with its More sheet.
import { Fragment, type ReactNode, type RefObject, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { count } from '../lib/format';
import { type Session, useSession } from '../session/session';
import { EmptyState, HeaderRoot, Icon, Kbd, Mark, PageHeader, Segmented } from '../ui/kit';
import { toast } from '../ui/Toast';
import { ShellPalette } from './palette';
import { remember } from './recent';
import { redirectFor } from './redirects';
import { href, replaceHash, useRoute } from './route';
import { findScreen } from './screens';
import { SectionHeader } from './SectionHeader';
import { phoneBar, SECTIONS, SETTINGS, type Section, sectionOf, visibleTabs } from './sections';
import { type Theme, useTheme } from './theme';

// The sidebar lists the sections of web/src/shell/sections.ts (docs/web.md) in their groups, with a
// divider between two groups; Settings stays the footer link. The phone bar holds the four lowest bar
// ranks, and its More sheet Search and the rest.

// shown is the sections with a tab the signed-in role sees: a tab with a role needs it or higher.
function shown(s: Session): Section[] {
  return SECTIONS.filter((x) => visibleTabs(x, s).length > 0);
}

// first is where a section's link goes: its first tab the person sees.
function first(x: Section, s: Session): string {
  return href(visibleTabs(x, s)[0]?.path ?? x.tabs[0].path);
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

// useMenu is a menu's open state and the box it lives in: a press outside the box or Escape closes it.
// Escape puts the focus back on the box's button, which the closing menu would take with it.
function useMenu(): [boolean, (open: boolean) => void, RefObject<HTMLDivElement | null>] {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      setOpen(false);
      box.current?.querySelector('button')?.focus();
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);
  return [open, setOpen, box];
}

// Project is the head of the sidebar: the mark, "bobr" and the project. A sign-in is one project, so its
// menu switches nothing: it names the project and copies the name. The API has no project id.
function Project() {
  const s = useSession();
  const [open, setOpen, box] = useMenu();
  const project = s.principal!.project;
  const copy = () => {
    setOpen(false);
    box.current?.querySelector('button')?.focus();
    void navigator.clipboard.writeText(project).then(
      () => toast('Project name copied'),
      () => toast({ message: 'The browser did not let bobr copy the name.', tone: 'fail' }),
    );
  };
  return (
    <div className="proj-wrap" ref={box}>
      <button type="button" className="proj-btn" aria-label={`Project ${project}`} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Mark size={20} />
        <span className="word">bobr</span>
        <span className="sep">/</span>
        <span className="pname">{project}</span>
        <Icon name="chev" size={14} />
      </button>
      {open && (
        <div className="menu down" role="menu" aria-label="Project">
          <div className="menu-info">
            <span className="proj">{project}</span>
            <span className="name">Project</span>
          </div>
          {/* A browser that gives the page no clipboard gets no copy line. */}
          {navigator.clipboard && (
            <>
              <div className="menu-sep" />
              <button type="button" role="menuitem" className="menu-row" onClick={copy}>
                <Icon name="copy" />Copy project name
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}

const MAC = /Mac|iPhone|iPad/.test(navigator.platform);

// SearchEntry opens the palette. The keys beside it are a hint for the eye; aria-keyshortcuts says them.
function SearchEntry({ onOpen }: { onOpen(): void }) {
  return (
    <button type="button" className="side-search" aria-keyshortcuts="Meta+K Control+K" onClick={onOpen}>
      <Icon name="search" />
      <span>Search</span>
      <Kbd aria-hidden="true">{MAC ? '⌘' : 'Ctrl'}</Kbd>
      <Kbd aria-hidden="true">K</Kbd>
    </button>
  );
}

// Person is the footer's avatar, name and role; a click opens the menu with Sign out.
function Person() {
  const s = useSession();
  const [open, setOpen, box] = useMenu();
  const p = s.principal!;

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

function NavLink({ x, on }: { x: Section; on: boolean }) {
  const s = useSession();
  const n = x.useCount?.();
  return (
    <a className={on ? 'nv on' : 'nv'} href={first(x, s)} aria-current={on ? 'page' : undefined}>
      <Icon name={x.icon} />
      <span>{x.label}</span>
      {n ? <b className="count">{count(n)}</b> : null}
    </a>
  );
}

// SheetLink is a section's row in the More sheet, with its number as the sidebar draws it.
function SheetLink({ x, onClose }: { x: Section; onClose(): void }) {
  const s = useSession();
  const n = x.useCount?.();
  return (
    <a href={first(x, s)} onClick={onClose}>
      <Icon name={x.icon} />
      {x.label}
      {n ? <b className="count">{count(n)}</b> : null}
    </a>
  );
}

// CountDot is a dot on a phone bar entry (a section, or More for the sections in its sheet) while it has a number,
// such as open Inbox items; the page says the number, the dot only says to look.
function CountDot({ useCount }: { useCount: () => number | undefined }) {
  return useCount() ? <i className="tb-dot" aria-hidden="true" /> : null;
}

// MoreSheet is the phone's list: Search, then the sections off the bar. Only the list scrolls, fading at the
// bottom while more of it is below; the theme switch and Sign out stay pinned under it. Escape closes
// it through onEscape, which puts the focus back on the button that opened it.
function MoreSheet({ sections, onClose, onEscape, onSearch }: { sections: Section[]; onClose(): void; onEscape(): void; onSearch(): void }) {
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
          <button type="button" className="row" onClick={onSearch}>
            <Icon name="search" />
            Search
          </button>
          {sections.map((x) => <SheetLink key={x.key} x={x} onClose={onClose} />)}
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

// Placeholder is the page for a path no screen claims: a tab with no screen yet, or nothing.
function Placeholder({ path }: { path: string }) {
  if (sectionOf(path)) {
    return (
      <>
        <SectionHeader tab={path} />
        <EmptyState title="Not in this build yet" />
      </>
    );
  }
  return (
    <>
      <PageHeader title="Not found" />
      <EmptyState title="Nothing here" action={<a className="link" href={href('inbox')}>Go to Inbox</a>} />
    </>
  );
}

export function Shell() {
  const s = useSession();
  const route = useRoute();
  const [more, setMore] = useState(false);
  const [palette, setPalette] = useState(false);
  const moreButton = useRef<HTMLButtonElement>(null);
  const moved = redirectFor(route);
  // An old address goes to its new place before anything draws.
  useLayoutEffect(() => {
    if (moved) replaceHash(moved);
  }, [moved]);
  const screen = moved ? undefined : findScreen(route.path);
  const section = sectionOf(screen?.nav ?? route.path);
  const active = section?.key;
  const sections = shown(s);
  const bar = phoneBar(sections);
  const phoneMore: Section[] = [...sections.filter((x) => !bar.includes(x)), SETTINGS];

  // A new page closes the More sheet.
  useEffect(() => setMore(false), [route.path]);

  // Cmd+K, or Ctrl+K, opens the palette from anywhere, and closes it again.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'k') return;
      e.preventDefault();
      setPalette((open) => !open);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Every page's header starts its breadcrumb line at the section the page is in, and tells the shell
  // when it is an object's page, which the palette lists under Recently viewed.
  const project = s.principal!.project;
  const viewed = useCallback((v: { href: string; label: string }) => remember(project, v), [project]);
  const rootHref = section && first(section, s);
  const header = useMemo(
    () => ({ root: section && rootHref ? { label: section.label, href: rootHref } : undefined, viewed }),
    [section, rootHref, viewed],
  );

  // An address on its way to its new place draws nothing.
  let page: ReactNode = null;
  if (screen) page = screen.render(route.rest, route.query);
  else if (!moved) page = <Placeholder path={route.path} />;

  return (
    <div className="app">
      <aside className="side">
        <Project />
        <SearchEntry onOpen={() => setPalette(true)} />
        <nav className="nav" aria-label="Sections">
          {sections.map((x, i) => (
            <Fragment key={x.key}>
              {i > 0 && x.group !== sections[i - 1].group && <hr className="nav-div" />}
              <NavLink x={x} on={active === x.key} />
            </Fragment>
          ))}
        </nav>
        <div className="side-foot">
          <NavLink x={SETTINGS} on={active === SETTINGS.key} />
          <Person />
        </div>
      </aside>

      <main className="main">
        <HeaderRoot.Provider value={header}>
          <section className="view" key={route.path}>{page}</section>
        </HeaderRoot.Provider>
      </main>

      <nav className="tabbar" aria-label="Sections on phone">
        {bar.map((x) => (
          <a key={x.key} href={first(x, s)} className={active === x.key ? 'on' : undefined} aria-current={active === x.key ? 'page' : undefined}>
            <Icon name={x.icon} size={20} />
            {x.label}
            {x.useCount && <CountDot useCount={x.useCount} />}
          </a>
        ))}
        <button
          ref={moreButton}
          type="button"
          className={more || phoneMore.some((x) => x.key === active) ? 'on' : undefined}
          aria-expanded={more}
          onClick={() => setMore(!more)}
        >
          <Icon name="more" size={20} />
          More
          {phoneMore.map((x) => x.useCount && <CountDot key={x.key} useCount={x.useCount} />)}
        </button>
      </nav>
      {more && (
        <MoreSheet
          sections={phoneMore}
          onClose={() => setMore(false)}
          onEscape={() => {
            setMore(false);
            moreButton.current?.focus();
          }}
          onSearch={() => {
            setMore(false);
            setPalette(true);
          }}
        />
      )}
      <ShellPalette open={palette} onClose={() => setPalette(false)} />
    </div>
  );
}
