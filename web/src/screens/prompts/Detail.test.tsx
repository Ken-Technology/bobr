// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import { EditorView } from '@codemirror/view';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { findScreen } from '../../shell/screens';
import { fixtures as registry } from '../registry/fixtures';
import { perCall } from './Detail';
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

// cellsOf are a table row's cells as a person reads them on a wide screen: without the header a phone row
// writes before a value (.dtbl-lbl), which a wide screen hides.
function cellsOf(row: Element): string[] {
  return [...row.querySelectorAll('th,td')].map((c) => {
    const copy = c.cloneNode(true) as Element;
    copy.querySelectorAll('.dtbl-lbl').forEach((l) => l.remove());
    return copy.textContent ?? '';
  });
}

// What a screen reader hears before the header's version chip.
const SHOWN = 'The version shown: ';
// versionChip is the chip of the version shown, after the header's title, and facts the header's line of facts as text.
const versionChip = () => document.querySelector('.hdr .hdr-bar > .chip');
const facts = () => document.querySelector('.hdr-facts')?.textContent;

const versionLink = (n: number) => document.querySelector<HTMLAnchorElement>(`a.pr-ver[href$="version=${n}"]`)!;

describe('prompt detail', () => {
  it('lists the versions, newest first, with reasons and authors, and shows the newest', async () => {
    renderWithApp({ routes: promptFixtures(), hash: REPLY });
    const list = await screen.findByRole('region', { name: 'Versions' });
    await waitFor(() => expect(list.querySelectorAll('.pr-ver')).toHaveLength(3));
    const entries = [...list.querySelectorAll('.pr-ver')].map((e) => e.textContent);
    expect(entries[0]).toBe("v35\u00a0h\u00a0agoName the customer's planana@example.com");
    expect(entries[1]).toContain('staging v2');
    expect(entries[1]).toContain('Say reply, not answer');
    expect(entries[1]).toContain('bo@example.com for TICKET-12');
    expect(entries[2]).toContain('production v1');
    expect(entries[2]).toContain('First version');
    expect(versionLink(3).getAttribute('aria-current')).toBe('true');
    expect(await editorText('Template')).toBe('You reply for {{product}}. The customer is {{customer_name}} on the {{plan}} plan.');
    // The line under the version says whose calls it counts: the prompt has calls, this version has none.
    expect(document.querySelector('.pr-vstats')!.textContent).toBe('v3 had no calls in the last 7 days.');
    // The header: the name alone in the title and the version shown after it, then the type, the labels and what uses it.
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('support/reply-system');
    await waitFor(() => expect(facts()).toBe('Type Textproduction v1staging v2Used by support.replysupport.draftagents.plan'));
    // The type is a fact: the tinted chip, what it is in grey before its value, as a fact of an operation's page is.
    // Only a chip that links to a record is ringed.
    const type = document.querySelector('.hdr-facts > .chip')!;
    expect([type.className, type.querySelector('.faint')!.textContent]).toEqual(['chip', 'Type']);
    expect([...document.querySelectorAll('.hdr-facts .chip.ol')].map((c) => c.tagName)).toEqual(['A', 'A', 'A']);
    // The version shown is a chip in the code font. What it is, is said to a screen reader in words, not in a tooltip.
    const chip = versionChip()!;
    expect([chip.textContent, chip.classList.contains('chip'), chip.classList.contains('ol'), chip.classList.contains('mono'), chip.getAttribute('title')]).toEqual([`${SHOWN}v3`, true, true, true, null]);
    expect(chip.querySelector('.sr')!.textContent).toBe(SHOWN);
    // The labels are names, not states: none is green.
    expect(document.querySelectorAll('.hdr .pill.gr')).toHaveLength(0);
  });

  it("writes the name alone in the title and at the end of the breadcrumb line, under the project, the section and the list", async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/billing%2Finvoice-note' });
    const h1 = await screen.findByRole('heading', { level: 1, name: 'billing/invoice-note' });
    expect(h1.querySelector('.mono')).toBeNull();
    const nav = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(nav).getAllByRole('link').map((a) => a.textContent)).toEqual(['demo', 'Operations', 'Prompts']);
    expect(within(nav).getByRole('link', { name: 'Prompts' }).getAttribute('href')).toBe('#/prompts');
    expect(nav.querySelector('.crumb-here')?.getAttribute('data-label')).toBe('billing/invoice-note');
    await waitFor(() => expect(facts()).toMatch(/^Type Text/));
  });

  it('shows a version picked from the list, with its variables, examples and stats', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
    await waitFor(() => expect(versionLink(1)).toBeTruthy());
    await user.click(versionLink(1));
    expect(window.location.hash).toBe(`${REPLY}?version=1`);
    await waitFor(async () => expect(await editorText('Template')).toBe(V1));
    // The header's chip follows the version shown.
    expect(versionChip()!.textContent).toBe(`${SHOWN}v1`);
    const vars = screen.getByRole('table', { name: 'Variables' });
    // The kit's table: a value there is none of is its dash, in every cell.
    expect(vars.classList.contains('dtbl')).toBe(true);
    expect([...vars.querySelectorAll('tbody tr')].map(cellsOf)).toEqual([
      ['product', 'Required', NONE, 'The product the customer uses'], ['customer_name', 'Required', NONE, NONE],
    ]);
    expect(screen.getByText(/^Last 7 days:/).textContent).toBe('Last 7 days: 1,200 calls, 12 errors (1.0%), $0.0020 per call, p50 950\u00a0ms');

    await user.click(versionLink(2));
    await waitFor(async () => expect(await editorText('Template')).toBe(V2));
    expect(within(screen.getByRole('table', { name: 'Examples' })).getByText('product: Kite, customer_name: Lee')).toBeTruthy();
  });

  it("shows a chat prompt one message at a time as the kit's message cards, and a placeholder by name", async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Ftriage' });
    const messages = await screen.findByRole('group', { name: 'Messages' });
    const cards = [...messages.querySelectorAll<HTMLElement>('.msg')];
    expect(cards.map((c) => c.getAttribute('aria-label'))).toEqual(['Message 1, system', 'Message 3, user']);
    expect(cards[0].textContent).toContain('System');
    expect(cards[0].textContent).toContain('Answer with one word.');
    expect(cards[1].textContent).toContain('{{message}}');
    const slot = messages.querySelector('.pr-ph')!;
    // Only a placeholder named messages takes the caller's messages; the page says what this one gets.
    expect(slot.textContent).toBe('PlaceholderhistoryNothing fills this name at the gateway');
    // The slot sits between the two messages, where the prompt holds it.
    expect([...messages.children].map((c) => c.className.split(' ')[0])).toEqual(['msg', 'pr-ph', 'msg']);
  });

  it('shows a deleted version as deleted, with no link to open it', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/onboarding%2Fwelcome' });
    const list = await screen.findByRole('region', { name: 'Versions' });
    await waitFor(() => expect(list.querySelectorAll('.pr-ver')).toHaveLength(3));
    const deleted = within(list).getByText('v2').closest('.pr-ver')!;
    expect(deleted.tagName).toBe('DIV');
    expect(deleted.className).toBe('pr-ver del');
    // Deleted is a state: the kit's mark for what is off, with its word, and not an amber pill.
    const mark = deleted.querySelector('.si-w')!;
    expect([mark.getAttribute('data-tone'), mark.textContent, deleted.querySelector('.pill.am')]).toEqual(['off', 'Deleted', null]);
    expect(deleted.textContent).toContain('Not used yet');
    expect([...list.querySelectorAll('a.pr-ver')].map((a) => a.getAttribute('href'))).toEqual([
      '#/prompts/onboarding%2Fwelcome?version=3', '#/prompts/onboarding%2Fwelcome?version=1',
    ]);
  });

  it('loads older versions with Load more, as the kit names it', async () => {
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
    await user.click(await within(list).findByRole('button', { name: 'Load more' }));
    expect(await within(list).findByText('Reason 1')).toBeTruthy();
    expect(calls.find((c) => c.query.get('before'))!.query.get('before')).toBe('2');
    expect(within(list).queryByRole('button', { name: 'Load more' })).toBeNull();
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
    const row = (label: string) => cellsOf(within(stats).getByText(label).closest('tr')!);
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

  it("names the variables a version adds, and shows the table's dash, never a minus sign, where there is no value", async () => {
    renderWithApp({ routes: promptFixtures(), hash: `${REPLY}?tab=diff` });
    const added = await screen.findByText('Variables added');
    expect(added.nextElementSibling!.textContent).toBe('plan');
    const removed = screen.getByText('Variables removed').nextElementSibling!;
    expect([removed.textContent, removed.className]).toEqual([NONE, 'none']);
    const stats = screen.getByRole('table', { name: 'Stats of both versions' });
    expect(stats.classList.contains('dtbl')).toBe(true);
    const cost = within(stats).getByText('Cost per call').closest('tr')!;
    expect(cellsOf(cost)).toEqual(['Cost per call', '$0.0030', NONE]);
    expect(cost.querySelectorAll('th,td')[2].querySelector('.none')).toBeTruthy();
    expect(perCall(undefined, () => 'x')).toBe(NONE);
  });

  it("picks the versions to compare with the kit's select", async () => {
    renderWithApp({ routes: promptFixtures(), hash: `${REPLY}?tab=diff` });
    const to = await screen.findByLabelText('To');
    expect([to.tagName, to.classList.contains('sel-in'), screen.getByLabelText('From').classList.contains('sel-in')]).toEqual(['SELECT', true, true]);
  });

  it('says there is nothing to compare for a prompt with one version, in a title with no period', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Ftone?tab=diff' });
    const title = await screen.findByText('Nothing to compare yet');
    const empty = title.closest('.empty') as HTMLElement;
    expect(empty.textContent).toContain('This prompt has one version.');
    expect(within(empty).getByRole('link', { name: 'Edit the prompt' }).getAttribute('href')).toBe('#/prompt-edit/support%2Ftone');
  });

  it('lists what uses the prompt, each operation linked', async () => {
    const { user } = renderWithApp({ routes: [...promptFixtures(), ...registry], hash: REPLY });
    await user.click(await screen.findByRole('link', { name: 'Used by' }));
    const card = (await screen.findByRole('heading', { name: 'Used by' })).closest('.card') as HTMLElement;
    const ops = await within(card).findByRole('list', { name: 'Operations' });
    expect(within(ops).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
  });

  it('says what uses the prompt in its header, each a link, and keeps the tab for the whole list', async () => {
    renderWithApp({ routes: promptFixtures(), hash: REPLY });
    const used = await waitFor(() => {
      const el = document.querySelector<HTMLElement>('.hdr-facts .pr-used');
      expect(el).toBeTruthy();
      return el!;
    });
    const tag = within(used).getByRole('link', { name: 'support.reply' });
    expect([tag.getAttribute('href'), tag.classList.contains('chip')]).toEqual(['#/operations/support.reply', true]);
    expect(screen.getByRole('link', { name: 'Used by' }).getAttribute('href')).toBe(`${REPLY}?tab=bindings`);
    cleanup();

    // Nothing uses it: the header says so instead of an empty line.
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/onboarding%2Fwelcome' });
    await waitFor(() => expect(facts()).toContain('Not used yet'));
  });

  it('keeps the tabs, the labels and what uses the prompt in its header on a phone', async () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener() {}, removeEventListener() {} })));
    try {
      const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
      const header = (await screen.findByRole('heading', { level: 1, name: 'support/reply-system' })).closest('header')!;
      // The header is the one every record's page has: no second row of tabs under it, and one way back.
      expect([...header.querySelectorAll('.tabs a')].map((a) => a.textContent)).toEqual(['Versions', 'Diff', 'Labels', 'Used by']);
      const back = within(header).getAllByRole('link', { name: 'Prompts' });
      expect(back.map((a) => a.getAttribute('href'))).toEqual(['#/prompts']);
      await waitFor(() => expect(facts()).toBe('Type Textproduction v1staging v2Used by support.replysupport.draftagents.plan'));
      await user.click(within(header).getByRole('link', { name: 'Used by' }));
      expect(window.location.hash).toBe(`${REPLY}?tab=bindings`);
      expect(await screen.findByRole('heading', { name: 'Used by' })).toBeTruthy();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // Four columns squeeze a description to a word a line on a phone. The kit's table lays each row out there as its
  // name with Required or Optional at its end, then the other cells under it, each after its header. The columns
  // are the editor's, in its order, and the word is the editor's (needWord): Required, then Default, then Description.
  it("lists a version's variables in the kit's table, which a phone reads as a name and its lines", async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/billing%2Finvoice-note' });
    const vars = await screen.findByRole('table', { name: 'Variables' });
    expect(vars.classList.contains('dtbl')).toBe(true);
    expect(within(vars).getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Variable', 'Required', 'Default', 'Description']);
    const rows = [...vars.querySelectorAll('tbody tr')];
    expect(rows.map(cellsOf)).toEqual([
      ['invoice_id', 'Required', NONE, 'The invoice number'],
      ['tone', 'Optional', 'plain', NONE],
    ]);
    // The word is the row's end cell on a phone with no header before it; Default and Description carry theirs there.
    const cells = [...rows[1].querySelectorAll('td')];
    expect(cells[0].classList.contains('dtbl-aside')).toBe(true);
    expect(cells.map((c) => [c.querySelector('.dtbl-lbl')!.textContent, c.classList.contains('dtbl-named')])).toEqual([['Required', false], ['Default', true], ['Description', true]]);
    expect(screen.queryByRole('list', { name: 'Variables' })).toBeNull();
    // One error is one error: the line counts in the singular too.
    await waitFor(() => expect(screen.getByText(/^Last 7 days:/).textContent).toBe('Last 7 days: 42 calls, 1 error (2.4%), $0.0012 per call, p50 800\u00a0ms'));
  });

  it('links Edit to the editor, and Try to the playground at the version shown', async () => {
    // Both screens exist; Detail shows each link only when its screen does.
    expect(findScreen('prompt-edit') && findScreen('playground')).toBeTruthy();
    const { user } = renderWithApp({ routes: promptFixtures(), hash: REPLY });
    expect((await screen.findByRole('link', { name: 'Edit' })).getAttribute('href')).toBe('#/prompt-edit/support%2Freply-system');
    expect((await screen.findByRole('link', { name: 'Try in the playground' })).getAttribute('href')).toBe('#/playground?prompt=support%2Freply-system&version=3');
    // Edit is the page's one filled button, last and with no icon; Try is outline.
    const [edit, tryIt] = [screen.getByRole('link', { name: 'Edit' }), screen.getByRole('link', { name: 'Try in the playground' })];
    expect([edit.classList.contains('pri'), edit.querySelector('svg'), tryIt.classList.contains('pri')]).toEqual([true, null, false]);
    expect(tryIt.compareDocumentPosition(edit) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(document.querySelectorAll('.hdr .btn.pri')).toHaveLength(1);
    expect(document.querySelectorAll('.pr .btn.pri')).toHaveLength(1);
    await waitFor(() => expect(versionLink(1)).toBeTruthy());
    await user.click(versionLink(1));
    await waitFor(() => expect(screen.getByRole('link', { name: 'Try in the playground' }).getAttribute('href')).toBe('#/playground?prompt=support%2Freply-system&version=1'));
  });

  it('says when the prompt does not exist, as a missing run does: the empty state with the way back, no tabs and no Edit', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Fnope' });
    const box = (await screen.findByText('No prompt named support/nope')).closest('.empty') as HTMLElement;
    expect(within(box).getByRole('link', { name: 'All prompts' }).getAttribute('href')).toBe('#/prompts');
    // A person who may write prompts can start it from here.
    expect(within(box).getByRole('link', { name: 'Start it as a new prompt' }).getAttribute('href')).toBe('#/prompt-edit/support%2Fnope');
    expect(screen.queryByRole('link', { name: 'Edit' })).toBeNull();
    expect(document.querySelector('.hdr .tabs')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('offers a reader no way to start a prompt that does not exist', async () => {
    const reader: FixtureRoute = { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }) };
    renderWithApp({ routes: [reader, ...promptFixtures()], hash: '#/prompts/support%2Fnope' });
    const box = (await screen.findByText('No prompt named support/nope')).closest('.empty') as HTMLElement;
    expect(within(box).queryByRole('link', { name: 'Start it as a new prompt' })).toBeNull();
  });

  it('removes a label with an empty note, sent as no header', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts/onboarding%2Fwelcome?tab=labels' });
    await user.click(await screen.findByRole('button', { name: 'Remove staging' }));
    expect(screen.getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    // The kit's confirm dialog: named by its question, Cancel then the one button that removes.
    const dialog = screen.getByRole('dialog', { name: 'Remove staging from onboarding/welcome?' });
    expect([...dialog.querySelectorAll('.dlg-f button')].map((b) => b.textContent)).toEqual(['Cancel', 'Remove label']);
    expect(dialog.textContent).toContain('Calls that ask for onboarding/welcome@staging will find no version.');
    await user.click(within(dialog).getByRole('button', { name: 'Remove label' }));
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
    await user.click(screen.getByRole('button', { name: 'Remove label' }));
    expect(await screen.findByText('operation support.reply binds support/reply-system@production')).toBeTruthy();
    expect(calls.find((c) => c.method === 'DELETE')!.headers['X-Bobr-Reason']).toBe('Clean up');
    // A refusal keeps the panel open and says no toast.
    expect(screen.getByRole('dialog', { name: 'Remove production from support/reply-system?' })).toBeTruthy();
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
      expect(versionChip()!.textContent).toBe(`${SHOWN}v1`);
      await user.click(within(box).getByRole('button', { name: 'Move a label' }));
      expect(screen.getByRole('dialog', { name: /^Move a label of / })).toBeTruthy();
    });

    it('offers a reader no button there', async () => {
      renderWithApp({ routes: [signedInAs('read'), bare, ...promptFixtures()], hash: '#/prompts/support%2Ftone?tab=labels' });
      const box = (await screen.findByText('No labels yet')).closest('.empty') as HTMLElement;
      expect(box.textContent).toContain('Calls that ask for this prompt by label find no version.');
      expect(screen.queryByRole('button', { name: 'Move a label' })).toBeNull();
    });
  });
});
