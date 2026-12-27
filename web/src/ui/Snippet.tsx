// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Snippet is code a person copies into a shell, an editor or a config file: one block, or a tab per
// language or tool, with a copy button. {{name}} in the code is a value bobr fills in (the server's
// address, a key, a model the project has), drawn marked so a person sees what is theirs. The code is
// React text, never markup.
import { type ReactElement, type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { ButtonTabs } from './form';
import { IconButton } from './kit';
import '../styles/cards.css';

const SLOT = /\{\{(\w+)\}\}/g;

// fillSnippet is code with each {{name}} that values holds replaced by its value: the text the copy button
// copies. A name values does not hold stays as written.
export function fillSnippet(code: string, values: Record<string, string> = {}): string {
  return code.replace(SLOT, (whole, name: string) => (Object.hasOwn(values, name) ? values[name] : whole));
}

// marked is the same text as fillSnippet's, with each filled value in a <mark>.
function marked(code: string, values: Record<string, string>): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  for (const m of code.matchAll(SLOT)) {
    if (!Object.hasOwn(values, m[1])) continue;
    out.push(code.slice(last, m.index), <mark key={m.index}>{values[m[1]]}</mark>);
    last = m.index + m[0].length;
  }
  out.push(code.slice(last));
  return out;
}

// copyByField copies text where the page has no clipboard (plain http) or the browser refused it, as the
// kit's id chip does: it selects the text in a field nobody sees and asks the document to copy, then gives
// the focus back. It says whether that worked.
function copyByField(text: string): boolean {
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

// label names the snippet (and its tab strip). tabs is one entry per language or tool; with one entry
// there is no strip. A tab's filename shows over its code. value and onChange let the caller keep the
// picked tab, so two snippets on a page can follow each other; without value the snippet keeps it. A tab
// and its panel are named by the tab's place in tabs, so any text can be a tab's value. The copy button
// says how the copy went: "Copied" for 2 seconds, or "Copy failed" for 1.5 when neither the clipboard nor
// a hidden field took the text; either goes away when another tab shows.
export function Snippet({ label, tabs, value, onChange, values = {} }: {
  label: string;
  tabs: { value: string; label: string; code: string; filename?: string }[];
  value?: string;
  onChange?(v: string): void;
  values?: Record<string, string>;
}): ReactElement {
  const id = useId();
  const [own, setOwn] = useState(tabs[0]?.value);
  const picked = value ?? own;
  const at = Math.max(0, tabs.findIndex((t) => t.value === picked));
  const tab = tabs.at(at);
  const many = tabs.length > 1;
  // How the last copy went, and of which tab: what it says is about the code that was copied.
  const [said, setSaid] = useState<{ of: string; ok: boolean } | null>(null);
  if (said && said.of !== tab?.value) setSaid(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = (of: string, text: string) => {
    const say = (ok: boolean) => {
      setSaid({ of, ok });
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => setSaid(null), ok ? 2000 : 1500);
    };
    const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
    // With no clipboard the field copies now, inside the click, which is when a browser allows it.
    if (!clipboard?.writeText) say(copyByField(text));
    else clipboard.writeText(text).then(() => say(true), () => say(copyByField(text)));
  };
  const pick = (v: string) => {
    if (value === undefined) setOwn(v);
    onChange?.(v);
  };
  const file = tab?.filename ?? (many ? undefined : tab?.label);
  return (
    <div className="snip" role="group" aria-label={label}>
      <div className="snip-h">
        {many && tab && (
          <ButtonTabs label={label} value={String(at)} tabs={tabs.map((t, i) => ({ value: String(i), label: t.label }))}
            onChange={(i) => pick(tabs[Number(i)].value)} controls={id} />
        )}
        {file && <span className="snip-file">{file}</span>}
        <span className="snip-sp" />
        {tab && (
          <IconButton
            icon={!said ? 'copy' : said.ok ? 'check' : 'x'}
            label={!said ? 'Copy code' : said.ok ? 'Copied' : 'Copy failed'}
            onClick={() => copy(tab.value, fillSnippet(tab.code, values))}
          />
        )}
      </div>
      {tab && (
        <pre
          className="snip-code"
          tabIndex={many ? 0 : undefined}
          role={many ? 'tabpanel' : undefined}
          id={many ? `${id}-${at}` : undefined}
          aria-labelledby={many ? `${id}-${at}-tab` : undefined}
        >
          {marked(tab.code, values)}
        </pre>
      )}
    </div>
  );
}
