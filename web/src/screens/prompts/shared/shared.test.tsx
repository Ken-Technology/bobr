// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { useState } from 'react';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { EditorView } from '@codemirror/view';
import { type ApiRequest, setTransport } from '../../../api/client';
import { baseFixtures } from '../../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../../fixtures/transport';
import { SessionProvider } from '../../../session/session';
import { CodeEditor, NOT_LOADED } from './CodeEditor';
import { reasonProblem } from './reason';
import { SaveVersion } from './SaveVersion';
import type { PromptSpec } from './types';
import { VariablesForm } from './VariablesForm';

// jsdom has no layout: CodeMirror measures text through ranges, so they answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});

// editorOf is the view of the editor labelled label, once CodeMirror has loaded; editors live in
// their host's shadow root.
async function editorOf(label: string): Promise<EditorView> {
  let view: EditorView | null = null;
  await waitFor(() => {
    for (const host of document.querySelectorAll<HTMLElement>('.pr-code')) {
      const content = host.shadowRoot?.querySelector<HTMLElement>(`.cm-content[aria-label="${label}"]`);
      if (content) view = EditorView.findFromDOM(content.closest<HTMLElement>('.cm-editor')!);
    }
    expect(view).not.toBeNull();
  });
  return view!;
}

describe('CodeEditor', () => {
  // This test comes first in the file: CodeMirror, once loaded, stays loaded for the file's tests.
  it('says when CodeMirror did not load, and the next editor loads it again', async () => {
    vi.doMock('@codemirror/commands', () => {
      throw new Error('chunk not found');
    });
    try {
      render(<CodeEditor label="Broken" value="text" />);
      expect((await screen.findByRole('alert')).textContent).toBe(NOT_LOADED);
    } finally {
      vi.doUnmock('@codemirror/commands');
    }
    render(<CodeEditor label="Next" value="loads" />);
    expect((await editorOf('Next')).state.doc.toString()).toBe('loads');
  });

  it('keeps the room of its lines before CodeMirror has loaded: the least it is made with, or the lines its text has', async () => {
    const { container, rerender } = render(<CodeEditor label="Short" value="one line" />);
    const host = container.querySelector<HTMLElement>('.pr-code')!;
    // No editor is mounted yet: the host alone holds the height (prompts.css reads --pr-lines).
    expect(host.shadowRoot).toBeNull();
    expect(host.style.getPropertyValue('--pr-lines')).toBe('3');
    rerender(<CodeEditor label="Short" value={'a\nb\nc\nd\ne'} minLines={2} />);
    expect(host.style.getPropertyValue('--pr-lines')).toBe('5');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../prompts.css`, 'utf8');
    // A line is 1.55 of 12.5px, and the content has 8px over and under it, inside a 1px border: the editor's own
    // least height (minHeight), so the block does not move when the editor arrives.
    expect(css).toContain('.pr-code{min-height:calc(var(--pr-lines,3) * 19.375px + 18px)}');
    await editorOf('Short');
  });

  it('shows its value in a shadow root, marks the tokens, and reports a change', async () => {
    const changes: string[] = [];
    function Host() {
      const [v, setV] = useState('Hi {{ name }}. {{> support/tone@v2}} {{bad-name}}');
      return <CodeEditor label="Template" value={v} onChange={(x) => { changes.push(x); setV(x); }} />;
    }
    render(<Host />);
    const view = await editorOf('Template');
    expect(view.state.doc.toString()).toBe('Hi {{ name }}. {{> support/tone@v2}} {{bad-name}}');
    expect(view.state.readOnly).toBe(false);
    const root = document.querySelector('.pr-code')!.shadowRoot!;
    expect([...root.querySelectorAll('.pr-var')].map((e) => e.textContent)).toEqual(['{{ name }}']);
    expect([...root.querySelectorAll('.pr-include')].map((e) => e.textContent)).toEqual(['{{> support/tone@v2}}']);
    // The page itself gets no <style> element: CodeMirror's styles stay inside the shadow root.
    expect(document.head.querySelector('style')).toBeNull();

    act(() => view.dispatch({ changes: { from: 0, to: 2, insert: 'Hello' } }));
    expect(changes).toEqual(['Hello {{ name }}. {{> support/tone@v2}} {{bad-name}}']);
    expect(view.state.doc.toString()).toBe('Hello {{ name }}. {{> support/tone@v2}} {{bad-name}}');
  });

  it('takes a new value from its parent without echoing it, and is read only with no onChange', async () => {
    const { rerender } = render(<CodeEditor label="Shown" value="v1 text" />);
    const view = await editorOf('Shown');
    rerender(<CodeEditor label="Shown" value="v2 text" />);
    expect(view.state.doc.toString()).toBe('v2 text');
    expect(view.state.readOnly).toBe(true);
  });

  it('follows its parent from read only to editable, and takes a new label', async () => {
    const changes: string[] = [];
    const { rerender } = render(<CodeEditor label="Shown" value="v1 text" />);
    expect((await editorOf('Shown')).state.readOnly).toBe(true);
    rerender(<CodeEditor label="Draft" value="v1 text" onChange={(x) => changes.push(x)} />);
    const view = await editorOf('Draft');
    expect(view.state.readOnly).toBe(false);
    expect(document.querySelector('.pr-code')!.className).toBe('pr-code');
    act(() => view.dispatch({ changes: { from: 0, to: 2, insert: 'v2' } }));
    expect(changes).toEqual(['v2 text']);
    rerender(<CodeEditor label="Draft" value="v2 text" />);
    expect(view.state.readOnly).toBe(true);
  });

  it('starts with the newest value when it changed while CodeMirror loaded, and is gone after unmount', async () => {
    const { rerender, unmount } = render(<CodeEditor label="Late" value="first" />);
    rerender(<CodeEditor label="Late" value="second" />);
    const view = await editorOf('Late');
    expect(view.state.doc.toString()).toBe('second');
    const host = document.querySelector('.pr-code')!;
    unmount();
    expect(host.shadowRoot!.querySelector('.cm-editor')).toBeNull();
  });
});

describe('VariablesForm', () => {
  it('marks a required variable, shows a default as the placeholder, and reports typed values', async () => {
    const seen: Record<string, string>[] = [];
    function Host() {
      const [values, setValues] = useState<Record<string, string>>({});
      return (
        <VariablesForm
          variables={[{ name: 'product', description: 'What the customer bought' }, { name: 'plan', required: false, default: 'free' }]}
          values={values}
          onChange={(v) => { seen.push(v); setValues(v); }}
        />
      );
    }
    render(<Host />);
    // A variable is written as the prompt's page writes one: its name, which the stylesheet sets in the code font,
    // and "required" quiet beside it, not in the name.
    const product = screen.getByText('product');
    expect([product.tagName, product.parentElement!.className, product.nextElementSibling?.className, product.nextElementSibling?.textContent])
      .toEqual(['LABEL', 'field-l', 'pr-need', 'required']);
    expect(screen.queryByText('product (required)')).toBeNull();
    const plan = screen.getByText('plan');
    expect([plan.tagName, plan.closest('.field')!.querySelector('.pr-need')]).toEqual(['LABEL', null]);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../prompts.css`, 'utf8');
    expect(css).toContain('.pr-varform .field label{font-family:var(--mono);font-size:12.5px;font-weight:400;letter-spacing:-.01em;color:var(--text)}');
    expect(css).toContain('.pr-varform .pr-need{font-size:12.5px;color:var(--muted)}');
    expect(screen.getByText('What the customer bought')).toBeTruthy();
    expect(screen.getByLabelText('plan').getAttribute('placeholder')).toBe('free');
    await userEvent.setup().type(screen.getByLabelText('product'), 'Kite');
    expect(seen.at(-1)).toEqual({ product: 'Kite' });
  });
});

describe('reasonProblem', () => {
  it('takes an empty note', () => {
    expect(reasonProblem('')).toBeUndefined();
    expect(reasonProblem('   ')).toBeUndefined();
    expect(reasonProblem('a\tb')).toBe('Keep the note under 1000 bytes, on one line.');
  });

  it('refuses a note too long or on two lines', () => {
    expect(reasonProblem('Shorter reply')).toBeUndefined();
    expect(reasonProblem('a\nb')).toBe('Keep the note under 1000 bytes, on one line.');
    expect(reasonProblem('é'.repeat(501))).toBe('Keep the note under 1000 bytes, on one line.');
    expect(reasonProblem('é'.repeat(500))).toBeUndefined();
  });
});

const SPEC: PromptSpec = { type: 'text', text: 'You reply for {{product}}.' };
const OBJECT = { project: 'demo', kind: 'prompt' as const, name: 'support/reply-system', version: 3, spec: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com' };

const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

function renderSave(routes: FixtureRoute[]) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([...routes, ...baseFixtures()]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  const onSaved = vi.fn();
  render(
    <SessionProvider>
      <SaveVersion name="support/reply-system" spec={SPEC} expectedVersion={3} onSaved={onSaved} onClose={() => undefined} />
    </SessionProvider>,
  );
  return { calls, onSaved, user: userEvent.setup() };
}

// signedIn waits until the session asked who is signed in and took the answer.
async function signedIn(calls: ApiRequest[]) {
  await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/me')).toBe(true));
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

const put = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'PUT', path: '/admin/v1/objects/prompt/support%2Freply-system', reply });

describe('SaveVersion', () => {
  it('saves the spec with the note and the version it was opened at', async () => {
    const { calls, onSaved, user } = renderSave([
      put(() => ({ body: { object: { ...OBJECT, version: 4 }, change: { id: 9, project: 'demo', kind: 'prompt', name: 'support/reply-system', version: 4, reason: 'x', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z' } } })),
    ]);
    const save = await screen.findByRole('button', { name: 'Save' });
    await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
    await user.type(screen.getByLabelText('Note (optional)'), 'Shorter reply');
    await user.type(screen.getByLabelText('On behalf of'), 'TICKET-7');
    await user.click(save);
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(4));
    const req = calls.find((c) => c.method === 'PUT')!;
    expect(req.headers['X-Bobr-Reason']).toBe('Shorter reply');
    expect(req.headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-7');
    expect(JSON.parse(req.body!)).toEqual({ spec: SPEC, expected_version: 3 });
  });

  it('sends an empty note as no header', async () => {
    const { calls, onSaved, user } = renderSave([
      put(() => ({ body: { object: { ...OBJECT, version: 4 }, change: { id: 9, project: 'demo', kind: 'prompt', name: 'support/reply-system', version: 4, reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z' } } })),
    ]);
    const note = await screen.findByLabelText('Note (optional)');
    expect(note.getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    const save = screen.getByRole('button', { name: 'Save' });
    await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
    await user.click(save);
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(4));
    const req = calls.find((c) => c.method === 'PUT')!;
    expect(req.headers).not.toHaveProperty('X-Bobr-Reason');
  });

  it("says what is wrong with On behalf of in its own words, not the note's", async () => {
    const { calls, onSaved, user } = renderSave([]);
    const save = await screen.findByRole('button', { name: 'Save' });
    await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
    fireEvent.change(screen.getByLabelText('On behalf of'), { target: { value: 'TICKET\u0007' } });
    await user.click(save);
    const said = screen.getByText(/^A request header cannot carry/);
    expect(said.previousElementSibling).toBe(screen.getByLabelText('On behalf of'));
    expect(screen.queryByText(/Keep the note/)).toBeNull();
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('says when nothing changed, and keeps the dialog open', async () => {
    const { onSaved, user } = renderSave([
      put(() => ({ body: { changed: false, error: { code: 'no_change', message: 'the spec is the same' }, object: OBJECT } })),
    ]);
    await user.type(await screen.findByLabelText('Note (optional)'), 'Same text');
    await waitFor(() => expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Nothing changed: this is already v3.')).toBeTruthy();
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('says to reload when the prompt moved since it was opened', async () => {
    const { user } = renderSave([put(() => ({ status: 409, body: { error: { code: 'conflict', message: 'version moved' } } }))]);
    await user.type(await screen.findByLabelText('Note (optional)'), 'Late edit');
    await waitFor(() => expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('This prompt changed since you opened it. Reload to see the newest version.')).toBeTruthy();
  });

  it('shows the message of any other refusal', async () => {
    const { onSaved, user } = renderSave([put(() => ({ status: 400, body: { error: { code: 'invalid', message: 'variables: product is declared twice' } } }))]);
    await user.type(await screen.findByLabelText('Note (optional)'), 'Declare product');
    await waitFor(() => expect((screen.getByRole('button', { name: 'Save' }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect((await screen.findByRole('alert')).textContent).toBe('variables: product is declared twice');
    expect(onSaved).not.toHaveBeenCalled();
  });

  it('holds Save for a key below change, and says why in words on the dialog', async () => {
    const { calls } = renderSave([signedInAs('read')]);
    const save = await screen.findByRole('button', { name: 'Save' });
    await signedIn(calls);
    expect((save as HTMLButtonElement).disabled).toBe(true);
    // The reason is text a person reads, not a tooltip.
    expect(save.getAttribute('title')).toBeNull();
    expect(within(screen.getByRole('dialog')).getByText('Saving needs a key with role change or admin.')).toBeTruthy();
  });

  it("is the kit's confirm dialog: named by its question, Cancel then the one filled Save in its foot", async () => {
    const { calls } = renderSave([signedInAs('change')]);
    const dialog = await screen.findByRole('dialog', { name: 'Save support/reply-system as v4?' });
    await signedIn(calls);
    expect(dialog.classList.contains('dlg')).toBe(true);
    const foot = [...dialog.querySelectorAll('.dlg-f button')].map((b) => b.textContent);
    expect(foot).toEqual(['Cancel', 'Save']);
    expect(dialog.querySelectorAll('.btn.pri')).toHaveLength(1);
    expect(within(dialog).queryByText(/Saving needs a key/)).toBeNull();
  });

  it('says what is wrong with a note it cannot send, and sends nothing', async () => {
    const { calls, user } = renderSave([]);
    const save = await screen.findByRole('button', { name: 'Save' });
    await waitFor(() => expect((save as HTMLButtonElement).disabled).toBe(false));
    fireEvent.change(screen.getByLabelText('Note (optional)'), { target: { value: 'x'.repeat(1001) } });
    await user.click(save);
    expect((await screen.findByRole('alert')).textContent).toBe('Keep the note under 1000 bytes, on one line.');
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('lets a change key save', async () => {
    const { calls } = renderSave([signedInAs('change')]);
    const save = await screen.findByRole('button', { name: 'Save' });
    await signedIn(calls);
    expect((save as HTMLButtonElement).disabled).toBe(false);
    expect(save.getAttribute('title')).toBeNull();
  });
});
