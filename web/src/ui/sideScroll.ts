// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A row of tabs or chips scrolls sideways when it is wider than the screen (kit.css, on a phone). useSideScroll
// keeps such a row readable: it scrolls the tab or chip that is on into view, and says which ends of the row have
// more of it past them, which kit.css fades ([data-more]), over what shows of the item cut there.
import { type RefObject, useLayoutEffect, useRef, useState } from 'react';

// More is the ends of a row with more of it past them.
export type More = 'start' | 'end' | 'both';

// FADE is how far in from an end kit.css fades a row with more past that end ([data-more]), at least; WIDE is the
// most, where more than that shows of the item cut there.
const FADE = 32;
const WIDE = 64;

// moreOf reads a row's ends. A pixel of slack keeps a width that rounds from fading an end that shows everything.
export function moreOf(row: HTMLElement): More | undefined {
  const start = row.scrollLeft > 1;
  const end = row.scrollLeft + row.clientWidth < row.scrollWidth - 1;
  return start && end ? 'both' : start ? 'start' : end ? 'end' : undefined;
}

// fadeCut sets how wide each end's fade is (--fade-start, --fade-end): what shows of the item cut there, so that item
// fades whole.
function fadeCut(row: HTMLElement) {
  const r = row.getBoundingClientRect();
  const items = [...row.children].map((c) => c.getBoundingClientRect());
  const first = items.find((b) => b.left < r.left && b.right > r.left);
  const last = items.find((b) => b.left < r.right && b.right > r.right);
  const px = (shows: number) => `${Math.min(WIDE, Math.max(FADE, Math.round(shows)))}px`;
  row.style.setProperty('--fade-start', px(first ? first.right - r.left : 0));
  row.style.setProperty('--fade-end', px(last ? r.right - last.left : 0));
}

// useSideScroll scrolls row to the item that matches on whenever key changes: by hand, since scrollIntoView would
// scroll the page under it too, and again whenever the items take another width: a web font that loads late, or a
// count that arrives, widens them and pushes the item that is on out of view.
// In a row that scrolls, the item stops FADE short of an end, so a fade never covers it; at the row's last item the
// row runs out of room first, and that end has nothing past it to fade.
// It answers the row's More, read again after each render (a count that loads widens a chip), on a scroll, and when
// the row's size changes.
export function useSideScroll(row: RefObject<HTMLElement | null>, on: string, key: unknown): More | undefined {
  const [more, setMore] = useState<More>();
  const width = useRef(0); // of the items, when the row was last scrolled to the one that is on
  const read = (el: HTMLElement) => {
    setMore(moreOf(el));
    fadeCut(el);
  };
  const show = () => {
    const el = row.current;
    const item = el?.querySelector(on);
    if (el && item) {
      width.current = el.scrollWidth;
      const fade = el.scrollWidth > el.clientWidth ? FADE : 0;
      const r = el.getBoundingClientRect();
      const t = item.getBoundingClientRect();
      if (t.right > r.right - fade) el.scrollLeft += t.right - r.right + fade;
      else if (t.left < r.left + fade) el.scrollLeft = Math.max(0, el.scrollLeft - (r.left + fade - t.left));
      read(el);
    }
  };
  useLayoutEffect(() => {
    show();
    void document.fonts?.ready.then(show);
  }, [key]); // row and on are fixed for a row's life
  useLayoutEffect(() => {
    const el = row.current;
    if (!el) return;
    if (el.scrollWidth !== width.current) show();
    read(el);
  });
  useLayoutEffect(() => {
    const el = row.current;
    if (!el) return;
    // A row scrolled by hand stays where it is: the redraw this asks for does not take it back.
    const scrolled = () => {
      width.current = el.scrollWidth;
      read(el);
    };
    el.addEventListener('scroll', scrolled, { passive: true });
    const ro = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => read(el));
    ro?.observe(el);
    return () => {
      el.removeEventListener('scroll', scrolled);
      ro?.disconnect();
    };
  }, []);
  return more;
}
