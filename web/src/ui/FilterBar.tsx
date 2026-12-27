// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { type KeyboardEvent, useEffect, useId, useRef, useState } from 'react';
import { lookup } from '../lib/lookup';
import { type Facet, type Filters, filterTokens, formatFilter, parseFilter } from './filter';
import { Button, Icon } from './kit';

// suggestions are what the row under the field offers for the token being typed: each facet's
// "key:", or after "key:" that facet's values, each under its word when the facet has words. A value is
// offered when it, its word or a part of a word "A or B" starts with what was typed; what it writes is the value.
function suggestions(text: string, facets: Facet[]): { label: string; text: string }[] {
  const ended = text === '' || /\s$/.test(text);
  const all = filterTokens(text);
  const last = ended ? '' : (all[all.length - 1] ?? '');
  const head = text.slice(0, text.length - last.length);
  const colon = last.indexOf(':');
  if (colon > 0) {
    const f = facets.find((x) => x.key === last.slice(0, colon));
    const typed = last.slice(colon + 1).replace(/^"/, '');
    const word = (v: string) => lookup(f?.words, v);
    // A word "A or B" is found by either part too, as parseFilter takes either.
    const byWord = (v: string) => {
      const w = word(v)?.toLowerCase();
      return !!w && [w, ...w.split(' or ')].some((part) => part.startsWith(typed.toLowerCase()));
    };
    return (f?.values ?? [])
      .filter((v) => (v.startsWith(typed) || byWord(v)) && v !== typed)
      .map((v) => ({ label: word(v) ?? v, text: `${head}${f!.key}:${/\s/.test(v) ? `"${v}"` : v} ` }));
  }
  return facets
    .filter((f) => f.key.startsWith(last))
    .map((f) => ({ label: `${f.key}:`, text: `${head}${f.key}:` }));
}

// FilterBar is the filter field the spend, registry and calls screens share. Enter applies the
// text: the valid filters and the free text go to onChange, and each error shows under the field.
export function FilterBar({ facets, value, free = '', onChange, placeholder = 'Filter' }: {
  facets: Facet[];
  value: Filters;
  free?: string;
  onChange(filters: Filters, free: string): void;
  placeholder?: string;
}) {
  const shown = formatFilter(value, free);
  const [text, setText] = useState(shown);
  const [errors, setErrors] = useState<string[]>([]);
  const [focused, setFocused] = useState(false);
  const applied = useRef<string | null>(null); // what Enter last sent, so its echo keeps the typed text
  const input = useRef<HTMLInputElement>(null);
  const errId = useId();

  // Follow a change from outside: a link, the back button.
  useEffect(() => {
    if (applied.current === shown) {
      applied.current = null;
      return;
    }
    applied.current = null;
    setText(shown);
    setErrors([]);
  }, [shown]);

  const apply = () => {
    const p = parseFilter(text, facets);
    const next = formatFilter(p.filters, p.free);
    setErrors(p.errors);
    if (!p.errors.length) setText(next);
    if (next !== shown) applied.current = next;
    onChange(p.filters, p.free);
  };

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter') {
      e.preventDefault();
      apply();
    } else if (e.key === 'Escape' && text !== shown) {
      e.stopPropagation();
      setText(shown);
      setErrors([]);
    }
  };

  const offered = focused ? suggestions(text, facets) : [];
  return (
    <div className="filter">
      <div className="filter-in">
        <Icon name="search" size={14} />
        <input
          ref={input}
          className="input"
          value={text}
          placeholder={placeholder}
          aria-label={placeholder}
          aria-invalid={errors.length ? true : undefined}
          aria-describedby={errors.length ? errId : undefined}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={onKeyDown}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
        />
      </div>
      {offered.length > 0 && (
        <div className="filter-sug" aria-label="Suggestions">
          {offered.map((s) => (
            <Button
              key={s.label}
              variant="ghost"
              size="xs"
              className="mono"
              // Keep the focus in the field, so the row stays open.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                setText(s.text);
                input.current?.focus();
              }}
            >
              {s.label}
            </Button>
          ))}
        </div>
      )}
      {errors.length > 0 && (
        <div id={errId} className="filter-err" role="alert">
          {errors.map((e) => <div key={e}>{e}</div>)}
        </div>
      )}
    </div>
  );
}
