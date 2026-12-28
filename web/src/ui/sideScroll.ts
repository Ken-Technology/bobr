// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A row of tabs or chips scrolls sideways when it is wider than the screen (kit.css, on a phone). useSideScroll
// keeps such a row readable: it scrolls the tab or chip that is on into view, and says which ends of the row have
// more of it past them, which kit.css fades ([data-more]).
import { type RefObject, useLayoutEffect, useRef, useState } from 'react';

// More is the ends of a row with more of it past them.
export type More = 'start' | 'end' | 'both';

// FADE is how far in from an end kit.css fades a row with more past that end ([data-more]).
const FADE = 32;

// moreOf reads a row's ends. A pixel of slack keeps a width that rounds from fading an end that shows everything.
export function moreOf(row: HTMLElement): More | undefined {
  const start = row.scrollLeft > 1;
  const end = row.scrollLeft + row.clientWidth < row.scrollWidth - 1;
  return start && end ? 'both' : start ? 'start' : end ? 'end' : undefined;
}

// useSideScroll scrolls row to the item that matches on whenever key changes: by hand, since scrollIntoView would
// scroll the page under it too, and again once the fonts are in, since a web font that loads late widens the items.
// In a row that scrolls, the item stops FADE short of an end, so a fade never covers it; at the row's last item the
// row runs out of room first, and that end has nothing past it to fade.
// And again when a draw changes what the row's items say under the same key: tab counts that load after the row
// is drawn widen every tab, and the one that is on (the last, most of all) would be left cut at the row's edge.
// A draw that changes no word leaves the row where a person scrolled it.
// It answers the row's More, read again after each render (a count that loads widens a chip), on a scroll, and when
// the row's size changes.
export function useSideScroll(row: RefObject<HTMLElement | null>, on: string, key: unknown): More | undefined {
  const [more, setMore] = useState<More>();
  // said is what the row's items said when it was last scrolled to the one that is on.
  const said = useRef<string | null>(null);
  // row and on are fixed for a row's life, so the first draw's show serves every later one.
  const show = useRef(() => {
    const el = row.current;
    if (!el) return;
    // A row with no item on has nothing to show, and still says its words were read and which ends hold more.
    said.current = el.textContent;
    const item = el.querySelector(on);
    if (item) {
      const fade = el.scrollWidth > el.clientWidth ? FADE : 0;
      const r = el.getBoundingClientRect();
      const t = item.getBoundingClientRect();
      if (t.right > r.right - fade) el.scrollLeft += t.right - r.right + fade;
      else if (t.left < r.left + fade) el.scrollLeft -= r.left + fade - t.left;
    }
    setMore(moreOf(el));
  }).current;
  useLayoutEffect(() => {
    show();
    void document.fonts?.ready.then(show);
  }, [key]);
  useLayoutEffect(() => {
    const el = row.current;
    if (!el) return;
    if (el.textContent !== said.current) show();
    else setMore(moreOf(el));
  });
  useLayoutEffect(() => {
    const el = row.current;
    if (!el) return;
    const read = () => setMore(moreOf(el));
    el.addEventListener('scroll', read, { passive: true });
    const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(read);
    ro?.observe(el);
    return () => {
      el.removeEventListener('scroll', read);
      ro?.disconnect();
    };
  }, []);
  return more;
}
