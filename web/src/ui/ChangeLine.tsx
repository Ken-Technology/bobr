// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChangeLine draws one sentence of describeChange (or of a route): each part in backticks is a name, drawn in
// mono; the rest is plain text. The caller gives the element the line sits in.
import type { ReactElement } from 'react';

export function ChangeLine({ text }: { text: string }): ReactElement {
  return <>{text.split('`').map((part, i) => (i % 2 ? <span key={i} className="mono">{part}</span> : part))}</>;
}
