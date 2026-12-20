// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A row of tabs or chips scrolls sideways when it is wider than the screen (kit.css, on a phone). useSideScroll
// keeps such a row readable: it scrolls the tab or chip that is on into view, and says which ends of the row have
// more of it past them, which kit.css fades ([data-more]).
import { type RefObject, useLayoutEffect, useState } from 'react';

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
// It answers the row's More, read again after each render (a count that loads widens a chip), on a scroll, and when
// the row's size changes.
export function useSideScroll(row: RefObject<HTMLElement | null>, on: string, key: unknown): More | undefined {
  const [more, setMore] = useState<More>();
  useLayoutEffect(() => {
    const show = () => {
      const el = row.current;
      const item = el?.querySelector(on);
      if (!el || !item) return;
      const fade = el.scrollWidth > el.clientWidth ? FADE : 0;
      const r = el.getBoundingClientRect();
      const t = item.getBoundingClientRect();
      if (t.right > r.right - fade) el.scrollLeft += t.right - r.right + fade;
      else if (t.left < r.left + fade) el.scrollLeft -= r.left + fade - t.left;
      setMore(moreOf(el));
    };
    show();
    void document.fonts?.ready.then(show);
  }, [key]); // row and on are fixed for a row's life
  useLayoutEffect(() => {
    if (row.current) setMore(moreOf(row.current));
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
