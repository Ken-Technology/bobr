// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { api } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { NONE } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { promptFixtures } from '../prompts/fixtures';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// A DataTable row's first cell is its title (a th); every other cell holds its phone label and then its value.
const cellsOf = (name: string) => {
  const row = screen.getByText(name, { selector: 'th a' }).closest('tr') as HTMLElement;
  return [...row.children].map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
};
const namesShown = () => [...document.querySelectorAll('tbody tr')].map((r) => r.children[0].textContent);
// counted is the list's count, at the foot of the box it scrolls in.
const counted = () => document.querySelector('.lbody-foot [role="status"]')!.textContent;

// answering is the variables route answering body, whatever the query.
const answering = (body: unknown): FixtureRoute[] => [{ method: 'GET', path: '/admin/v1/prompt-variables', reply: () => ({ body }) }];

// stubDownload catches what downloadText saves: the names clicked and the blobs made.
function stubDownload(): { names: string[]; blobs: Blob[] } {
  const blobs: Blob[] = [];
  Object.assign(URL, { createObjectURL: vi.fn((b: Blob) => (blobs.push(b), 'blob:x')), revokeObjectURL: vi.fn() });
  const names: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download);
  });
  return { names, blobs };
}

describe('Prompts > Variables', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    vi.restoreAllMocks();
  });

  it('keeps a row one line: beside an open peek Used by names one prompt and counts the rest', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables/product?label=latest' });
    const product = (await screen.findByText('product', { selector: 'th a' })).closest('tr') as HTMLElement;
    const used = product.querySelector('.pr-used') as HTMLElement;
    expect([...used.children].map((c) => c.textContent)).toEqual(['onboarding/welcome v3', '+1']);
    // The count says what it leaves out and opens the variable's peek, which lists every prompt, on the filter shown.
    const more = within(used).getByRole('link', { name: '1 more: support/reply-system v3. Open product' });
    expect(more.getAttribute('href')).toBe('#/prompt-variables/product?label=latest');
    expect(more.getAttribute('title')).toBe('support/reply-system v3');
    // A variable one prompt uses has no count.
    const tone = screen.getByText('tone', { selector: 'th a' }).closest('tr') as HTMLElement;
    expect([...tone.querySelector('.pr-used')!.children].map((c) => c.textContent)).toEqual(['billing/invoice-note v1']);
  });

  it('lists every variable with the prompts that use it', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'name', 'plan', 'product', 'tone']);
    // The columns are the prompt's page's and the editor's, in their order: the name, Required, Default, then what
    // only this list has.
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Variable', 'Required', 'Default', 'Used by', 'Description']);
    expect(cellsOf('tone')).toEqual(['tone', 'Optional', 'plain', 'billing/invoice-note v1', NONE]);
    expect(cellsOf('product')).toEqual(['product', 'Required', NONE, 'onboarding/welcome v3support/reply-system v3', 'The product the customer uses']);
    const product = screen.getByText('product', { selector: 'th a' }).closest('tr') as HTMLElement;
    const link = within(product).getByRole('link', { name: 'onboarding/welcome v3' });
    expect(link.getAttribute('href')).toBe('#/prompts/onboarding%2Fwelcome?version=3');
    // The prompt's tag, as every page draws one: the name in the text face, the version in the code font.
    expect([link.className, link.querySelector('.mono')!.textContent]).toEqual(['chip ol', 'v3']);
    expect(counted()).toBe('7 variables across 4 prompts');
    const sub = within(screen.getByRole('toolbar', { name: 'Variables' })).getByRole('group', { name: 'Prompts' });
    expect(within(sub).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([['All prompts', 'false'], ['Variables', 'true']]);
    expect(screen.queryByRole('navigation', { name: 'Prompts' })).toBeNull();
    expect(document.querySelector('.tabs.subnav')).toBeNull();
    // The page lights Operations > Prompts.
    const tabs = screen.getByRole('navigation', { name: 'Operations' });
    // The tab's name is its label, then how many prompts there are once that is read ("Prompts 4").
    expect(within(tabs).getByRole('link', { name: /^Prompts( \d+)?$/ }).getAttribute('aria-current')).toBe('page');
  });

  it("reads a label's versions", async () => {
    const { calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=production' });
    await screen.findByText('invoice_id');
    expect(calls.some((c) => c.path === '/admin/v1/prompt-variables' && c.query.get('label') === 'production')).toBe(true);
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'product', 'tone']);
    expect(cellsOf('product')[3]).toBe('support/reply-system v1');
    expect(counted()).toBe('5 variables across 3 prompts');
  });

  it('sends the tag to the route, and the search narrows the rows on the page', async () => {
    const { calls, user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?tag=support' });
    await screen.findByText('customer_name');
    expect(calls.some((c) => c.path === '/admin/v1/prompt-variables' && c.query.get('tag') === 'support')).toBe(true);
    expect(namesShown()).toEqual(['customer_name', 'message', 'plan', 'product']);
    // Free text matches a description, case aside: "The plan the customer pays for".
    const box = screen.getByRole('textbox', { name: 'Search variables' });
    await user.clear(box);
    await user.type(box, 'tag:support PAYS{Enter}');
    await waitFor(() => expect(namesShown()).toEqual(['plan']));
    expect(location.hash).toBe('#/prompt-variables?tag=support&q=PAYS');
    expect(calls.filter((c) => c.path === '/admin/v1/prompt-variables').every((c) => !c.query.has('q'))).toBe(true);
    expect(counted()).toBe('1 of 4 variables across 1 prompt');
  });

  it('keeps a row by the name of a prompt that uses it', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=triage' });
    await screen.findByText('message');
    expect(namesShown()).toEqual(['message']);
  });

  it('says required in some, and a default that differs', async () => {
    const routes = answering({
      variables: [{ name: 'tone', prompts: [
        { prompt: 'billing/invoice-note', version: 1, required: false, default: 'plain' },
        { prompt: 'billing/letter', version: 2, required: false, default: 'formal' },
        { prompt: 'support/reply', version: 4, required: true },
      ] }],
      errors: [{ prompt: 'support/broken', version: 2, message: 'prompt support/none does not exist' }],
    });
    renderWithApp({ routes, hash: '#/prompt-variables' });
    await screen.findByText('tone', { selector: 'th a' });
    expect(cellsOf('tone').slice(1, 3)).toEqual(['Optional in 2 of 3', 'Differs']);
    // Which default each prompt gives is in the variable's peek, not in a tooltip.
    expect(screen.getByText('Differs').closest('td')!.querySelector('[title]')).toBeNull();
    expect(screen.getByText('bobr cannot read the variables of 1 prompt, so calls to it are refused:')).toBeTruthy();
    const broken = screen.getByRole('link', { name: 'support/broken v2' });
    expect(broken.getAttribute('href')).toBe('#/prompts/support%2Fbroken?version=2');
    expect(broken.closest('li')!.textContent).toBe('support/broken v2: prompt support/none does not exist');
  });

  describe('a row opens beside the list: a variable is read, not worked on', () => {
    const differing = answering({
      variables: [
        { name: 'plan', prompts: [{ prompt: 'support/reply', version: 4, required: true, description: 'The plan the customer pays for' }] },
        { name: 'tone', prompts: [
          { prompt: 'billing/invoice-note', version: 1, required: false, default: 'plain' },
          { prompt: 'billing/letter', version: 2, required: false, default: 'formal', description: 'How formal the letter reads' },
          { prompt: 'support/reply', version: 4, required: true },
        ] },
      ],
      errors: [],
    });
    const peek = () => document.querySelector('.panel.peek') as HTMLElement;
    const uses = () => [...peek().querySelectorAll('.pv-uses > li')].map((li) => [
      li.querySelector('a')!.textContent, ...[...li.querySelectorAll('dd')].map((d) => d.textContent),
    ]);

    it('opens the peek on a press, at its own address, and spells out what each prompt says of the variable', async () => {
      const { user } = renderWithApp({ routes: differing, hash: '#/prompt-variables' });
      const name = await screen.findByRole('link', { name: 'tone' });
      expect(name.getAttribute('href')).toBe('#/prompt-variables/tone');
      await user.click(name);
      expect(window.location.hash).toBe('#/prompt-variables/tone');
      await waitFor(() => expect(peek()).toBeTruthy());
      expect(peek().closest('.peek-layout')!.hasAttribute('data-peek')).toBe(true);
      expect(document.getElementById(peek().getAttribute('aria-labelledby')!)!.textContent).toBe('tone');
      await waitFor(() => expect(peek().textContent).toContain('3 prompts, optional in 2 of 3'));
      // The default that differs, prompt by prompt, each a link to the version read.
      expect(uses()).toEqual([
        ['billing/invoice-note v1', 'No, optional', 'plain', NONE],
        ['billing/letter v2', 'No, optional', 'formal', 'How formal the letter reads'],
        ['support/reply v4', 'Yes', NONE, NONE],
      ]);
      expect(within(peek()).getByRole('link', { name: 'billing/letter v2' }).getAttribute('href')).toBe('#/prompts/billing%2Fletter?version=2');
      // The row shown is marked in the list.
      expect(screen.getByText('tone', { selector: 'th a' }).closest('tr')!.getAttribute('aria-current')).toBe('true');
    });

    it('walks the rows with J and K, in the order the table draws them, and closes back to the list', async () => {
      const { user } = renderWithApp({ routes: differing, hash: '#/prompt-variables/plan' });
      await waitFor(() => expect(peek()).toBeTruthy());
      await waitFor(() => expect(peek().textContent).toContain('1 of 2'));
      expect(peek().textContent).toContain('1 prompt, required');
      expect((within(peek()).getByRole('button', { name: /Previous/ }) as HTMLButtonElement).disabled).toBe(true);
      await user.keyboard('j');
      await waitFor(() => expect(window.location.hash).toBe('#/prompt-variables/tone'));
      expect(peek().textContent).toContain('2 of 2');
      await user.keyboard('k');
      await waitFor(() => expect(window.location.hash).toBe('#/prompt-variables/plan'));
      await user.click(within(peek()).getByRole('button', { name: 'Close' }));
      expect(window.location.hash).toBe('#/prompt-variables');
      expect(peek()).toBeNull();
    });

    it('keeps the filter beside the peek, and the peek through a change of the filter', async () => {
      const { user, calls } = renderWithApp({ routes: differing, hash: '#/prompt-variables?label=production' });
      await user.click(await screen.findByRole('link', { name: 'plan' }));
      expect(window.location.hash).toBe('#/prompt-variables/plan?label=production');
      await waitFor(() => expect(peek()).toBeTruthy());
      expect(calls.filter((c) => c.path === '/admin/v1/prompt-variables').every((c) => c.query.get('label') === 'production')).toBe(true);
      const search = screen.getByPlaceholderText('Search variables');
      await user.type(search, 'pla{Enter}');
      expect(window.location.hash).toBe('#/prompt-variables/plan?label=production&q=pla');
      expect(peek()).toBeTruthy();
    });

    it('says so for a name the rows shown do not hold', async () => {
      renderWithApp({ routes: differing, hash: '#/prompt-variables/nope' });
      expect(await screen.findByText('No variable named nope here')).toBeTruthy();
      expect(peek().querySelector('.pv-uses')).toBeNull();
    });
  });

  it('lists the prompts it cannot read even when no variable is left, in the plural', async () => {
    const routes = answering({
      variables: [],
      errors: [
        { prompt: 'support/broken', version: 2, message: 'prompt support/none does not exist' },
        { prompt: 'billing/letter', version: 5, message: 'prompt billing/head does not exist' },
      ],
    });
    renderWithApp({ routes, hash: '#/prompt-variables' });
    expect(await screen.findByText('bobr cannot read the variables of 2 prompts, so calls to them are refused:')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'billing/letter v5' }).getAttribute('href')).toBe('#/prompts/billing%2Fletter?version=5');
    expect(screen.queryByText('No prompt uses a variable yet')).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('says no variables match when a label leaves nothing, not that no prompt uses one', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=nope' });
    const box = (await screen.findByText('No variables match')).closest('.empty') as HTMLElement;
    expect(screen.queryByText('No prompt uses a variable yet')).toBeNull();
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/prompt-variables'));
  });

  it("leaves the prompt list's own columns and search as they were", async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    expect([...screen.getByRole('table', { name: 'Prompts' }).querySelectorAll('th[scope="col"]')].map((s) => s.textContent)).toEqual(
      ['Status', 'Name', 'Labels', 'Newest', 'Last change', 'Used by', 'Calls, 24 hours'],
    );
    const box = screen.getByRole('textbox', { name: 'Search prompts' });
    await user.type(box, 'label:production{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/prompts?label=production'));
  });

  it('says when no prompt uses a variable', async () => {
    renderWithApp({ routes: answering({ variables: [], errors: [] }), hash: '#/prompt-variables' });
    const box = (await screen.findByText('No prompt uses a variable yet')).closest('.empty') as HTMLElement;
    expect(box.querySelector('.empty-i')).toBeTruthy();
    const back = within(box).getByRole('link', { name: 'All prompts' });
    expect([back.getAttribute('href'), back.classList.contains('out'), back.classList.contains('pri')]).toEqual(['#/prompts', true, false]);
    // The switch stays over an empty list, and the page has no filled button.
    expect(within(screen.getByRole('toolbar', { name: 'Variables' })).getByRole('button', { name: 'All prompts' })).toBeTruthy();
    expect(document.querySelector('.pv .btn.pri')).toBeNull();
    expect(screen.getByText('{{name}}')).toBeTruthy();
    expect(screen.queryByRole('table')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Download CSV' })).toBeNull();
  });

  it('offers a retry when the variables cannot be read', async () => {
    const down: FixtureRoute = {
      method: 'GET', path: '/admin/v1/prompt-variables',
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }),
    };
    renderWithApp({ routes: [down], hash: '#/prompt-variables' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download CSV' })).toBeNull();
  });

  it('says when a search leaves nothing, with a way back', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=nothing-like-this' });
    const box = (await screen.findByText('No variables match')).closest('.empty') as HTMLElement;
    expect(box.textContent).toContain('Nothing matches these filters.');
    expect(screen.queryByRole('button', { name: 'Download CSV' })).toBeNull();
    await user.click(within(box).getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(location.hash).toBe('#/prompt-variables'));
    expect(await screen.findByText('invoice_id')).toBeTruthy();
  });

  it('sorts by whether the prompts require a variable', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    await user.click(screen.getByRole('button', { name: 'Required' }));
    expect(namesShown().at(0)).toBe('tone');
    await user.click(screen.getByRole('button', { name: 'Required' }));
    expect(namesShown().at(-1)).toBe('tone');
    await user.click(screen.getByRole('button', { name: 'Variable' }));
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'name', 'plan', 'product', 'tone']);
  });

  it('downloads the rows shown as CSV', async () => {
    const { names, blobs } = stubDownload();
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=tone' });
    await screen.findByText('tone', { selector: 'th a' });
    await user.click(screen.getByRole('button', { name: 'Download CSV' }));
    await waitFor(() => expect(names).toEqual(['prompt-variables.csv']));
    expect(blobs[0].type).toBe('text/csv');
    expect(await blobs[0].text()).toBe('variable,prompt,version,required,default,description\r\ntone,billing/invoice-note,1,no,plain,\r\n');
  });

  it("names the file by the label, and writes the rows in the table's order", async () => {
    const { names, blobs } = stubDownload();
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=production' });
    await screen.findByText('invoice_id');
    await user.click(screen.getByRole('button', { name: 'Variable' })); // now descending
    await user.click(screen.getByRole('button', { name: 'Download CSV' }));
    await waitFor(() => expect(names).toEqual(['prompt-variables-production.csv']));
    const lines = (await blobs[0].text()).split('\r\n');
    expect(lines[0]).toBe('variable,prompt,version,required,default,description');
    expect(lines.slice(1, -1).map((l) => l.split(',')[0])).toEqual(['tone', 'product', 'message', 'invoice_id', 'customer_name']);
  });

  it('offers the download only once the answer to the search shown has come', async () => {
    const { names, blobs } = stubDownload();
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const fixtures = promptFixtures();
    const vars = fixtures.find((r) => r.path === '/admin/v1/prompt-variables')!;
    // The answer for a label waits until released; the page meanwhile shows the last answer, the newest versions.
    const slow: FixtureRoute = { ...vars, reply: async (req, m) => (req.query.has('label') && (await held), vars.reply(req, m)) };
    const { user } = renderWithApp({ routes: [slow, ...fixtures], hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    await user.type(screen.getByRole('textbox', { name: 'Search variables' }), 'label:production{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/prompt-variables?label=production'));
    expect(namesShown()).toContain('name'); // still the last answer
    const button = screen.getByRole('button', { name: 'Download CSV' });
    expect(button.hasAttribute('disabled')).toBe(true);
    await user.click(button);
    expect(names).toEqual([]);
    release();
    await waitFor(() => expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'product', 'tone']));
    await user.click(screen.getByRole('button', { name: 'Download CSV' }));
    await waitFor(() => expect(names).toEqual(['prompt-variables-production.csv']));
    expect(await blobs[0].text()).toContain('\r\nproduct,support/reply-system,1,yes,,');
  });

  it('has the Prompts tabs on the prompt list too', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    const sub = within(await screen.findByRole('toolbar', { name: 'Prompts' })).getByRole('group', { name: 'Prompts' });
    expect(within(sub).getAllByRole('button').map((b) => b.textContent)).toEqual(['All prompts', 'Variables']);
    expect(within(sub).getByRole('button', { name: 'All prompts' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('shows a prompt saved in the demo', async () => {
    const routes = promptFixtures();
    const { user } = renderWithApp({ routes, hash: '#/prompts' });
    await screen.findByRole('link', { name: 'support/reply-system' });
    // Save a new prompt through the fixture's own write route, as the editor does.
    await api.send('PUT', '/admin/v1/objects/prompt/support%2Fsurvey', { spec: { type: 'text', text: 'Ask {{customer_name}} about {{topic}}.' }, expected_version: 0 }, { reason: 'Survey' });
    await user.click(within(screen.getByRole('toolbar', { name: 'Prompts' })).getByRole('button', { name: 'Variables' }));
    await screen.findByText('topic');
    expect(cellsOf('topic')[3]).toBe('support/survey v1');
    expect(cellsOf('customer_name')[3]).toBe('support/reply-system v3support/survey v1');
  });

  it('has one toolbar: the switch, the search, the filters, the columns menu and the row height', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=production&q=name' });
    const bar = await screen.findByRole('toolbar', { name: 'Variables' });
    expect(bar.firstElementChild?.firstElementChild).toBe(within(bar).getByRole('group', { name: 'Prompts' }));
    expect((within(bar).getByLabelText('Search variables') as HTMLInputElement).value).toBe('name');
    expect(within(bar).getByRole('button', { name: 'Search help' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Row height: Comfortable' })).toBeTruthy();
    await user.click(within(bar).getByRole('button', { name: 'Columns' }));
    await user.click(within(screen.getByRole('dialog', { name: 'Columns' })).getByRole('checkbox', { name: 'Description' }));
    expect(localStorage.getItem('bobr-cols:prompt-variables')).toContain('description');
    expect(screen.queryByRole('columnheader', { name: 'Description' })).toBeNull();
    await user.click(within(bar).getByRole('button', { name: 'Remove filter: Label is production' }));
    await waitFor(() => expect(location.hash).toBe('#/prompt-variables?q=name'));
  });

  it('asks the route once per filter: the words wait for Enter and never go to it', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    const asked = () => calls.filter((c) => c.path === '/admin/v1/prompt-variables').length;
    const before = asked();
    await user.type(screen.getByLabelText('Search variables'), 'triage');
    expect(location.hash).toBe('#/prompt-variables');
    expect(namesShown()).toContain('invoice_id');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(namesShown()).toEqual(['message']));
    expect(location.hash).toBe('#/prompt-variables?q=triage');
    expect(asked()).toBe(before);
  });

  it('refuses a term the address cannot hold, and says why under the search', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    const box = screen.getByLabelText('Search variables') as HTMLInputElement;
    await user.type(box, '-label:production{Enter}');
    expect(await screen.findByText('Label and Tag each take one value, as in label:production.')).toBeTruthy();
    expect(location.hash).toBe('#/prompt-variables');
    expect(box.value).toBe('-label:production');
    expect(calls.filter((c) => c.path === '/admin/v1/prompt-variables').every((c) => !c.query.has('label'))).toBe(true);
    // Typing again takes the reason away.
    await user.type(box, 'x');
    expect(screen.queryByText('Label and Tag each take one value, as in label:production.')).toBeNull();
  });

  it('adds a filter from the builder, which the route answers', async () => {
    const { user, calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=name' });
    await screen.findByText('customer_name');
    await user.type(screen.getByLabelText('Search variables'), ' tag:support{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/prompt-variables?tag=support&q=name'));
    expect(await screen.findByRole('button', { name: 'Remove filter: Tag is support' })).toBeTruthy();
    expect((screen.getByLabelText('Search variables') as HTMLInputElement).value).toBe('name');
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/prompt-variables' && c.query.get('tag') === 'support')).toBe(true));
  });

  it('draws the table edge to edge in the list body', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    const table = await screen.findByRole('table', { name: 'Variables' });
    expect(table.closest('.card')).toBeNull();
    expect(table.closest('.lbody')).toBeTruthy();
    // A variable's name keeps the code font: it is an identifier a template writes.
    expect(within(table).getAllByRole('rowheader')[0].classList.contains('mono')).toBe(true);
  });

  it('keeps Used by and Description on a phone, puts Required or Optional beside the name there, and leaves out a dash', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    const header = (name: RegExp) => screen.getByRole('columnheader', { name });
    expect(header(/Used by/).classList.contains('hide-phone')).toBe(false);
    expect(header(/Description/).classList.contains('hide-phone')).toBe(false);
    const product = screen.getByText('product', { selector: 'th a' }).closest('tr') as HTMLElement;
    expect(within(product).getByRole('link', { name: 'onboarding/welcome v3' }).closest('td')!.classList.contains('hide-phone')).toBe(false);
    // Every card says the word, so each has one shape: product is required by every prompt that uses it.
    const required = within(product).getByText('Required', { selector: 'td .dtbl-v span' });
    expect([required.className, required.closest('td')!.classList.contains('dtbl-aside')]).toEqual(['', true]);
    const tone = screen.getByText('tone', { selector: 'th a' }).closest('tr') as HTMLElement;
    // Plain text, as a kind is in every list: a pill would read as a state. Optional is the quieter of the two.
    const pill = within(tone).getByText('Optional', { selector: 'td .dtbl-v span' });
    expect(pill.className).toBe('muted');
    expect(pill.closest('td')!.classList.contains('dtbl-aside')).toBe(true);
    expect(within(tone).getByText(NONE, { selector: '.pv-nodesc' })).toBeTruthy();
    const css = await cssOf('variables.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.pv \.dtbl-aside \.dtbl-lbl\{display:none\}/);
    // The rule outweighs the kit's, which draws every labelled line (.dtbl:is(...) .dtbl-row > .dtbl-named:not(.dtbl-nil)).
    expect(phone).toContain('.pv .dtbl .dtbl-row > td.dtbl-named:has(.pv-nodesc):not(.dtbl-nil){display:none}');
    expect(phone).not.toContain('pv-req');
  });
});

describe("Settings > Export's prompt variables card", () => {
  afterEach(() => vi.restoreAllMocks());

  it("says a failed download in the kit's failing note", async () => {
    const { names } = stubDownload();
    const down: FixtureRoute = { method: 'GET', path: '/admin/v1/prompt-variables', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the store is down' } } }) };
    const { user } = renderWithApp({ routes: [down], hash: '#/export' });
    const card = (await screen.findByRole('heading', { name: 'Prompt variables' })).closest('.card') as HTMLElement;
    await user.click(within(card).getByRole('button', { name: 'Download prompt variables' }));
    // The kit's note, as an alert: red, the failing icon and what failed first. No red line of the card's own.
    const failed = await within(card).findByRole('alert');
    expect(failed.textContent).toBe('Could not download the prompt variables: the store is down');
    expect(failed.className).toBe('note fail ex-failed');
    expect(failed.querySelector('b')!.textContent).toBe('Could not download the prompt variables:');
    expect(failed.querySelector('svg')).toBeTruthy();
    expect(card.querySelector('.ex-err')).toBeNull();
    expect(within(card).getByRole('button', { name: 'Download prompt variables' }).hasAttribute('disabled')).toBe(false);
    expect(names).toEqual([]);
  });
});
