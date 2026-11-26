// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { act, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { EditorView } from '@codemirror/view';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { navEntries } from '../../shell/screens';
import { renderWithApp } from '../../test/render';
import { CAPTURED, type ColumnError, NAME, playgroundFixtures, SENSITIVE, TRIAGE, V2 } from './fixtures';
import type { RunRequest } from './run';

// jsdom has no layout: CodeMirror measures text through ranges, so they answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});

const REPLY = '#/playground?prompt=support%2Freply-system&version=1&op=support.reply';
const RUN_TAG = 'playground-0193f0b7-2a0f-7b11-9d02-6e4a1c8b5f30';
const NO_ROLE = 'Running needs a key with role change or admin';
const BUDGET: ColumnError = {
  status: 429, code: 'budget_exceeded', kind: 'budget', message: "the project's playground spend today reached its cap of 0.000001 USD",
};

const column = (n: number) => screen.getByRole('region', { name: `Column ${n}` });
const button = (name: string, within_: HTMLElement = document.body) => within(within_).getByRole<HTMLButtonElement>('button', { name });
const field = <T extends HTMLElement = HTMLInputElement>(label: string, inside: HTMLElement = document.body) => within(inside).getByLabelText<T>(label);
const runs = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/playground/runs');
const formNames = () => [...document.querySelectorAll<HTMLInputElement>('.pr-varform input')].map((i) => i.getAttribute('aria-label'));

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

// opened renders the playground at hash and waits for column 1 to show its prompt's variables.
async function opened(routes: FixtureRoute[], hash = REPLY) {
  const r = renderWithApp({ routes, hash });
  await screen.findByLabelText('product');
  return r;
}

// loadFromCall opens Load from call and picks the call with a capture.
async function loadFromCall(user: UserEvent) {
  await user.click(button('Load from call'));
  const panel = await screen.findByRole('complementary', { name: 'Load from a call of support.reply' });
  await user.click(await within(panel).findByRole('button', { name: new RegExp(CAPTURED) }));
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
    // It highlights Prompts and adds no line of its own.
    const nav = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(nav).getByRole('link', { name: 'Prompts' }).getAttribute('aria-current')).toBe('page');
    expect(navEntries.some((e) => e.path === 'playground')).toBe(false);
  });

  it('opens on a label', async () => {
    const { calls } = await opened(playgroundFixtures(), '#/playground?prompt=support%2Freply-system&label=production');
    const col = column(1);
    expect(button('Label', col).getAttribute('aria-pressed')).toBe('true');
    expect(field<HTMLSelectElement>('Label', col).value).toBe('production');
    expect(field('Operation', col).value).toBe('');
    const read = calls.find((c) => c.path === '/admin/v1/prompts/support%2Freply-system')!;
    expect(read.query.get('label')).toBe('production');
  });

  it('opens with one empty column with no query', async () => {
    renderWithApp({ routes: playgroundFixtures(), hash: '#/playground' });
    const col = await screen.findByRole('region', { name: 'Column 1' });
    expect(button('None', col).getAttribute('aria-pressed')).toBe('true');
    expect(within(col).queryByLabelText('Prompt')).toBeNull();
    expect(screen.getByText('No column declares a variable.')).toBeTruthy();
    expect(button('Load from call').disabled).toBe(true);
  });

  it('loads variables from a call', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await user.click(button('Load from call'));
    const panel = await screen.findByRole('complementary', { name: 'Load from a call of support.reply' });
    // Only the call with a capture: the sensitive one has none.
    const items = await within(panel).findAllByRole('listitem');
    expect(items).toHaveLength(1);
    expect(items[0].textContent).toContain(CAPTURED);
    expect(items[0].textContent).toContain('h ago');
    expect(panel.textContent).not.toContain(SENSITIVE);
    const list = calls.find((c) => c.path === '/admin/v1/calls')!;
    expect(Object.fromEntries(list.query)).toEqual({ operation: 'support.reply', limit: '20' });

    await user.click(within(items[0]).getByRole('button'));
    await waitFor(() => expect(field('customer_name').value).toBe('Ana'));
    expect(field('product').value).toBe('Widget');
    expect(calls.some((c) => c.path === `/admin/v1/calls/${CAPTURED}/capture`)).toBe(true);
    expect(screen.queryByRole('complementary', { name: /^Load from a call/ })).toBeNull();
  });

  it('says when no call has a capture, or a capture has no variables', async () => {
    const capture = (body: unknown): FixtureRoute => ({ method: 'GET', path: /\/capture$/, reply: () => ({ body }) });
    const { user } = await opened([capture({ request: '{"format": "native", "messages": []}', response: '', truncated: false }), ...playgroundFixtures()]);
    await user.click(button('Load from call'));
    let panel = await screen.findByRole('complementary', { name: 'Load from a call of support.reply' });
    await user.click(await within(panel).findByRole('button', { name: new RegExp(CAPTURED) }));
    expect(await within(panel).findByText("This call's capture holds no variables.")).toBeTruthy();
    expect(field('product').value).toBe('');
    await user.click(button('Close', panel));

    // A call of an operation with no capture.
    await user.clear(field('Operation', column(1)));
    await user.type(field('Operation', column(1)), 'support.other');
    await user.click(button('Load from call'));
    panel = await screen.findByRole('complementary', { name: 'Load from a call of support.other' });
    expect(await within(panel).findByText('No recent call of support.other has a capture. Calls of a sensitive operation never do.')).toBeTruthy();
  });

  it('says when a capture was cut short', async () => {
    const cut = { request: '{"format": "native", "variables": {"customer_na', response: '', truncated: true };
    const { user } = await opened([{ method: 'GET', path: /\/capture$/, reply: () => ({ body: cut }) }, ...playgroundFixtures()]);
    await user.click(button('Load from call'));
    const panel = await screen.findByRole('complementary', { name: 'Load from a call of support.reply' });
    await user.click(await within(panel).findByRole('button', { name: new RegExp(CAPTURED) }));
    expect(await within(panel).findByText("This call's capture was cut short.")).toBeTruthy();
  });

  it('fills from an example', async () => {
    const { user } = await opened(playgroundFixtures());
    const pick = field<HTMLSelectElement>('Fill from example');
    await waitFor(() => expect(pick.disabled).toBe(false));
    await user.selectOptions(pick, 'ana');
    expect(field('customer_name').value).toBe('Ana');
    expect(field('product').value).toBe('Widget');
  });

  it('runs two versions side by side', async () => {
    const { user, calls } = await opened(playgroundFixtures());
    await loadFromCall(user);
    await user.type(field('Message 1'), 'Hi');
    await user.click(button('Add column'));
    await setVersion(user, 2, '2');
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
      for (const text of ['small-fast via fake-a', '12 in', '5 out', '$0.000022', '840 ms', `v${n}`]) expect(within(col).getByText(text)).toBeTruthy();
      expect(within(col).getByRole('link', { name: `0193f0b7-2a10-7e55-8c3d-00000000000${n}` }).getAttribute('href')).toBe(`#/calls/0193f0b7-2a10-7e55-8c3d-00000000000${n}`);
    }
    // The request after the fill.
    await user.click(button('Request', column(1)));
    expect(within(column(1)).getByText(/You answer for Widget\. The customer is Ana\./)).toBeTruthy();
    // The run tag opens its calls.
    expect(screen.getByRole('link', { name: RUN_TAG }).getAttribute('href')).toBe(`#/calls?q=run%3A${RUN_TAG}`);
  });

  it('shows a refusal per column', async () => {
    const { user, calls } = await opened(playgroundFixtures({ refuse: { 1: BUDGET } }));
    await user.click(button('Add column'));
    await setVersion(user, 2, '2');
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

    await user.click(button('Run'));
    await waitFor(() => expect(runs(calls)).toHaveLength(1));
    const body = JSON.parse(runs(calls)[0].body!) as RunRequest;
    expect(body.columns[1]).toEqual({ operation: 'support.reply', prompt: { name: NAME }, draft: expect.objectContaining({ type: 'text', text: changed }) });
    expect(await within(column(2)).findByText('Answer from the draft.')).toBeTruthy();
    expect(within(column(2)).getByText('draft')).toBeTruthy();

    await user.click(button('Save as version', column(2)));
    const dialog = await screen.findByRole('complementary', { name: `Save ${NAME} as v3` });
    await user.type(within(dialog).getByLabelText('Message'), 'Say write back');
    await user.click(button('Save', dialog));
    await waitFor(() => expect(calls.some((c) => c.method === 'PUT')).toBe(true));
    const put = calls.find((c) => c.method === 'PUT')!;
    expect(put.path).toBe('/admin/v1/objects/prompt/support%2Freply-system');
    expect(put.headers['X-Bobr-Reason']).toBe('Say write back');
    const saved = JSON.parse(put.body!) as { spec: { text: string }; expected_version: number };
    expect(saved.expected_version).toBe(2);
    expect(saved.spec.text).toBe(changed);

    await waitFor(() => expect(button('Version', column(2)).getAttribute('aria-pressed')).toBe('true'));
    expect(field('Version', column(2)).value).toBe('3');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/prompts/support%2Freply-system' && c.query.get('version') === '3')).toBe(true));
    expect(await within(column(2)).findByText('The newest is v3')).toBeTruthy();
  });

  it('refuses a chat draft whose messages are not JSON', async () => {
    const { user } = renderWithApp({ routes: playgroundFixtures(), hash: `#/playground?${new URLSearchParams({ prompt: TRIAGE, version: '1', op: 'support.triage' })}` });
    await screen.findByLabelText('message');
    await user.click(button('Draft', column(1)));
    const view = await editorOf('Column 1 draft messages');
    expect(JSON.parse(view.state.doc.toString())).toEqual([
      { role: 'system', content: 'Sort the message into billing, bug or question.' },
      { role: 'user', content: '{{message}}' },
    ]);
    act(() => view.dispatch({ changes: { from: 0, to: 1, insert: '{' } }));
    expect(await within(column(1)).findByText('The messages are not valid JSON')).toBeTruthy();
    expect(button('Run').disabled).toBe(true);
    expect(button('Save as version', column(1)).disabled).toBe(true);
    act(() => view.dispatch({ changes: { from: 0, to: 1, insert: '[' } }));
    await waitFor(() => expect(button('Run').disabled).toBe(false));
    expect(within(column(1)).queryByText('The messages are not valid JSON')).toBeNull();
  });

  it('blocks a read key', async () => {
    const { user, calls } = await opened([signedInAs('read'), ...playgroundFixtures()]);
    const run = button('Run');
    expect(run.disabled).toBe(true);
    expect(screen.getByText(NO_ROLE)).toBeTruthy();
    await user.click(run);
    expect(runs(calls)).toHaveLength(0);
  });

  it('limits columns', async () => {
    const { user } = await opened(playgroundFixtures());
    expect(screen.queryByRole('button', { name: 'Remove column 1' })).toBeNull();
    for (let i = 0; i < 3; i++) await user.click(button('Add column'));
    expect(screen.getAllByRole('region', { name: /^Column \d$/ })).toHaveLength(4);
    expect(button('Add column').disabled).toBe(true);
    await user.click(button('Remove column 2'));
    expect(screen.getAllByRole('region', { name: /^Column \d$/ })).toHaveLength(3);
    expect(button('Add column').disabled).toBe(false);
  });

  it('shows a bad run', async () => {
    const bad: FixtureRoute = {
      method: 'POST', path: '/admin/v1/playground/runs',
      reply: () => ({ status: 400, body: { error: { code: 'invalid', message: 'column 1 names no operation and no model' } } }),
    };
    const { user } = renderWithApp({ routes: [bad, ...playgroundFixtures()], hash: '#/playground' });
    await screen.findByRole('region', { name: 'Column 1' });
    await waitFor(() => expect(button('Run').disabled).toBe(false));
    await user.click(button('Run'));
    expect((await screen.findByRole('alert')).textContent).toBe('column 1 names no operation and no model');
  });
});
