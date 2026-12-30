// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A CodeMirror 6 editor for a template, with its {{ }} tokens marked.
//
// CodeMirror loads on first use, in chunks of its own, so the screens that show no editor do not
// carry it.
//
// The app's CSP is style-src 'self'. CodeMirror's styles come from style-mod, which writes a
// <style> element (refused by that CSP) into a document, and a constructed style sheet
// (adoptedStyleSheets, which the CSP allows) into a shadow root. So every editor lives in a shadow
// root of its host element: its look comes from the theme below, its size and border from
// prompts.css on the host. CodeMirror sets inline styles only through the CSSOM, which the CSP
// allows too.
import { type CSSProperties, useEffect, useRef, useState } from 'react';
import type { AnnotationType, Compartment, Extension } from '@codemirror/state';
import type { DecorationSet, EditorView, ViewUpdate } from '@codemirror/view';
import { scanTemplate } from './template';

export interface CodeMirror {
  state: typeof import('@codemirror/state');
  view: typeof import('@codemirror/view');
  commands: typeof import('@codemirror/commands');
  templateMarks: Extension; // marks variables with the class pr-var and includes with pr-include
  editorTheme: Extension; // CodeMirror's look in the app's colors
  minHeight(lines: number): Extension; // the editor's least height in lines
  fromParent: AnnotationType<boolean>; // a value written by the parent, not typed
}

// A candidate is "{{", then no brace or line break, then "}}". Every token starts a candidate and
// is all of it, and no token starts inside one, so scanning each candidate marks exactly the tokens
// scanTemplate finds.
const CANDIDATE = /\{\{ *>? *[A-Za-z0-9_./@-]* *\}\}/g;

function parts(state: CodeMirror['state'], v: CodeMirror['view']): Omit<CodeMirror, 'state' | 'view' | 'commands'> {
  const marks = { variable: v.Decoration.mark({ class: 'pr-var' }), include: v.Decoration.mark({ class: 'pr-include' }) };
  const marker = new v.MatchDecorator({
    regexp: CANDIDATE,
    decoration: (m) => {
      const t = scanTemplate(m[0]);
      const kind = t.length === 1 ? t[0].kind : 'text';
      return kind === 'text' ? null : marks[kind];
    },
  });
  const templateMarks = v.ViewPlugin.fromClass(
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
  // The tokens come from tokens.css and reach into the shadow root as inherited custom properties.
  const editorTheme = v.EditorView.theme({
    '&': { flex: '1 1 auto', color: 'var(--text)', backgroundColor: 'transparent', fontSize: '12.5px' },
    '&.cm-focused': { outline: 'none' },
    '.cm-scroller': { flex: '1 1 auto', fontFamily: 'var(--mono)', lineHeight: '1.55' },
    '.cm-content': { alignSelf: 'stretch', caretColor: 'var(--text)', padding: '8px 0' },
    '.cm-line': { padding: '0 10px' },
    '.cm-gutters': { backgroundColor: 'var(--well)', color: 'var(--faint)', borderRight: '1px solid var(--line)' },
    '&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': { backgroundColor: 'var(--sel)' },
    // A variable and an include are marked as the kit marks a value in a snippet: a grey tint and a heavier
    // weight, no color (violet is for selection and focus, green for what runs or passes). An include names
    // another prompt, so it is underlined too.
    '.pr-var': { color: 'var(--text)', backgroundColor: 'var(--sel)', borderRadius: '4px', fontWeight: '500' },
    '.pr-include': {
      color: 'var(--text)', backgroundColor: 'var(--sel)', borderRadius: '4px', fontWeight: '500',
      textDecoration: 'underline dotted var(--line-strong)', textUnderlineOffset: '3px',
    },
  });
  const heights = new Map<number, Extension>(); // one theme per count, made once
  const minHeight = (lines: number) => {
    if (!heights.has(lines)) heights.set(lines, v.EditorView.theme({ '.cm-content': { minHeight: `calc(${lines} * 1.55em + 16px)` } }));
    return heights.get(lines)!;
  };
  return { templateMarks, editorTheme, minHeight, fromParent: state.Annotation.define<boolean>() };
}

let loading: Promise<CodeMirror> | undefined;

// loadCodeMirror loads CodeMirror once, for every editor. A load that fails is forgotten, so the next
// editor tries again: a tab left open across an upgrade asks for chunk names the server no longer has.
export function loadCodeMirror(): Promise<CodeMirror> {
  loading ??= Promise.all([import('@codemirror/state'), import('@codemirror/view'), import('@codemirror/commands')]).then(
    ([state, view, commands]) => ({ state, view, commands, ...parts(state, view) }),
    (e: unknown) => {
      loading = undefined;
      throw e;
    },
  );
  return loading;
}

// NOT_LOADED is what an editor's box says when CodeMirror did not load.
export const NOT_LOADED = 'The editor did not load. Reload the page.';

// shadowParent is a new element inside host's shadow root, for an editor to mount in.
export function shadowParent(host: HTMLElement): { root: ShadowRoot; parent: HTMLDivElement } {
  const root = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
  const parent = document.createElement('div');
  parent.className = 'pr-cm';
  root.appendChild(parent);
  return { root, parent };
}

export function CodeEditor({ value, onChange, label, minLines = 3 }: {
  value: string;
  onChange?: (value: string) => void; // absent: read only
  label: string; // the editor's aria-label
  minLines?: number;
}) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<{ view: EditorView; cm: CodeMirror; access: Compartment } | null>(null);
  const [failed, setFailed] = useState(false);
  const readOnly = !onChange;
  // The view is made once, from the newest props when CodeMirror has loaded. Its height stays the one
  // it was made with; read only and the label follow the props (the effect below).
  const latest = useRef({ value, onChange, readOnly, label, minLines });
  latest.current = { value, onChange, readOnly, label, minLines };

  useEffect(() => {
    let live = true;
    let made: { view: EditorView; parent: HTMLElement } | undefined;
    void loadCodeMirror().then((cm) => {
      if (!live || !host.current) return;
      const { root, parent } = shadowParent(host.current);
      // The editor is as tall as its host: a host a page stretches (the prompt editor's template) is all editor.
      Object.assign(parent.style, { display: 'flex', flexDirection: 'column', flex: '1 1 auto' });
      const at = latest.current;
      const access = new cm.state.Compartment();
      const v = new cm.view.EditorView({
        root,
        parent,
        state: cm.state.EditorState.create({
          doc: latest.current.value,
          extensions: [
            cm.commands.history(),
            cm.view.keymap.of([...cm.commands.defaultKeymap, ...cm.commands.historyKeymap]),
            cm.view.EditorView.lineWrapping,
            access.of(accessOf(cm, at.readOnly, at.label)),
            cm.view.EditorView.updateListener.of((u) => {
              if (u.docChanged && !u.transactions.some((t) => t.annotation(cm.fromParent))) latest.current.onChange?.(u.state.doc.toString());
            }),
            cm.templateMarks,
            cm.editorTheme,
            cm.minHeight(at.minLines),
          ],
        }),
      });
      made = { view: v, parent };
      view.current = { view: v, cm, access };
    }, () => live && setFailed(true));
    return () => {
      live = false;
      made?.view.destroy();
      made?.parent.remove();
      view.current = null;
    };
  }, []);

  useEffect(() => {
    const at = view.current;
    at?.view.dispatch({ effects: at.access.reconfigure(accessOf(at.cm, readOnly, label)) });
  }, [readOnly, label]);

  // A new value from the parent replaces the text in one transaction.
  useEffect(() => {
    const at = view.current;
    if (at && at.view.state.doc.toString() !== value) {
      at.view.dispatch({ changes: { from: 0, to: at.view.state.doc.length, insert: value }, annotations: at.cm.fromParent.of(true) });
    }
  }, [value]);

  // CodeMirror mounts in a shadow root only once it loaded, so a message in the box shows.
  // The host holds the editor's height before the editor is there (prompts.css reads --pr-lines): the least it is
  // made with, or the lines its text has, so what is under it does not move when CodeMirror arrives.
  const lines = Math.max(minLines, value.split('\n').length);
  return (
    <div ref={host} className={onChange ? 'pr-code' : 'pr-code ro'} style={{ '--pr-lines': lines } as CSSProperties}>
      {failed && <p className="pr-err" role="alert">{NOT_LOADED}</p>}
    </div>
  );
}

// accessOf is whether an editor takes typing, and its aria-label.
function accessOf(cm: CodeMirror, readOnly: boolean, label: string): Extension {
  return [cm.state.EditorState.readOnly.of(readOnly), cm.view.EditorView.contentAttributes.of({ 'aria-label': label })];
}
