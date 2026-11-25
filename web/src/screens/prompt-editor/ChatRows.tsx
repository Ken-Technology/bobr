// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The messages of a chat prompt, one row each: a role and its template, or a placeholder that takes
// messages the caller sends.
import { useState } from 'react';
import { Button } from '../../ui/kit';
import { CodeEditor } from '../prompts/shared/CodeEditor';
import type { PromptMessage } from '../prompts/shared/types';

const ROLES = ['system', 'user', 'assistant'] as const;
const MAX_MESSAGES = 100;
const CALLER = 'messages'; // the placeholder name that takes the caller's messages

// TemplateEditor is a CodeEditor that keeps the text it mounts with as its value. CodeEditor writes
// a value that differs from its text over that text, and the echo of what was typed can reach it a
// key or two behind the typing, which undoes those keys. To replace the text from outside, remount
// it with a new key.
export function TemplateEditor(props: Parameters<typeof CodeEditor>[0]) {
  const [first] = useState(props.value);
  return <CodeEditor {...props} value={first} />;
}

export function ChatRows({ messages, onChange }: {
  messages: PromptMessage[];
  onChange?: (messages: PromptMessage[]) => void; // absent: read only
}) {
  // generation counts the moves and removals. Rows are keyed by it and their place, so "Message 2"
  // stays the second row and a move or removal remounts the editors with their new text and labels.
  const [generation, setGeneration] = useState(0);
  const set = (i: number, m: PromptMessage) => onChange?.(messages.map((x, j) => (j === i ? m : x)));
  const reshape = (next: PromptMessage[]) => {
    setGeneration((g) => g + 1);
    onChange?.(next);
  };
  const move = (i: number, to: number) => {
    const next = [...messages];
    [next[i], next[to]] = [next[to], next[i]];
    reshape(next);
  };
  const full = messages.length >= MAX_MESSAGES;

  return (
    <div className="pe-rows">
      {messages.map((m, i) => {
        const n = i + 1;
        return (
          <div key={`${generation}:${i}`} className="pe-row">
            <div className="pe-row-h">
              {m.placeholder !== undefined ? (
                <span className="pe-tag">Placeholder</span>
              ) : (
                <select className="input pe-role" aria-label={`Message ${n} role`} value={m.role ?? 'user'} onChange={(e) => set(i, { ...m, role: e.target.value as PromptMessage['role'] })}>
                  {ROLES.map((r) => <option key={r} value={r}>{r}</option>)}
                </select>
              )}
              <span className="sp" />
              <Button size="xs" aria-label={`Move message ${n} up`} disabled={i === 0} onClick={() => move(i, i - 1)}>Up</Button>
              <Button size="xs" aria-label={`Move message ${n} down`} disabled={i === messages.length - 1} onClick={() => move(i, i + 1)}>Down</Button>
              <Button size="xs" aria-label={`Remove message ${n}`} disabled={messages.length === 1} onClick={() => reshape(messages.filter((_, j) => j !== i))}>Remove</Button>
            </div>
            {m.placeholder !== undefined ? (
              <div className="pe-ph">
                <input
                  className="input mono"
                  aria-label={`Message ${n} placeholder`}
                  value={m.placeholder}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(e) => set(i, { placeholder: e.target.value })}
                />
                {m.placeholder === CALLER && <span className="pe-muted">The caller's messages go here</span>}
              </div>
            ) : (
              <TemplateEditor label={`Message ${n}`} value={m.content ?? ''} onChange={onChange && ((content) => set(i, { ...m, content }))} />
            )}
          </div>
        );
      })}
      <div className="pe-acts">
        <Button size="sm" disabled={full} onClick={() => onChange?.([...messages, { role: 'user', content: '' }])}>Add message</Button>
        <Button size="sm" disabled={full || messages.some((m) => m.placeholder === CALLER)} onClick={() => onChange?.([...messages, { placeholder: CALLER }])}>
          Add placeholder
        </Button>
      </div>
    </div>
  );
}
