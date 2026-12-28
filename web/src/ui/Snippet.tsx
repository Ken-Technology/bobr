// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Snippet is code a person copies into a shell, an editor or a config file: one block, or a tab per
// language or tool, with a copy button. {{name}} in the code is a value bobr fills in (the server's
// address, a key, a model the project has), drawn marked so a person sees what is theirs. The code is
// React text, never markup.
//
// A person pastes this code and runs it, so a value never ends the string it was filled into. Code that says its
// language (lang: a shell, Python or TypeScript) has each value written for the place its slot stands in: a bare
// word of a shell command, its double or single quotes, a JSON string inside them, a Python or TypeScript
// string. A value that cannot be written there stays out, and its slot shows as it is written, {{name}}.
import { type ReactElement, type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { Chip } from './Chip';
import { copyByField } from './copyByField';
import { ButtonTabs } from './form';
import { IconButton } from './kit';
import '../styles/cards.css';

// The fallback copy of a page with no clipboard, shared with the kit's id chip.
export { copyByField } from './copyByField';

const SLOT = /\{\{(\w+)\}\}/g;

// SnippetLang is the language a snippet's code is written in: a shell, Python or TypeScript (without JSX).
export type SnippetLang = 'sh' | 'py' | 'ts';

// Place is where a slot stands in its code, which decides how its value is written there:
//   word   a bare word of a shell command
//   dq     inside a shell's double quotes
//   sq     inside a shell's single quotes
//   json   inside a JSON string that is inside a shell's single quotes
//   str    inside a Python or TypeScript string
//   plain  where the code is not read: outside a string, in a comment, a template, a here-document
//   raw    in code that says no language
// first says the slot starts a word of a shell command, where a value that begins with a dash is an option.
interface Place { in: 'word' | 'dq' | 'sq' | 'json' | 'str' | 'plain' | 'raw'; first?: boolean }
const PLAIN: Place = { in: 'plain' };
const STR: Place = { in: 'str' };
const RAW: Place = { in: 'raw' };

// readShell is the place of each slot of a shell script, in the order they are written, or undefined when its
// quotes do not close. slots holds where each slot starts and how long it is. It reads backslashes, both quotes
// and comments. What it does not read ends the reading, and every slot after it is plain: a command or a
// parameter expansion, $'...', a here-document, a slot that a backslash stands before.
function readShell(code: string, slots: Map<number, number>): Place[] | undefined {
  const out: Place[] = [];
  let state: 'code' | 'sq' | 'dq' | 'note' | 'lost' = 'code';
  let first = true; // nothing of the word is written yet
  let doc = false; // the single quotes hold a JSON document
  let json = false; // inside a string of it
  for (let i = 0; i < code.length; i++) {
    const c = code[i];
    const next = code[i + 1] ?? '';
    const len = slots.get(i);
    if (len) {
      // In a JSON document a value outside a string would be JSON of its own.
      if (state === 'code') out.push({ in: 'word', first });
      else if (state === 'dq') out.push({ in: 'dq', first });
      else if (state === 'sq' && (json || !doc)) out.push({ in: json ? 'json' : 'sq', first });
      else out.push(PLAIN);
      first = false;
      i += len - 1;
    } else if (state === 'lost') {
      continue;
    } else if (state === 'note') {
      if (c !== '\n') continue;
      state = 'code';
      first = true;
    } else if (c === '\\' && (state !== 'sq' || json)) {
      // In single quotes a backslash is only JSON's, and never takes the quote that ends them.
      if (slots.has(i + 1)) state = 'lost';
      else if (state !== 'sq' || next !== "'") i++;
      first = false;
    } else if (state === 'sq') {
      if (c === "'") state = 'code';
      else if (c === '"') json = !json;
      first = false;
    } else if (c === '`' || (c === '$' && (next === '(' || next === '{'))) {
      state = 'lost';
    } else if (state === 'dq') {
      if (c === '"') state = 'code';
      first = false;
    } else if (c === "'") {
      // A JSON document starts with a brace or a bracket of its own, not with a slot's.
      const at = i + 1 + code.slice(i + 1).search(/\S|$/);
      state = 'sq';
      json = false;
      doc = (code[at] === '{' || code[at] === '[') && !slots.has(at);
    } else if (c === '"') {
      state = 'dq';
    } else if (c === '#' && first) {
      state = 'note';
    } else if ((c === '$' && (next === "'" || next === '"')) || (c === '<' && next === '<')) {
      state = 'lost';
    } else {
      first = /[\s;|&()]/.test(c);
    }
  }
  return state === 'sq' || state === 'dq' ? undefined : out;
}

// readCode is the same for Python and TypeScript: a slot is in a string, or it is plain. It reads strings in
// either quote and comments. A string that does not end on its line is not one, and the code is not read at all.
// A Python string with a prefix or three quotes, a TypeScript template and a slash that starts no comment (a
// regular expression, which may hold a quote) end the reading.
function readCode(code: string, slots: Map<number, number>, lang: 'py' | 'ts'): Place[] | undefined {
  const out: Place[] = [];
  let state: 'code' | 'str' | 'line' | 'block' | 'lost' = 'code';
  let quote = '';
  for (let i = 0; i < code.length; i++) {
    const c = code[i];
    const next = code[i + 1] ?? '';
    const len = slots.get(i);
    if (len) {
      out.push(state === 'str' ? STR : PLAIN);
      i += len - 1;
    } else if (state === 'lost') {
      continue;
    } else if (state === 'line') {
      if (c === '\n') state = 'code';
    } else if (state === 'block') {
      if (c !== '*' || next !== '/') continue;
      state = 'code';
      i++;
    } else if (state === 'str') {
      if (c === '\n') return undefined;
      if (c === quote) state = 'code';
      else if (c === '\\' && slots.has(i + 1)) state = 'lost';
      else if (c === '\\') i++;
    } else if (c === '"' || c === "'") {
      const unread = lang === 'py' && (code.startsWith(c.repeat(3), i) || /\w/.test(code[i - 1] ?? ''));
      state = unread ? 'lost' : 'str';
      quote = c;
    } else if (lang === 'py' ? c === '#' : c === '/' && next === '/') {
      state = 'line';
    } else if (lang === 'ts' && c === '/' && next === '*') {
      state = 'block';
      i++;
    } else if (lang === 'ts' && (c === '/' || c === '`')) {
      state = 'lost';
    }
  }
  return state === 'str' ? undefined : out;
}

// unpasteable says no quoting keeps text in its place once it is pasted: it holds a line break, a control
// character, or a mark that turns the direction a line is read in, which shows code other than the code that runs.
function unpasteable(text: string): boolean {
  return [...text].some((ch) => {
    const n = ch.codePointAt(0)!;
    return n < 0x20 || (n >= 0x7f && n <= 0x9f) || n === 0x2028 || n === 0x2029
      || n === 0x61c || n === 0x200e || n === 0x200f || (n >= 0x202a && n <= 0x202e) || (n >= 0x2066 && n <= 0x2069);
  });
}

// A name any code takes as it is, wherever it stands: an object's name, a key, an address.
const NAME = /^[A-Za-z0-9_][A-Za-z0-9_.:/@+-]*$/;
// What a shell reads as one word and nothing more.
const WORD = /^[A-Za-z0-9_@%+:,./-]+$/;
const inSingle = (text: string) => text.replace(/'/g, "'\\''");

// written is a value as the code takes it at place, or undefined for a value that cannot stand there.
function written(value: string, place: Place): string | undefined {
  if (unpasteable(value)) return undefined;
  if (place.in === 'raw') return value;
  if (place.in === 'plain') return NAME.test(value) ? value : undefined;
  if (place.in === 'str') return value.replace(/[\\"']/g, '\\$&');
  if (place.first && value.startsWith('-')) return undefined;
  if (place.in === 'word') return WORD.test(value) ? value : `'${inSingle(value)}'`;
  // In double quotes a shell reads ! as its history, and a backslash before it stays in the text.
  if (place.in === 'dq') return value.includes('!') ? undefined : value.replace(/[\\"$`]/g, '\\$&');
  return inSingle(place.in === 'json' ? JSON.stringify(value).slice(1, -1) : value);
}

// textsOf is what stands in each slot of code, in the order the slots are written: its value as the code's
// language takes it there, or undefined for a slot that stays as written.
function textsOf(code: string, values: Record<string, string>, lang?: SnippetLang): (string | undefined)[] {
  const slots = [...code.matchAll(SLOT)];
  const starts = new Map(slots.map((m) => [m.index, m[0].length]));
  const places = !lang ? undefined : lang === 'sh' ? readShell(code, starts) : readCode(code, starts, lang);
  return slots.map((m, i) => (Object.hasOwn(values, m[1]) ? written(values[m[1]], lang ? places?.[i] ?? PLAIN : RAW) : undefined));
}

// fillSnippet is code with each {{name}} that values holds replaced by its value: the text the copy button
// copies. A name values does not hold stays as written. With lang, the language the code is written in, each
// value is written for the place its slot stands in, and a value that cannot be written there stays out: its
// slot stays as written too. Without lang the values go in as they are, for code filled with nothing but what the
// page made itself; a value with a line break or a control character stays out of any code.
export function fillSnippet(code: string, values: Record<string, string> = {}, lang?: SnippetLang): string {
  const texts = textsOf(code, values, lang);
  let n = 0;
  return code.replace(SLOT, (whole) => texts[n++] ?? whole);
}

// marked is the same text as fillSnippet's, with each filled value in a <mark>; the value named once is marked
// as the one shown once.
function marked(code: string, values: Record<string, string>, once?: string, lang?: SnippetLang): ReactNode[] {
  const texts = textsOf(code, values, lang);
  const out: ReactNode[] = [];
  let last = 0;
  [...code.matchAll(SLOT)].forEach((m, i) => {
    if (texts[i] === undefined) return;
    out.push(code.slice(last, m.index), <mark key={m.index} className={m[1] === once ? 'once' : undefined}>{texts[i]}</mark>);
    last = m.index + m[0].length;
  });
  out.push(code.slice(last));
  return out;
}

// label names the snippet (and its tab strip). tabs is one entry per language or tool; with one entry
// there is no strip. A tab's filename shows over its code, and its lang is the language its values are written
// for (fillSnippet). value and onChange let the caller keep the
// picked tab, so two snippets on a page can follow each other; without value the snippet keeps it. A tab
// and its panel are named by the tab's place in tabs, so any text can be a tab's value. The copy button
// says how the copy went: "Copied" for 2 seconds, or "Copy failed" for 1.5 when neither the clipboard nor
// a hidden field took the text; either goes away when another tab shows.
//
// once says the code holds something bobr shows only now (a new key): a "Shown once" chip sits beside the
// copy button, which it also describes. As a text it names the value that is shown once ("key"), and that
// value is marked in amber in the code, apart from the values that can be read again.
export function Snippet({ label, tabs, value, onChange, values = {}, once }: {
  label: string;
  tabs: { value: string; label: string; code: string; filename?: string; lang?: SnippetLang }[];
  value?: string;
  onChange?(v: string): void;
  values?: Record<string, string>;
  once?: boolean | string;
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
        {once && <Chip size="sm" tone="warn" id={`${id}-once`} className="snip-once">Shown once</Chip>}
        {tab && (
          <IconButton
            icon={!said ? 'copy' : said.ok ? 'check' : 'x'}
            label={!said ? 'Copy code' : said.ok ? 'Copied' : 'Copy failed'}
            aria-describedby={once ? `${id}-once` : undefined}
            onClick={() => copy(tab.value, fillSnippet(tab.code, values, tab.lang))}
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
          {marked(tab.code, values, typeof once === 'string' ? once : undefined, tab.lang)}
        </pre>
      )}
    </div>
  );
}
