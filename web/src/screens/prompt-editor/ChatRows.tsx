// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The messages of a chat prompt, one row each: a role and its template, or a placeholder that takes
// messages the caller sends.
import { useEffect, useId, useRef, useState } from 'react';
import { Select } from '../../ui/form';
import { Button, IconButton } from '../../ui/kit';
import { CodeEditor } from '../prompts/shared/CodeEditor';
import type { PromptMessage } from '../prompts/shared/types';

type Role = NonNullable<PromptMessage['role']>;
const ROLES: { value: Role; label: string }[] = [
  { value: 'system', label: 'System' },
  { value: 'user', label: 'User' },
  { value: 'assistant', label: 'Assistant' },
];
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

// What a press leaves the focus on: the same button of the row that moved, or the Remove that took the
// removed row's place.
type After = { row: number; button: 'up' | 'down' | 'rm' };

export function ChatRows({ messages, onChange }: {
  messages: PromptMessage[];
  onChange?: (messages: PromptMessage[]) => void; // absent: read only
}) {
  // generation counts the moves and removals. Rows are keyed by it and their place, so "Message 2"
  // stays the second row and a move or removal remounts the editors with their new text and labels.
  const [generation, setGeneration] = useState(0);
  const root = useRef<HTMLDivElement>(null);
  const after = useRef<After | null>(null);
  const hint = useId();
  const set = (i: number, m: PromptMessage) => onChange?.(messages.map((x, j) => (j === i ? m : x)));
  const reshape = (next: PromptMessage[], to: After) => {
    after.current = to;
    setGeneration((g) => g + 1);
    onChange?.(next);
  };
  // The rows are drawn again after a move or a removal, so the pressed button is gone: the focus goes to
  // the button that stands for it, or to the row's other arrow when that one is off (the first row's Up).
  useEffect(() => {
    const to = after.current;
    after.current = null;
    if (!to || !root.current) return;
    const row = root.current.querySelector(`[data-row="${to.row}"]`);
    const pick = (b: After['button']) => row?.querySelector<HTMLButtonElement>(`.pe-${b}:not(:disabled)`);
    const other = to.button === 'up' ? 'down' : 'up';
    (pick(to.button) ?? (to.button === 'rm' ? undefined : pick(other)) ?? root.current.querySelector<HTMLButtonElement>('.pe-add'))?.focus();
  }, [generation]);
  const move = (i: number, to: number) => {
    const next = [...messages];
    [next[i], next[to]] = [next[to], next[i]];
    reshape(next, { row: to, button: to < i ? 'up' : 'down' });
  };
  const remove = (i: number) => reshape(messages.filter((_, j) => j !== i), { row: Math.min(i, messages.length - 2), button: 'rm' });
  const full = messages.length >= MAX_MESSAGES;

  return (
    <div className="pe-rows" ref={root} role="group" aria-label="Messages">
      {messages.map((m, i) => {
        const n = i + 1;
        return (
          <div key={`${generation}:${i}`} className="pe-row" data-row={i}>
            <div className="pe-row-h">
              {m.placeholder !== undefined ? (
                <span className="pe-tag">Placeholder</span>
              ) : (
                <Select<Role> className="pe-role" aria-label={`Message ${n} role`} value={m.role ?? 'user'} options={ROLES} disabled={!onChange}
                  onChange={(role) => set(i, { ...m, role })} />
              )}
              <span className="sp" />
              {onChange && (
                <span className="rowlist-acts">
                  <IconButton icon="down" className="rowlist-up pe-up" label={`Move message ${n} up`} disabled={i === 0} onClick={() => move(i, i - 1)} />
                  <IconButton icon="down" className="pe-down" label={`Move message ${n} down`} disabled={i === messages.length - 1} onClick={() => move(i, i + 1)} />
                  <IconButton icon="trash" className="pe-rm" label={`Remove message ${n}`} disabled={messages.length === 1} onClick={() => remove(i)} />
                </span>
              )}
            </div>
            {m.placeholder !== undefined ? (
              <div className="pe-ph">
                <input
                  className="input mono"
                  aria-label={`Message ${n} placeholder`}
                  aria-describedby={`${hint}-${i}`}
                  value={m.placeholder}
                  autoComplete="off"
                  spellCheck={false}
                  readOnly={!onChange}
                  onChange={(e) => set(i, { placeholder: e.target.value })}
                />
                {/* The gateway fills the placeholder named messages and removes any other. */}
                <span className="field-hint" id={`${hint}-${i}`}>
                  {m.placeholder === CALLER ? "The caller's messages go here" : `Nothing fills this name at the gateway: name it ${CALLER} to take the caller's messages`}
                </span>
              </div>
            ) : (
              <TemplateEditor label={`Message ${n}`} value={m.content ?? ''} onChange={onChange && ((content) => set(i, { ...m, content }))} />
            )}
          </div>
        );
      })}
      {onChange && (
        <div className="pe-acts">
          <Button size="sm" variant="ghost" icon="plus" className="pe-add" disabled={full} onClick={() => onChange([...messages, { role: 'user', content: '' }])}>Add message</Button>
          <Button size="sm" variant="ghost" icon="plus" disabled={full || messages.some((m) => m.placeholder === CALLER)} onClick={() => onChange([...messages, { placeholder: CALLER }])}>
            Add placeholder
          </Button>
        </div>
      )}
    </div>
  );
}
