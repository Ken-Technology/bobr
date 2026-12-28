// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The frame every screen lives in: the sidebar on the canvas, one main card, and on a phone the
// bottom bar with its More sheet. While a Settings page is open, the sidebar and the bar give way to
// the Settings menu and its picker (../screens/settings/SettingsMenu.tsx).
import {
  type FocusEvent, Fragment, type KeyboardEvent as ReactKeyboardEvent, type ReactNode, type RefObject, useCallback, useEffect, useLayoutEffect, useMemo, useRef,
  useState,
} from 'react';
import { count } from '../lib/format';
import { usePhone } from '../lib/usePhone';
import { SettingsMenu, SettingsPicker } from '../screens/settings/SettingsMenu';
import { type Session, useSession } from '../session/session';
import { copyText } from '../ui/copyByField';
import { Button, EmptyState, HeaderRoot, Icon, IconButton, type IconName, Kbd, Mark, PageHeader, Segmented } from '../ui/kit';
import { toast } from '../ui/Toast';
import { backHref, rememberBack } from './back';
import { claimed } from './claims';
import { SectionCounts } from './counts';
import { goneOf } from './gone';
import { ShellPalette } from './palette';
import { forget, moved as movedRecent, pageOf, remember } from './recent';
import { redirectFor } from './redirects';
import { href, onReplaced, parseHash, replaceHash, useRoute } from './route';
import { findScreen, navOf, pageKey } from './screens';
import { SectionHeader } from './SectionHeader';
import { phoneBar, SECTIONS, SETTINGS, type Section, sectionOf, visibleTabs } from './sections';
import { type Theme, useTheme } from './theme';
import './shell.css';

// The sidebar lists the sections of web/src/shell/sections.ts (docs/web.md) in their groups, with a
// divider between two groups; Settings stays the footer link. The phone bar holds the four lowest bar
// ranks, and its More sheet Search and the rest.
// While Settings is open neither is drawn: see SettingsMenu.tsx.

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

// ThemeSwitch is the theme as a segmented control with its words, for the phone's More sheet.
function ThemeSwitch() {
  const [theme, setTheme] = useTheme();
  return (
    <Segmented<Theme>
      label="Theme"
      value={theme}
      onChange={setTheme}
      options={[
        { value: 'light', title: 'Light theme', label: <><Icon name="sun" size={14} />Light</> },
        { value: 'dark', title: 'Dark theme', label: <><Icon name="moon" size={14} />Dark</> },
      ]}
    />
  );
}

// ThemeRow is the theme switch as a line of the account menu: two choices of the menu, drawn as the
// segmented control. Picking one leaves the menu open, so the person sees the theme they picked.
function ThemeRow() {
  const [theme, setTheme] = useTheme();
  const choice = (value: Theme, icon: IconName, title: string) => (
    <button type="button" role="menuitemradio" aria-checked={theme === value} aria-label={title} title={title} className={theme === value ? 'on' : undefined} onClick={() => setTheme(value)}>
      <Icon name={icon} size={14} />
    </button>
  );
  return (
    <div className="menu-theme" role="group" aria-label="Theme">
      <span aria-hidden="true">Theme</span>
      <span className="seg ic">
        {choice('light', 'sun', 'Light theme')}
        {choice('dark', 'moon', 'Dark theme')}
      </span>
    </div>
  );
}

const TYPEAHEAD_MS = 500;

interface Menu {
  open: boolean;
  setOpen(open: boolean): void;
  box: RefObject<HTMLDivElement | null>; // the element that holds the button and the menu
  close(): void; // closes it and puts the focus back on its button
  onKeyDown(e: ReactKeyboardEvent): void; // for the box
  onBlur(e: FocusEvent): void; // for the box
}

// useMenu is a menu's open state, the box it lives in and its keys. Opening moves the focus to the first
// line, or to the last when ArrowUp on the button opened it. ArrowDown and ArrowUp walk the lines around
// the ends, Home and End go to the first and the last, and a typed letter goes to the next line that
// starts with it, or with the letters typed in a row. Escape closes it and puts the focus back on its
// button, without reaching a panel open under it. A press outside the box closes it, and so does the
// focus moving to anything outside (Tab, the other menu, the palette), so one menu is open at a time.
function useMenu(): Menu {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const start = useRef<'first' | 'last'>('first');
  const typed = useRef({ text: '', at: 0 });
  const lines = () => [...(box.current?.querySelectorAll<HTMLElement>('[role="menuitem"],[role="menuitemradio"]') ?? [])];
  const close = useCallback(() => {
    setOpen(false);
    box.current?.querySelector<HTMLElement>('button[aria-haspopup]')?.focus();
  }, []);

  useEffect(() => {
    if (!open) return;
    const all = lines();
    (start.current === 'last' ? all.at(-1) : all[0])?.focus();
    start.current = 'first';
    const onDown = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const onKeyDown = (e: ReactKeyboardEvent) => {
    if (e.nativeEvent.isComposing) return;
    if (!open) {
      // On the button: the arrows open the menu, as Enter and Space do through its click.
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
      e.preventDefault();
      start.current = e.key === 'ArrowUp' ? 'last' : 'first';
      setOpen(true);
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close();
      return;
    }
    const all = lines();
    if (!all.length) return;
    const at = all.indexOf(document.activeElement as HTMLElement);
    let to: HTMLElement | undefined;
    if (e.key === 'ArrowDown') to = all[(at + 1) % all.length];
    else if (e.key === 'ArrowUp') to = all[(Math.max(at, 0) + all.length - 1) % all.length];
    else if (e.key === 'Home') to = all[0];
    else if (e.key === 'End') to = all.at(-1);
    else if (e.key.length === 1 && e.key !== ' ' && !e.ctrlKey && !e.metaKey && !e.altKey) {
      // A letter soon after another adds to the text, and a line that starts with the text is looked for from
      // this one. One letter alone, or a text no line starts with, looks from the line after this one.
      const now = Date.now();
      const key = e.key.toLowerCase();
      const find = (text: string, from: number) =>
        [...all.slice(from), ...all.slice(0, from)].find((el) => (el.getAttribute('aria-label') ?? el.textContent ?? '').trim().toLowerCase().startsWith(text));
      const text = (now - typed.current.at < TYPEAHEAD_MS ? typed.current.text : '') + key;
      to = text.length > 1 ? find(text, Math.max(at, 0)) : undefined;
      typed.current = { text: to ? text : key, at: now };
      to ??= find(key, at + 1);
      if (!to) return;
    } else return;
    e.preventDefault();
    to?.focus();
  };
  // A press on a line of the menu may take the focus nowhere (a browser that does not focus a pressed
  // button): only the focus arriving outside closes it.
  const onBlur = (e: FocusEvent) => {
    if (open && e.relatedTarget instanceof Node && !box.current?.contains(e.relatedTarget)) setOpen(false);
  };
  return { open, setOpen, box, close, onKeyDown, onBlur };
}

// Project is the head of the sidebar: the mark, "bobr" and the project. A sign-in is one project, so its
// menu switches nothing: it names the project and copies the name. The API has no project id.
function Project() {
  const s = useSession();
  const { open, setOpen, box, close, onKeyDown, onBlur } = useMenu();
  const project = s.principal!.project;
  const copy = () => {
    close();
    // Where the browser gives the page no clipboard (plain http) a field nobody sees takes the name.
    void copyText(project).then((ok) => (ok ? toast('Copied the project name.') : toast({ message: 'The browser did not let bobr copy the name.', tone: 'fail' })));
  };
  return (
    <div className="proj-wrap" ref={box} onKeyDown={onKeyDown} onBlur={onBlur}>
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
            <span className="name">This project</span>
          </div>
          <div className="menu-sep" />
          <button type="button" role="menuitem" className="menu-row" onClick={copy}>
            <Icon name="copy" />Copy project name
          </button>
        </div>
      )}
    </div>
  );
}

const MAC = /Mac|iPhone|iPad/.test(navigator.platform);

// SearchEntry opens the palette. The keys beside it are a hint for the eye; aria-keyshortcuts says them.
function SearchEntry({ onOpen, button }: { onOpen(): void; button: RefObject<HTMLButtonElement | null> }) {
  return (
    <button ref={button} type="button" className="side-search" aria-keyshortcuts="Meta+K Control+K" onClick={onOpen}>
      <Icon name="search" />
      <span>Search</span>
      <Kbd aria-hidden="true">{MAC ? '⌘' : 'Ctrl'}</Kbd>
      <Kbd aria-hidden="true">K</Kbd>
    </button>
  );
}

// Person is the footer's row: the avatar, the whole name and the role, and a chevron. It is one button, so
// the name has the row's width; its menu holds the theme switch and Sign out.
function Person() {
  const s = useSession();
  const { open, setOpen, box, onKeyDown, onBlur } = useMenu();
  const p = s.principal!;

  return (
    <div className="me" ref={box} onKeyDown={onKeyDown} onBlur={onBlur}>
      <button type="button" className="me-btn" aria-label="Account" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className="avatar" aria-hidden="true">{initials(p.name)}</span>
        <span className="who">
          {/* A name longer than the sidebar is cut; the tip has it whole. */}
          <b title={p.name}>{p.name}</b>
          <small>{ROLES[p.role]}</small>
        </span>
        <Icon name="chev" size={14} />
      </button>
      {open && (
        <div className="menu" role="menu" aria-label="Account">
          <ThemeRow />
          <div className="menu-sep" />
          <button type="button" role="menuitem" className="menu-row" onClick={() => void s.signOut()}>
            <Icon name="logout" size={14} />Sign out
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

// SheetLink is a section's row in the More sheet, with its number as the sidebar draws it. on says the open page
// is in this section: the row is marked as the sidebar marks its link.
function SheetLink({ x, on, onClose }: { x: Section; on: boolean; onClose(): void }) {
  const s = useSession();
  const n = x.useCount?.();
  return (
    <a href={first(x, s)} className={on ? 'on' : undefined} aria-current={on ? 'page' : undefined} onClick={onClose}>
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

// MoreSheet is the phone's list: Search, then the sections off the bar, the one the open page is in (active, a
// section's key) marked. Only the list scrolls, fading at the bottom while more of it is below; the theme switch
// and Sign out stay pinned under it. Escape closes it through onEscape, which puts the focus back on the button
// that opened it. Search closes the sheet and opens the palette, which gives the focus to More when it closes.
function MoreSheet({ sections, active, onClose, onEscape, onSearch }: { sections: Section[]; active?: string; onClose(): void; onEscape(): void; onSearch(): void }) {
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
          {sections.map((x) => <SheetLink key={x.key} x={x} on={x.key === active} onClose={onClose} />)}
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

// Placeholder is the page for a path no screen claims: a tab with no screen yet, or nothing. Both are the kit's
// empty state: an icon, a title, one sentence, and the page's one filled button, which leads home. lost is an
// address under a page that the page does not read (#/spend/x, ./claims.ts): no page has it either, and the
// state is marked gone, as a deleted object's page is, so the address is no page to come back to.
function Placeholder({ path, lost }: { path: string; lost?: boolean }) {
  const home = <Button variant="primary" href={href('home')}>Go to Home</Button>;
  if (!lost && sectionOf(path)) {
    return (
      <>
        <SectionHeader tab={path} />
        <EmptyState icon="info" title="Not in this build yet" action={home}>This build of bobr does not draw this page yet.</EmptyState>
      </>
    );
  }
  return (
    <>
      <PageHeader icon="search" title="Not found" />
      <EmptyState gone={lost} icon="search" title="Nothing here" action={home}>No page has this address. The link may be old, or mistyped.</EmptyState>
    </>
  );
}

export function Shell() {
  const s = useSession();
  const route = useRoute();
  const [more, setMore] = useState(false);
  const [palette, setPalette] = useState(false);
  const moreButton = useRef<HTMLButtonElement>(null);
  const searchButton = useRef<HTMLButtonElement>(null);
  const openPalette = useCallback(() => setPalette(true), []);
  const phone = usePhone();
  // The theme follows the device while the person has picked none, and something on the page must read it for
  // that: the switches are in the account menu and the More sheet, which are closed most of the time.
  useTheme();
  const moved = redirectFor(route);
  // An old address goes to its new place before anything draws.
  useLayoutEffect(() => {
    if (moved) replaceHash(moved);
  }, [moved]);
  const screen = moved ? undefined : findScreen(route.path);
  // The tab the page lights: the screen's nav, which may depend on the address (a sheet over the page it was
  // opened from), else the address's own first word.
  const tab = navOf(screen, route);
  const section = sectionOf(tab);
  const active = section?.key;
  const sections = shown(s);
  const bar = phoneBar(sections);
  const phoneMore: Section[] = [...sections.filter((x) => !bar.includes(x)), SETTINGS];
  // Settings is a page of its own: while one of its tabs is open, its menu stands where the sidebar is and a
  // picker where the phone's bar is. settingsTab is the open tab, also for an address below it
  // (#/observability/ingest).
  const inSettings = active === SETTINGS.key;
  const settingsTabs = visibleTabs(SETTINGS, s);
  const settingsTab = tab;

  // A new page closes the More sheet.
  useEffect(() => setMore(false), [route.path]);

  // Cmd+K, or Ctrl+K, opens the palette from anywhere, and closes it again. It closes the More sheet as the
  // sheet's Search row does: left open under the palette, the sheet would take the palette's Escape and move
  // the focus out of its field.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== 'k') return;
      e.preventDefault();
      setMore(false);
      setPalette((open) => !open);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Every page's header starts its breadcrumb line at the project, which opens the first page of the
  // sidebar, then the section the page is in: "demo / Calls" on a section's first tab, "demo / Calls /
  // Traces" on another (SectionHeader), "demo / Operations / support.reply" on an object's page. At the
  // line's end a phone has Search, which the sidebar has on a wider window. A header also tells the shell
  // when it is an object's page, which the palette lists under Recently viewed, for this person only.
  const { project, name: who } = s.principal!;
  // "Back to app" opens the last page outside Settings: the shell keeps the address of each one as it draws it,
  // for this person. route is a new object for each new address, a changed query included.
  const keptFor = `${project}/${who}`;
  useEffect(() => {
    if (!inSettings && !moved) rememberBack(keptFor, window.location.hash);
  }, [inSettings, moved, keptFor, route]);
  const back = inSettings ? backHref(keptFor) : '#/';
  const drawn = useRef(route);
  drawn.current = route;
  // gone is the address of an object's page that said no such object is there: it is no page to come back to.
  const gone = useRef<string | undefined>(undefined);
  // reported is the last thing the page's header told of itself. A header tells once for a name, so a page that
  // turns out to be there after it said it was not is kept from this.
  const reported = useRef<{ href: string; label: string } | undefined>(undefined);
  const viewed = useCallback((v: { href: string; label: string }) => {
    // A header reports the window's address. While a page with unsaved changes holds the person back, that
    // is the page they asked for and not the one drawn, and a page they did not reach is not kept.
    const at = parseHash(v.href);
    if (at.path !== drawn.current.path || at.rest.join('/') !== drawn.current.rest.join('/')) return;
    reported.current = v;
    if (gone.current === pageOf(v.href)) return;
    remember(project, v, undefined, who);
  }, [project, who]);
  // A recently viewed page follows its object. A page that sends itself to another address and says the object was
  // renamed (an object renamed from its page, a former name's page opening under the name it has now) takes what
  // was kept under the old address with it. An address replaced without that word moves nothing: a peek stepping
  // to the next alert is another object.
  useEffect(() => onReplaced((from, to, renamed) => {
    if (renamed) movedRecent(project, from, to, who);
  }), [project, who]);
  // And an object's page that answers that nothing is there (the object was deleted, or renamed somewhere else,
  // or the server answered 404 to the read of it) is dropped the first time it is opened, and not kept while it
  // says so. Every such page marks the state that says so (EmptyState's gone, which ErrorState sets for the 404 of
  // a read the page calls its own), which is all the shell can read of a page: it looks as the page draws and as
  // it changes. Only the page's own object counts (./gone.ts): a page that is there keeps its place when a part
  // inside it is not, such as a trace's step that is gone. A page that stops saying so is there after all (Try
  // again found an object made a moment ago): it is kept again, as its header last reported it.
  const main = useRef<HTMLElement>(null);
  const object = route.rest.length > 0;
  useEffect(() => {
    const el = main.current;
    gone.current = undefined;
    if (!el || !object) return;
    const look = () => {
      const page = pageOf(window.location.hash);
      if (goneOf(el)) {
        gone.current = page;
        forget(project, window.location.hash, who);
      } else if (gone.current !== undefined) {
        gone.current = undefined;
        const last = reported.current;
        if (last && pageOf(last.href) === page) remember(project, last, undefined, who);
      }
    };
    look();
    const seen = new MutationObserver(look);
    seen.observe(el, { childList: true, subtree: true, characterData: true });
    return () => seen.disconnect();
  }, [route, object, project, who]);
  const rootHref = section && first(section, s);
  const home = first(sections[0] ?? SETTINGS, s);
  const header = useMemo(
    () => ({
      project: { label: project, href: home },
      root: section && rootHref ? { label: section.label, href: rootHref } : undefined,
      viewed,
      end: phone ? <IconButton icon="search" label="Search" className="hdr-search" onClick={openPalette} /> : undefined,
    }),
    [project, home, section, rootHref, viewed, phone, openPalette],
  );

  // An address on its way to its new place draws nothing.
  // A page is drawn only at an address it reads all of: the rest of an address no page claims is an unknown
  // address, whatever page its first word names.
  let page: ReactNode = null;
  if (screen && claimed(screen, route.rest)) page = screen.render(route.rest, route.query);
  else if (!moved) page = <Placeholder path={route.path} lost={screen !== undefined} />;

  return (
    <div className="app">
      {inSettings ? (
        <>
          <SettingsMenu tabs={settingsTabs} current={settingsTab} back={back} />
          <SettingsPicker tabs={settingsTabs} current={settingsTab} back={back} />
        </>
      ) : (
        <aside className="side">
          <Project />
          <SearchEntry onOpen={openPalette} button={searchButton} />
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
      )}

      <main className="main" ref={main}>
        <HeaderRoot.Provider value={header}>
          <SectionCounts section={section} open={route.path}>
            {/* A page is drawn anew at each new path, but under a sheet that draws itself over it (ScreenDef over). */}
            <section className="view" key={pageKey(screen, route)}>{page}</section>
          </SectionCounts>
        </HeaderRoot.Provider>
      </main>

      {!inSettings && (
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
      )}
      {!inSettings && more && (
        <MoreSheet
          sections={phoneMore}
          active={active}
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
      <ShellPalette
        open={palette}
        onClose={() => setPalette(false)}
        // What opened it may be gone when it closes (the More sheet's Search row): the focus goes to More on a
        // phone, where the bar shows, and to the sidebar's Search on a wider window.
        returnTo={() => (phone ? moreButton.current : searchButton.current)}
      />
    </div>
  );
}
