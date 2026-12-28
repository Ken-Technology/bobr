// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { EditorView } from '@codemirror/view';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { recent } from '../../shell/recent';
import { sectionOf } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { needWord } from '../prompts/shared/template';
import { TemplateEditor } from './ChatRows';
import { editorFixtures } from './fixtures';

// jsdom has no layout: CodeMirror measures text through ranges, so they answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});

const REPLY = '#/prompt-edit/support%2Freply-system';
const V2 = 'You reply for {{product}}. The customer is {{customer_name}}.';
const VARS = [{ name: 'product', description: 'The product the customer uses' }, { name: 'customer_name' }];
const SORT = 'Sort the message into billing, bug or question.';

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

// write replaces the text from..to of view, as typing does.
function write(view: EditorView, insert: string, from = view.state.doc.length, to = from) {
  act(() => view.dispatch({ changes: { from, to, insert } }));
}

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const input = (name: string) => screen.getByRole<HTMLInputElement>('textbox', { name });
const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name });
const variableNames = () => within(screen.getByRole('table', { name: 'Variables' })).queryAllByRole<HTMLInputElement>('textbox', { name: /^Variable \d+ name$/ }).map((i) => i.value);
// cellsOf is the text of a kit table's cells, row by row, without the label each cell carries for a phone.
const cellsOf = (table: HTMLElement) => within(table).getAllByRole('row').map((r) => [...r.querySelectorAll('th,td')].map((c) => {
  const copy = c.cloneNode(true) as HTMLElement;
  copy.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
  return copy.textContent;
}));
const sent = (calls: ApiRequest[], method: string, path?: string) => calls.filter((c) => c.method === method && (!path || c.path === path));
const renders = (calls: ApiRequest[]) => sent(calls, 'POST', '/admin/v1/prompts/render');
const headers = (table: string) => within(screen.getByRole('table', { name: table })).getAllByRole('columnheader').map((h) => h.textContent);
const prefixText = (n: number, total: number) => `${n} bytes can be cached before the first variable` + (total > n ? `, of ${total}` : '');

// save opens the save dialog, types message and saves; it waits for the PUT.
async function save(user: UserEvent, calls: ApiRequest[], message: string) {
  await user.click(button('Save'));
  const dialog = await screen.findByRole('dialog', { name: /^Save / });
  await user.type(within(dialog).getByLabelText('Note (optional)'), message);
  await user.click(within(dialog).getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(sent(calls, 'PUT')).toHaveLength(1));
  const put = sent(calls, 'PUT')[0];
  return { put, body: JSON.parse(put.body!) as { spec: Record<string, unknown>; expected_version: number } };
}

describe('TemplateEditor', () => {
  // In a browser the echo of a key can reach the editor after the next key landed. CodeEditor
  // writes any value that differs from its text over it, which undid that next key.
  it('keeps what was typed when the echo of it lags behind', async () => {
    const typed: string[] = [];
    const onChange = (v: string) => typed.push(v);
    const { rerender } = render(<TemplateEditor label="Lagging" value="" onChange={onChange} />);
    const view = await editorOf('Lagging');
    write(view, 'a');
    write(view, 'b');
    rerender(<TemplateEditor label="Lagging" value="a" onChange={onChange} />);
    expect(view.state.doc.toString()).toBe('ab');
    expect(typed).toEqual(['a', 'ab']);
  });
});

describe('prompt editor', () => {
  it('loads the newest version', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    expect((await editorOf('Template')).state.doc.toString()).toBe(V2);
    expect(variableNames()).toEqual(['product', 'customer_name']);
    expect(screen.getByText('draft of v2')).toBeTruthy();
    // The title says this page edits the prompt: the prompt's own page carries the bare name.
    const h1 = screen.getByRole('heading', { level: 1, name: 'Edit support/reply-system' });
    const head = h1.closest('header')!;
    // The name is plain text; what the page holds is a chip beside it, outside the title.
    expect(h1.querySelector('.mono')).toBeNull();
    const chip = within(head).getByText('draft of v2');
    expect(chip.classList.contains('chip')).toBe(true);
    expect(h1.contains(chip)).toBe(false);
    // Save is the page's one filled button, and the last of the header's actions.
    expect([...document.querySelectorAll('.pe .btn.pri')].map((b) => b.textContent)).toEqual(['Save']);
    expect(head.querySelector('.acts')?.lastElementChild?.textContent).toBe('Save');
    // Cancel goes back to the prompt's page.
    expect(within(head).getByRole('link', { name: 'Cancel' }).getAttribute('href')).toBe('#/prompts/support%2Freply-system');
    // The shell starts the line at the project and the section; the page adds its list and the prompt it edits.
    const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Operations', 'Prompts', 'support/reply-system']);
    expect(within(crumbs).getByRole('link', { name: 'Prompts' }).getAttribute('href')).toBe('#/prompts');
    expect(within(crumbs).getByRole('link', { name: 'support/reply-system' }).getAttribute('href')).toBe('#/prompts/support%2Freply-system');
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('Edit');
    // It lights Operations > Prompts and is not a tab of its own.
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
    expect(sectionOf('prompt-edit')).toBeUndefined();
    expect(screen.queryByRole('list', { name: 'Warnings' })).toBeNull();
  });

  it('is Edit under the prompt in the breadcrumb line, and its whole name in the recently viewed pages', async () => {
    renderWithApp({ hash: REPLY, routes: editorFixtures() });
    expect(await screen.findByText('draft of v2')).toBeTruthy();
    const here = screen.getByRole('navigation', { name: 'Breadcrumb' }).querySelector('.crumb-here')!;
    await waitFor(() => expect(here.getAttribute('data-label')).toBe('Edit'));
    // By its whole name: "Edit" alone would not say of what.
    expect(recent('demo', 'ana@example.com')[0]).toMatchObject({ href: REPLY, label: 'Edit support/reply-system' });
  });

  it('opens the stored version in the playground, and offers no such link for a prompt not stored yet', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    const head = screen.getByRole('heading', { level: 1, name: 'Edit support/reply-system' }).closest('header')!;
    const actions = [...head.querySelectorAll<HTMLElement>('.acts .btn')];
    expect(actions.map((b) => b.textContent)).toEqual(['Try in the playground', 'Cancel', 'Save']);
    expect(actions[0].getAttribute('href')).toBe('#/playground?prompt=support%2Freply-system&version=2');
    cleanup();

    const { user } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/team%2Fnew-one' });
    await user.click(await screen.findByRole('button', { name: 'Start team/new-one as a new prompt' }));
    expect(await screen.findByRole('heading', { level: 1, name: 'New prompt team/new-one' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'Try in the playground' })).toBeNull();
    // There is no page of the prompt to go back to yet either.
    expect(within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').at(-1)!.textContent).toBe('Prompts');
  });

  it('flags an undeclared variable', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    write(await editorOf('Template'), ' Ask {{unknown}}.');
    const warning = within(await screen.findByRole('list', { name: 'Warnings' })).getByText('{{unknown}} is used but not declared').closest('li')!;
    // The kit's warning mark, not a dot of the screen's own.
    expect(warning.className).toBe('am');
    expect(within(warning).getByRole('img', { name: 'Warning' }).getAttribute('data-tone')).toBe('warn');
    await user.click(button('Declare unknown'));
    expect(variableNames()).toEqual(['product', 'customer_name', 'unknown']);
    expect(screen.queryByText('{{unknown}} is used but not declared')).toBeNull();
    expect(screen.queryByRole('list', { name: 'Warnings' })).toBeNull();
  });

  it('warns on a missing include', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    write(view, ' {{> support/missing}}');
    expect(await screen.findByText('{{> support/missing}}: prompt support/missing does not exist')).toBeTruthy();
    write(view, '{{> support/tone@staging}}', V2.length, view.state.doc.length);
    expect(await screen.findByText('{{> support/tone@staging}}: support/tone has no label staging')).toBeTruthy();
    expect(screen.queryByText(/support\/missing/)).toBeNull();
    write(view, '{{> support/tone}}', V2.length, view.state.doc.length);
    await waitFor(() => expect(screen.queryByRole('list', { name: 'Warnings' })).toBeNull());
  });

  it('names a declared variable the template no longer uses, in plain text', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    write(view, 'You reply for {{product}}.', 0, view.state.doc.length);
    const warning = within(await screen.findByRole('list', { name: 'Warnings' })).getByText('customer_name is declared but not used').closest('li')!;
    expect(warning.className).toBe('');
    expect(within(warning).getByRole('img', { name: 'Note' }).getAttribute('data-tone')).toBe('off');
  });

  it('shows the cacheable prefix', async () => {
    const { calls } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    expect(await screen.findByText(prefixText(14, V2.length), undefined, { timeout: 3000 })).toBeTruthy();
    expect(JSON.parse(renders(calls)[0].body!)).toEqual({ name: 'support/reply-system', spec: { type: 'text', text: V2, variables: VARS, description: 'The system prompt of support replies', tags: ['support'] }, variables: {} });

    // Each change is sent once typing stops, and the answer follows the draft.
    write(view, 'Hello. ', 0);
    write(view, 'Hi. ', 0);
    expect(await screen.findByText(prefixText(25, V2.length + 11), undefined, { timeout: 3000 })).toBeTruthy();
    expect(JSON.parse(renders(calls).at(-1)!.body!).spec.text).toBe(`Hi. Hello. ${V2}`);
    expect(renders(calls)).toHaveLength(2);

    // A text with no variable can be cached whole.
    write(view, 'No variables here.', 0, view.state.doc.length);
    expect(await screen.findByText(prefixText(18, 18), undefined, { timeout: 3000 })).toBeTruthy();

    // A draft the server refuses says why in place of the prefix.
    write(view, '', 0, view.state.doc.length);
    expect(await screen.findByText('The draft is not valid yet: text: is required for a text prompt', undefined, { timeout: 3000 })).toBeTruthy();
    expect(screen.queryByText(/bytes can be cached/)).toBeNull();
  });

  it('counts the cacheable prefix in bytes, as the route does', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    // "Café. " is 6 characters and 7 bytes: the é takes two.
    write(view, 'Café. ', 0);
    expect(await screen.findByText(`21 bytes can be cached before the first variable, of ${V2.length + 7}`, undefined, { timeout: 3000 })).toBeTruthy();
  });

  it('drops a render answer for a draft that is no longer current', async () => {
    let release: (() => void) | undefined;
    const slow: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/prompts/render',
      reply: async (req) => {
        const text = (JSON.parse(req.body!) as { spec: { text: string } }).spec.text;
        if (text === V2) await new Promise<void>((r) => (release = r)); // the first answer waits
        return { body: { type: 'text', text, missing: [], cacheable_prefix: text.indexOf('{{') } };
      },
    };
    renderWithApp({ routes: [slow, ...editorFixtures()], hash: REPLY });
    const view = await editorOf('Template');
    await waitFor(() => expect(release).toBeDefined(), { timeout: 3000 });
    write(view, 'Hello. ', 0);
    expect(await screen.findByText(prefixText(21, V2.length + 7), undefined, { timeout: 3000 })).toBeTruthy();
    await act(async () => release!());
    expect(screen.queryByText(prefixText(14, V2.length))).toBeNull();
    expect(screen.getByText(prefixText(21, V2.length + 7))).toBeTruthy();
  });

  it('edits variables', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    // The server refuses a default on a required variable, so the table says so.
    await user.type(input('Variable 1 default'), 'mail');
    const refusal = screen.getByText('A required variable takes no default: turn Required off or clear it');
    // The field says it under itself, as every kit field says its error.
    expect(refusal.className).toBe('field-err');
    expect(input('Variable 1 default').getAttribute('aria-describedby')).toBe(refusal.id);
    expect(input('Variable 1 default').getAttribute('aria-invalid')).toBe('true');
    await user.clear(input('Variable 1 default'));
    expect(screen.queryByText(/takes no default/)).toBeNull();
    // Required is the kit's switch, not the browser's checkbox.
    expect(document.querySelector('.pe input[type=checkbox]')).toBeNull();
    const required = screen.getByRole('switch', { name: 'Variable 2 required' });
    expect(required.getAttribute('aria-checked')).toBe('true');
    await user.click(required);
    expect(required.getAttribute('aria-checked')).toBe('false');
    await user.type(input('Variable 2 default'), 'there');
    expect(screen.queryByText(/takes no default/)).toBeNull();
    await user.type(input('Variable 2 description'), 'Who writes in');
    await user.clear(input('Variable 1 name'));
    await user.type(input('Variable 1 name'), 'the product');
    expect(screen.getByText('Variable names use A-Z, a-z, 0-9 and _')).toBeTruthy();
    await user.clear(input('Variable 1 name'));
    await user.type(input('Variable 1 name'), 'product');
    expect(screen.queryByText('Variable names use A-Z, a-z, 0-9 and _')).toBeNull();
    const { body } = await save(user, calls, 'Default the name');
    expect(body.spec.variables).toEqual([VARS[0], { name: 'customer_name', required: false, default: 'there', description: 'Who writes in' }]);
  });

  // The declared variables are one table: Name, Default and Description stand once, as its column headers, and each
  // field still has a label of its own, which a phone shows (.pe-vtable) and a screen reader reads.
  it('heads the declared variables with their columns once, and keeps a label on every field', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    const table = screen.getByRole('table', { name: 'Variables' });
    // The columns are the prompt's page's, in its order: the name, Required, Default, Description.
    expect(within(table).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Name', 'Required', 'Default', 'Description', 'Remove']);
    const first = within(table).getAllByRole('row')[1];
    expect([...first.querySelectorAll('.field > label')].map((l) => l.textContent)).toEqual(['Name', 'Default', 'Description']);
    expect(first.querySelector('.swt-t label')?.textContent).toBe('Required');
    for (const name of ['Variable 1 name', 'Variable 1 default', 'Variable 1 description']) {
      const field = input(name);
      expect(field.placeholder).toBe('');
      expect(field.closest('.field')?.querySelector('label')?.getAttribute('for')).toBe(field.id);
    }
  });

  it('says Required or Optional beside the switch, the word the prompt\'s page says for the variable', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    const row = within(screen.getByRole('table', { name: 'Variables' })).getAllByRole('row')[2];
    const word = () => row.querySelector('.swt-t label')?.textContent;
    expect(word()).toBe(needWord({}));
    expect(word()).toBe('Required');
    await user.click(screen.getByRole('switch', { name: 'Variable 2 required' }));
    expect(word()).toBe('Optional');
    // The switch keeps one name whatever the word beside it says.
    expect(screen.getByRole('switch', { name: 'Variable 2 required' }).getAttribute('aria-checked')).toBe('false');
  });

  it('keeps a description on one line, so every row is one height: its field is as wide as the row leaves, and holds the whole text in its tooltip', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    const field = input('Variable 2 description');
    expect([field.tagName, field.type]).toEqual(['INPUT', 'text']);
    expect(field.hasAttribute('title')).toBe(false);
    await user.type(field, 'Who writes in');
    expect(field.value).toBe('Who writes in');
    expect(field.title).toBe('Who writes in');
    // The table runs the page's width, under the template: Name, Required and Default keep the widths their
    // content needs and Description takes the rest.
    const css = await cssOf('prompt-editor.css');
    expect(css).not.toContain('pe-split');
    expect(css).toContain('.pe .pe-vtable th:nth-child(1){width:232px}');
    expect(css).toContain('.pe .pe-vtable th:nth-child(2){width:128px}');
    expect(css).toContain('.pe .pe-vtable th:nth-child(3){width:200px}');
    expect(css).not.toContain('.pe .pe-vtable th:nth-child(4)');
    const table = screen.getByRole('table', { name: 'Variables' });
    expect(table.closest('.card')!.parentElement!.classList.contains('pe-fs')).toBe(true);
  });

  // A phone has no room for a column per variable: the examples table wraps each example (.pe-etable)
  // and hides the variable headers, so each value cell carries its variable's name (data-name) to show.
  it('wraps examples, and names each value cell by its variable', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    await user.click(button('Add example'));
    expect(screen.getByRole('table', { name: 'Examples' }).classList.contains('pe-etable')).toBe(true);
    expect(input('Example 1 product').closest('td')?.dataset.name).toBe('product');
    expect(input('Example 1 customer_name').closest('td')?.dataset.name).toBe('customer_name');
  });

  it('declares the inferred variables, and removes a declared one', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Ftriage' });
    await editorOf('Message 1');
    // The inferred variables are a kit table.
    const table = screen.getByRole('table', { name: 'Variables' });
    expect(table.classList.contains('dtbl')).toBe(true);
    // An inferred variable is required: the table says so in the word and under the header the declared ones have.
    expect(cellsOf(table)).toEqual([['Name', 'Required'], ['message', 'Required']]);
    // On a phone the word is at the right of the name, as on the prompt's page.
    expect(table.querySelector('tbody td')!.classList.contains('dtbl-aside')).toBe(true);
    // Required starts where the declared table has it, not halfway across the card.
    expect(await cssOf('prompt-editor.css')).toContain('.pe .pe-vars .dtbl[aria-label="Variables"] th:first-child{width:230px}');
    expect(screen.getByText('Inferred from the template. Declare them to make one optional, give it a default or describe it.')).toBeTruthy();
    await user.click(button('Declare variables'));
    expect(variableNames()).toEqual(['message']);
    // The pressed button is gone: the focus is in the new variable's name, and after Remove back on Declare variables.
    expect(document.activeElement).toBe(input('Variable 1 name'));
    await user.click(button('Remove variable message'));
    expect(cellsOf(screen.getByRole('table', { name: 'Variables' }))).toEqual([['Name', 'Required'], ['message', 'Required']]);
    expect(document.activeElement).toBe(button('Declare variables'));
  });

  it('edits examples', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    await user.click(button('Add example'));
    await user.type(input('Example 1 customer_name'), 'Ana');
    await user.click(button('Add example'));
    expect(input('Example 2 name').value).toBe('example 2');
    await user.click(button('Remove example 2'));
    const { body } = await save(user, calls, 'Add an example');
    expect(body.spec.examples).toEqual([{ name: 'example 1', variables: { customer_name: 'Ana' } }]);
  });

  it('keeps example values to the variables it shows', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    await user.click(button('Add example'));
    await user.type(input('Example 1 customer_name'), 'Ana');
    await user.type(input('Example 1 product'), 'Mail');
    // A cleared name gives no column, and a name typed twice gives one.
    await user.clear(input('Variable 1 name'));
    expect(headers('Examples')).toEqual(['Name', 'customer_name', 'Remove']);
    await user.type(input('Variable 1 name'), 'customer_name');
    expect(headers('Examples')).toEqual(['Name', 'customer_name', 'Remove']);
    expect(input('Example 1 customer_name').value).toBe('Ana');
    // The value of a renamed variable is not saved under its old name.
    await user.clear(input('Variable 1 name'));
    await user.type(input('Variable 1 name'), 'item');
    expect(headers('Examples')).toEqual(['Name', 'item', 'customer_name', 'Remove']);
    expect(input('Example 1 item').value).toBe('');
    const { body } = await save(user, calls, 'Rename product');
    expect(body.spec.examples).toEqual([{ name: 'example 1', variables: { customer_name: 'Ana' } }]);
  });

  it('stops adding examples at 20', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    for (let i = 0; i < 20; i++) await user.click(button('Add example'));
    expect(input('Example 20 name').value).toBe('example 20');
    expect(button('Add example').disabled).toBe(true);
    // The button that is off says why beside it.
    expect(screen.getByText('A prompt holds at most 20 examples.')).toBeTruthy();
  });

  // The server stores no version equal to the newest (it answers "no change"), so Save waits for an edit.
  it('keeps Save off until the draft differs from the version it opened, and says why beside it', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    // The reason is text on the page next to the button, which the button names as its description: no tooltip.
    const why = () => screen.queryByText('No changes yet');
    expect(button('Save').disabled).toBe(true);
    expect(button('Save').title).toBe('');
    expect(why()!.closest('.acts')).toBe(button('Save').closest('.acts'));
    expect(button('Save').getAttribute('aria-describedby')).toBe(why()!.id);
    write(view, 'We', 0, 3);
    expect(button('Save').disabled).toBe(false);
    expect(why()).toBeNull();
    expect(button('Save').getAttribute('aria-describedby')).toBeNull();
    write(view, 'You', 0, 2);
    expect(button('Save').disabled).toBe(true);
    expect(why()).toBeTruthy();
    // A field typed and cleared again, or a variable edited back, is no change either.
    await user.type(input('Variable 2 description'), 'Who');
    expect(button('Save').disabled).toBe(false);
    await user.clear(input('Variable 2 description'));
    expect(button('Save').disabled).toBe(true);
    await user.type(input('Description'), '!');
    expect(button('Save').disabled).toBe(false);
    await user.type(input('Description'), '{Backspace}');
    expect(button('Save').disabled).toBe(true);
  });

  // Typing and then pressing a link dropped the draft without a word.
  it('asks before the page goes elsewhere with unsaved edits', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    write(view, 'We', 0, 3);
    act(() => {
      location.hash = '#/prompts';
    });
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    expect(dialog.textContent).toContain('Nothing you changed in support/reply-system is saved yet.');
    await waitFor(() => expect(location.hash).toBe(REPLY));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(view.state.doc.toString()).toBe(V2.replace('You', 'We'));

    act(() => {
      location.hash = '#/prompts';
    });
    await user.click(within(await screen.findByRole('dialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave the page' }));
    await waitFor(() => expect(location.hash).toBe('#/prompts'));
  });

  it('lets an unchanged draft go without a question', async () => {
    renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    // An edit taken back is no change.
    write(view, 'We', 0, 3);
    write(view, 'You', 0, 2);
    act(() => {
      location.hash = '#/prompts';
    });
    await waitFor(() => expect(location.hash).toBe('#/prompts'));
    expect(screen.queryByRole('dialog', { name: 'Leave without saving?' })).toBeNull();
  });

  it('saves and opens the detail', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    const view = await editorOf('Template');
    write(view, 'We', 0, 3);
    await user.clear(input('Description'));
    await user.type(input('Description'), 'Support replies');
    // Tags are the kit's chips: the stored tag is one, and a new one is typed and added with Enter.
    const tags = screen.getByRole('combobox', { name: 'Tags' });
    expect(within(tags.closest<HTMLElement>('.field')!).getByRole('button', { name: 'Remove support' })).toBeTruthy();
    await user.type(tags, 'replies{Enter}');
    const { put, body } = await save(user, calls, 'Say we');
    expect(put.path).toBe('/admin/v1/objects/prompt/support%2Freply-system');
    expect(put.headers['X-Bobr-Reason']).toBe('Say we');
    expect(body.expected_version).toBe(2);
    expect(body.spec).toEqual({
      type: 'text', text: V2.replace('You', 'We'), variables: VARS, description: 'Support replies', tags: ['support', 'replies'],
    });
    // The save leaves the page with no question: nothing is unsaved any more.
    await waitFor(() => expect(location.hash).toBe('#/prompts/support%2Freply-system'));
    expect(screen.queryByRole('dialog', { name: 'Leave without saving?' })).toBeNull();
    // SaveVersion says it, on the prompt's page the editor opened.
    expect((await screen.findByText('Saved version 3 of support/reply-system.')).closest('.toasts .toast')).toBeTruthy();
  });

  // A locked prompt refuses a save below admin with 403 forbidden (internal/prompts/rules.go lockRule).
  it('keeps the dialog and the draft when the prompt is locked', async () => {
    const locked: FixtureRoute = {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/prompt\/([^/]+)$/,
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'prompt support/reply-system is locked; only an admin may change it or its labels' } } }),
    };
    const { user, calls } = renderWithApp({ routes: [locked, ...editorFixtures()], hash: REPLY });
    const view = await editorOf('Template');
    write(view, 'We', 0, 3);
    await save(user, calls, 'Say we');
    const dialog = screen.getByRole('dialog', { name: 'Save support/reply-system as v3?' });
    expect((await within(dialog).findByRole('alert')).textContent).toBe('prompt support/reply-system is locked; only an admin may change it or its labels');
    expect(within(dialog).getByLabelText<HTMLInputElement>('Note (optional)').value).toBe('Say we');
    expect(view.state.doc.toString()).toBe(V2.replace('You', 'We'));
    expect(location.hash).toBe(REPLY);
    // A refusal stays in the dialog: nothing was saved, so no toast says so.
    expect(screen.queryByText(/^Saved version \d+ of /)).toBeNull();
  });

  it('starts a new prompt', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit' });
    // As every other create: a sheet over the list, with Cancel and then its one filled button in the bar.
    const sheet = await screen.findByRole('dialog', { name: 'New prompt' });
    expect(sheet.classList.contains('sht')).toBe(true);
    expect([...sheet.querySelectorAll('.btn')].map((b) => b.textContent)).toEqual(['Cancel', 'Continue']);
    expect([...sheet.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Continue']);
    expect(document.querySelector('.pr .dtbl, .pr .lst-body, .pr [aria-label="Prompts"]')).toBeTruthy();
    const name = within(sheet).getByLabelText('Name');
    await waitFor(() => expect(document.activeElement).toBe(name));
    await user.type(name, 'Bad Name');
    await user.click(button('Continue'));
    expect(screen.getByText('Use segments of a-z, 0-9, ., _ and - joined by /')).toBeTruthy();
    await user.clear(name);
    await user.type(name, 'support/tone');
    await waitFor(() => expect(sent(calls, 'GET', '/admin/v1/prompts').length).toBeGreaterThan(0));
    await waitFor(() => expect(button('Continue').disabled).toBe(false));
    await user.click(button('Continue'));
    expect(screen.getByText('support/tone exists already: open it from Prompts to edit it.')).toBeTruthy();

    await user.clear(name);
    await user.type(name, 'support/new');
    // Type is a kit field: its name above it and what each choice means under it.
    const type = within(sheet).getByRole('group', { name: 'Type' });
    expect(type.closest('.field')?.querySelector('label')?.textContent).toBe('Type');
    expect(within(sheet).getByText('Text is one template. Chat is a list of messages, each with a role.')).toBeTruthy();
    await user.click(within(type).getByRole('button', { name: 'Chat' }));
    await user.click(button('Continue'));
    await waitFor(() => expect(location.hash).toBe('#/prompt-edit/support%2Fnew'));
    expect((await screen.findByRole<HTMLSelectElement>('combobox', { name: 'Message 1 role' })).value).toBe('system');
    expect(input('Message 2 placeholder').value).toBe('messages');
    expect(screen.getByText("The caller's messages go here")).toBeTruthy();
    // The title and the chip say it is new and stored nowhere, and Cancel goes back to the list.
    const head = screen.getByRole('heading', { level: 1, name: 'New prompt support/new' }).closest('header')!;
    expect(within(head).getByText('not saved yet').classList.contains('chip')).toBe(true);
    expect(within(head).getByRole('link', { name: 'Cancel' }).getAttribute('href')).toBe('#/prompts');
    // The new draft is not read from the server.
    expect(sent(calls, 'GET', '/admin/v1/prompts/support%2Fnew')).toHaveLength(0);

    const { body } = await save(user, calls, 'First version');
    expect(body.expected_version).toBe(0);
    expect(body.spec).toEqual({ type: 'chat', messages: [{ role: 'system', content: '' }, { placeholder: 'messages' }] });
    await waitFor(() => expect(location.hash).toBe('#/prompts/support%2Fnew'));
    expect((await screen.findByText('Saved version 1 of support/new.')).closest('.toasts .toast')).toBeTruthy();
  });

  it('closes the new-prompt sheet onto the list of prompts', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit' });
    const sheet = await screen.findByRole('dialog', { name: 'New prompt' });
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(location.hash).toBe('#/prompts'));
    expect(screen.queryByRole('dialog', { name: 'New prompt' })).toBeNull();
  });

  it('starts a new prompt with Enter in Name', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit' });
    const name = await screen.findByLabelText('Name');
    await waitFor(() => expect(sent(calls, 'GET', '/admin/v1/prompts').length).toBeGreaterThan(0));
    await waitFor(() => expect(button('Continue').disabled).toBe(false));
    await user.type(name, 'support/enter{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/prompt-edit/support%2Fenter'));
  });

  it('gives a name that is no prompt yet a way to start it', async () => {
    renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Fghost' });
    // A title is no sentence: it ends without a period.
    const box = (await screen.findByText('support/ghost does not exist yet')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('Pick its type and start it as a new prompt.');
    expect(within(box).getByRole('group', { name: 'Type' })).toBeTruthy();
    expect(within(box).getByRole('button', { name: 'Start support/ghost as a new prompt' })).toBeTruthy();
    // The header has no Save on this page, so the start is its one filled button.
    expect([...document.querySelectorAll('.pe .btn.pri')].map((b) => b.textContent)).toEqual(['Start support/ghost as a new prompt']);
  });

  it('offers Add example once: in the empty state, then under the table', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: REPLY });
    await editorOf('Template');
    const card = screen.getByRole('heading', { name: 'Examples' }).closest('.card') as HTMLElement;
    const box = within(card).getByText('No examples yet').closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    expect(box.textContent).toContain('An example is a set of sample values the render check fills the template with.');
    expect(within(card).getAllByRole('button', { name: 'Add example' })).toHaveLength(1);
    await user.click(within(box).getByRole('button', { name: 'Add example' }));
    expect(within(card).queryByText('No examples yet')).toBeNull();
    expect(within(card).getAllByRole('button', { name: 'Add example' })).toHaveLength(1);
    // The pressed button left with the empty state: the focus goes on to the new example, and back to the
    // button when the last example is removed.
    expect(document.activeElement).toBe(input('Example 1 name'));
    await user.click(button('Remove example 1'));
    expect(document.activeElement).toBe(within(card).getByRole('button', { name: 'Add example' }));
    expect(within(card).getByText('No examples yet')).toBeTruthy();
  });

  it('starts no prompt before the list of prompts answers', async () => {
    let release: (() => void) | undefined;
    const slow: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/prompts',
      reply: async () => {
        await new Promise<void>((r) => (release = r));
        return { body: { prompts: [] } };
      },
    };
    const { user } = renderWithApp({ routes: [slow, ...editorFixtures()], hash: '#/prompt-edit' });
    await user.type(await screen.findByLabelText('Name'), 'support/tone');
    await waitFor(() => expect(release).toBeDefined());
    expect(button('Continue').disabled).toBe(true);
    await act(async () => release!());
    expect(button('Continue').disabled).toBe(false);
  });

  it('offers to start a prompt that does not exist', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Fghost' });
    await user.click(await screen.findByRole('button', { name: 'Start support/ghost as a new prompt' }));
    const view = await editorOf('Template');
    write(view, 'Hello {{name}}.');
    const { body } = await save(user, calls, 'First version');
    expect(body).toEqual({ spec: { type: 'text', text: 'Hello {{name}}.' }, expected_version: 0 });
  });

  it('chat rows', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Ftriage' });
    await editorOf('Message 1');
    expect(button('Add placeholder').disabled).toBe(true);
    expect(screen.getByText('This version carries config, kept as it is.')).toBeTruthy();
    // The role is the kit's select and the row's actions are its icon buttons, each named for its row.
    expect(screen.getByRole('combobox', { name: 'Message 1 role' }).classList.contains('sel-in')).toBe(true);
    expect(button('Move message 1 down').classList.contains('ibtn')).toBe(true);
    await user.click(button('Move message 1 down'));
    expect(input('Message 1 placeholder').value).toBe('messages');
    // The rows are drawn again after a move: the focus stays on the button of the row that moved.
    expect(document.activeElement).toBe(button('Move message 2 down'));
    // The field says what its name gets: the caller's messages, or nothing under any other name.
    const says = () => document.getElementById(input('Message 1 placeholder').getAttribute('aria-describedby')!)!.textContent;
    expect(says()).toBe("The caller's messages go here");
    await user.type(input('Message 1 placeholder'), '2');
    expect(says()).toBe("Nothing fills this name at the gateway: name it messages to take the caller's messages");
    await user.type(input('Message 1 placeholder'), '{Backspace}');
    expect((await editorOf('Message 2')).state.doc.toString()).toBe('Sort the message into billing, bug or question.');
    await user.selectOptions(screen.getByRole('combobox', { name: 'Message 3 role' }), 'assistant');
    const { body } = await save(user, calls, 'Caller messages first');
    expect(body.spec).toEqual({
      type: 'chat',
      messages: [{ placeholder: 'messages' }, { role: 'system', content: 'Sort the message into billing, bug or question.' }, { role: 'assistant', content: '{{message}}' }],
      config: { temperature: 0 },
    });
  });

  it('moves and removes message rows with their text', async () => {
    const { user, calls } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Ftriage' });
    await editorOf('Message 1');
    await user.click(button('Remove message 2'));
    await user.click(button('Move message 1 down'));
    expect((await editorOf('Message 1')).state.doc.toString()).toBe('{{message}}');
    expect((await editorOf('Message 2')).state.doc.toString()).toBe(SORT);
    await user.click(button('Remove message 1'));
    const view = await editorOf('Message 1');
    expect(view.state.doc.toString()).toBe(SORT);
    write(view, ' Be brief.');
    const { body } = await save(user, calls, 'One message');
    expect(body.spec.messages).toEqual([{ role: 'system', content: `${SORT} Be brief.` }]);
  });

  it('adds and removes chat rows, keeping one', async () => {
    const { user } = renderWithApp({ routes: editorFixtures(), hash: '#/prompt-edit/support%2Ftriage' });
    await editorOf('Message 1');
    await user.click(button('Remove message 2'));
    expect(button('Add placeholder').disabled).toBe(false);
    await user.click(button('Add placeholder'));
    expect(input('Message 3 placeholder').value).toBe('messages');
    expect(button('Add placeholder').disabled).toBe(true);
    await user.click(button('Add message'));
    expect((await screen.findByRole<HTMLSelectElement>('combobox', { name: 'Message 4 role' })).value).toBe('user');
    await user.click(button('Remove message 4'));
    // The focus goes to the Remove that took the removed row's place, and to Add message when none can be pressed.
    expect(document.activeElement).toBe(button('Remove message 3'));
    for (const n of [3, 2]) await user.click(button(`Remove message ${n}`));
    expect(button('Remove message 1').disabled).toBe(true);
    expect(document.activeElement).toBe(button('Add message'));
  });

  it("draws the header row of the Variables and Examples tables on the ground every table's header has", async () => {
    const css = await cssOf('prompt-editor.css');
    const kit = await cssOf('../../styles/datatable.css');
    // The kit's header: the tinted surface, and in the dark theme a mix that reads as tinted there.
    expect(kit).toContain('background:var(--well);border-top:1px solid var(--line);border-bottom:1px solid var(--line)}');
    expect(kit).toContain('.dark .dtbl thead th,.dark .dtbl thead td{background:color-mix(in srgb,var(--text) 4%,var(--surface))}');
    // The editor's own tables of fields take the same two, on a wide screen: a phone draws no row of headers.
    expect(css.replace(/\s+/g, ' ')).toContain('@media (min-width:768px){ .pe .pe-table th{background:var(--well)} .dark .pe .pe-table th{background:color-mix(in srgb,var(--text) 4%,var(--surface))} }');
  });

  it('shows a person below change the draft read only', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'lee@example.com', kind: 'user', role: 'read' } }) };
    renderWithApp({ routes: [reader, ...editorFixtures()], hash: REPLY });
    const view = await editorOf('Template');
    expect(view.state.readOnly).toBe(true);
    const save = button('Save');
    expect(save.disabled).toBe(true);
    // Why Save is off is text on the page, beside the button and above the draft: no tooltip holds it.
    expect(save.title).toBe('');
    expect(save.getAttribute('aria-describedby')).toBe(screen.getByText('Read only').id);
    expect(screen.getByText('Saving needs a key with role change or admin. You can read this draft but not change it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Move message|^Remove message/ })).toBeNull();
    expect(button('Add example').matches(':disabled')).toBe(true);
    expect(input('Variable 1 name').matches(':disabled')).toBe(true);
  });
});
