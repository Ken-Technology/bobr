// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes, ReactNode } from 'react';
import '../styles/toolbar.css';

// Toolbar is the one row of controls over a list, in one order on every page: saved view, time range, scope
// switch, search, Add filter, and in end, at the right edge, the columns menu and the layout switch. It is a
// toolbar named by label; Tab moves between its controls. The row wraps, so a search error and the filter
// chips sit on a line of their own under the controls. Beside a peek the end box is hidden. Extra props go
// to the element.
export function Toolbar({ label, children, end, className, ...rest }:
  { label: string; children: ReactNode; end?: ReactNode } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={className ? `tb ${className}` : 'tb'} role="toolbar" aria-label={label}>
      {children}
      {end != null && end !== false && <div className="tb-r pk-hide">{end}</div>}
    </div>
  );
}
