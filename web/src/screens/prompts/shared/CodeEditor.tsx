// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A CodeMirror 6 editor for a template, with its {{ }} tokens marked.
//
// The app's CSP is style-src 'self'. CodeMirror's styles come from style-mod, which writes a
// <style> element (refused by that CSP) into a document, and a constructed style sheet
// (adoptedStyleSheets, which the CSP allows) into a shadow root. So every editor lives in a shadow
// root of its host element: its look comes from the theme below, its size and border from
// prompts.css on the host.
import { useEffect, useRef } from 'react';
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
import { Annotation, EditorState, type Extension } from '@codemirror/state';
import { Decoration, type DecorationSet, EditorView, keymap, MatchDecorator, ViewPlugin, type ViewUpdate } from '@codemirror/view';
import { scanTemplate } from './template';

// shadowParent is a new element inside host's shadow root, for an editor to mount in.
export function shadowParent(host: HTMLElement): { root: ShadowRoot; parent: HTMLDivElement } {
  const root = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
  const parent = document.createElement('div');
  parent.className = 'pr-cm';
  root.appendChild(parent);
  return { root, parent };
}

// A candidate is "{{", then no brace or line break, then "}}". Every token starts a candidate and
// is all of it, and no token starts inside one, so scanning each candidate marks exactly the tokens
// scanTemplate finds.
const CANDIDATE = /\{\{ *>? *[A-Za-z0-9_./@-]* *\}\}/g;
const VAR_MARK = Decoration.mark({ class: 'pr-var' });
const INCLUDE_MARK = Decoration.mark({ class: 'pr-include' });

const marker = new MatchDecorator({
  regexp: CANDIDATE,
  decoration: (m) => {
    const t = scanTemplate(m[0]);
    if (t.length !== 1) return null;
    return t[0].kind === 'variable' ? VAR_MARK : t[0].kind === 'include' ? INCLUDE_MARK : null;
  },
});

// templateMarks marks variables with the class pr-var and includes with pr-include.
export const templateMarks: Extension = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = marker.createDeco(view);
    }
    update(u: ViewUpdate) {
      this.decorations = marker.updateDeco(u, this.decorations);
    }
  },
  { decorations: (p) => p.decorations },
);

// editorTheme keeps CodeMirror plain and in the app's colors; the tokens come from tokens.css and
// reach into the shadow root as inherited custom properties.
export const editorTheme: Extension = EditorView.theme({
  '&': { color: 'var(--text)', backgroundColor: 'transparent', fontSize: '12.5px' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: '1.55' },
  '.cm-content': { caretColor: 'var(--text)', padding: '8px 0' },
  '.cm-line': { padding: '0 10px' },
  '.cm-gutters': { backgroundColor: 'var(--well)', color: 'var(--faint)', borderRight: '1px solid var(--line)' },
  '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': { backgroundColor: 'var(--sel)' },
  '.pr-var': { color: 'var(--violet)', backgroundColor: 'var(--violet-tint)', borderRadius: '3px' },
  '.pr-include': { color: 'var(--green)', backgroundColor: 'var(--green-bg)', borderRadius: '3px' },
});

// minHeight sets the editor's least height in lines; one theme per count, made once.
const minThemes = new Map<number, Extension>();
function minHeight(lines: number): Extension {
  let t = minThemes.get(lines);
  if (!t) {
    t = EditorView.theme({ '.cm-content': { minHeight: `calc(${lines} * 1.55em + 16px)` } });
    minThemes.set(lines, t);
  }
  return t;
}

// fromParent marks the transaction that writes a new value from the parent, so it is not echoed
// back through onChange.
const fromParent = Annotation.define<boolean>();

export function CodeEditor({ value, onChange, label, minLines = 3 }: {
  value: string;
  onChange?: (value: string) => void; // absent: read only
  label: string; // the editor's aria-label
  minLines?: number;
}) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const changed = useRef(onChange);
  changed.current = onChange;
  // The view is made once, with what the first render gave it.
  const first = useRef({ value, readOnly: !onChange, label, minLines });

  useEffect(() => {
    const { root, parent } = shadowParent(host.current!);
    const at = first.current;
    const v = new EditorView({
      root,
      parent,
      state: EditorState.create({
        doc: at.value,
        extensions: [
          history(),
          keymap.of([...defaultKeymap, ...historyKeymap]),
          EditorView.lineWrapping,
          EditorState.readOnly.of(at.readOnly),
          EditorView.contentAttributes.of({ 'aria-label': at.label }),
          EditorView.updateListener.of((u) => {
            if (u.docChanged && !u.transactions.some((t) => t.annotation(fromParent))) changed.current?.(u.state.doc.toString());
          }),
          templateMarks,
          editorTheme,
          minHeight(at.minLines),
        ],
      }),
    });
    view.current = v;
    return () => {
      v.destroy();
      parent.remove();
      view.current = null;
    };
  }, []);

  useEffect(() => {
    const v = view.current;
    if (v && v.state.doc.toString() !== value) {
      v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value }, annotations: fromParent.of(true) });
    }
  }, [value]);

  return <div ref={host} className={onChange ? 'pr-code' : 'pr-code ro'} data-label={label} />;
}
