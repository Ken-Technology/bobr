// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type HTMLAttributes, isValidElement, type ReactNode } from 'react';
import '../styles/toolbar.css';

// Toolbar is the one row of controls over a list, in one order on every page: saved view, time range, scope
// switch, search, Add filter, and in end, at the right edge, the columns menu and the layout switch. It is a
// toolbar named by label; Tab moves between its controls. The row wraps, so a search error and the filter
// chips sit on a line of their own under the controls. Beside a peek the end box is hidden. An end that holds
// nothing draws no box. Extra props go to the element.
// blank is an end with nothing to draw: what `show && <Menu />` and `count && <Menu />` leave, an empty text,
// an empty list or fragment. A 0 counts: the end holds controls, never a number.
function blank(node: ReactNode): boolean {
  if (node == null || typeof node === 'boolean' || node === '' || node === 0) return true;
  if (Array.isArray(node)) return node.every(blank);
  return isValidElement<{ children?: ReactNode }>(node) && node.type === Fragment && blank(node.props.children);
}

export function Toolbar({ label, children, end, className, ...rest }:
  { label: string; children: ReactNode; end?: ReactNode } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={className ? `tb ${className}` : 'tb'} role="toolbar" aria-label={label}>
      {children}
      {!blank(end) && <div className="tb-r pk-hide">{end}</div>}
    </div>
  );
}
