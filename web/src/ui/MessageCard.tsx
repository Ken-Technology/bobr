// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// MessageCard is one message of a model call: who said it (the role's icon and name), a copy button, and
// what was said as text, as code or as JSON. The text is React text, never markup, a link or an image
// source: it is whatever a caller or a vendor sent. The JSON side is the one place a message is drawn as
// JSON (test/noJsonForAPerson.test.ts allows this file); a screen passes format, it never indents JSON.
import { type HTMLAttributes, type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { Icon, IconButton, type IconName } from './kit';
import '../styles/message.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// A role's icon; a role not listed here draws the prompt icon.
const ROLE_ICON: Record<string, IconName> = {
  system: 'settings', developer: 'settings', user: 'user', human: 'user', assistant: 'bot', ai: 'bot', model: 'bot', tool: 'stack', function: 'stack',
};

// roleLabel is a role as a person reads it: "assistant" is Assistant, "tool_result" is Tool result.
export function roleLabel(role: string): string {
  const words = role.trim().replace(/[_-]+/g, ' ');
  return words ? words[0].toUpperCase() + words.slice(1) : 'Message';
}

// messageJson is the message as indented JSON: its role, its name when it has one (an empty name is none),
// and its content, which is the parsed value when the text is a JSON object or array and the text itself
// otherwise.
export function messageJson(role: string, name: string | undefined, text: string): string {
  let content: unknown = text;
  try {
    const parsed: unknown = JSON.parse(text);
    if (parsed !== null && typeof parsed === 'object') content = parsed;
  } catch {
    // Plain text stays text.
  }
  return JSON.stringify({ role, name: name || undefined, content }, null, 2);
}

// role is the message's role as the call sent it (system, user, assistant, tool); name is who sent it,
// such as a tool's name; meta sits beside them (a token count, a time), and a meta of 0, false or '' is no
// meta, so a caller may write count && <span>…</span>. format text (default) draws the text with its line
// breaks, or "No text" for one that is empty or only spaces; code draws it in a code block, json draws
// messageJson. The copy button copies what is shown, says "Copied" to a screen reader too, and is left out
// where the browser gives the page no clipboard.
export function MessageCard({ role, name, text, format = 'text', meta, className, ...rest }: {
  role: string;
  name?: string;
  text: string;
  format?: 'text' | 'code' | 'json';
  meta?: ReactNode;
} & HTMLAttributes<HTMLElement>): ReactElement {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const label = roleLabel(role);
  const shown = format === 'json' ? messageJson(role, name, text) : text;
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  const copy = () => {
    void clipboard?.writeText(shown).then(() => {
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 2000);
    }, () => undefined);
  };
  return (
    <article {...rest} className={cx('msg', className)} aria-label={rest['aria-label'] ?? `${label} message`}>
      <header className="msg-h">
        <span className="msg-kind"><Icon name={ROLE_ICON[role.toLowerCase()] ?? 'prompt'} size={12} /></span>
        <b>{label}</b>
        {name && <small className="mono">{name}</small>}
        {meta && meta !== true ? <span className="msg-meta">{meta}</span> : null}
        <span className="msg-sp" />
        {clipboard?.writeText && (
          <>
            <IconButton icon={copied ? 'check' : 'copy'} label={copied ? 'Copied' : 'Copy message'} className="msg-copy" onClick={copy} />
            <span className="msg-said" aria-live="polite">{copied ? 'Copied' : ''}</span>
          </>
        )}
      </header>
      {format === 'text'
        ? <div className="msg-b">{text.trim() ? text : <span className="muted">No text</span>}</div>
        : <pre className="msg-b msg-code">{shown}</pre>}
    </article>
  );
}
