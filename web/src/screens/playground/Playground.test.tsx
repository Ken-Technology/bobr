// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { EditorView } from '@codemirror/view';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { sectionOf } from '../../shell/sections';
import { renderWithApp } from '../../test/render';
import { CAPTURED, type ColumnError, GREETING, NAME, playgroundFixtures, SENSITIVE, SENSITIVE_CAPTURED, TRIAGE, V1, V2 } from './fixtures';
import type { PromptVersion } from '../prompts/shared/types';
import type { RunRequest } from './run';

// jsdom has no layout: CodeMirror measures text through ranges, so they answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});
afterEach(() => {
  vi.restoreAllMocks();
});

const REPLY = '#/playground?prompt=support%2Freply-system&version=1&op=support.reply';
const RUN_TAG = 'playground-0193f0b7-2a0f-7b11-9d02-6e4a1c8b5f30';
const NO_ROLE = 'Running needs a key with role change or admin';
// EMPTY_OUT is what a column's output says before a run: the kit's small empty state, with the Run shortcut.
const EMPTY_OUT = 'OutputNo output yetPress Run or Ctrl Enter to send the variables and messages to this column.';
const BUDGET: ColumnError = {
  status: 429, code: 'budget_exceeded', kind: 'budget', message: "the project's playground spend today reached its cap of 0.000001 USD",
};

// cssOf is a stylesheet beside this test, without its comments: jsdom lays nothing out, so a layout rule is read
// from the file.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const column = (n: number) => screen.getByRole('region', { name: `Column ${n}` });
const button = (name: string, within_: HTMLElement = document.body) => within(within_).getByRole<HTMLButtonElement>('button', { name });
const field = <T extends HTMLElement = HTMLInputElement>(label: string, inside: HTMLElement = document.body) => within(inside).getByLabelText<T>(label);
const runs = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/playground/runs');
// short is how the call picker prints a call id: its last 8 characters.
const short = (id: string) => id.replace(/-/g, '').slice(-8);
const formNames = () => [...document.querySelectorAll<HTMLInputElement>('.pr-varform input')].map((i) => i.getAttribute('aria-label'));
// fillVariables gives every variable of the form that has no value one: Run asks for the required ones first.
async function fillVariables(user: UserEvent) {
  for (const input of document.querySelectorAll<HTMLInputElement>('.pr-varform input')) if (!input.value) await user.type(input, 'x');
}
// cellsOf is the text of a kit table's cells, row by row, without the label each cell carries for a phone.
const cellsOf = (table: HTMLElement) => within(table).getAllByRole('row').map((r) => [...r.querySelectorAll('th,td')].map((c) => {
  const copy = c.cloneNode(true) as HTMLElement;
  copy.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
  return copy.textContent;
}));

// editorOf is the view of the editor labelled label inside inside, once CodeMirror has loaded;
// editors live in their host's shadow root.
async function editorOf(label: string, inside: HTMLElement = document.body): Promise<EditorView> {
  let view: EditorView | null = null;
  await waitFor(() => {
    for (const host of inside.querySelectorAll<HTMLElement>('.pr-code')) {
      const content = host.shadowRoot?.querySelector<HTMLElement>(`.cm-content[aria-label="${label}"]`);
      if (content) view = EditorView.findFromDOM(content.closest<HTMLElement>('.cm-editor')!);
    }
    expect(view).not.toBeNull();
  });
  return view!;
}

// editorText is the text of the editor labelled label inside inside, or undefined while none shows.
function editorText(label: string, inside: HTMLElement): string | undefined {
  for (const host of inside.querySelectorAll<HTMLElement>('.pr-code')) {
    const content = host.shadowRoot?.querySelector<HTMLElement>(`.cm-content[aria-label="${label}"]`);
    if (content) return EditorView.findFromDOM(content.closest<HTMLElement>('.cm-editor')!)?.state.doc.toString();
  }
  return undefined;
}

// opened renders the playground at hash and waits for column 1 to show its prompt's variables.
async function opened(routes: FixtureRoute[], hash = REPLY) {
  const r = renderWithApp({ routes, hash });
  await screen.findByLabelText('product');
  return r;
}

// loadFromCall opens Load from call and picks the call with a capture.
async function loadFromCall(user: UserEvent) {
  await user.click(button('Load from call'));
  const panel = await screen.findByRole('dialog', { name: 'Load from a call of support.reply' });
  await user.click(await within(panel).findByText(CAPTURED));
  await waitFor(() => expect(field('customer_name').value).toBe('Ana'));
}

// setVersion types version into column n's version box.
async function setVersion(user: UserEvent, n: number, version: string) {
  const input = field('Version', column(n));
  await user.clear(input);
  await user.type(input, version);
}

const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// never is a route that never answers.
const never = (method: string, path: string): FixtureRoute => ({ method, path, reply: () => new Promise(() => {}) });

// failingOnce answers the first read of version with a 500, and every other request as routes do.
function failingOnce(routes: FixtureRoute[], version: string): FixtureRoute[] {
  let failed = false;
  return routes.map((r): FixtureRoute => {
    if (r.method !== 'GET' || typeof r.path === 'string' || !r.path.test('/admin/v1/prompts/x')) return r;
    return {
      ...r,
      reply: (req, m) => {
        if (failed || req.query.get('version') !== version) return r.reply(req, m);
        failed = true;
        return { status: 500, body: { error: { code: 'internal', message: 'the store did not answer' } } };
      },
    };
  });
}

// saveDraft saves column n's draft as the next version, with message.
async function saveDraft(user: UserEvent, n: number, next: number, message: string) {
  await user.click(button('Save as version', column(n)));
  const dialog = await screen.findByRole('dialog', { name: `Save ${NAME} as v${next}?` });
  await user.type(within(dialog).getByLabelText('Note (optional)'), message);
  await user.click(button('Save', dialog));
}

describe('playground', () => {
  it('opens on the query', async () => {
    await opened(playgroundFixtures());
    const col = column(1);
    expect(button('Version', col).getAttribute('aria-pressed')).toBe('true');
    await waitFor(() => expect(field<HTMLSelectElement>('Prompt', col).value).toBe(NAME));
    expect(field('Version', col).value).toBe('1');
    expect(field('Operation', col).value).toBe('support.reply');
    expect(screen.queryByRole('region', { name: 'Column 2' })).toBeNull();
    expect(formNames()).toEqual(['product', 'customer_name']);
    // It lights Operations > Prompts and is not a tab of its own.
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Operations' }).getAttribute('aria-current')).toBe('page');
    expect(sectionOf('playground')).toBeUndefined();
  });

  it("draws a column's selects as the kit's select, as Thinking is", async () => {
    const { user } = await opened(playgroundFixtures());
    const col = column(1);
    const kit = (label: string) => field<HTMLSelectElement>(label, col).classList.contains('sel-in');
    expect([kit('Prompt'), kit('Model')]).toEqual([true, true]);
    await user.click(button('Label', col));
    expect(kit('Label')).toBe(true);
    await user.click(button('Draft', col));
    expect(kit('Start from')).toBe(true);
  });

  it('opens on a label', async () => {
    const { calls } = await opened(playgroundFixtures(), '#/playground?prompt=support%2Freply-system&label=production');
    const col = column(1);
    expect(button('Label', col).getAttribute('aria-pressed')).toBe('true');
    expect(field<HTMLSelectElement>('Label', col).value).toBe('production');
    expect(field('Operation', col).value).toBe('');
    const read = calls.find((c) => c.path === '/admin/v1/prompts/support%2Freply-system')!;
    expect(read.query.get('label')).toBe('production');
    expect(read.query.get('resolve')).toBe('true');
  });

  it("lists the variables of a version's includes", async () => {
    renderWithApp({ routes: playgroundFixtures(), hash: `#/playground?${new URLSearchParams({ prompt: GREETING, version: '1', op: 'support.reply' })}` });
    // product comes only from support/reply-system v1, which the greeting includes.
    await screen.findByLabelText('product');
    expect(formNames()).toEqual(['customer_name', 'product']);
  });

  it('opens with one empty column with no query', async () => {
    renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    const col = await screen.findByRole('region', { name: 'Column 1' });
    expect(button('None', col).getAttribute('aria-pressed')).toBe('true');
    expect(within(col).queryByLabelText('Prompt')).toBeNull();
    expect(screen.getByText('No column declares a variable.')).toBeTruthy();
  });

  // The button was off with its reason in a tooltip: now it opens, and the sheet says what is missing.
  it('says in the sheet that Load from call needs an operation', async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    await screen.findByRole('region', { name: 'Column 1' });
    expect(button('Load from call').disabled).toBe(false);
    expect(button('Load from call').title).toBe('');
    await user.click(button('Load from call'));
    const sheet = await screen.findByRole('dialog', { name: 'Load from a call' });
    expect(within(sheet).getByText('Set an operation first').closest('.empty')!.textContent)
      .toContain('Set the Operation of column 1, then load the variables of one of its calls.');
    expect(calls.some((c) => c.path === '/admin/v1/calls')).toBe(false);
    await user.click(button('Close', sheet));
    expect(screen.queryByRole('dialog', { name: 'Load from a call' })).toBeNull();
    // Its button leaves the sheet for the field it asks for.
    await user.click(button('Load from call'));
    await user.click(await screen.findByRole('button', { name: 'Set the operation' }));
    expect(screen.queryByRole('dialog', { name: 'Load from a call' })).toBeNull();
    const operation = within(screen.getByRole('region', { name: 'Column 1' })).getByRole('combobox', { name: 'Operation' });
    await waitFor(() => expect(document.activeElement).toBe(operation));
  });

  it('loads variables from a call', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.click(button('Load from call'));
    // The kit's sheet: a dialog whose bar closes it, with no filled button, since a row is the pick.
    const panel = await screen.findByRole('dialog', { name: 'Load from a call of support.reply' });
    expect(panel.classList.contains('sht')).toBe(true);
    expect([...panel.querySelectorAll('.btn')].map((b) => b.textContent)).toEqual(['Close']);
    // Only the call with a capture: the sensitive one has none. A row is the kit table's: its time, model,
    // vendor and the whole id as text, where a tooltip held it.
    const table = await within(panel).findByRole('table', { name: 'Calls' });
    expect(cellsOf(table)).toEqual([['When', 'Model', 'Vendor', 'Call'], ['2\u00a0h\u00a0ago', 'large-1', 'fake-a', CAPTURED]]);
    // The model and the vendor are names, in the text face; only the call's id is in the code font.
    expect([...table.querySelectorAll('tbody th, tbody td')].map((td) => td.classList.contains('mono') || td.querySelector('.mono') !== null))
      .toEqual([false, false, false, true]);
    expect(panel.textContent).not.toContain(short(SENSITIVE));
    // A sensitive call is never offered, even when its row claims a capture.
    expect(panel.textContent).not.toContain(short(SENSITIVE_CAPTURED));
    expect(within(panel).getByText('1 call with a capture')).toBeTruthy();
    const list = calls.find((c) => c.path === '/admin/v1/calls')!;
    expect(Object.fromEntries(list.query)).toEqual({ operation: 'support.reply', limit: '20' });

    // The row is pressed with the keyboard too.
    const row = within(table).getAllByRole('row')[1];
    row.focus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(field('customer_name').value).toBe('Ana'));
    expect(field('product').value).toBe('Widget');
    expect(calls.some((c) => c.path === `/admin/v1/calls/${CAPTURED}/capture`)).toBe(true);
    expect(screen.queryByRole('dialog', { name: /^Load from a call/ })).toBeNull();
  });

  it('says when no call has a capture, or a capture has no variables', async () => {
    const capture = (body: unknown): FixtureRoute => ({ method: 'GET', path: /\/capture$/, reply: () => ({ body }) });
    const { user } = await opened([capture({ request: '{"format": "native", "messages": []}', response: '', truncated: false }), ...playgroundFixtures()]);
    await user.click(button('Load from call'));
    let panel = await screen.findByRole('dialog', { name: 'Load from a call of support.reply' });
    await user.click(await within(panel).findByText(CAPTURED));
    // The sheet's footer says it, where it stays in view.
    expect((await within(panel).findByText("This call's capture holds no variables.")).closest('.sht-foot')).toBeTruthy();
    expect(field('product').value).toBe('');
    await user.click(button('Close', panel));

    // A call of an operation with no capture.
    // Operation is the kit's picker of operations, and takes a name its list does not hold.
    expect(field('Operation', column(1)).getAttribute('role')).toBe('combobox');
    await user.clear(field('Operation', column(1)));
    await user.type(field('Operation', column(1)), 'support.other');
    await user.click(button('Load from call'));
    panel = await screen.findByRole('dialog', { name: 'Load from a call of support.other' });
    const none = (await within(panel).findByText('No recent call of support.other has a capture')).closest('.empty')!;
    expect(none.textContent).toContain('Calls of a sensitive or zero-retention operation keep no capture.');
  });

  it('says when a capture was cut short', async () => {
    const cut = { request: '{"format": "native", "variables": {"customer_na', response: '', truncated: true };
    const { user } = await opened([{ method: 'GET', path: /\/capture$/, reply: () => ({ body: cut }) }, ...playgroundFixtures()]);
    await user.click(button('Load from call'));
    const panel = await screen.findByRole('dialog', { name: 'Load from a call of support.reply' });
    await user.click(await within(panel).findByText(CAPTURED));
    expect(await within(panel).findByText("This call's capture was cut short.")).toBeTruthy();
  });

  it('fills from an example', async () => {
    const { user } = await opened(playgroundFixtures());
    const pick = field<HTMLSelectElement>('Fill from example');
    // The kit's select. While it is off it says why in itself.
    expect(pick.classList.contains('sel-in')).toBe(true);
    await waitFor(() => expect(pick.disabled).toBe(false));
    expect(pick.selectedOptions[0].text).toBe('Fill from example');
    await user.selectOptions(pick, 'ana');
    expect(field('customer_name').value).toBe('Ana');
    expect(field('product').value).toBe('Widget');
    // It keeps no value of its own: the next pick starts from the same words.
    expect(pick.selectedOptions[0].text).toBe('Fill from example');
  });

  it('says in the select that there is no example to fill from', async () => {
    renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    await screen.findByRole('region', { name: 'Column 1' });
    const pick = field<HTMLSelectElement>('Fill from example');
    expect(pick.disabled).toBe(true);
    expect(pick.selectedOptions[0].text).toBe('No example to fill from');
  });

  // Run went ahead with required variables empty, and every column answered with a refusal.
  it('asks for the required variables before it runs', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.click(button('Run'));
    expect(runs(calls)).toHaveLength(0);
    // Each empty required field says so under itself, and the focus is in the first.
    for (const name of ['product', 'customer_name']) {
      expect(field(name).getAttribute('aria-invalid')).toBe('true');
      expect(field(name).closest('.field')!.querySelector('.field-err')?.textContent).toBe('The prompt needs a value here');
    }
    expect(document.activeElement).toBe(field('product'));
    // A field with a value says nothing more; the other still does.
    await user.type(field('product'), 'Widget');
    expect(field('product').getAttribute('aria-invalid')).toBeNull();
    expect(field('customer_name').getAttribute('aria-invalid')).toBe('true');
    await user.click(button('Run'));
    expect(runs(calls)).toHaveLength(0);
    expect(document.activeElement).toBe(field('customer_name'));
    await user.type(field('customer_name'), 'Ana');
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect((JSON.parse(runs(calls)[0].body!) as RunRequest).variables).toEqual({ product: 'Widget', customer_name: 'Ana' });
  });

  // The gateway counts a required variable that holds "" as given: only one that was never given is refused.
  it('runs with a required variable typed and cleared, and sends it as an empty value', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.type(field('customer_name'), 'Ana');
    await user.type(field('product'), 'W');
    await user.clear(field('product'));
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect((JSON.parse(runs(calls)[0].body!) as RunRequest).variables).toEqual({ customer_name: 'Ana', product: '' });
    expect(field('product').getAttribute('aria-invalid')).toBeNull();
  });

  it('runs with the empty value a call sent for a required variable', async () => {
    const sent = { request: JSON.stringify({ format: 'native', messages: [], variables: { customer_name: 'Ana', product: '' } }), response: '', truncated: false };
    const { user, calls } = await opened([{ method: 'GET', path: /\/capture$/, reply: () => ({ body: sent }) }, ...playgroundFixtures()]);
    await loadFromCall(user);
    expect(field('product').value).toBe('');
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect((JSON.parse(runs(calls)[0].body!) as RunRequest).variables).toEqual({ customer_name: 'Ana', product: '' });
  });

  it('leaves out the empty box of an optional variable, so its default fills it', async () => {
    const routes = playgroundFixtures();
    const read = routes.find((r) => r.method === 'GET' && typeof r.path !== 'string' && r.path.test('/admin/v1/prompts/x'))!;
    // The version as the fixtures hold it, with one more variable: optional, with a default.
    const withTone: FixtureRoute = {
      ...read,
      reply: async (req, m) => {
        const res = await read.reply(req, m);
        const body = res.body as PromptVersion;
        if (!body.resolved) return res;
        return { ...res, body: { ...body, resolved: { ...body.resolved, variables: [...(body.resolved.variables ?? []), { name: 'tone', required: false, default: 'warm' }] } } };
      },
    };
    const { user, calls } = await opened([withTone, ...routes]);
    expect(field('tone').placeholder).toBe('warm');
    await user.type(field('tone'), 'c');
    await user.clear(field('tone'));
    await user.type(field('product'), 'Widget');
    await user.type(field('customer_name'), 'Ana');
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect((JSON.parse(runs(calls)[0].body!) as RunRequest).variables).toEqual({ product: 'Widget', customer_name: 'Ana' });
  });

  it('still asks for a required variable that a cleared one sits beside', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.type(field('product'), 'W');
    await user.clear(field('product'));
    await user.click(button('Run'));
    // customer_name was never given: the server would refuse the run for it, and for it alone.
    expect(runs(calls)).toHaveLength(0);
    expect(field('customer_name').closest('.field')!.querySelector('.field-err')?.textContent).toBe('The prompt needs a value here');
    expect(field('product').getAttribute('aria-invalid')).toBeNull();
    expect(document.activeElement).toBe(field('customer_name'));
  });

  it('runs two versions side by side', async () => {
    const { user, calls } = await opened(playgroundFixtures({ variants: { 1: 'b' } }));
    await loadFromCall(user);
    await user.type(field('Message 1'), 'Hi');
    await user.click(button('Add column'));
    await setVersion(user, 2, '2');
    // Nothing of the run is kept in the browser's storage.
    const stored = vi.spyOn(Storage.prototype, 'setItem');
    await user.click(button('Run'));

    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect(JSON.parse(runs(calls)[0].body!)).toEqual({
      variables: { customer_name: 'Ana', product: 'Widget' },
      messages: [{ role: 'user', content: [{ type: 'text', text: 'Hi' }] }],
      columns: [
        { operation: 'support.reply', prompt: { name: NAME, version: 1 } },
        { operation: 'support.reply', prompt: { name: NAME, version: 2 } },
      ],
    } satisfies RunRequest);

    for (const n of [1, 2]) {
      const col = column(n);
      expect(await within(col).findByText(`Answer from v${n}.`)).toBeTruthy();
      // The model and the vendor are tags that open their pages.
      expect(within(col).getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe('#/models/large-1');
      expect(within(col).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
      // Only a variant other than default is named.
      if (n === 2) expect(within(col).getByText('variant b').classList.contains('chip')).toBe(true);
      else expect(within(col).queryByText(/^variant /)).toBeNull();
      // The measures of the call are chips; a token count says which way it went.
      const chips = [...col.querySelectorAll('.pg-meta > .chip:not(a)')].map((c) => c.textContent);
      expect(chips).toEqual([...(n === 2 ? ['variant b'] : []), '12 tokens in', '5 tokens out', '<$0.0001', '840\u00a0ms', `v${n}`]);
      expect(within(col).getByTitle('12 tokens in')).toBeTruthy();
      expect(within(col).getByRole('link', { name: `0193f0b7-2a10-7e55-8c3d-00000000000${n}` }).getAttribute('href')).toBe(`#/calls/0193f0b7-2a10-7e55-8c3d-00000000000${n}`);
    }
    // The answer is the kit's message card, and so is each message of the request after the fill.
    expect(within(column(1)).getByText('Answer from v1.').closest('.msg')).toBeTruthy();
    await user.click(button('Request', column(1)));
    const request = within(column(1)).getByRole('group', { name: 'Request' });
    expect(within(request).getByText(/You answer for Widget\. The customer is Ana\./).closest('.msg')).toBeTruthy();
    expect(request.querySelector('pre:not(.msg pre)')).toBeNull();
    // The run tag opens its calls.
    expect(screen.getByRole('link', { name: RUN_TAG }).getAttribute('href')).toBe(`#/calls?q=run%3A${RUN_TAG}&range=all`);
    // It is a linked id in the text's color.
    expect(screen.getByRole('link', { name: RUN_TAG }).className).toBe('ent mono');
    expect(stored).not.toHaveBeenCalled();
  });

  // The answer was below the fold of one stacked form. Its place is there from the start, beside
  // what the column sends (playground.css), and says what fills it.
  it("keeps each column's output in its place before, during and after a run", async () => {
    let release: (() => void) | undefined;
    const routes = playgroundFixtures();
    const run = routes.find((r) => r.method === 'POST' && r.path === '/admin/v1/playground/runs')!;
    const slow: FixtureRoute = { ...run, reply: async (req, m) => {
      await new Promise<void>((r) => (release = r));
      return run.reply(req, m);
    } };
    const { user } = await opened([slow, ...routes]);
    await user.click(button('Add column'));
    const out = (n: number) => within(column(n)).getByRole('group', { name: `Output of column ${n}` });
    for (const n of [1, 2]) expect(out(n).textContent).toBe(EMPTY_OUT);
    // It is no part of the column's settings: the stylesheet lines the outputs up across the columns.
    expect(field('Prompt', column(1)).closest('.pg-set')!.contains(out(1))).toBe(false);
    await fillVariables(user);
    await user.click(button('Run'));
    for (const n of [1, 2]) expect(out(n).textContent).toBe('OutputRunning');
    await waitFor(() => expect(release).toBeDefined());
    await act(async () => release!());
    expect(await within(out(1)).findByText('Answer from v1.')).toBeTruthy();
    expect(out(1).textContent).not.toContain('Running');
  });

  // An output with nothing yet was one gray line in a blank half card. The output's place holds the kit's small empty state,
  // which the stylesheet centres in it: an icon, a title, one sentence, and the shortcut that runs.
  it("draws an output that has nothing yet as the kit's empty state, with the Run shortcut", async () => {
    await opened(playgroundFixtures());
    const out = within(column(1)).getByRole('group', { name: 'Output of column 1' });
    const empty = out.querySelector('.empty')!;
    expect(empty.classList.contains('sm')).toBe(true);
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    expect(empty.querySelector('.empty-t')!.textContent).toBe('No output yet');
    expect(empty.querySelector('.empty-b')!.textContent).toBe('Press Run or Ctrl Enter to send the variables and messages to this column.');
    expect([...empty.querySelectorAll('kbd')].map((k) => k.textContent)).toEqual(['Ctrl', 'Enter']);
    // A phone has no keys: the shortcut is left out there.
    expect(empty.querySelector('kbd')!.closest('.hide-phone')).toBeTruthy();
    const css = await cssOf('playground.css');
    expect(css).toContain('.pg .pg-out > .empty{flex:1;');
  });

  it("writes a column's Output heading at the size of the column's own name, and lays a variable's label out with what stands beside it", async () => {
    await opened(playgroundFixtures());
    const col = column(1);
    expect(col.querySelector('.card-h h2')!.textContent).toBe('Column 1');
    expect(within(col).getByRole('heading', { level: 3, name: 'Output' }).className).toBe('pg-out-h');
    const css = await cssOf('playground.css');
    // The kit's card heading is 14px and 600 (styles/kit.css, .card-h h2).
    expect(css).toContain('.pg .pg-out-h{margin:0;font-size:14px;font-weight:600}');
    // A variable's name with "required" beside it is one part of the form's grid, as a name alone is.
    expect(css).toContain('.pg .pr-varform .field > :is(label,.field-l){overflow-wrap:anywhere}');
    expect(css).toContain('.pg .pr-varform .field:not(:has(> .field-hint)) > :is(label,.field-l){grid-row:1 / span 2}');
    const product = col.ownerDocument.querySelector('.pr-varform .field-l')!;
    expect([product.querySelector('label')!.textContent, product.querySelector('.pr-need')!.textContent]).toEqual(['product', 'required']);
  });

  it('runs on Ctrl+Enter and on Cmd+Enter from any field, as a press on Run does', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await fillVariables(user);
    field('Message 1').focus();
    await user.keyboard('{Control>}{Enter}{/Control}');
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    expect(await within(column(1)).findByText('Answer from v1.')).toBeTruthy();
    // The key ran: it wrote no line into the message it was pressed in.
    expect(field<HTMLTextAreaElement>('Message 1').value).toBe('');
    await user.keyboard('{Meta>}{Enter}{/Meta}');
    await waitFor(() => expect(runs(calls)).toHaveLength(2));
    // Enter alone, and with Shift, stay the field's own.
    await user.keyboard('{Enter}{Shift>}{Enter}{/Shift}');
    expect(runs(calls)).toHaveLength(2);
  });

  it('does nothing on Ctrl+Enter while Run is off', async () => {
    const { user, calls } = await opened([signedInAs('read'), ...playgroundFixtures()]);
    await waitFor(() => expect(button('Run').disabled).toBe(true));
    await fillVariables(user);
    await user.keyboard('{Control>}{Enter}{/Control}');
    expect(runs(calls)).toHaveLength(0);
  });

  it('keeps Run off, with the reason as its tooltip, while a column has no operation and no model: the server refuses that call', async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    await screen.findByRole('region', { name: 'Column 1' });
    const why = 'Pick an operation or a model first';
    await waitFor(() => expect(field<HTMLSelectElement>('Model', column(1)).options.length).toBeGreaterThan(1));
    expect([button('Run').disabled, button('Run').title]).toEqual([true, why]);
    // The reason is text beside the button too, as every other is: a phone and a keyboard have no tooltip.
    const line = document.getElementById(button('Run').getAttribute('aria-describedby')!)!;
    expect(line.textContent).toBe(`Column 1: ${why}`);
    // No field is wrong: either one of the two would do.
    expect(column(1).querySelector('[aria-invalid="true"], .field-err')).toBeNull();
    field('Message 1').focus();
    await user.keyboard('{Control>}{Enter}{/Control}{Meta>}{Enter}{/Meta}');
    expect(runs(calls)).toHaveLength(0);
    // A model alone is enough.
    const model = field<HTMLSelectElement>('Model', column(1));
    const pick = [...model.options].find((o) => o.value)!.value;
    await user.selectOptions(model, pick);
    expect([button('Run').disabled, button('Run').title, button('Run').getAttribute('aria-describedby')]).toEqual([false, '', null]);
    await user.keyboard('{Control>}{Enter}{/Control}');
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    // A second column copies the first; with its model taken off, the tooltip names the column.
    await waitFor(() => expect(button('Run').disabled).toBe(false));
    await user.click(button('Add column'));
    await user.selectOptions(field<HTMLSelectElement>('Model', column(2)), '');
    expect([button('Run').disabled, button('Run').title]).toEqual([true, `Column 2: ${why}`]);
  });

  it('leaves Ctrl+Enter to a dialog that is open over the page', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await fillVariables(user);
    await user.click(button('Load from call'));
    await screen.findByRole('dialog', { name: 'Load from a call of support.reply' });
    await user.keyboard('{Control>}{Enter}{/Control}');
    expect(runs(calls)).toHaveLength(0);
  });

  // With No operation picked, Model read "the operation's" as a value and the three under it
  // as placeholders. An unset field says what it takes the same way in all four: in the placeholder's tone, and of
  // the operation only when the column has one.
  const unset = (col: HTMLElement) => {
    const model = field<HTMLSelectElement>('Model', col);
    const thinking = field<HTMLSelectElement>('Thinking', col);
    return [
      [model.selectedOptions[0].text, model.classList.contains('sel-ph')],
      [thinking.selectedOptions[0].text, thinking.classList.contains('sel-ph')],
      [field('Max tokens', col).placeholder, field('Max tokens', col).value === ''],
      [field('Temperature', col).placeholder, field('Temperature', col).value === ''],
    ];
  };

  it("says an unset field takes the operation's value, the same way in all four, when the column has an operation", async () => {
    const { user } = await opened(playgroundFixtures());
    const col = column(1);
    expect(unset(col)).toEqual(Array(4).fill(["The operation's", true]));
    // A model picked is a value, in ink; unset again it is the placeholder again.
    await within(col).findByRole('option', { name: 'large-1' });
    await user.selectOptions(field<HTMLSelectElement>('Model', col), 'large-1');
    expect(field<HTMLSelectElement>('Model', col).classList.contains('sel-ph')).toBe(false);
    await user.selectOptions(field<HTMLSelectElement>('Model', col), '');
    expect(unset(col)[0]).toEqual(["The operation's", true]);
  });

  it('says what an unset field takes with no operation: a model to pick, and the model\'s default in the other three', async () => {
    await opened(playgroundFixtures(), '#/playground?prompt=support%2Freply-system&version=1');
    const col = column(1);
    expect(within(col).getByRole('combobox', { name: 'Operation' }).getAttribute('placeholder')).toBe('No operation');
    expect(unset(col)).toEqual([['Pick a model', true], ["Model's default", true], ["Model's default", true], ["Model's default", true]]);
    expect(col.textContent).not.toContain("operation's");
  });

  // With three or four columns side by side a column is narrow, its fields stack, and the output started below
  // the fold of a 1280x800 window. There the four overrides fold into one line, so the output's place is in view
  // under the prompt, its version and the operation. One or two columns have the room and show them all.
  it('folds the overrides of three or four columns, so each output is in view under what the column runs', async () => {
    const { user } = await opened(playgroundFixtures());
    const fold = (n: number) => within(column(n)).queryByRole('button', { name: 'Overrides' });
    const OVERRIDES = ['Model', 'Thinking', 'Max tokens', 'Temperature'];
    const shown = (n: number) => OVERRIDES.map((l) => field(l, column(n))).every((f) => f.closest('[hidden]') === null);
    expect(fold(1)).toBeNull();
    expect(shown(1)).toBe(true);
    await user.click(button('Add column'));
    expect([fold(1), fold(2)]).toEqual([null, null]);
    // A third column: every column folds, closed, and says that nothing is set under it.
    await user.click(button('Add column'));
    for (const n of [1, 2, 3]) {
      expect(fold(n)!.getAttribute('aria-expanded')).toBe('false');
      expect(shown(n)).toBe(false);
      expect(within(column(n)).getByText('None set')).toBeTruthy();
      // What the column runs stays in view, and the output's place after it with its one line.
      for (const l of ['Prompt', 'Version', 'Operation']) expect(field(l, column(n)).closest('[hidden]')).toBeNull();
      expect(within(column(n)).getByRole('group', { name: `Output of column ${n}` }).textContent).toBe(EMPTY_OUT);
    }
    // A press opens the fold on its four fields; what is typed there stays when it closes, and the fold counts it.
    await user.click(fold(2)!);
    expect(fold(2)!.getAttribute('aria-expanded')).toBe('true');
    expect(shown(2)).toBe(true);
    await user.type(field('Max tokens', column(2)), '256');
    await user.click(fold(2)!);
    expect(shown(2)).toBe(false);
    expect(within(column(2)).getByText('1 set')).toBeTruthy();
    expect(field('Max tokens', column(2)).value).toBe('256');
    // A fourth column, a copy of the last, folds too. Back at two columns the fields are all shown again.
    await user.click(button('Add column'));
    expect(fold(4)!.getAttribute('aria-expanded')).toBe('false');
    await user.click(button('Remove column 4'));
    await user.click(button('Remove column 3'));
    expect([fold(1), fold(2)]).toEqual([null, null]);
    expect(shown(2)).toBe(true);
    expect(field('Max tokens', column(2)).value).toBe('256');
  });

  // Run is off while a column's max tokens is wrong, and the field says why: a fold must not close over it.
  it('keeps the fold of three or four columns open over a wrong override, which a press does not hide', async () => {
    const { user } = await opened(playgroundFixtures());
    await user.click(button('Add column'));
    await user.click(button('Add column'));
    const fold = () => within(column(2)).getByRole('button', { name: 'Overrides' });
    await user.click(fold());
    await user.type(field('Max tokens', column(2)), '0');
    expect(within(column(2)).getByText('Set a whole number above 0')).toBeTruthy();
    expect(button('Run').disabled).toBe(true);
    await user.click(fold());
    expect(fold().getAttribute('aria-expanded')).toBe('true');
    expect(field('Max tokens', column(2)).closest('[hidden]')).toBeNull();
    // Put right, the fold closes on a press again.
    await user.clear(field('Max tokens', column(2)));
    await user.click(fold());
    expect(fold().getAttribute('aria-expanded')).toBe('false');
  });

  it('opens the fold of a column that has an override when the third column is added, and sends what the folds hold', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.type(field('Temperature', column(1)), '0.2');
    await user.click(button('Add column'));
    await user.click(button('Add column'));
    // The columns are copies of the first, so each has its temperature and opens on it.
    for (const n of [1, 2, 3]) expect(within(column(n)).getByRole('button', { name: 'Overrides' }).getAttribute('aria-expanded')).toBe('true');
    await user.click(within(column(3)).getByRole('button', { name: 'Overrides' }));
    await fillVariables(user);
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    const sent = JSON.parse(runs(calls)[0].body!) as RunRequest;
    expect(sent.columns.map((c) => c.temperature)).toEqual([0.2, 0.2, 0.2]);
  });

  it('brings the outputs into view when a run starts and when it answers', async () => {
    const shown: string[] = [];
    const before = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element) { shown.push(this.getAttribute('aria-label') ?? ''); };
    try {
      const { user } = await opened(playgroundFixtures());
      await fillVariables(user);
      expect(shown).toEqual([]);
      await user.click(button('Run'));
      await within(column(1)).findByText('Answer from v1.');
      expect(shown).toEqual(['Output of column 1', 'Output of column 1']);
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it('brings the reason into view when a run fails: it stands over the columns the run scrolled to', async () => {
    const shown: string[] = [];
    const before = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element) { shown.push(this.getAttribute('aria-label') ?? this.textContent ?? ''); };
    try {
      const refused: FixtureRoute = { method: 'POST', path: '/admin/v1/playground/runs', reply: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the gateway did not answer' } } }) };
      const { user } = await opened([refused, ...playgroundFixtures()]);
      await fillVariables(user);
      await user.click(button('Run'));
      const said = await screen.findByText('the gateway did not answer');
      await waitFor(() => expect(shown).toEqual(['Output of column 1', said.textContent]));
    } finally {
      Element.prototype.scrollIntoView = before;
    }
  });

  it('puts the version beside its prompt, and the sent messages in the text face', async () => {
    const { user } = await opened(playgroundFixtures());
    const row = field('Version', column(1)).closest('.pg-row')!;
    expect(row.contains(field('Prompt', column(1)))).toBe(true);
    // A variable's value is words a person types, not code.
    expect(field('product').className).toBe('input');
    await fillVariables(user);
    await user.click(button('Run'));
    await within(column(1)).findByText('Answer from v1.');
    await user.click(button('Request', column(1)));
    const sent = within(column(1)).getByRole('group', { name: 'Request' });
    expect(sent.querySelector('pre, .mono')).toBeNull();
  });

  it('scrolls its content, answers included', async () => {
    // The shell's main box hides what overflows it: only a .scroll box inside it scrolls.
    const { user } = await opened(playgroundFixtures());
    await user.type(field('Message 1'), 'Hi');
    await fillVariables(user);
    await user.click(button('Run'));
    const answer = await within(column(1)).findByText('Answer from v1.');
    expect(answer.closest('.scroll')).not.toBeNull();
    expect(field('product').closest('.scroll')).not.toBeNull();
  });

  it('runs a column only as it shows', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    const col = column(1);
    // A version column with no version would run the production label.
    // Version, Max tokens and Temperature are the kit's number fields.
    for (const name of ['Version', 'Max tokens', 'Temperature']) expect(field(name, col).closest('.numf')).toBeTruthy();
    await user.clear(field('Version', col));
    expect(within(col).getByText('Set a version')).toBeTruthy();
    expect(button('Run').disabled).toBe(true);
    // Why Run is off is text beside it, which names the column: the field says it too.
    const why = () => screen.queryByText(/^Column 1: /);
    expect(why()!.textContent).toBe('Column 1: Set a version');
    expect(why()!.closest('.acts')).toBe(button('Run').closest('.acts'));
    expect(button('Run').getAttribute('aria-describedby')).toBe(why()!.id);
    // The button's tooltip is the reason alone while the page has one column.
    expect(button('Run').title).toBe('Set a version');
    await setVersion(user, 1, '2');
    expect(within(col).queryByText('Set a version')).toBeNull();
    expect(button('Run').disabled).toBe(false);
    expect(why()).toBeNull();

    await user.type(field('Max tokens', col), '0');
    expect(within(col).getByText('Set a whole number above 0')).toBeTruthy();
    expect(button('Run').disabled).toBe(true);
    await user.clear(field('Max tokens', col));
    expect(button('Run').disabled).toBe(false);

    // A label column with no prompt would run the operation's own prompt.
    await user.click(button('None', col));
    await user.click(button('Label', col));
    expect(within(col).getByText('Pick a prompt, or set the source to None')).toBeTruthy();
    expect(button('Run').disabled).toBe(true);
    await user.click(button('Run'));
    expect(runs(calls)).toHaveLength(0);
    await user.selectOptions(field<HTMLSelectElement>('Prompt', col), NAME);
    expect(within(col).queryByText('Pick a prompt, or set the source to None')).toBeNull();
    expect(button('Run').disabled).toBe(false);
  });

  it('disables Run while a run is in flight', async () => {
    const { user, calls } = await opened([never('POST', '/admin/v1/playground/runs'), ...playgroundFixtures()]);
    await fillVariables(user);
    await user.click(button('Run'));
    const running = button('Running');
    expect(running.disabled).toBe(true);
    await user.click(running);
    expect(runs(calls)).toHaveLength(1);
  });

  it('shows a refused run', async () => {
    const forbidden: FixtureRoute = {
      method: 'POST', path: '/admin/v1/playground/runs',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'running the playground needs the change or admin role' } } }),
    };
    const { user } = await opened([forbidden, ...playgroundFixtures()]);
    await fillVariables(user);
    await user.click(button('Run'));
    expect((await screen.findByRole('alert')).textContent).toBe('running the playground needs the change or admin role');
    expect(within(column(1)).queryByText(/Answer from/)).toBeNull();
    expect(button('Run').disabled).toBe(false);
  });

  it('reads a version again after a failed read', async () => {
    const { user } = await opened(failingOnce(playgroundFixtures(), '2'));
    await setVersion(user, 1, '2');
    expect(await within(column(1)).findByText('the store did not answer')).toBeTruthy();
    await setVersion(user, 1, '1');
    await setVersion(user, 1, '2');
    await waitFor(() => expect(within(column(1)).queryByText('the store did not answer')).toBeNull());
  });

  it('shows a refusal per column', async () => {
    const { user, calls } = await opened(playgroundFixtures({ refuse: { 1: BUDGET } }));
    await user.click(button('Add column'));
    await setVersion(user, 2, '2');
    await fillVariables(user);
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));

    expect(await within(column(1)).findByText('Answer from v1.')).toBeTruthy();
    const refused = column(2);
    expect(await within(refused).findByText('Test spend cap reached')).toBeTruthy();
    expect(within(refused).getByText(BUDGET.message)).toBeTruthy();
    expect(within(refused).getByText(/Raise tests\.playground_daily_cap_usd/)).toBeTruthy();
    expect(within(refused).queryByText(/Answer from/)).toBeNull();
  });

  it('shows another column error with its status and code', async () => {
    const { user } = await opened(playgroundFixtures({ refuse: { 0: { status: 404, code: 'not_found', message: 'operation support.reply does not exist' } } }));
    await fillVariables(user);
    await user.click(button('Run'));
    expect(await within(column(1)).findByText('404 not_found')).toBeTruthy();
    expect(within(column(1)).getByText('operation support.reply does not exist')).toBeTruthy();
  });

  it('saves a draft as a version', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.click(button('Add column'));
    await setVersion(user, 2, '2');
    await user.click(button('Draft', column(2)));
    const view = await editorOf('Column 2 draft');
    expect(view.state.doc.toString()).toBe(V2);
    const changed = V2.replace('reply', 'write back');
    act(() => view.dispatch({ changes: { from: 4, to: 9, insert: 'write back' } }));

    await fillVariables(user);
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    const body = JSON.parse(runs(calls)[0].body!) as RunRequest;
    expect(body.columns[1]).toEqual({ operation: 'support.reply', prompt: { name: NAME }, draft: expect.objectContaining({ type: 'text', text: changed }) });
    expect(await within(column(2)).findByText('Answer from the draft.')).toBeTruthy();
    expect(within(column(2)).getByText('draft').classList.contains('chip')).toBe(true);

    await user.click(button('Save as version', column(2)));
    const dialog = await screen.findByRole('dialog', { name: `Save ${NAME} as v3?` });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Say write back');
    await user.click(button('Save', dialog));
    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    const put = calls.find((c) => c.method === 'PUT')!;
    expect(put.path).toBe('/admin/v1/objects/prompt/support%2Freply-system');
    expect(put.headers['X-Bobr-Reason']).toBe('Say write back');
    const saved = JSON.parse(put.body!) as { spec: { text: string }; expected_version: number };
    expect(saved.expected_version).toBe(2);
    expect(saved.spec.text).toBe(changed);
    // SaveVersion says it, on the page the column stays on.
    expect((await screen.findByText(`Saved version 3 of ${NAME}.`)).closest('.toasts .toast')).toBeTruthy();

    await waitFor(() => expect(button('Version', column(2)).getAttribute('aria-pressed')).toBe('true'));
    expect(field('Version', column(2)).value).toBe('3');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/prompts/support%2Freply-system' && c.query.get('version') === '3')).toBe(true));
    expect(await within(column(2)).findByText('Newest v3')).toBeTruthy();
  });

  it('reads a label column again after a draft is saved', async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: '#/playground?prompt=support%2Freply-system&label=latest' });
    await screen.findByLabelText('product');
    const latest = () => calls.filter((c) => c.path === '/admin/v1/prompts/support%2Freply-system' && c.query.get('label') === 'latest');
    await user.click(button('Add column'));
    await user.click(button('Draft', column(2)));
    await editorOf('Column 2 draft');
    expect(latest()).toHaveLength(1);
    await saveDraft(user, 2, 3, 'Same again');
    // latest moved to v3, so column 1 reads it again.
    await waitFor(() => expect(latest()).toHaveLength(2));
  });

  it('saves a draft before the prompt list loads', async () => {
    const { user, calls } = await opened([never('GET', '/admin/v1/prompts'), ...playgroundFixtures()]);
    await user.click(button('Draft', column(1)));
    await editorOf('Column 1 draft');
    // The version read names v2 the newest, so the save expects v2 and writes v3.
    await saveDraft(user, 1, 3, 'Same again');
    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    expect((JSON.parse(calls.find((c) => c.method === 'PUT')!.body!) as { expected_version: number }).expected_version).toBe(2);
    await waitFor(() => expect(field('Version', column(1)).value).toBe('3'));
  });

  it('edits a chat draft message by message', async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: `#/playground?${new URLSearchParams({ prompt: TRIAGE, version: '1', op: 'support.triage' })}` });
    await screen.findByLabelText('message');
    await user.click(button('Draft', column(1)));
    const col = column(1);
    expect((await within(col).findByLabelText('Message 1 role') as HTMLSelectElement).value).toBe('system');
    expect((within(col).getByLabelText('Message 2 role') as HTMLSelectElement).value).toBe('user');
    const second = await editorOf('Message 2');
    expect(second.state.doc.toString()).toBe('{{message}}');
    act(() => second.dispatch({ changes: { from: second.state.doc.length, insert: ' Thanks.' } }));

    await fillVariables(user);
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    const body = JSON.parse(runs(calls)[0].body!) as RunRequest;
    expect(body.columns[0].draft).toEqual(expect.objectContaining({
      type: 'chat',
      messages: [
        { role: 'system', content: 'Sort the message into billing, bug or question.' },
        { role: 'user', content: '{{message}} Thanks.' },
      ],
    }));
    expect(button('Save as version', col).disabled).toBe(false);

    // A copied column starts from the same messages.
    await user.click(button('Add column'));
    expect((within(column(2)).getByLabelText('Message 2 role') as HTMLSelectElement).value).toBe('user');
  });

  it('copies a chat draft with its edits, and each copy changes on its own', async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: `#/playground?${new URLSearchParams({ prompt: TRIAGE, version: '1', op: 'support.triage' })}` });
    await screen.findByLabelText('message');
    await user.click(button('Draft', column(1)));
    const first = await editorOf('Message 2', column(1));
    act(() => first.dispatch({ changes: { from: first.state.doc.length, insert: ' Thanks.' } }));

    // The copy starts from the edited messages, not from the stored version.
    await user.click(button('Add column'));
    const copy = await editorOf('Message 2', column(2));
    expect(copy.state.doc.toString()).toBe('{{message}} Thanks.');
    await user.selectOptions(field<HTMLSelectElement>('Message 1 role', column(2)), 'assistant');
    act(() => copy.dispatch({ changes: { from: copy.state.doc.length, insert: ' Bye.' } }));

    await fillVariables(user);
    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    const body = JSON.parse(runs(calls)[0].body!) as RunRequest;
    expect(body.columns[0].draft?.messages).toEqual([
      { role: 'system', content: 'Sort the message into billing, bug or question.' },
      { role: 'user', content: '{{message}} Thanks.' },
    ]);
    expect(body.columns[1].draft?.messages).toEqual([
      { role: 'assistant', content: 'Sort the message into billing, bug or question.' },
      { role: 'user', content: '{{message}} Thanks. Bye.' },
    ]);
  });

  it("starts a chat draft's rows over when Start from changes", async () => {
    const { user, calls } = renderWithApp({ routes: playgroundFixtures(), hash: `#/playground?${new URLSearchParams({ prompt: TRIAGE, version: '1', op: 'support.triage' })}` });
    await screen.findByLabelText('message');
    await user.click(button('Draft', column(1)));
    const view = await editorOf('Message 2', column(1));
    act(() => view.dispatch({ changes: { from: view.state.doc.length, insert: ' Thanks.' } }));

    // Saved, the edited messages are v2.
    await user.click(button('Save as version', column(1)));
    const dialog = await screen.findByRole('dialog', { name: `Save ${TRIAGE} as v2?` });
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Say thanks');
    await user.click(button('Save', dialog));
    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    const saved = JSON.parse(calls.find((c) => c.method === 'PUT')!.body!) as { spec: { messages: unknown[] } };
    expect(saved.spec.messages[1]).toEqual({ role: 'user', content: '{{message}} Thanks.' });
    await waitFor(() => expect(field('Version', column(1)).value).toBe('2'));

    // A draft from v2 shows v2's messages; Start from v1 starts the rows over from v1's.
    await user.click(button('Draft', column(1)));
    await waitFor(() => expect(editorText('Message 2', column(1))).toBe('{{message}} Thanks.'));
    await user.selectOptions(field<HTMLSelectElement>('Start from', column(1)), '1');
    await waitFor(() => expect(editorText('Message 2', column(1))).toBe('{{message}}'));
  });

  it("draws the run's messages with the kit's select and text area, and keeps the focus when one is removed", async () => {
    const { user } = await opened(playgroundFixtures());
    const box = screen.getByRole('group', { name: 'Messages' });
    expect(field<HTMLSelectElement>('Message 1 role', box).classList.contains('sel-in')).toBe(true);
    expect(field('Message 1', box).tagName).toBe('TEXTAREA');
    expect(button('Remove message 1', box).disabled).toBe(true);
    await user.click(button('Add message', box));
    await user.click(button('Add message', box));
    expect(field<HTMLSelectElement>('Message 2 role', box).value).toBe('assistant');
    expect(field<HTMLSelectElement>('Message 3 role', box).value).toBe('user');
    await user.click(button('Remove message 2', box));
    expect(document.activeElement).toBe(button('Remove message 2', box));
    await user.click(button('Remove message 2', box));
    // One message is left, whose Remove is off: the focus goes to Add message.
    expect(document.activeElement).toBe(button('Add message', box));
  });

  it('keeps one template editor for a text draft', async () => {
    const { user } = await opened(playgroundFixtures());
    await user.click(button('Draft', column(1)));
    expect((await editorOf('Column 1 draft', column(1))).state.doc.toString()).toBe(V1);
    expect(within(column(1)).queryByLabelText('Message 1 role')).toBeNull();
    expect(within(column(1)).queryByRole('button', { name: 'Add placeholder' })).toBeNull();
  });

  it('blocks a read key', async () => {
    const { user, calls } = await opened([signedInAs('read'), ...playgroundFixtures()]);
    const run = button('Run');
    expect(run.disabled).toBe(true);
    // The reason is text beside the button, which the button names as its description; the tooltip only repeats it.
    expect(run.title).toBe(NO_ROLE);
    expect(screen.getByText(NO_ROLE).closest('.acts')).toBe(run.closest('.acts'));
    expect(run.getAttribute('aria-describedby')).toBe(screen.getByText(NO_ROLE).id);
    await user.click(run);
    expect(runs(calls)).toHaveLength(0);
  });

  it('keeps Run and Add column in the header, Run the one filled button', async () => {
    await opened(playgroundFixtures());
    const head = screen.getByRole('heading', { level: 1, name: 'Playground' }).closest('header')!;
    expect(within(head).getAllByRole('button').filter((b) => b.classList.contains('btn')).map((b) => b.textContent)).toEqual(['Add column', 'Run']);
    expect([...document.querySelectorAll('.pg .btn.pri')].map((b) => b.textContent)).toEqual(['Run']);
    expect(screen.getAllByRole('button', { name: 'Run' })).toHaveLength(1);
    // The row under the inputs is there only when it has something to say.
    expect(document.querySelector('.pg-run')).toBeNull();
    // The path names the prompt the page was opened on, as a link back to it, before the page's own name.
    const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href')]).slice(2)).toEqual([
      ['Prompts', '#/prompts'], ['support/reply-system', '#/prompts/support%2Freply-system'],
    ]);
    expect(crumbs.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('Playground');
  });

  it('names no prompt in the path when it was opened on none', async () => {
    renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    await screen.findByRole('heading', { level: 1, name: 'Playground' });
    const links = () => within(screen.getByRole('navigation', { name: 'Breadcrumb' })).getAllByRole('link').map((a) => a.textContent);
    expect(links()).toEqual(['demo', 'Operations', 'Prompts']);
  });

  it("gives a variable's name and description half of the form, so a short description stays on one line", async () => {
    const css = await cssOf('playground.css');
    expect(css).toContain('.pg .pr-varform .field{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);column-gap:16px;row-gap:2px;align-items:center}');
  });

  it('limits columns', async () => {
    const { user } = await opened(playgroundFixtures());
    expect(screen.queryByRole('button', { name: 'Remove column 1' })).toBeNull();
    for (let i = 0; i < 3; i++) await user.click(button('Add column'));
    expect(screen.getAllByRole('region', { name: /^Column \d$/ })).toHaveLength(4);
    expect(button('Add column').disabled).toBe(true);
    // The button that is off says why beside it.
    expect(button('Add column').getAttribute('aria-describedby')).toBe(screen.getByText('4 columns at most').id);
    await user.click(button('Remove column 2'));
    expect(screen.queryByText('4 columns at most')).toBeNull();
    expect(screen.getAllByRole('region', { name: /^Column \d$/ })).toHaveLength(3);
    expect(button('Add column').disabled).toBe(false);
  });

  it('shows a bad run', async () => {
    const bad: FixtureRoute = {
      method: 'POST', path: '/admin/v1/playground/runs',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'message 1 has role tool; use system, user or assistant' } } }),
    };
    const { user } = renderWithApp({ routes: [bad, ...playgroundFixtures()], hash: '#/playground?op=support.reply' });
    await screen.findByRole('region', { name: 'Column 1' });
    await waitFor(() => expect(button('Run').disabled).toBe(false));
    await user.click(button('Run'));
    expect((await screen.findByRole('alert')).textContent).toBe('message 1 has role tool; use system, user or assistant');
  });
});

describe("a column's thinking level", () => {
  // GET /admin/v1/thinking/levels: large-1 takes low, medium and high; small-1 has no thinking control.
  const levels: FixtureRoute = {
    method: 'GET', path: '/admin/v1/thinking/levels',
    reply: (req) => {
      const name = req.query.get('model');
      if (name === 'large-1') return { body: { models: [{ name, model: name, levels: ['low', 'medium', 'high'], vendors: [] }] } };
      if (name === 'small-1') return { body: { models: [{ name, model: name, levels: [], vendors: [] }] } };
      return { status: 404, body: { error: { code: 'not_found', message: `model ${name} does not exist` } } };
    },
  };

  it("offers the column's model's levels in words, and says when the model has none", async () => {
    const { user } = renderWithApp({ routes: [levels, ...playgroundFixtures()], hash: REPLY });
    const col = await waitFor(() => column(1));
    await within(col).findByRole('option', { name: 'large-1' }); // the models are read
    await user.selectOptions(field<HTMLSelectElement>('Model', col), 'large-1');
    await waitFor(() => expect([...field<HTMLSelectElement>('Thinking', col).options].map((o) => o.text))
      .toEqual(["The operation's", 'Low', 'Medium', 'High']));
    await user.selectOptions(field<HTMLSelectElement>('Model', col), 'small-1');
    expect(await within(col).findByText(/has no thinking control\./)).toBeTruthy();
  });

  it("offers the levels of the operation's model while the column picks none", async () => {
    // support.reply runs small-1 from its group; a column with no model of its own runs that.
    const object = (kind: string, name: string, spec: unknown) => ({
      project: 'demo', kind, name, version: 1, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
    });
    const registry: FixtureRoute[] = [
      { method: 'GET', path: '/admin/v1/objects/operation', reply: () => ({ body: [object('operation', 'support.reply', { group: 'support', type: 'chat' })] }) },
      { method: 'GET', path: '/admin/v1/objects/group', reply: () => ({ body: [object('group', 'support', { settings: { model: 'small-1' } })] }) },
    ];
    const { user } = renderWithApp({ routes: [levels, ...registry, ...playgroundFixtures()], hash: REPLY });
    const col = await waitFor(() => column(1));
    expect(await within(col).findByText(/has no thinking control\./)).toBeTruthy();
    // The model's name is a name, so it is in the text face, not the code font.
    expect(within(col).getByText('small-1', { selector: '.nm' })).toBeTruthy();
    // The column's own pick wins over the operation's model.
    await within(col).findByRole('option', { name: 'large-1' });
    await user.selectOptions(field<HTMLSelectElement>('Model', col), 'large-1');
    await waitFor(() => expect([...field<HTMLSelectElement>('Thinking', col).options].map((o) => o.text))
      .toEqual(["The operation's", 'Low', 'Medium', 'High']));
  });
});
