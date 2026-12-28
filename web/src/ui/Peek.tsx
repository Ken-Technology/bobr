// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Peek is a detail beside its list: a trace, a call, a chart's calls. It is kit's side Panel (so Escape
// and the close button are Panel's, and panels opened over each other still close one at a time) with
// what a list needs in its bar: the record's status, name and id, where the row is in the list, previous and
// next, a link to copy, a link to the full page when the thing has one, and the J and K keys. PeekLayout
// holds a toolbar, the list and its peek.
// A peek does not navigate: it calls onPrev, onNext and onClose and the screen changes the address. A
// screen pushes a history entry when a peek opens and replaces the address on previous and next (and on
// a step or a tab inside it), so Back closes the peek and never replays every row a person moved through.
import { Children, createContext, Fragment, type HTMLAttributes, isValidElement, type ReactElement, type ReactNode, useContext, useId, useLayoutEffect, useState } from 'react';
import { usePhone } from '../lib/usePhone';
import { copyByField, copyText } from './copyByField';
import { Button, Icon, IconButton, IdChip, Kbd, Panel } from './kit';
import { type MoreItem, MoreMenu } from './MoreMenu';
import { toast } from './Toast';
import '../styles/peek.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// TYPING is where a pressed letter is text or a choice, not a move through the list.
const TYPING = 'input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="textbox"], [role="combobox"], [role="listbox"], [role="menu"]';

// OVER is what opens over a page and keeps its own keys: a popover, a menu, a list of choices.
const OVER = '[role="dialog"], [role="menu"], [role="listbox"]';

// PICKED is the row a list marks as the one its peek shows.
const PICKED = ':is([aria-current]:not([aria-current="false"]), [data-active]:not([data-active="false"]))';

// byKeyboard says the keyboard put the focus on el: a mouse press on a row or a button leaves it without
// the focus ring.
function byKeyboard(el: Element | null): el is HTMLElement {
  if (!(el instanceof HTMLElement) || el === document.body) return false;
  try {
    return el.matches(':focus-visible');
  } catch {
    return false;
  }
}

// factsOf is the meta as the facts it holds: each element as it is, each run of text in a part of its own, and
// nothing for what draws nothing. A fragment is its children, so a screen may group the facts as it likes.
// The callback says what it returns: left to be inferred, the element's type is read from whichever JSX types the
// build met first, and the check passed or failed by the order the files were read in.
function factsOf(meta: ReactNode): ReactNode[] {
  return Children.toArray(meta).flatMap((node): ReactNode[] => {
    if (isValidElement<{ children?: ReactNode }>(node)) return node.type === Fragment ? factsOf(node.props.children) : [node];
    return node === '' ? [] : [<span>{node}</span>];
  });
}

// InLayout says a peek is the one a PeekLayout draws beside its list, where it may cover the list and needs a way
// back. A peek drawn inside the layout's list or toolbar is not that one: it floats.
const InLayout = createContext(false);

// Peek draws inside a PeekLayout beside the list: size md is 452px and the list keeps the rest, wide takes
// the rest and the list narrows to its kept columns. Below 1150px it covers the list, and its bar starts
// with a back chevron that closes it. Outside a PeekLayout (or inside its list) it floats over the page as a
// side Panel does, over a scrim that dims the page area and closes the peek on a press; on a phone it is the
// whole screen and has no scrim.
// The record leads the bar, from the left: status (a StatusIcon), the title, idChip (an id as text is drawn
// as a copy chip; a node is drawn as it is) and meta (a start time, a user); then, at the right of the first
// line, position ("2 of 14"), previous and next (with K and J beside them), the caller's actions, Copy link
// (with link or onCopyLink), the link to the full page (with expandHref) and Close. meta is one fact or
// several: each element in it, and each run of text, is a part of the bar of its own, the one that matters
// most first.
// Every peek's bar is this one, at every width: K and J stand beside previous and next wherever the bar has
// room for them, a 452px peek beside its list included. In a bar with room (styles/peek.css: a title's place of
// 720px or more) the status, the title, the id and the facts are one line, the moves at its end, and a long
// title is cut for them. In a narrower bar the id chip and the facts are a second line of the bar, under the
// title and the moves, so the title has the first line's room, no fact is dropped and the id is never cut to
// make room: the chip is as wide as its id, or as its screen holds it, and no narrower. When the first line is
// too narrow the keys go first, then the labels of the actions are cut, then the title, with an ellipsis; the
// position goes only in a very narrow bar, so a narrow peek still says "2 of 46". Close never leaves the bar.
// The moves keep their place from row to row: the end of the first line, whatever the title's length.
// menu is the peek's own actions as data (Edit, Revert, Undo): each is a small button in the bar, before Copy
// link, and on a phone a row of the More menu at the end of the bar, before Copy link's row, so no action
// stands alone on a line under the title. actions is for what is no plain action, a picker or a menu of the
// screen's own; a text button passed there stays on the title's line on a phone, whole.
// On a phone previous and next follow the title too, the id chip and the facts sit under the title, full
// size, a picker among the actions (a
// RangeChip) is its icon alone, and Copy link is a row of the More menu, where its icon has no room. A peek in a layout starts at the top of
// a phone's screen: the page's header is not drawn while it covers the list (styles/peek.css).
// link has the peek copy the link itself and say so: true is the address of the page, which holds the open
// object, and a string is that address. It copies as the id chip beside it does: by the browser's clipboard, and
// by a field nobody sees where the page has no clipboard (plain http on a host that is not localhost) or the
// browser refused it. It says "Copied the link.", or that it could not when neither took the text. No screen
// writes that toast. onCopyLink is for a screen that copies for itself: one that answers the clipboard's own
// promise has the peek say the line once it settles, and where its copy throws or is refused the peek copies the
// page's address by the field, so no peek fails where the id chip copies. One whose onCopyLink answers nothing
// has said so itself, as screens did before the peek owned the line.
// J calls onNext and K onPrev on the peek opened last only, the one Escape would close: one under
// another peek or panel stays as it is. A key typed in a field, held with Ctrl, Cmd or Alt, or already
// used does nothing; neither does one pressed while a dialog or drawer (aria-modal) is open over the
// page, or while the focus is in a popover, a menu or a list of choices that is not the peek itself. A
// missing onPrev or onNext turns its button off: the first and the last row. className "flush" drops the
// body's padding and lays it out as a row, for a tree beside a detail.
// Opened with the keyboard (Enter on a row), it takes the focus to its title; opened with a mouse press
// it leaves the focus where it is. J and K leave the focus where it is inside the peek. When it closes
// with the focus inside it, or on nothing, the focus goes to the row the list marks with aria-current or
// data-active, which is the row shown last, not the one first opened; with no such row, to what had the
// focus on open. Where the peek covers its list (below 1150px) the row takes the focus as soon as the list
// is drawn again.
export function Peek({ title, onClose, onPrev, onNext, position, expandHref, actions, menu, status, idChip, meta, link, onCopyLink, size = 'md', children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  onPrev?(): void;
  onNext?(): void;
  position?: string;
  expandHref?: string;
  actions?: ReactNode;
  menu?: MoreItem[];
  status?: ReactNode;
  idChip?: ReactNode;
  meta?: ReactNode;
  link?: boolean | string;
  onCopyLink?(): void | Promise<unknown>;
  size?: 'md' | 'wide';
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const titleId = useId();
  const inLayout = useContext(InLayout);
  const phone = usePhone();
  const [opener] = useState(() => {
    const el = document.activeElement;
    return { el, keys: byKeyboard(el) };
  });
  // A layout effect, so its undo runs while the peek is still in the page and can tell where the focus is.
  useLayoutEffect(() => {
    const heading = document.getElementById(titleId);
    const peek = heading?.closest<HTMLElement>('.peek');
    if (!heading || !peek) return;
    if (opener.keys && !peek.contains(document.activeElement)) heading.focus({ preventScroll: true });
    return () => {
      const at = document.activeElement;
      if (at && at !== document.body && !peek.contains(at)) return;
      // The list is the layout's own: beside the peek, or under the toolbar in .peek-side.
      const layout = peek.parentElement;
      const shown = layout?.querySelector<HTMLElement>(`:scope > .peek-list ${PICKED}`) ?? layout?.querySelector<HTMLElement>(`:scope > .peek-side > .peek-list ${PICKED}`);
      const from = opener.el instanceof HTMLElement && opener.el !== document.body && opener.el.isConnected ? opener.el : null;
      const to = shown ?? from;
      if (!to) return;
      to.focus();
      if (document.activeElement === to) return;
      // Below 1150px the peek covers its list: the list is not drawn, and takes no focus, until the layout is
      // drawn without the peek, which is right after this. The focus goes to the row then, unless a person
      // has put it somewhere else by then.
      const again = () => {
        const at = document.activeElement;
        if (to.isConnected && (!at || at === document.body)) to.focus();
      };
      queueMicrotask(again);
      if (typeof requestAnimationFrame === 'function') requestAnimationFrame(again);
    };
  }, [titleId, opener]);
  const onKey = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
    if (document.querySelector('[aria-modal="true"]')) return;
    if (e.target instanceof Element) {
      if (e.target.closest(TYPING)) return;
      const over = e.target.closest(OVER);
      if (over && !over.contains(document.getElementById(titleId))) return;
    }
    const move = e.key === 'j' || e.key === 'J' ? onNext : e.key === 'k' || e.key === 'K' ? onPrev : undefined;
    if (!move) return;
    e.preventDefault();
    move();
  };
  const copies = Boolean(link || onCopyLink);
  const copyLink = () => {
    const say = (ok: boolean) => (ok ? toast('Copied the link.') : toast({ message: 'Could not copy the link. Copy it from the address bar.', tone: 'fail' }));
    if (link) {
      void copyText(link === true ? location.href : link).then(say);
      return;
    }
    // The screen's own copy had no clipboard, or was refused it: the field copies the page's address.
    const byField = () => say(copyByField(location.href));
    try {
      const copied = onCopyLink?.();
      if (copied instanceof Promise) copied.then(() => say(true), byField);
    } catch {
      byField();
    }
  };
  // On a phone the peek's own actions and Copy link are the rows of one More menu.
  const own = menu ?? [];
  const folded: MoreItem[] = phone ? [...own, ...(copies ? [{ key: 'copy-link', label: 'Copy link', icon: 'link' as const, run: copyLink }] : [])] : [];
  const moves = Boolean(onPrev || onNext || position);
  const has = (v: ReactNode) => v !== undefined && v !== null && v !== false && v !== '';
  const facts = factsOf(meta);
  const panel = (
    <Panel
      {...rest}
      aria-labelledby={rest['aria-labelledby'] ?? titleId}
      size={size}
      onClose={onClose}
      onKey={onKey}
      className={cx('peek', className)}
      title={
        <>
          <span className="pk-head">
          {inLayout && <IconButton icon="chevl" label="Back to the list" className="pk-back" onClick={onClose} />}
          {has(status) && <span className="pk-st">{status}</span>}
          <span id={titleId} className="pk-t" tabIndex={-1}>{title}</span>
          {has(idChip) && <span className="pk-id">{typeof idChip === 'string' ? <IdChip value={idChip} /> : idChip}</span>}
          </span>
          {facts.length > 0 && <span className="pk-go pk-meta"><span>{facts.map((fact, i) => <Fragment key={i}>{fact}</Fragment>)}</span></span>}
          {position && <span className="pk-go pk-pos"><span>{position}</span></span>}
          {moves && (
            <span className="pk-nav">
              <IconButton icon="chev" label="Previous" className="pk-prev" disabled={!onPrev} onClick={() => onPrev?.()} />
              <span className="pk-go pk-keys" aria-hidden="true"><Kbd>K</Kbd></span>
              <IconButton icon="chev" label="Next" disabled={!onNext} onClick={() => onNext?.()} />
              <span className="pk-go pk-keys" aria-hidden="true"><Kbd>J</Kbd></span>
            </span>
          )}
          <span className="pk-brk" />
        </>
      }
      actions={
        <>
          <span className="pk-ab" />
          {actions}
          {!phone && own.map((m) => (
            <Button key={m.key} size="sm" variant={m.danger ? 'danger' : 'outline'} disabled={m.disabled} title={m.disabled ? m.reason : undefined} onClick={m.run}>{m.label}</Button>
          ))}
          {copies && !phone && <IconButton icon="link" label="Copy link" className="pk-link" onClick={copyLink} />}
          {expandHref && (
            <a className="ibtn pk-full" href={expandHref} aria-label="Open full page" title="Open full page">
              <Icon name="expand" />
            </a>
          )}
          {folded.length > 0 && <MoreMenu items={folded} />}
        </>
      }
    >
      {children}
    </Panel>
  );
  if (inLayout) return panel;
  return (
    <>
      <div className="pk-scrim" aria-hidden="true" onMouseDown={(e) => {
        e.preventDefault();
        onClose();
      }} />
      {panel}
    </>
  );
}

// PeekLayout is a toolbar, a list (children) and the detail beside it (peek). While a peek is open its root
// carries data-peek: a table in the list keeps only the cells marked data-keep (datatable.css), and anything
// with the class pk-hide is hidden, so a toolbar passed as toolbar folds to what fits the narrowed list. The
// toolbar is drawn above the list inside the layout: with a wide peek open it is as narrow as the list and
// the peek runs the full height beside both. Below 1150px, and on a phone, the peek covers the toolbar and
// the list; its back chevron returns to them.
export function PeekLayout({ peek, toolbar, children }: { peek?: ReactNode; toolbar?: ReactNode; children: ReactNode }): ReactElement {
  const open = peek !== undefined && peek !== null && peek !== false;
  const bar = toolbar !== undefined && toolbar !== null && toolbar !== false;
  // Only the peek slot is the layout's peek: one drawn in the list or the toolbar floats.
  const list = <div className="peek-list"><InLayout.Provider value={false}>{children}</InLayout.Provider></div>;
  // The peek is a child of the layout's own element, with nothing between them: React takes a removed child
  // out before it updates its siblings, so a closing peek still finds the row the list marks as shown.
  return (
    <InLayout.Provider value={true}>
      <div className="peek-layout" data-peek={open ? '' : undefined}>
        {bar ? <div className="peek-side"><div className="peek-tb"><InLayout.Provider value={false}>{toolbar}</InLayout.Provider></div>{list}</div> : list}
        {open && peek}
      </div>
    </InLayout.Provider>
  );
}
