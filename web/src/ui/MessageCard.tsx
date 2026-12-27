// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// MessageCard is one message of a model call: who said it (the role's icon and name), a copy button, and
// what was said as text, as code or as JSON. The text is React text, never markup, a link or an image
// source: it is whatever a caller or a vendor sent. The JSON side is the one place a message is drawn as
// JSON (test/noJsonForAPerson.test.ts allows this file); a screen passes format and raw, it never indents
// JSON. On the rendered side nothing is JSON: text that is a JSON object or list, a tool call's arguments
// and the message's other keys are rows of keys and values (ValueRows).
import { type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { lookup } from '../lib/lookup';
import { copyText } from './copyByField';
import { Icon, IconButton, type IconName } from './kit';
import { ValueRows } from './ValueRows';
import '../styles/message.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// A role's icon; a role not listed here draws the prompt icon.
const ROLE_ICON: Record<string, IconName> = {
  system: 'settings', developer: 'settings', user: 'user', human: 'user', assistant: 'bot', ai: 'bot', model: 'bot', tool: 'tool', function: 'tool',
};

// roleLabel is a role as a person reads it: "assistant" is Assistant, "tool_result" is Tool result.
export function roleLabel(role: string): string {
  const words = role.trim().replace(/[_-]+/g, ' ');
  return words ? words[0].toUpperCase() + words.slice(1) : 'Message';
}

// parsed is text as the JSON object or list it holds, else undefined: a number, a word in quotes and text
// that is no JSON are text.
function parsed(text: string): object | undefined {
  const t = text.trim();
  if (!t.startsWith('{') && !t.startsWith('[')) return undefined;
  try {
    const v: unknown = JSON.parse(t);
    return v !== null && typeof v === 'object' ? v : undefined;
  } catch {
    return undefined;
  }
}

// messageJson is the message as indented JSON: its role, its name when it has one (an empty name is none),
// and its content, which is the parsed value when the text is a JSON object or array and the text itself
// otherwise. It is what the JSON side shows for a card that was given no raw value.
export function messageJson(role: string, name: string | undefined, text: string): string {
  let content: unknown = text;
  try {
    const value: unknown = JSON.parse(text);
    if (value !== null && typeof value === 'object') content = value;
  } catch {
    // Plain text stays text.
  }
  return JSON.stringify({ role, name: name || undefined, content }, null, 2);
}

// rawJson is a value exactly as it was sent, indented: no envelope around it and no key renamed.
function rawJson(raw: unknown): string {
  return JSON.stringify(raw, null, 2) ?? '';
}

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
// The keys the card already draws: the role and the name in its header, the content as its text.
const DRAWN = new Set(['role', 'name', 'content']);

// readable is a value with every "arguments" that is JSON text read as the object it holds, so a tool
// call's arguments are rows and not a line of JSON. Arguments that are no JSON object stay as sent.
function readable(v: unknown, depth = 0): unknown {
  if (depth > 6 || v === null || typeof v !== 'object') return v;
  if (Array.isArray(v)) return v.map((x) => readable(x, depth + 1));
  return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, k === 'arguments' && typeof x === 'string' ? parsed(x) ?? x : readable(x, depth + 1)]));
}

// extraOf is what a message carries beside its role, name and content (tool_calls, tool_call_id,
// finish_reason, anything else), or undefined when raw is no message or carries nothing more.
function extraOf(raw: unknown): Obj | undefined {
  if (!isObj(raw) || !('role' in raw || 'content' in raw)) return undefined;
  const rest = Object.entries(raw).filter(([k, v]) => !DRAWN.has(k) && v !== undefined);
  return rest.length ? Object.fromEntries(rest) : undefined;
}

// Cut is a part of the header that gives way with an ellipsis and is never dropped: it keeps its floor, or
// all of a shorter text (message.css, .msg-cut). Its text is repeated in data-t, which the stylesheet
// measures, and in its tooltip; text that is a node is read from the page after it is drawn.
function Cut({ part, text, children }: { part: 'r' | 'n' | 'm'; text?: string; children: ReactNode }) {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (el && text === undefined) el.dataset.t = el.textContent ?? '';
  });
  return <span ref={ref} className={`msg-cut msg-cut-${part}`} data-t={text} title={text}>{children}</span>;
}

// How deep a message's other keys draw as rows: a tool call's arguments are four levels down.
const DEEP = 8;

// role is the message's role as the call sent it (system, user, assistant, tool); name is who sent it,
// such as a tool's name; meta sits beside them (a token count, a time), and a meta of 0, false or '' is no
// meta, so a caller may write count && <span>…</span>. A role, a name or a meta too long for the header is
// cut with an ellipsis, never dropped.
// format text (default) is the rendered side: the text with its line breaks, or "No text" for one that is
// null, empty or only spaces; text that is a JSON object or list is drawn as rows of its keys and values.
// Under the text come the message's other keys as rows: extra when given, else what raw holds beside role,
// name and content (tool_calls, tool_call_id, finish_reason), with a tool call's arguments read as rows.
// format code draws the text in a code block exactly as sent. format json is the JSON side: raw, when
// given, printed exactly as it is (no envelope, no display label for a role), else messageJson.
// fold starts the card as one line, the role and the start of its text, with a button that opens it: a
// long system prompt above a conversation. Opened or folded with the focus on the button pressed, the
// button drawn in its place has the focus.
// The copy button copies what is shown (the text, or the JSON on the JSON side) and says "Copied" to a screen
// reader too. Where the browser gives the page no clipboard (plain http) it copies by a field nobody sees, as
// the id chip does (copyByField.ts).
export function MessageCard({ role, name, text, format = 'text', meta, raw, extra, fold, className, ...rest }: {
  role: string;
  name?: string;
  text: string | null;
  format?: 'text' | 'code' | 'json';
  meta?: ReactNode;
  raw?: unknown;
  extra?: Record<string, unknown>;
  fold?: boolean;
} & HTMLAttributes<HTMLElement>): ReactElement {
  const [copied, setCopied] = useState(false);
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const box = useRef<HTMLElement>(null);
  // Opening and folding replace the pressed button with the other one. When the pressed one had the focus
  // (a key press, or a mouse press in a browser that focuses a button) the other takes it, so it never
  // falls to the page.
  const held = useRef(false);
  const setShown = (to: boolean, pressed: HTMLElement) => {
    held.current = pressed === document.activeElement;
    setOpen(to);
  };
  useLayoutEffect(() => {
    if (!held.current) return;
    held.current = false;
    box.current?.querySelector<HTMLElement>('.msg-open, .msg-less')?.focus();
  }, [open]);
  const label = roleLabel(role);
  const said = text ?? '';
  const json = raw !== undefined ? rawJson(raw) : messageJson(role, name, said);
  const shown = format === 'json' ? json : said.trim() || raw === undefined ? said : json;
  const copy = () => {
    void copyText(shown).then((ok) => {
      if (!ok) return;
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 2000);
    });
  };
  const copyButton = (
    <>
      <IconButton icon={copied ? 'check' : 'copy'} label={copied ? 'Copied' : 'Copy message'} className="msg-copy" onClick={copy} />
      <span className="msg-said" aria-live="polite">{copied ? 'Copied' : ''}</span>
    </>
  );
  const kind = <span className="msg-kind"><Icon name={lookup(ROLE_ICON, role.toLowerCase()) ?? 'prompt'} size={12} /></span>;
  const named = rest['aria-label'] ?? `${label} message`;
  if (fold && !open && format !== 'json') {
    return (
      <article {...rest} ref={box} className={cx('msg', 'one', className)} aria-label={named}>
        <button type="button" className="msg-open" aria-expanded="false" aria-label={`Show the whole ${label} message`} onClick={(e) => setShown(true, e.currentTarget)}>
          {kind}
          <b>{label}</b>
          <span className="msg-line">{said.trim() ? said : 'No text'}</span>
        </button>
        {copyButton}
      </article>
    );
  }
  const rows = format === 'text' ? parsed(said) : undefined;
  const more = format === 'text' ? extra ?? extraOf(raw) : undefined;
  let body: ReactNode;
  if (format !== 'text') body = <pre className="msg-b msg-code">{shown}</pre>;
  else if (rows) body = <div className="msg-b msg-rows"><ValueRows value={readable(rows)} maxDepth={DEEP} /></div>;
  else body = <div className="msg-b">{said.trim() ? said : <span className="muted">No text</span>}</div>;
  return (
    <article {...rest} ref={box} className={cx('msg', className)} aria-label={named}>
      <header className="msg-h">
        {kind}
        <Cut part="r" text={label}><b>{label}</b></Cut>
        {name && <Cut part="n" text={name}><small className="mono">{name}</small></Cut>}
        {meta && meta !== true ? <Cut part="m" text={typeof meta === 'string' || typeof meta === 'number' ? String(meta) : undefined}><span className="msg-meta">{meta}</span></Cut> : null}
        <span className="msg-sp" />
        {fold && open && <IconButton icon="chev" label={`Show less of the ${label} message`} className="msg-copy msg-less" aria-expanded="true" onClick={(e) => setShown(false, e.currentTarget)} />}
        {copyButton}
      </header>
      {body}
      {more && Object.keys(more).length > 0 && <div className="msg-b msg-x"><ValueRows value={readable(more)} maxDepth={DEEP} /></div>}
    </article>
  );
}
