// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Sheet is the full-height panel a create or an edit of more than three fields opens in. It is kit's
// modal Panel (a dialog over a scrim, the page behind it inert, the focus moved in and given back, Escape
// and a press on the scrim closing it) with the bar of a sheet: a collapse chevron at the left, which
// closes it, the title, then an outline Cancel and the caller's one filled button. A form Section inside
// it is two columns: its title and hint at the left, its fields at the right. Its CSS class is sht: kit's
// .sheet is the phone's More sheet.
import { type HTMLAttributes, type ReactElement, type ReactNode, useId, useLayoutEffect, useRef, useState } from 'react';
import { usePhone } from '../lib/usePhone';
import { Button, Icon, Panel } from './kit';
import '../styles/sheet.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// primary is the one filled button (Create, Save), drawn last in the title bar; cancelLabel names the
// outline button before it, which calls onClose, or onCancel when the caller gives one (Back, in a second
// step: the chevron still closes). more is drawn before Cancel, for a More menu. sub is a muted line
// beside the title, outside the dialog's name: a version, where a template came from; a phone has no room
// for it. preview splits the sheet: what the form builds, drawn at the right (under the form on a phone);
// a preview that is nothing (undefined, null, false, '') does not split it. footer is a bar under the
// body, for a line that must stay in view; one whose only child is hidden is not drawn. A sheet is 880px
// wide, or 1040px with a preview; size "wide" is kept for its callers and draws as md. initialFocus is
// Panel's: the first field, or the title. Tab goes the way a form is filled: the fields, then the more
// menu, Cancel, the filled button and Close, which come after the form in the page and are drawn in the
// title bar (Close at its left). A title that is more than text names the dialog too, through
// aria-labelledby.
//
// done is for a last step that only closes: the bar then holds one filled button with that label, which
// calls onClose, and neither the outline button nor primary. (A sheet has one filled button; with two ways
// that both close, the chevron is the other.)
//
// A sheet has one button named Close. When the bar's own button says Close and closes (cancelLabel or done
// is "Close": a sheet that only says something, a reader's view of a form, a key shown once), the chevron
// is for the pointer only: still drawn, still closing, out of the tab order and unnamed for a screen reader.
//
// The body is the sheet's one scroll box: the form and, beside it, the preview, which sticks to the top and
// scrolls by itself when it is taller. A layer a field opens (a filter's panel, a date range, a menu) is
// therefore cut only where the sheet ends, and draws over the preview.
//
// The way out says one word at every width: Cancel in a sheet with a submit button, Close in one that only shows
// something. It is the word the caller gave the outline button (cancelLabel), wherever it is drawn. On a phone the
// bar has room for the buttons and little else, and the title stays on one line. The outline button that only
// closes (Cancel, Close) is not drawn there: the button in the corner closes the sheet the same way, and on a
// phone it is drawn as that word in an outline button, not as the chevron, which alone did not read as the way
// out. So a sheet that says Cancel on a wide screen says Cancel on a phone, and the corner is named by the word
// it shows. A sheet with done keeps the chevron
// (it carries data-done for the styles): its filled button already says the way out in a word. An outline
// button that does something else (Back, with onCancel) stays, and the corner beside it says the sheet's own way
// out: Cancel beside a submit button, Close with none. The sheet measures the title beside what is left. A title that fits beside the
// buttons as they are is left there. One that does not gets the room the buttons can give: Back is drawn as
// its icon in a square (the arrow back; its name stays), and a button drops the words it marked with
// SheetExtra ("Review and create" reads "Review"): the panel then carries data-bar="short". A title that does
// not fit beside those either (an object's long name) is drawn on its own line under the bar, whole, and the
// buttons have their words back: data-title="under". sheet.css draws both.

// SheetExtra marks the words of a bar button that a phone leaves out when the title needs their room:
// <Button variant="primary">Review <SheetExtra>and create</SheetExtra></Button>, the space before the mark.
// What is left must say what the button does. On a wide screen, and wherever the title fits, the words are
// drawn.
export function SheetExtra({ children }: { children: ReactNode }): ReactElement {
  return <span className="sht-x">{children}</span>;
}

type Bar = 'full' | 'short' | 'under';

export function Sheet({ title, onClose, primary, cancelLabel = 'Cancel', onCancel, done, more, sub, preview, footer, initialFocus = 'field', size = 'md', children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  primary?: ReactNode;
  cancelLabel?: string;
  onCancel?(): void;
  done?: string;
  more?: ReactNode;
  sub?: ReactNode;
  preview?: ReactNode;
  footer?: ReactNode;
  initialFocus?: 'field' | 'title';
  size?: 'md' | 'wide';
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>): ReactElement {
  const titleId = useId();
  const split = preview !== undefined && preview !== null && preview !== false && preview !== '';
  const phone = usePhone();
  // On a phone the outline button that does what the chevron does is not drawn.
  const outline = !phone || onCancel !== undefined;
  // closeNamed: the bar's button is named as the chevron is and does what it does.
  const closeNamed = done ? done === 'Close' : outline && cancelLabel === 'Close' && !onCancel;
  // way is the sheet's way out in a word, which a phone's corner says: the outline button's own word, or beside
  // Back the word of a sheet with a submit button (Cancel) or without one (Close).
  const submits = primary !== undefined && primary !== null && primary !== false && primary !== '';
  const way = onCancel ? (submits ? 'Cancel' : 'Close') : cancelLabel;
  const head = useRef<HTMLHeadingElement>(null);
  const [bar, setBar] = useState<Bar>('full');
  // measured is the sheet's width, the title's text and the buttons' words (the corner's too) at the last reading: a draw that
  // changes none of them (a key typed in a field) measures nothing.
  const measured = useRef('');
  // fits measures the title on its one line beside the buttons, whole and then short, so it takes the marks off
  // for the reading and puts them back: nothing is painted in between.
  const fits = useRef((again?: boolean) => {
    const t = head.current;
    const panel = t?.closest<HTMLElement>('.panel');
    if (!t || !panel) return;
    const now = `${panel.clientWidth} ${t.textContent} ${panel.querySelector('.ph-acts')?.textContent ?? ''} ${panel.querySelector('.ph-x')?.textContent ?? ''}`;
    if (!again && now === measured.current) return;
    measured.current = now;
    const was = { title: panel.getAttribute('data-title'), bar: panel.getAttribute('data-bar') };
    // The whole-number widths say a title is cut, but not one cut by a part of a pixel: a text of 109.94px in a
    // box of 109.59px ends in an ellipsis while both read 110. So the text itself is measured too.
    const cut = () => {
      if (t.scrollWidth > t.clientWidth + 1) return true;
      const text = document.createRange();
      text.selectNodeContents(t);
      return typeof text.getBoundingClientRect === 'function' && text.getBoundingClientRect().width > t.getBoundingClientRect().width + 0.01;
    };
    panel.removeAttribute('data-title');
    panel.removeAttribute('data-bar');
    let next: Bar = 'full';
    if (cut()) {
      panel.setAttribute('data-bar', 'short');
      next = cut() ? 'under' : 'short';
      panel.removeAttribute('data-bar');
    }
    if (was.title !== null) panel.setAttribute('data-title', was.title);
    if (was.bar !== null) panel.setAttribute('data-bar', was.bar);
    setBar(next);
  });
  // After a draw: the title changes with the step (the review's is short) and with the object, and the
  // buttons' words with the step.
  useLayoutEffect(() => {
    if (phone) fits.current();
    else {
      measured.current = '';
      setBar('full');
    }
  });
  // And when the screen turns, or the title's own box changes (its font arrives).
  useLayoutEffect(() => {
    const t = head.current;
    const panel = t?.closest<HTMLElement>('.panel');
    if (!phone || !t || !panel || typeof ResizeObserver !== 'function') return;
    const watch = new ResizeObserver(() => fits.current(true));
    watch.observe(panel);
    watch.observe(t);
    return () => watch.disconnect();
  }, [phone]);
  return (
    <Panel
      {...rest}
      aria-labelledby={rest['aria-labelledby'] ?? titleId}
      data-title={bar === 'under' ? 'under' : undefined}
      data-bar={bar === 'short' ? 'short' : undefined}
      data-done={done ? '' : undefined}
      modal
      actionsLast
      closeNamed={closeNamed}
      closeWord={phone && !done ? way : undefined}
      title={
        <>
          <h2 ref={head} id={titleId} className="sht-t">{title}</h2>
          {sub !== undefined && sub !== null && sub !== false && sub !== '' && <span className="sht-sub">{sub}</span>}
        </>
      }
      onClose={onClose}
      initialFocus={initialFocus}
      size={size}
      className={cx('sht', split && 'split', className)}
      actions={
        <>
          {more}
          {done ? <Button variant="primary" onClick={onClose}>{done}</Button> : (
            <>
              {/* The icon is drawn in place of the word only on a phone whose title needs the room (sheet.css). */}
              {outline && (
                <Button aria-label={cancelLabel} onClick={() => (onCancel ?? onClose)()}>
                  <Icon className="sht-ci" name={onCancel ? 'arrowl' : 'x'} size={16} />
                  <span className="sht-lbl">{cancelLabel}</span>
                </Button>
              )}
              {primary}
            </>
          )}
        </>
      }
    >
      <div className="sht-body">
        <div className="sht-scroll">{children}</div>
        {split && <aside className="sht-aside" aria-label="Preview">{preview}</aside>}
      </div>
      {footer && <div className="sht-foot">{footer}</div>}
    </Panel>
  );
}
