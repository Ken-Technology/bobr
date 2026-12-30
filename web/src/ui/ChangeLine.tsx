// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// ChangeLine draws one sentence of describeChange (or of a route, or one a screen writes): each part in backticks is
// set apart from the words around it, and the rest is plain text. A name is in the text face, as a name is
// everywhere; an id, a version, a value or a field is in the code font. A sentence a screen writes itself puts only
// names in backticks, so with no names every part is one. A caller whose sentences mix the two (describeChange's)
// says which parts are names (names), and the rest are in the code font. The caller gives the element the line sits in.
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

// ENDS are the marks that end a name in a sentence and stay on its line.
const ENDS = /^[:;,.!?)\]]+/;

// whole is a name with the mark that ends it (end, the start of the words after it), as one piece: in running
// text it goes to the next line whole (styles/kit.css, the class nm-whole), so a line breaks neither at the name's
// hyphen nor before its full stop. One longer than the line still wraps inside. A sentence a screen draws itself
// from its own text (the inbox's) uses it too.
export function whole(name: ReactNode, end: string, key?: string | number): ReactElement {
  return <span key={key} className="nm-whole">{name}{end}</span>;
}

// endOf is the marks a name's piece takes from the words after it.
export const endOf = (after: string | undefined): string => (after === undefined ? '' : ENDS.exec(after)?.[0] ?? '');

// ChangeLine draws a change sentence. names says which of its parts in backticks are names, and of what kind: the
// vendors and models a change names (namesIn), a route's vendors. Such a part is the kit's link to the record, in
// the face its kind has everywhere (a name in the text face); with links false it is the name alone, a little
// heavier than the words around it, for a sentence that already sits in a link or beside the same links (a row of
// the history, a route's summary over its vendors), or in a drawer a link would leave. links may also say it name
// by name: a page's own name is no link on that page. A part names does not hold is in the code font: an empty
// map sets every part in it. With no names at all every part is a name, the name alone: the line cannot tell its
// kind, so it links none. breaks lets a part wrap only at its parts (nameBreaks); a change row sets it. A name, a
// link or not, is one piece with the mark after it (whole); a part in the code font is as it was.
export function ChangeLine({ text, names, links = true, breaks }: {
  text: string; names?: ReadonlyMap<string, EntityKind>; links?: boolean | ((name: string) => boolean); breaks?: boolean;
}): ReactElement {
  const parts = text.split('`');
  // A part in backticks is a name unless names leaves it out; a name's piece takes its mark from the words after.
  const named = (i: number) => i % 2 === 1 && (!names || names.has(parts[i]));
  return (
    <>
      {parts.map((part, i) => {
        if (i % 2 === 0) return named(i - 1) ? part.slice(endOf(part).length) : part;
        const kind = names?.get(part);
        const shown = breaks ? nameBreaks(part) : part;
        if (names && !kind) return <span key={i} className="mono">{shown}</span>;
        const name = kind && (typeof links === 'function' ? links(part) : links)
          ? <EntityLink kind={kind} name={part} preview={false}>{shown}</EntityLink>
          : <span className="nm">{shown}</span>;
        return whole(name, endOf(parts[i + 1]), i);
      })}
    </>
  );
}
