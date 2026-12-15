// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { expectFormFirst } from '../test/formFirst';
import { CodeField, jsonProblem } from './CodeField';
import { TextArea } from './form';
import { ProblemScope } from './formContext';

const describedBy = (el: HTMLElement) => document.getElementById(el.getAttribute('aria-describedby')!)?.textContent;

describe('jsonProblem', () => {
  it('says why text is not JSON, and takes empty text', () => {
    expect(jsonProblem('')).toBeUndefined();
    expect(jsonProblem('  \n ')).toBeUndefined();
    expect(jsonProblem('{"model": "small-1"}')).toBeUndefined();
    expect(jsonProblem('[1, 2]')).toBeUndefined();
    expect(jsonProblem('{"model": }')).toMatch(/^This is not valid JSON: .+/);
  });
});

describe('CodeField', () => {
  it('is a labelled text area in the code font, marked as a code field', () => {
    const seen: string[] = [];
    function Harness() {
      const [v, setV] = useState('');
      return <CodeField label="Sample request" hint="The body a call sends, as JSON." value={v} onChange={(x) => { seen.push(x); setV(x); }} />;
    }
    render(<Harness />);
    const area = screen.getByLabelText('Sample request') as HTMLTextAreaElement;
    expect(area.tagName).toBe('TEXTAREA');
    expect(area.classList.contains('mono')).toBe(true);
    expect(area.getAttribute('spellcheck')).toBe('false');
    expect(area.closest('[data-code-field]')).not.toBeNull();
    expect(describedBy(area)).toBe('The body a call sends, as JSON.');
    fireEvent.change(area, { target: { value: '{"input": "hi"}' } });
    expect(seen.at(-1)).toBe('{"input": "hi"}');
    expect(area.getAttribute('aria-invalid')).toBeNull();
  });

  it('says when its text is not JSON, and the caller\'s problem wins', () => {
    const { rerender } = render(<CodeField label="JSON Schema" value='{"type": ' onChange={() => undefined} />);
    const area = screen.getByLabelText('JSON Schema');
    expect(area.getAttribute('aria-invalid')).toBe('true');
    expect(describedBy(area)).toMatch(/^This is not valid JSON: /);
    rerender(<CodeField label="JSON Schema" value='{"type": ' onChange={() => undefined} error="A schema is an object." />);
    expect(describedBy(screen.getByLabelText('JSON Schema'))).toBe('A schema is an object.');
  });

  it('holds the review while its text is not JSON', () => {
    const hold = vi.fn();
    const { rerender } = render(<ProblemScope hold={hold}><CodeField label="Request body" value="{" onChange={() => undefined} /></ProblemScope>);
    expect(hold).toHaveBeenLastCalledWith(expect.any(String), expect.stringMatching(/^Request body: This is not valid JSON: /));
    rerender(<ProblemScope hold={hold}><CodeField label="Request body" value="{}" onChange={() => undefined} /></ProblemScope>);
    expect(hold).toHaveBeenLastCalledWith(expect.any(String), undefined);
  });

  it('takes an id, a row count and disabled', () => {
    render(<CodeField id="sample-response" label="Sample response" value="{}" rows={4} disabled onChange={() => undefined} />);
    const area = screen.getByLabelText('Sample response') as HTMLTextAreaElement;
    expect(area.id).toBe('sample-response');
    expect(area.rows).toBe(4);
    expect(area.disabled).toBe(true);
  });

  it('takes empty text: it holds nothing and marks nothing', () => {
    const hold = vi.fn();
    render(<ProblemScope hold={hold}><CodeField label="Request body" hint="Sent as it is." value="" onChange={() => undefined} /></ProblemScope>);
    const area = screen.getByLabelText('Request body');
    expect(area.getAttribute('aria-invalid')).toBeNull();
    expect(describedBy(area)).toBe('Sent as it is.');
    expect(hold).not.toHaveBeenCalled();
  });

  it('says why its text is not JSON when the caller has no problem to show', () => {
    // An empty error is no problem: the JSON message stays, as the held review does.
    render(<CodeField label="JSON Schema" value='{"type": ' error="" onChange={() => undefined} />);
    const area = screen.getByLabelText('JSON Schema');
    expect(area.getAttribute('aria-invalid')).toBe('true');
    expect(describedBy(area)).toMatch(/^This is not valid JSON: /);
  });

  it('may hold JSON in a form-first view, where a plain text area of JSON still fails', () => {
    const json = '{"model": "small-1"}';
    const code = render(<form><CodeField label="Sample request" value={json} onChange={() => undefined} /></form>);
    expect(() => expectFormFirst(code.container)).not.toThrow();
    code.unmount();
    const plain = render(<form><TextArea aria-label="Spec" mono value={json} onChange={() => undefined} /></form>);
    expect(() => expectFormFirst(plain.container)).toThrow(/holds JSON \("Spec"\)/);
  });
});
