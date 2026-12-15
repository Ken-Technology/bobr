// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import { createPortal } from 'react-dom';
import { expectFormFirst } from './formFirst';

describe('expectFormFirst', () => {
  it('passes a form with inputs and text areas of plain text', () => {
    const { container } = render(
      <form>
        <label htmlFor="n">Note</label>
        <textarea id="n" defaultValue="Owned by support. [draft]" />
        <textarea aria-label="Empty" defaultValue="" />
        <input aria-label="Limit" defaultValue="5" />
        <div className="cm-content"><div className="cm-line">Hello {'{{name}}'}</div></div>
      </form>,
    );
    expect(() => expectFormFirst(container)).not.toThrow();
  });

  it('fails on the JSON tab\'s editor', () => {
    const { container } = render(<textarea data-json-editor="" aria-label="Spec as JSON" defaultValue="" />);
    expect(() => expectFormFirst(container)).toThrow(/JSON editor \("Spec as JSON"\)/);
  });

  it('fails on a text area that holds a JSON object or a JSON array', () => {
    const first = render(<textarea aria-label="Spec" defaultValue={'{ "limit": 5 }'} />);
    expect(() => expectFormFirst(first.container)).toThrow(/holds JSON \("Spec"\)/);
    first.unmount();
    const second = render(<textarea aria-label="Cases" defaultValue={'[{ "input": "hi" }]'} />);
    expect(() => expectFormFirst(second.container)).toThrow(/holds JSON \("Cases"\)/);
  });

  it('fails on JSON in a CodeMirror editor', () => {
    const { container } = render(
      <div className="cm-editor" aria-label="Messages">
        <div className="cm-content"><div className="cm-line">{'{'}</div><div className="cm-line">{'  "role": "user"'}</div><div className="cm-line">{'}'}</div></div>
      </div>,
    );
    expect(() => expectFormFirst(container)).toThrow(/holds JSON/);
  });

  it('fails on JSON in a dialog drawn outside the container', () => {
    const { container } = render(
      <div>
        {createPortal(<div role="dialog" aria-label="New case"><textarea aria-label="Input" defaultValue='{"a": 1}' /></div>, document.body)}
      </div>,
    );
    expect(() => expectFormFirst(container)).toThrow(/holds JSON \("Input"\)/);
  });

  it('skips the JSON of a labelled code field, and still fails on JSON beside it', () => {
    const { container, unmount } = render(
      <form>
        <div data-code-field=""><textarea aria-label="Sample request" defaultValue={'{ "model": "small-1" }'} /></div>
        <textarea aria-label="Note" defaultValue="Checked with the vendor." />
      </form>,
    );
    expect(() => expectFormFirst(container)).not.toThrow();
    unmount();
    const beside = render(
      <form>
        <div data-code-field=""><textarea aria-label="Sample request" defaultValue={'{ "model": "small-1" }'} /></div>
        <textarea aria-label="Spec" defaultValue={'{ "limit": 5 }'} />
      </form>,
    );
    expect(() => expectFormFirst(beside.container)).toThrow(/holds JSON \("Spec"\)/);
  });
});
