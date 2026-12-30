// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the shell reads of a page whose object is not there. A page marks the state that says so (EmptyState's
// gone, which ErrorState sets for the server's 404 to a read the page calls its own), and that mark is all the
// shell reads: no sentence, and no 404 of a read the page did not name. A page marks only the state of its own
// object. Where it stands is checked as well, since a part of a page that is there (a trace's step that is no
// longer stored) may be drawn by a component that is a page's own state somewhere else:
//
//   the page's own   in place of the page's body: nothing of the page is written before it but its header, its
//                    tabs and the head of its panel
//   a part's         after something of the page: the steps of the trace, the heading of its block
//
// An object the address names may open in a peek beside its list (#/calls/<id>, #/alerts/<name>): the peek is that
// object's page, so the list beside it does not count as written before.

// GONE is the mark.
const GONE = '.empty[data-gone]';
// FRAME is what a page draws around its body and says nothing of the object with: the page's header (the kit's
// PageHeader), a row of tabs, a toolbar, a panel's head. A heading inside the page is not one: a block's own
// heading over a state makes the state that block's.
const FRAME = '.hdr, nav, [role="navigation"], [role="tablist"], [role="toolbar"], .ph';
// PEEK is the panel that shows an object beside its list.
const PEEK = '.peek';

// says: el writes something outside a frame.
function says(el: Element): boolean {
  if (el.matches(FRAME)) return false;
  for (const n of el.childNodes) {
    if (n.nodeType === Node.TEXT_NODE ? !!n.textContent?.trim() : n.nodeType === Node.ELEMENT_NODE && says(n as Element)) return true;
  }
  return false;
}

// own: nothing of the page is written before mark, up to view or to the peek mark stands in.
function own(mark: Element, view: Element): boolean {
  for (let el: Element | null = mark; el && el !== view && !el.matches(PEEK); el = el.parentElement) {
    for (let b = el.previousElementSibling; b; b = b.previousElementSibling) if (says(b)) return false;
  }
  return true;
}

// goneOf is the state in view that says the page's own object is not there, null when the page has none: no state
// is marked, or the marked ones are parts of a page that is there.
export function goneOf(view: Element): Element | null {
  return [...view.querySelectorAll(GONE)].find((mark) => own(mark, view)) ?? null;
}
