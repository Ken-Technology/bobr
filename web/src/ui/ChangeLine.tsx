// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChangeLine draws one sentence of describeChange (or of a route): each part in backticks is a name, drawn in
// mono; the rest is plain text. The caller gives the element the line sits in.
import type { ReactElement } from 'react';
import { type EntityKind, EntityLink } from './EntityLink';

// ChangeLine draws a change sentence: each name in backticks in mono, and a link when names says it is a vendor or a
// model the change names (namesIn).
export function ChangeLine({ text, names }: { text: string; names?: ReadonlyMap<string, EntityKind> }): ReactElement {
  return (
    <>
      {text.split('`').map((part, i) => {
        if (i % 2 === 0) return part;
        const kind = names?.get(part);
        return kind ? <EntityLink key={i} kind={kind} name={part} preview={false} /> : <span key={i} className="mono">{part}</span>;
      })}
    </>
  );
}
