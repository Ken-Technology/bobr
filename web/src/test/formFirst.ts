// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// expectFormFirst fails when container opens on JSON instead of a form: when it holds the editor's
// JSON view ([data-json-editor]), or a text area or a CodeMirror editor whose text is a JSON object or
// array. It looks in the container and in every dialog drawn outside it (a Dialog is drawn in the
// body), so a confirm or a step that opens on JSON fails too. Every form test calls it on its editor's
// default view. A text area inside [data-code-field] is skipped: a labelled code field may hold JSON.
export function expectFormFirst(container: HTMLElement): void {
  const roots = [container, ...[...document.body.querySelectorAll<HTMLElement>('[role="dialog"]')].filter((d) => !container.contains(d))];
  for (const root of roots) {
    const json = root.querySelector('[data-json-editor]');
    if (json) throw new Error(`The view opens on the JSON editor (${describe(json)}), not on a form.`);
    for (const area of root.querySelectorAll('textarea')) {
      // A code field (data-code-field) holds one of the few values that are JSON by nature: a sample
      // request or response, a JSON Schema, a request body. Its JSON is allowed.
      if (area.closest('[data-code-field]')) continue;
      if (isJson(area.value)) throw new Error(`The view opens on a text area that holds JSON (${describe(area)}), not on a form.`);
    }
    for (const cm of root.querySelectorAll('.cm-content')) {
      const lines = cm.querySelectorAll('.cm-line');
      const text = lines.length ? [...lines].map((l) => l.textContent).join('\n') : (cm.textContent ?? '');
      if (isJson(text)) throw new Error(`The view opens on a code editor that holds JSON (${describe(cm.closest('.cm-editor') ?? cm)}), not on a form.`);
    }
  }
}

// isJson says text is a JSON object or array, the shapes a spec or a list of cases is written in.
function isJson(text: string): boolean {
  const t = text.trim();
  if (!t.startsWith('{') && !t.startsWith('[')) return false;
  try {
    const v: unknown = JSON.parse(t);
    return typeof v === 'object' && v !== null;
  } catch {
    return false;
  }
}

function describe(el: Element): string {
  const label = el.getAttribute('aria-label') ?? (el.id ? [...el.ownerDocument.querySelectorAll('label')].find((l) => l.htmlFor === el.id)?.textContent : null);
  return label ? `"${label}"` : `<${el.tagName.toLowerCase()}>`;
}
