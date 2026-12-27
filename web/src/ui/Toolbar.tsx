// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type HTMLAttributes, isValidElement, type ReactNode } from 'react';
import '../styles/toolbar.css';

// Toolbar is the one row of controls over a list, in one order on every page: saved view, time range, scope
// switch, search, Add filter, and in end, at the right edge, the columns menu and the row height. It is a
// toolbar named by label; Tab moves between its controls. The row wraps, so a search error and the filter
// chips sit on a line of their own under the controls. An end that holds nothing draws no box. Extra props go
// to the element.
//
// A phone has its own order, the same on every list whatever order the page wrote (styles/toolbar.css): the
// scope switch, the search on a line of its own, the view and the range, then Add filter with its label, and
// last what a page keeps in end. The columns menu and the row height are not drawn there, and neither is an end
// box left empty.
//
// Beside an open peek, which is under any ancestor marked data-peek, only the search stays: the end box and
// every part with the class pk-hide are gone (the view picker, the range chip, the search field's picker and
// help, Add filter and its chips mark themselves; a screen marks its scope switch), and summary, a muted line
// under the search, says what the list holds: "All traces · Last 24 hours". With onSummary the line is a
// button that closes the peek, which brings the whole toolbar back. Without a peek the line is not drawn. The
// fold is for the list side: a toolbar, a range chip or a filter inside the peek's own panel stays whole.
//
// The line hides itself as the peek closes, and would take the focus with it to the page's body. So a press on
// it gives the focus to the row that was open, the one the list marks with aria-current or data-active (its
// link when the row itself takes no focus), or with no such row to the toolbar's search.

// PICKED is the row a list marks as the one its peek shows, as ui/Peek.tsx reads it.
const PICKED = ':is([aria-current]:not([aria-current="false"]), [data-active]:not([data-active="false"]))';
const TAKES_FOCUS = 'a[href],button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])';

// afterClose is where the focus goes when the summary line closes the peek: read before the peek is gone, while
// the list still marks its open row. A mark inside the peek (a picked step) or the toolbar is not the list's.
function afterClose(line: HTMLElement): HTMLElement | null {
  const marked = [...(line.closest('[data-peek]')?.querySelectorAll<HTMLElement>(PICKED) ?? [])];
  const row = marked.find((el) => !el.closest('.panel.peek,[role="toolbar"]'));
  const to = row && (row.matches(TAKES_FOCUS) ? row : row.querySelector<HTMLElement>(TAKES_FOCUS));
  return to ?? line.closest('[role="toolbar"]')?.querySelector<HTMLElement>('.srch input') ?? null;
}

// blank is an end or a summary with nothing to draw: what `show && <Menu />` and `count && <Menu />` leave, an
// empty text, an empty list or fragment. A 0 counts: the end holds controls, never a number.
function blank(node: ReactNode): boolean {
  if (node == null || typeof node === 'boolean' || node === '' || node === 0) return true;
  if (Array.isArray(node)) return node.every(blank);
  return isValidElement<{ children?: ReactNode }>(node) && node.type === Fragment && blank(node.props.children);
}

export function Toolbar({ label, children, end, summary, onSummary, className, ...rest }:
  { label: string; children: ReactNode; end?: ReactNode; summary?: ReactNode; onSummary?(): void } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={className ? `tb ${className}` : 'tb'} role="toolbar" aria-label={label}>
      {children}
      {!blank(end) && <div className="tb-r pk-hide">{end}</div>}
      {!blank(summary) && (onSummary
        ? (
          <button type="button" className="tb-sum" title="Close the peek and show the full toolbar" onClick={(e) => {
            const to = afterClose(e.currentTarget);
            onSummary();
            to?.focus();
          }}>{summary}</button>
        )
        : <div className="tb-sum">{summary}</div>)}
    </div>
  );
}
