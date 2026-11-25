// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The filter bar: one field holding the filter grammar as typed, applied on Enter or on blur when it
// changed, so the page asks once per filter and never once per keystroke. Under it, one chip per filter
// the server echoed, written back with termOf; removing one applies the other chips' terms. The app never
// parses the grammar: the chips are the server's reading of it.
import { useState } from 'react';
import { Icon } from '../../ui/kit';
import { type Filter, termOf } from './analytics';

export function WhereBar({ where, filters, error, onApply }: {
  where: string; // the applied filter, from the address
  filters: Filter[]; // the last answer's echo of it
  error?: string; // the server's message for a filter it refused
  onApply(where: string): void;
}) {
  const [text, setText] = useState(where);
  // A new where from elsewhere (a chip, a view, Back) replaces the text; the text typed stays otherwise.
  const [seen, setSeen] = useState(where);
  if (seen !== where) {
    setSeen(where);
    setText(where);
  }
  const apply = () => {
    if (text !== where) onApply(text);
  };
  const terms = filters.map(termOf);

  return (
    <div className="an-where">
      <input
        className="input mono an-where-input"
        aria-label="Filter"
        placeholder="operation:support.* -status:ok cost:>0.01"
        spellCheck={false}
        autoCapitalize="off"
        autoComplete="off"
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => e.key === 'Enter' && apply()}
        onBlur={apply}
      />
      {error && <p className="an-where-err" role="alert">{error}</p>}
      {terms.length > 0 && (
        <ul className="an-chips" aria-label="Filters">
          {terms.map((t, i) => (
            <li key={`${i}:${t}`} className="an-chip">
              <span className="mono">{t}</span>
              {/* The press keeps the focus in the field, so its blur does not apply typed text before the chip goes. */}
              <button
                type="button"
                aria-label={`Remove ${t}`}
                title={`Remove ${t}`}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => onApply(terms.filter((_, j) => j !== i).join(' '))}
              >
                <Icon name="x" size={12} />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
