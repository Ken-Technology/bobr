// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Snippet is code a person copies into a shell, an editor or a config file: one block, or a tab per
// language or tool, with a copy button. {{name}} in the code is a value bobr fills in (the server's
// address, a key, a model the project has), drawn marked so a person sees what is theirs. The code is
// React text, never markup.
import { type ReactElement, type ReactNode, useEffect, useId, useState } from 'react';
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

// label names the snippet (and its tab strip). tabs is one entry per language or tool; with one entry
// there is no strip. A tab's filename shows over its code. value and onChange let the caller keep the
// picked tab, so two snippets on a page can follow each other; without value the snippet keeps it.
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
  const tab = tabs.find((t) => t.value === picked) ?? tabs.at(0);
  const many = tabs.length > 1;
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    const t = copied ? setTimeout(() => setCopied(false), 2000) : undefined;
    return () => clearTimeout(t);
  }, [copied]);
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  const pick = (v: string) => {
    if (value === undefined) setOwn(v);
    onChange?.(v);
  };
  const file = tab?.filename ?? (many ? undefined : tab?.label);
  return (
    <div className="snip" role="group" aria-label={label}>
      <div className="snip-h">
        {many && tab && (
          <ButtonTabs label={label} value={tab.value} tabs={tabs.map((t) => ({ value: t.value, label: t.label }))} onChange={pick} controls={id} />
        )}
        {file && <span className="snip-file">{file}</span>}
        <span className="snip-sp" />
        {tab && clipboard?.writeText && (
          <IconButton
            icon={copied ? 'check' : 'copy'}
            label={copied ? 'Copied' : 'Copy code'}
            onClick={() => void clipboard.writeText(fillSnippet(tab.code, values)).then(() => setCopied(true), () => undefined)}
          />
        )}
      </div>
      {tab && (
        <pre
          className="snip-code"
          tabIndex={many ? 0 : undefined}
          role={many ? 'tabpanel' : undefined}
          id={many ? `${id}-${tab.value}` : undefined}
          aria-labelledby={many ? `${id}-${tab.value}-tab` : undefined}
        >
          {marked(tab.code, values)}
        </pre>
      )}
    </div>
  );
}
