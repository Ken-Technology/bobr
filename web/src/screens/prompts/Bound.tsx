// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What binds a prompt, as tags: in the list's Used by cell and in the header of the prompt's page.
import { useLayoutEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import type { PromptBinding } from './shared/types';

// bindingText names what binds a prompt: "support.reply", "support.reply (b)" for a variant.
export function bindingText(b: PromptBinding): string {
  return (b.kind === 'operation' ? b.name : `${b.kind} ${b.name}`) + (b.variant ? ` (${b.variant})` : '');
}

// TAGGED are the kinds that bind a prompt and have a page: the kit's tag links to it. Any other kind is named in a plain tag.
const TAGGED = ['operation', 'group', 'experiment'] as const;
const tagged = (b: PromptBinding) => TAGGED.find((k) => k === b.kind);
// tagWords are the words in a binding's tag: its name alone where the tag's icon says its kind, with its variant.
const tagWords = (b: PromptBinding): string => (tagged(b) ? b.name + (b.variant ? ` (${b.variant})` : '') : bindingText(b));

// Bound names what binds a prompt as tags: the first few (shown, two in a list's cell), then how many more. The
// count is a link to the prompt's Used by tab, which lists them all: their names are in its tooltip too, but a
// phone and a keyboard have no hover.
// fit keeps them on one line, for a cell of a list: of those first few it draws as many as the cell has room for
// beside the count, and the count takes the rest. One tag is always drawn: where even that and the count have no
// room, its name is cut with an ellipsis. The cell asks the table for the width it did before (prompts.css, the
// sizer): all of them on a line where the table has the room, and no less than its widest tag, so the row being one
// line never makes the table wider.
export function Bound({ name, bindings, shown = 2, fit }: { name: string; bindings: PromptBinding[]; shown?: number; fit?: boolean }) {
  // One tag per name: a prompt one operation binds at two labels is named once.
  const own = [...new Map(bindings.map((b) => [bindingText(b), b])).values()];
  const most = Math.min(shown, own.length);
  // room is the row's width as it was last measured, and how many of these tags (of) fit it: a change of the width
  // or of the tags starts again from the most, and a row whose last part reaches past its end draws one tag fewer,
  // until one is left.
  const row = useRef<HTMLSpanElement>(null);
  const of = own.map(bindingText).join('\n');
  const [room, setRoom] = useState<{ width: number; n: number; of: string }>();
  const n = fit && room?.of === of ? Math.max(1, Math.min(room.n, most)) : most;
  useLayoutEffect(() => {
    const el = row.current;
    if (!fit || !el || typeof ResizeObserver === 'undefined') return;
    // Drawn before the browser paints the new width, so no tag is seen past the end of its cell.
    const seen = new ResizeObserver(() => flushSync(() => setRoom((was) => (was?.width === el.clientWidth && was.of === of ? was : { width: el.clientWidth, n: most, of }))));
    seen.observe(el);
    return () => seen.disconnect();
  }, [fit, most, of]);
  useLayoutEffect(() => {
    const el = row.current;
    const last = el?.lastElementChild as HTMLElement | null | undefined;
    if (!fit || !el || !last || n <= 1) return;
    if (last.offsetLeft + last.offsetWidth > el.clientWidth) setRoom({ width: el.clientWidth, n: n - 1, of });
  });
  const rest = own.slice(n).map(bindingText);
  // In a row that fits, a tag's words are a part of their own, which an ellipsis can cut (the one tag left, pr-one).
  const words = (text: string) => (fit ? <span className="pr-cut">{text}</span> : text);
  const tags = (
    <span className={fit && n === 1 && rest.length > 0 ? 'pr-used pr-one' : 'pr-used'} ref={row}>
      {own.slice(0, n).map((b) => {
        const kind = tagged(b);
        return kind
          ? <EntityLink key={bindingText(b)} kind={kind} name={b.name} variant="tag">{b.variant || fit ? words(tagWords(b)) : undefined}</EntityLink>
          : <Chip key={bindingText(b)} outline>{words(tagWords(b))}</Chip>;
      })}
      {rest.length > 0 && (
        <Chip outline href={`${href('prompts', name)}?tab=bindings`} title={rest.join(', ')} aria-label={`${rest.length} more: ${rest.join(', ')}. Open Used by`}>+{rest.length}</Chip>
      )}
    </span>
  );
  if (!fit) return tags;
  // The sizer is the cell's tags as they were before the row fitted, drawn by the stylesheet from data-w, with no
  // text of its own: nothing reads it, finds it or tabs to it. It is one line high, as the row over it, and gives the
  // cell its width.
  return (
    <span className="pr-fit">
      <span className="pr-fit-size" aria-hidden="true">
        {own.slice(0, most).map((b) => <span key={bindingText(b)} className="chip ol" data-ic={tagged(b) ? '' : undefined} data-w={tagWords(b)} />)}
        {own.length > most && <span className="chip ol" data-w={`+${own.length - most}`} />}
      </span>
      {tags}
    </span>
  );
}
