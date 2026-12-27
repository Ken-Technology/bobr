// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChangeLine draws one sentence of describeChange (or of a route): each part in backticks is a name, drawn in
// mono; the rest is plain text. The caller gives the element the line sits in.
import type { ReactElement, ReactNode } from 'react';
import { type EntityKind, EntityLink } from './EntityLink';

// BREAK is where a name may wrap: after a dot or a slash, and at a hyphen before a letter ("tenant-" / "a"), never
// between a hyphen and a digit ("embed-2").
const BREAK = /(?<=[./])|(?<=-)(?=[A-Za-z])/;

// nameBreaks is name with a <wbr> at each place it may wrap. The parts stay text nodes of one element, so its text,
// its accessible name and a test's getByText read the whole name.
export function nameBreaks(name: string): ReactNode {
  return name.split(BREAK).flatMap((part, i) => (i ? [<wbr key={i} />, part] : [part]));
}

// ChangeLine draws a change sentence: each name in backticks in mono, and a link when names says it is a vendor or a
// model the change names (namesIn). breaks lets a name wrap only at its parts (nameBreaks); a change row sets it.
export function ChangeLine({ text, names, breaks }: { text: string; names?: ReadonlyMap<string, EntityKind>; breaks?: boolean }): ReactElement {
  return (
    <>
      {text.split('`').map((part, i) => {
        if (i % 2 === 0) return part;
        const kind = names?.get(part);
        const shown = breaks ? nameBreaks(part) : part;
        return kind
          ? <EntityLink key={i} kind={kind} name={part} mono preview={false}>{shown}</EntityLink>
          : <span key={i} className="mono">{shown}</span>;
      })}
    </>
  );
}
