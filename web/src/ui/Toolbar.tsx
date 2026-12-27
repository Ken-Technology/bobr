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
// Beside an open peek, which is under any ancestor marked data-peek, only the search stays: the end box and
// every part with the class pk-hide are gone (the view picker, the range chip, the search field's picker and
// help, Add filter and its chips mark themselves; a screen marks its scope switch), and summary, a muted line
// under the search, says what the list holds: "All traces · Last 24 hours". With onSummary the line is a
// button that closes the peek, which brings the whole toolbar back. Without a peek the line is not drawn.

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
        ? <button type="button" className="tb-sum" title="Close the peek and show the full toolbar" onClick={onSummary}>{summary}</button>
        : <div className="tb-sum">{summary}</div>)}
    </div>
  );
}
