// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// copyByField copies text where the page has no clipboard (plain http) or the browser refused it: it selects the
// text in a field nobody sees and asks the document to copy, then gives the focus back. It says whether that
// worked. The kit's id chip and Snippet both fall back on it; it is in a file of its own, with no import, so
// either can use it without loading the other.
export function copyByField(text: string): boolean {
  if (typeof document.execCommand !== 'function') return false;
  const before = document.activeElement;
  const field = document.createElement('textarea');
  field.value = text;
  field.readOnly = true;
  field.setAttribute('aria-hidden', 'true');
  field.style.cssText = 'position:fixed;top:0;left:0;width:1px;height:1px;opacity:0';
  document.body.appendChild(field);
  let ok = false;
  try {
    field.focus({ preventScroll: true });
    field.select();
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  field.remove();
  if (before instanceof HTMLElement) before.focus({ preventScroll: true });
  return ok;
}
