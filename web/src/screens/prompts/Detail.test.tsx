// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { EditorView } from '@codemirror/view';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { findScreen } from '../../shell/screens';
import { fixtures as registry } from '../registry/fixtures';
import { promptFixtures } from './fixtures';
import { NOT_LOADED } from './shared/CodeEditor';

// jsdom has no layout: CodeMirror measures text through ranges, so they answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});

const REPLY = '#/prompts/support%2Freply-system';
const V1 = 'You answer for {{product}}. The customer is {{customer_name}}.';
const V2 = 'You reply for {{product}}. The customer is {{customer_name}}.';

// editorText is the text of the editor labelled label, which lives in its host's shadow root.
async function editorText(label: string): Promise<string> {
  let view: EditorView | null = null;
  await waitFor(() => {
    for (const host of document.querySelectorAll<HTMLElement>('.pr-code')) {
      const content = host.shadowRoot?.querySelector<HTMLElement>(`.cm-content[aria-label="${label}"]`);
      if (content) view = EditorView.findFromDOM(content.closest<HTMLElement>('.cm-editor')!);
    }
    expect(view).not.toBeNull();
  });
  return view!.state.doc.toString();
}

const versionLink = (n: number) => document.querySelector<HTMLAnchorElement>(`a.pr-ver[href$="version=${n}"]`)!;

describe('prompt detail', () => {
  it('lists the versions, newest first, with reasons and authors, and shows the newest', async () => {
    renderWithApp({ routes: promptFixtures(), hash: REPLY });
    const list = await screen.findByRole('region', { name: 'Versions' });
    await waitFor(() => expect(list.querySelectorAll('.pr-ver')).toHaveLength(3));
    const entries = [...list.querySelectorAll('.pr-ver')].map((e) => e.textContent);
    expect(entries[0]).toBe("v35 h agoName the customer's planana@example.com");
    expect(entries[1]).toContain('staging v2');
    expect(entries[1]).toContain('Say reply, not answer');
    expect(entries[1]).toContain('bo@example.com for TICKET-12');
    expect(entries[2]).toContain('production v1');
    expect(entries[2]).toContain('First version');
    expect(versionLink(3).getAttribute('aria-current')).toBe('true');
    expect(await editorText('Template')).toBe('You reply for {{product}}. The customer is {{customer_name}} on the {{plan}} plan.');
    // The header: the name alone in the title, then the version shown, the type and the label chips.
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('support/reply-system');
    await waitFor(() => expect(document.querySelector('.hdr .pr-hstate')?.textContent).toBe('v3textproduction v1staging v2'));
    // The version shown is a chip in the code font.
    const chip = document.querySelector('.hdr .pr-hstate')!.firstElementChild!;
    expect([chip.textContent, chip.classList.contains('chip'), chip.classList.contains('mono')]).toEqual(['v3', true, true]);
  });

  it("writes the name alone in the title and at the end of the breadcrumb line, under the project, the section and the list", async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/billing%2Finvoice-note' });
    const h1 = await screen.findByRole('heading', { level: 1, name: 'billing/invoice-note' });
    expect(h1.querySelector('.mono')).toBeNull();
    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(nav).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Operations', 'Prompts']);
    expect(within(nav).getByRole('link', { name: 'Prompts' }).getAttribute('href')).toBe('#/prompts');
    expect(nav.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('billing/invoice-note');
    await waitFor(() => expect(document.querySelector('.hdr .pr-hstate')?.textContent).toMatch(/^v\d+text/));
  });

  it('shows a version picked from the list, with its variables, examples and stats', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
    await waitFor(() => expect(versionLink(1)).toBeTruthy());
    await user.click(versionLink(1));
    expect(window.location.hash).toBe(`${REPLY}?version=1`);
    await waitFor(async () => expect(await editorText('Template')).toBe(V1));
    // The header's chip follows the version shown.
    expect(document.querySelector('.hdr .pr-hstate')!.firstElementChild!.textContent).toBe('v1');
    const vars = screen.getByRole('table', { name: 'Variables' });
    expect([...vars.querySelectorAll('tbody tr')].map((r) => r.textContent)).toEqual(['productYesThe product the customer uses', 'customer_nameYes']);
    expect(screen.getByText(/^Last 7 days:/).textContent).toBe('Last 7 days: 1,200 calls, 12 errors (1.0%), $0.0020 per call, p50 950 ms');

    await user.click(versionLink(2));
    await waitFor(async () => expect(await editorText('Template')).toBe(V2));
    expect(within(screen.getByRole('table', { name: 'Examples' })).getByText('product: Kite, customer_name: Lee')).toBeTruthy();
  });

  it('shows a chat prompt one message at a time, and a placeholder by name', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Ftriage' });
    expect(await editorText('Message 1, system')).toContain('Answer with one word.');
    expect(await editorText('Message 3, user')).toBe('{{message}}');
    expect(screen.getByText('{placeholder: history}')).toBeTruthy();
  });

  it('shows a deleted version as deleted, with no link to open it', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/onboarding%2Fwelcome' });
    const list = await screen.findByRole('region', { name: 'Versions' });
    await waitFor(() => expect(list.querySelectorAll('.pr-ver')).toHaveLength(3));
    const deleted = within(list).getByText('v2').closest('.pr-ver')!;
    expect(deleted.tagName).toBe('DIV');
    expect(deleted.className).toBe('pr-ver del');
    expect(deleted.textContent).toContain('deleted');
    expect(deleted.textContent).toContain('Not used yet');
    expect([...list.querySelectorAll('a.pr-ver')].map((a) => a.getAttribute('href'))).toEqual([
      '#/prompts/onboarding%2Fwelcome?version=3', '#/prompts/onboarding%2Fwelcome?version=1',
    ]);
  });

  it('loads older versions with More', async () => {
    const paged: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/prompts/support%2Freply-system/versions',
      reply: (req) => {
        const v = (n: number) => ({ version: n, labels: [], reason: `Reason ${n}`, actor: 'ana@example.com', actor_kind: 'user', change_id: n, created_at: '2026-11-20T10:00:00Z' });
        return { body: { name: 'support/reply-system', versions: req.query.get('before') === '2' ? [v(1)] : [v(3), v(2)] } };
      },
    };
    const { user, calls } = renderWithApp({ routes: [paged, ...promptFixtures()], hash: REPLY });
    const list = await screen.findByRole('region', { name: 'Versions' });
    await user.click(await within(list).findByRole('button', { name: 'More' }));
    expect(await within(list).findByText('Reason 1')).toBeTruthy();
    expect(calls.find((c) => c.query.get('before'))!.query.get('before')).toBe('2');
    expect(within(list).queryByRole('button', { name: 'More' })).toBeNull();
  });

  it('diffs two versions side by side, with what changed marked and both versions\' stats', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
    await user.click(await screen.findByRole('link', { name: 'Diff' }));
    await user.selectOptions(await screen.findByLabelText('To'), 'v2');
    await user.selectOptions(screen.getByLabelText('From'), 'v1');
    expect(window.location.hash).toBe(`${REPLY}?tab=diff&from=1&to=2`);
    await waitFor(() => expect(calls.some((c) => c.path.endsWith('/diff') && c.query.get('from') === '1' && c.query.get('to') === '2')).toBe(true));

    let root: ShadowRoot | null = null;
    await waitFor(() => {
      root = document.querySelector('.pr-merge')!.shadowRoot;
      expect(root!.querySelector('.cm-content[aria-label="Version 2"]')!.textContent).toBe(V2);
    });
    expect(root!.querySelector('.cm-content[aria-label="Version 1"]')!.textContent).toBe(V1);
    const changed = (label: string) =>
      [...root!.querySelector(`.cm-content[aria-label="${label}"]`)!.querySelectorAll('.cm-changedText')].map((e) => e.textContent).join('');
    expect(changed('Version 1')).toBe('answer');
    expect(changed('Version 2')).toBe('reply');

    const stats = screen.getByRole('table', { name: 'Stats of both versions' });
    const row = (label: string) => [...within(stats).getByText(label).closest('tr')!.querySelectorAll('td')].map((td) => td.textContent);
    expect(row('Cost per call')).toEqual(['Cost per call', '$0.0020', '$0.0030']);
    expect(row('Calls, 7 days')).toEqual(['Calls, 7 days', '1,200', '300']);
    expect(row('Errors per call')).toEqual(['Errors per call', '1.0%', '2.0%']);
  });

  it('says in the diff box when the diff view did not load', async () => {
    vi.doMock('@codemirror/merge', () => {
      throw new Error('chunk not found');
    });
    try {
      renderWithApp({ routes: promptFixtures(), hash: `${REPLY}?tab=diff` });
      await waitFor(() => expect(document.querySelector('.pr-merge')?.textContent).toBe(NOT_LOADED));
    } finally {
      vi.doUnmock('@codemirror/merge');
    }
  });

  it('names the variables a version adds, and shows - for a version with no calls', async () => {
    renderWithApp({ routes: promptFixtures(), hash: `${REPLY}?tab=diff` });
    const added = await screen.findByText('variables added');
    expect(added.nextElementSibling!.textContent).toBe('plan');
    const stats = screen.getByRole('table', { name: 'Stats of both versions' });
    expect([...within(stats).getByText('Cost per call').closest('tr')!.querySelectorAll('td')].map((td) => td.textContent)).toEqual(['Cost per call', '$0.0030', '-']);
  });

  it('lists what uses the prompt, each operation linked', async () => {
    const { user } = renderWithApp({ routes: [...promptFixtures(), ...registry], hash: REPLY });
    await user.click(await screen.findByRole('link', { name: 'Used by' }));
    const card = (await screen.findByRole('heading', { name: 'Used by' })).closest('.card') as HTMLElement;
    const ops = await within(card).findByRole('list', { name: 'Operations' });
    expect(within(ops).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
  });

  it('shows the label chips and the tabs under the header on a phone, the way back once', async () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener() {}, removeEventListener() {} })));
    try {
      const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
      const nav = await screen.findByRole('navigation', { name: 'support/reply-system' });
      // The header's crumb is the way back on a phone: the screen adds no second one.
      expect(within(nav).getAllByRole('link').map((a) => a.textContent)).toEqual(['Versions', 'Diff', 'Labels', 'Used by']);
      const back = within(nav.closest<HTMLElement>('.pr')!).getAllByRole('link', { name: 'Prompts' });
      expect(back).toHaveLength(1);
      expect(back[0].closest('.hdr')).toBeTruthy();
      expect(back[0].getAttribute('href')).toBe('#/prompts');
      await waitFor(() => expect(nav.textContent).toContain('production v1staging v2'));
      // The header keeps the name, the version and the type; it has no room for the labels.
      expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('support/reply-system');
      await waitFor(() => expect(document.querySelector('.hdr .pr-hstate')?.textContent).toBe('v3text'));
      expect(document.querySelector('.hdr')!.querySelector('.tabs')).toBeNull();
      await user.click(within(nav).getByRole('link', { name: 'Used by' }));
      expect(window.location.hash).toBe(`${REPLY}?tab=bindings`);
      expect(await screen.findByRole('heading', { name: 'Used by' })).toBeTruthy();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // Four columns squeeze a description to a word a line on a phone: each variable is a block instead.
  it('shows each variable as a block on a phone, its name and default over its description', async () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener() {}, removeEventListener() {} })));
    try {
      renderWithApp({ routes: promptFixtures(), hash: '#/prompts/billing%2Finvoice-note' });
      const vars = await screen.findByRole('list', { name: 'Variables' });
      expect(screen.queryByRole('table', { name: 'Variables' })).toBeNull();
      const blocks = within(vars).getAllByRole('listitem');
      expect(blocks.map((b) => [...b.children].map((c) => c.textContent))).toEqual([
        ['invoice_idrequired', 'The invoice number'],
        ['toneoptionaldefault plain'],
      ]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('links Edit to the editor, and Try to the playground at the version shown', async () => {
    // Both screens exist; Detail shows each link only when its screen does.
    expect(findScreen('prompt-edit') && findScreen('playground')).toBeTruthy();
    const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
    expect((await screen.findByRole('link', { name: 'Edit' })).getAttribute('href')).toBe('#/prompt-edit/support%2Freply-system');
    expect((await screen.findByRole('link', { name: 'Try' })).getAttribute('href')).toBe('#/playground?prompt=support%2Freply-system&version=3');
    // Edit is the page's one filled button, last and with no icon; Try is outline.
    const [edit, tryIt] = [screen.getByRole('link', { name: 'Edit' }), screen.getByRole('link', { name: 'Try' })];
    expect([edit.classList.contains('pri'), edit.querySelector('svg'), tryIt.classList.contains('pri')]).toEqual([true, null, false]);
    expect(tryIt.compareDocumentPosition(edit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(document.querySelectorAll('.hdr .btn.pri')).toHaveLength(1);
    expect(document.querySelectorAll('.pr .btn.pri')).toHaveLength(1);
    await waitFor(() => expect(versionLink(1)).toBeTruthy());
    await user.click(versionLink(1));
    await waitFor(() => expect(screen.getByRole('link', { name: 'Try' }).getAttribute('href')).toBe('#/playground?prompt=support%2Freply-system&version=1'));
  });

  it('says when the prompt does not exist', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Fnope' });
    expect(await screen.findByText('prompt support/nope does not exist')).toBeTruthy();
  });

  it('removes a label with an empty note, sent as no header', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts/onboarding%2Fwelcome?tab=labels' });
    await user.click(await screen.findByRole('button', { name: 'Remove staging' }));
    expect(screen.getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Remove staging' })).toBeNull());
    const del = calls.find((c) => c.method === 'DELETE')!;
    expect(del.path).toBe('/admin/v1/prompts/onboarding%2Fwelcome/labels/staging');
    expect(del.headers).not.toHaveProperty('X-Bobr-Reason');
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Removed the label staging from onboarding/welcome.')).toBeTruthy();
    // It was the prompt's only label: the card says so, with the way to put one on.
    const box = (await screen.findByText('No labels yet')).closest('.empty') as HTMLElement;
    expect(within(box).getByRole('button', { name: 'Move a label' })).toBeTruthy();
  });

  it('sends a note that is given, and shows the server\'s refusal to remove a label a binding uses', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: `${REPLY}?tab=labels` });
    await user.click(await screen.findByRole('button', { name: 'Remove production' }));
    await user.type(screen.getByLabelText('Note (optional)'), 'Clean up');
    await user.click(screen.getByRole('button', { name: 'Remove' }));
    expect(await screen.findByText('operation support.reply binds support/reply-system@production')).toBeTruthy();
    expect(calls.find((c) => c.method === 'DELETE')!.headers['X-Bobr-Reason']).toBe('Clean up');
    // A refusal keeps the panel open and says no toast.
    expect(screen.getByRole('complementary', { name: 'Remove production from support/reply-system' })).toBeTruthy();
    expect(screen.queryByText(/^Removed the label /)).toBeNull();
  });

  describe('a prompt with no label', () => {
    // Every prompt of the fixtures may have a label, so the list route answers one without.
    const bare: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompts',
      reply: () => ({ body: { prompts: [{ name: 'support/tone', type: 'text', newest_version: 1, labels: {}, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com', bindings: [] }] } }),
    };
    const signedInAs = (role: 'read' | 'change'): FixtureRoute => ({
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
    });

    it('says so on the Labels tab, with one button that opens the Move panel', async () => {
      const { user } = renderWithApp({ routes: [bare, ...promptFixtures()], hash: '#/prompts/support%2Ftone?tab=labels' });
      const box = (await screen.findByText('No labels yet')).closest('.empty') as HTMLElement;
      expect([box.classList.contains('sm'), box.querySelector('.empty-i') !== null]).toEqual([true, true]);
      expect(box.textContent).toContain('Calls that ask for this prompt by label find no version.');
      expect(screen.getAllByRole('button', { name: 'Move a label' })).toHaveLength(1);
      // The header holds the version and the type, and no label.
      expect(document.querySelector('.hdr .pr-hstate')!.textContent).toBe('v1text');
      await user.click(within(box).getByRole('button', { name: 'Move a label' }));
      expect(screen.getByRole('complementary', { name: /^Move a label of / })).toBeTruthy();
    });

    it('offers a reader no button there', async () => {
      renderWithApp({ routes: [signedInAs('read'), bare, ...promptFixtures()], hash: '#/prompts/support%2Ftone?tab=labels' });
      const box = (await screen.findByText('No labels yet')).closest('.empty') as HTMLElement;
      expect(box.textContent).toContain('Calls that ask for this prompt by label find no version.');
      expect(screen.queryByRole('button', { name: 'Move a label' })).toBeNull();
    });
  });
});
