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
  const row = screen.getByText(name, { selector: 'th' }).closest('tr') as HTMLElement;
  return [...row.children].map((c) => (c.querySelector('.dtbl-v') ?? c).textContent);
};
const namesShown = () => [...document.querySelectorAll('tbody tr')].map((r) => r.children[0].textContent);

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

  it('lists every variable with the prompts that use it', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'name', 'plan', 'product', 'tone']);
    expect(cellsOf('tone')).toEqual(['tone', 'optional', 'plain', 'billing/invoice-note v1', NONE]);
    expect(cellsOf('product')).toEqual(['product', NONE, NONE, 'onboarding/welcome v3, support/reply-system v3', 'The product the customer uses']);
    const product = screen.getByText('product', { selector: 'th' }).closest('tr') as HTMLElement;
    const link = within(product).getByRole('link', { name: 'onboarding/welcome v3' });
    expect(link.getAttribute('href')).toBe('#/prompts/onboarding%2Fwelcome?version=3');
    expect(link.querySelector('.mono')!.textContent).toBe('onboarding/welcome');
    expect([link.className, link.querySelector('.pv-ver')!.textContent]).toEqual(['ent', 'v3']);
    expect(screen.getByText('7 variables across 4 prompts.')).toBeTruthy();
    const sub = screen.getByRole('navigation', { name: 'Prompts' });
    expect(sub.classList.contains('pr-parts')).toBe(true);
    expect([sub.querySelector('.seg') !== null, sub.querySelector('.tabs') === null]).toEqual([true, true]);
    const on = within(sub).getByRole('link', { name: 'Variables' });
    expect([on.getAttribute('aria-current'), on.className]).toEqual(['page', 'on']);
    expect(within(sub).getByRole('link', { name: 'All prompts' }).getAttribute('href')).toBe('#/prompts');
    expect(document.querySelector('.tabs.subnav')).toBeNull();
    // The page lights Operations > Prompts.
    const tabs = screen.getByRole('navigation', { name: 'Operations' });
    expect(within(tabs).getByRole('link', { name: 'Prompts' }).getAttribute('aria-current')).toBe('page');
  });

  it("reads a label's versions", async () => {
    const { calls } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=production' });
    await screen.findByText('invoice_id');
    expect(calls.some((c) => c.path === '/admin/v1/prompt-variables' && c.query.get('label') === 'production')).toBe(true);
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'product', 'tone']);
    expect(cellsOf('product')[3]).toBe('support/reply-system v1');
    expect(screen.getByText('5 variables across 3 prompts.')).toBeTruthy();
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
    expect(screen.getByText('1 variable across 1 prompt.')).toBeTruthy();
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
    await screen.findByText('tone', { selector: 'th' });
    expect(cellsOf('tone').slice(1, 3)).toEqual(['optional in 2 of 3', 'Differs']);
    expect(screen.getByText('Differs').getAttribute('title')).toBe('plain in billing/invoice-note v1; formal in billing/letter v2');
    expect(screen.getByText('bobr cannot read the variables of 1 prompt, so calls to it are refused:')).toBeTruthy();
    const broken = screen.getByRole('link', { name: 'support/broken v2' });
    expect(broken.getAttribute('href')).toBe('#/prompts/support%2Fbroken?version=2');
    expect(broken.closest('li')!.textContent).toBe('support/broken v2: prompt support/none does not exist');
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
    expect(screen.queryByText('No prompt uses a variable yet.')).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('says no variables match when a label leaves nothing, not that no prompt uses one', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?label=nope' });
    expect(await screen.findByText('No variables match this search.')).toBeTruthy();
    expect(screen.queryByText('No prompt uses a variable yet.')).toBeNull();
    expect(screen.getByRole('link', { name: 'Clear the search' }).getAttribute('href')).toBe('#/prompt-variables');
  });

  it("leaves the prompt list's own columns and search as they were", async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts' });
    await screen.findByRole('link', { name: 'reply-system' });
    expect([...screen.getByRole('table', { name: 'Prompts' }).querySelectorAll('th[scope="col"]')].map((s) => s.textContent)).toEqual(
      ['Name', 'Folder', 'Labels', 'Newest', 'Last change', 'Used by', 'Calls, 7 days'],
    );
    const box = screen.getByRole('textbox', { name: 'Search prompts' });
    await user.type(box, 'label:production{Enter}');
    await waitFor(() => expect(location.hash).toBe('#/prompts?label=production'));
  });

  it('says when no prompt uses a variable', async () => {
    renderWithApp({ routes: answering({ variables: [], errors: [] }), hash: '#/prompt-variables' });
    expect(await screen.findByText('No prompt uses a variable yet.')).toBeTruthy();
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
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=nothing-like-this' });
    expect(await screen.findByText('No variables match this search.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Clear the search' }).getAttribute('href')).toBe('#/prompt-variables');
    expect(screen.queryByRole('button', { name: 'Download CSV' })).toBeNull();
  });

  it('sorts by whether the prompts require a variable', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    await user.click(screen.getByRole('button', { name: 'Optional' }));
    expect(namesShown().at(0)).toBe('tone');
    await user.click(screen.getByRole('button', { name: 'Optional' }));
    expect(namesShown().at(-1)).toBe('tone');
    await user.click(screen.getByRole('button', { name: 'Variable' }));
    expect(namesShown()).toEqual(['customer_name', 'invoice_id', 'message', 'name', 'plan', 'product', 'tone']);
  });

  it('downloads the rows shown as CSV', async () => {
    const { names, blobs } = stubDownload();
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables?q=tone' });
    await screen.findByText('tone', { selector: 'th' });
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
    const sub = await screen.findByRole('navigation', { name: 'Prompts' });
    expect(within(sub).getAllByRole('link').map((a) => a.textContent)).toEqual(['All prompts', 'Variables']);
    expect(within(sub).getByRole('link', { name: 'All prompts' }).getAttribute('aria-current')).toBe('page');
    expect(within(sub).getByRole('link', { name: 'Variables' }).getAttribute('href')).toBe('#/prompt-variables');
  });

  it('shows a prompt saved in the demo', async () => {
    const routes = promptFixtures();
    const { user } = renderWithApp({ routes, hash: '#/prompts' });
    await screen.findByRole('link', { name: 'reply-system' });
    // Save a new prompt through the fixture's own write route, as the editor does.
    await api.send('PUT', '/admin/v1/objects/prompt/support%2Fsurvey', { spec: { type: 'text', text: 'Ask {{customer_name}} about {{topic}}.' }, expected_version: 0 }, { reason: 'Survey' });
    await user.click(within(await screen.findByRole('navigation', { name: 'Prompts' })).getByRole('link', { name: 'Variables' }));
    await screen.findByText('topic');
    expect(cellsOf('topic')[3]).toBe('support/survey v1');
    expect(cellsOf('customer_name')[3]).toBe('support/reply-system v3, support/survey v1');
  });

  it('keeps Used by and Description on a phone, puts the Optional pill beside the name there, and leaves out a dash', async () => {
    renderWithApp({ routes: promptFixtures(), hash: '#/prompt-variables' });
    await screen.findByText('invoice_id');
    const header = (name: RegExp) => screen.getByRole('columnheader', { name });
    expect(header(/Used by/).classList.contains('hide-phone')).toBe(false);
    expect(header(/Description/).classList.contains('hide-phone')).toBe(false);
    const product = screen.getByText('product', { selector: 'th' }).closest('tr') as HTMLElement;
    expect(within(product).getByRole('link', { name: 'onboarding/welcome v3' }).closest('td')!.classList.contains('hide-phone')).toBe(false);
    // product is required by every prompt that uses it: a faint dash, left out of a phone card.
    expect(product.querySelector('.pv-req')!.closest('td')!.classList.contains('dtbl-aside')).toBe(true);
    expect(within(product).queryByText('required')).toBeNull();
    const tone = screen.getByText('tone', { selector: 'th' }).closest('tr') as HTMLElement;
    const pill = within(tone).getByText('optional');
    expect(pill.className).toBe('pill nt');
    expect(pill.closest('td')!.classList.contains('dtbl-aside')).toBe(true);
    expect(within(tone).getByText(NONE, { selector: '.pv-nodesc' })).toBeTruthy();
    const css = await cssOf('variables.css');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.pv \.dtbl-aside \.dtbl-lbl\{display:none\}/);
    expect(phone).toMatch(/\.pv \.dtbl-row > td:has\(\.pv-nodesc\)\{display:none\}/);
    expect(phone).toMatch(/\.pv \.dtbl-row > td:has\(\.pv-req\)\{display:none\}/);
  });
});
