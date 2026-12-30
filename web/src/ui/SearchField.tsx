// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { Fragment, type InputHTMLAttributes, isValidElement, type ReactNode, useEffect, useId, useRef } from 'react';
import { Icon } from './kit';
import { Popover } from './Popover';
import '../styles/toolbar.css';

// SearchForm is one form of typed filter as the help panel writes it: the term as a person types it, and what it does.
export interface SearchForm { term: string; says: string }

// SEARCH_FORMS are the three forms the server's term grammar has (ui/filter.ts). A list that takes fewer names
// the ones it takes: help={[SEARCH_FORMS.exact]}.
export const SEARCH_FORMS = {
  exact: { term: 'key:value', says: 'Only rows with that value' },
  not: { term: '-key:value', says: 'Leaves those rows out' },
  prefix: { term: 'key:val*', says: 'Values that start with val' },
} as const satisfies Record<string, SearchForm>;

// What a list's filter text takes unless the list says otherwise: all three.
const GRAMMAR: SearchForm[] = [SEARCH_FORMS.exact, SEARCH_FORMS.not, SEARCH_FORMS.prefix];

// formsOf reads help as a list of forms: an array of nothing but forms. Anything else is help to show as it is.
function formsOf(help: unknown): SearchForm[] | undefined {
  const form = (f: unknown) => typeof f === 'object' && f !== null && !isValidElement(f)
    && typeof (f as SearchForm).term === 'string' && typeof (f as SearchForm).says === 'string';
  return Array.isArray(help) && help.every(form) ? help as SearchForm[] : undefined;
}

// SearchField is a list's search box: a magnifier, an optional picker of what the text searches (fields, field,
// onField) and the field, named by its placeholder. It is controlled, so it shows what value says, also when the
// address changes under it: each keystroke goes to onChange, and onCommit gets the settled text, on Enter and
// when the focus leaves the field with a text it did not come in with. A screen replaces the address on the
// first and adds a step to the history on the second. A value that changes under the focused field without a
// keystroke (the address changed) is the screen's text, not the person's: leaving with it commits nothing. The
// Enter that ends a composition (an input method picking its candidate) commits nothing either. The violet ring
// is the field's while its text or its picker has the focus; the help button has a ring of its own. error turns
// the box red and reads under it; in a Toolbar the message takes a line of its own. help adds an info button at
// the field's end whose panel explains the typed grammar (key:value, a leading - to leave out, a trailing * for
// a prefix) and then shows help itself: the keys the screen takes only typed. help as true is the grammar alone.
// help as a list of forms (SEARCH_FORMS.exact, or a form of the list's own) shows those and no other: a list whose
// server takes one exact value per key does not offer "-key:value". help false, like no help, draws no button.
// helpTitle is the title over the forms, "Typed filters" unless said: a search of plain words names its own.
// keys are the keys the list's filter takes ("group", "model"): the help names them after the forms, so "key" is
// no riddle. A list on ui/listTools.tsx gets them with the rest of its search props.
// keyMenu adds the picker of a filter key, for a list whose filter is typed as key:value: a small menu before the
// field ("Field") that lists the keys in words, each with what it writes. A pick writes the key and a colon at
// the end of the text, a space after what is there, and puts the caret after them, so the next thing typed is
// the value; a key the text already ends in is not written twice. The pick goes through onChange as a keystroke
// does and commits nothing: "role:" is half a term until the person settles it. A list passes the keys it takes,
// and a list that passes none has no such menu.
// Beside a peek the pickers and the help are hidden. Extra props go to the input: an id replaces the field's own,
// an aria-describedby is read before the error, and onKeyDown, onFocus and onBlur are called before the field's
// own.
export function SearchField({ value, onChange, onCommit, placeholder, fields, field, onField, keyMenu, error, help, helpTitle = 'Typed filters', keys, id: given,
  'aria-describedby': described, onKeyDown, onFocus, onBlur, ...rest }: {
  value: string;
  onChange(text: string): void;
  onCommit?(text: string): void;
  placeholder: string;
  fields?: { value: string; label: string }[];
  field?: string;
  onField?(v: string): void;
  keyMenu?: readonly { key: string; label: string }[];
  error?: string;
  help?: ReactNode | SearchForm[];
  helpTitle?: string;
  keys?: readonly string[];
} & Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'placeholder'>) {
  const own = useId();
  const id = given ?? own;
  const errId = `${id}-err`;
  const input = useRef<HTMLInputElement>(null);
  // The text the field came in with, the one last committed, or the one the screen put under it: leaving with
  // it says nothing new.
  const settled = useRef(value);
  const commit = (text: string) => {
    settled.current = text;
    onCommit?.(text);
  };
  // typing is set by a keystroke until the render it causes: a value that arrives without one is the screen's.
  const typing = useRef(false);
  const seen = useRef(value);
  useEffect(() => {
    if (value !== seen.current && !typing.current) settled.current = value;
    seen.current = value;
    typing.current = false;
  });
  const picked = fields?.find((f) => f.value === field) ?? fields?.[0];
  // caret is where the caret goes once the text a picked key wrote is drawn: its end.
  const caret = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (caret.current === undefined) return;
    const at = Math.min(caret.current, value.length);
    caret.current = undefined;
    input.current?.setSelectionRange(at, at);
  });
  // writeKey puts "key:" at the end of the text, as the person's own typing, and the focus in the field.
  const writeKey = (key: string) => {
    const term = `${key}:`;
    // Written already when the text's last word is this key and its colon: "status:" does not end in the key "us".
    const text = value.trimEnd().split(/\s+/).pop() === term
      ? value : `${value}${value === '' || /\s$/.test(value) ? '' : ' '}${term}`;
    input.current?.focus();
    if (text === value) {
      input.current?.setSelectionRange(text.length, text.length);
      return;
    }
    caret.current = text.length;
    typing.current = true;
    onChange(text);
  };
  const forms = formsOf(help);
  const helped = forms ? forms.length > 0 : help !== undefined && help !== null && help !== false && help !== '';
  return (
    <>
      {/* A press on the box's own padding lands in the field, as one on the magnifier does. */}
      <div className={error ? 'srch err' : 'srch'} onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        e.preventDefault();
        input.current?.focus();
      }}>
        {/* The key menu is before the label in the page, so Tab meets it before the text, and outside the label,
            so a press in its panel does not land in the field; the sheet draws it after the magnifier. */}
        {keyMenu && keyMenu.length > 0 && (
          <Popover label="Filter by a field" className="srch-km pk-hide" button={(b) => (
            <button type="button" className="srch-key" aria-label="Filter by a field" title="Filter by a field" {...b}>
              Field<Icon name="chev" size={12} />
            </button>
          )}>
            {(close) => keyMenu.map((k) => (
              <button key={k.key} type="button" role="menuitem" className="menu-row" onClick={() => {
                close();
                writeKey(k.key);
              }}>
                <span className="pop-t">{k.label}</span>
                <code className="srch-kc">{k.key}:</code>
              </button>
            ))}
          </Popover>
        )}
        {/* htmlFor points at the input, so a click on the magnifier focuses it and not the picker. */}
        <label className="srch-in" htmlFor={id}>
          <Icon name="search" size={14} />
          {fields && picked && (
            <span className="srch-field pk-hide">
              <span aria-hidden="true">{picked.label}</span>
              <Icon name="chev" size={12} />
              <select aria-label="Search in" value={picked.value} onChange={(e) => onField?.(e.target.value)}>
                {fields.map((f) => <option key={f.value} value={f.value}>{f.label}</option>)}
              </select>
            </span>
          )}
          <input type="text" autoComplete="off" spellCheck={false} aria-label={placeholder} {...rest} ref={input} id={id} value={value}
            placeholder={placeholder} aria-invalid={error ? true : undefined}
            aria-describedby={[described, error ? errId : undefined].filter(Boolean).join(' ') || undefined}
            onChange={(e) => {
              typing.current = true;
              onChange(e.target.value);
            }}
            onFocus={(e) => {
              onFocus?.(e);
              settled.current = value;
            }}
            onKeyDown={(e) => {
              onKeyDown?.(e);
              // Not the Enter that picks an input method's candidate: the text is not settled yet.
              if (e.key === 'Enter' && !e.defaultPrevented && !e.nativeEvent.isComposing && e.keyCode !== 229) commit(value);
            }}
            onBlur={(e) => {
              onBlur?.(e);
              if (value !== settled.current) commit(value);
              // A keystroke the screen did not take is over with the visit: what comes next is the screen's.
              typing.current = false;
            }} />
        </label>
        {helped && (
          <Popover label="Search help" role="dialog" align="end" className="srch-help pk-hide" button={(b) => (
            <button type="button" className="srch-q" aria-label="Search help" title="Search help" {...b}><Icon name="info" size={14} /></button>
          )}>
            <div className="srch-tip">
              <div className="pop-lbl" role="presentation">{helpTitle}</div>
              <dl className="srch-gram">
                {(forms ?? GRAMMAR).map(({ term, says }) => <div key={term}><dt><code>{term}</code></dt><dd>{says}</dd></div>)}
              </dl>
              {keys && keys.length > 0 && (
                <div className="srch-keys">Keys:{keys.map((k) => <Fragment key={k}>{' '}<code>{k}</code></Fragment>)}</div>
              )}
              {help !== true && !forms && <div className="srch-more">{help as ReactNode}</div>}
            </div>
          </Popover>
        )}
      </div>
      {error && <div id={errId} className="field-err srch-err" role="alert">{error}</div>}
    </>
  );
}
