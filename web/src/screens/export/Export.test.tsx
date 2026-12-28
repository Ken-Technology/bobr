// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureReply, FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { promptFixtures } from '../prompts/fixtures';

const DOCS = [
  { kind: 'settings', name: 'project', spec: {} },
  { kind: 'vendor', name: 'fake-a', spec: { base_url: 'https://fake-a.example.com/v1' } },
  { kind: 'operation', name: 'support.classify', spec: { model: 'small-1' } },
  { kind: 'operation', name: 'support.reply', spec: { model: 'large-1' } },
];
const YAML = 'kind: settings\nname: project\nspec: {}\n';
const DOWN = { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } };

// exportRoute answers the export as JSON or YAML by Accept, as the server does. fail fails both; yaml, when
// set, answers the YAML read in its place.
function exportRoute(docs: unknown[] = DOCS, fail = false, yaml?: () => Promise<FixtureReply>): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/export',
    reply: (req) => {
      if (fail) return DOWN;
      if ((req.headers['Accept'] ?? '').includes('application/json')) return { body: docs };
      return yaml ? yaml() : { text: YAML };
    },
  };
}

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

describe('Settings > Export', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    vi.restoreAllMocks();
  });

  it('counts what the registry holds and is the Settings tab before History', async () => {
    renderWithApp({ routes: [exportRoute()], hash: '#/export' });
    // A grid of labelled numbers across the card: a kind in words over how many the registry holds, each pair a
    // cell of its own. No table of the page's own.
    const kinds = (await screen.findByText('Operations')).closest('dl') as HTMLElement;
    expect(kinds.className).toBe('ex-kinds');
    expect(kinds.getAttribute('aria-label')).toBe('What the file holds');
    const rows = [...kinds.querySelectorAll('dt')].map((dt) => [dt.textContent, dt.nextElementSibling!.textContent]);
    expect(rows).toEqual([['Project settings', '1'], ['Vendors', '1'], ['Operations', '2']]);
    expect([...kinds.children].map((c) => [c.tagName, c.className, c.children.length])).toEqual([['DIV', 'ex-kind', 2], ['DIV', 'ex-kind', 2], ['DIV', 'ex-kind', 2]]);
    expect(document.querySelector('.ex table')).toBeNull();
    expect(screen.getByText(/Every object of this project as one YAML file/)).toBeTruthy();
    expect(screen.getByText('API keys and secret values are never in it, and neither are calls, traces, datasets or eval results.')).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('heading', { level: 1, name: 'Export' })).toBeTruthy();
    const project = within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('group', { name: 'Project' });
    expect(within(project).getAllByRole('link').map((a) => a.textContent).slice(-2)).toEqual(['Export', 'History']);
    expect(within(project).getByRole('link', { name: 'Export' }).getAttribute('aria-current')).toBe('page');
    // Download registry is the page's one filled button, in the header.
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => [b.textContent, header.contains(b)])).toEqual([['Download registry', true]]);
  });

  it('downloads the YAML file', async () => {
    const { names, blobs } = stubDownload();
    const { user, calls } = renderWithApp({ routes: [exportRoute()], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download registry' }));
    await waitFor(() => expect(names).toEqual(['demo-registry.yaml']));
    expect(blobs[0].type).toBe('application/yaml');
    expect(await blobs[0].text()).toBe(YAML);
    const yamlRead = calls.find((c) => c.path === '/admin/v1/export' && c.headers['Accept'] === 'application/yaml');
    expect(yamlRead).toBeTruthy();
  });

  it('holds the button while it reads, and says when the read fails', async () => {
    const { names } = stubDownload();
    let answer: (out: FixtureReply) => void = () => {};
    const held = () => new Promise<FixtureReply>((resolve) => (answer = resolve));
    const { user } = renderWithApp({ routes: [exportRoute(DOCS, false, held)], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download registry' }));
    const busy = await screen.findByRole('button', { name: 'Downloading...' });
    expect(busy.hasAttribute('disabled')).toBe(true);
    answer(DOWN);
    // The kit's note, as an alert: no red line of the page's own.
    const failed = await screen.findByRole('alert');
    expect(failed.textContent).toBe('Could not download the registry: the store is down');
    // The failing note: red, the failing icon, and its word first.
    expect(failed.className).toBe('note fail ex-failed');
    expect(failed.querySelector('b')!.textContent).toBe('Could not download the registry:');
    expect(failed.querySelector('svg')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Download registry' }).hasAttribute('disabled')).toBe(false);
    expect(names).toEqual([]);
  });

  it('says when a project has nothing to export', async () => {
    renderWithApp({ routes: [exportRoute([])], hash: '#/export' });
    const none = (await screen.findByText('No objects yet')).closest('.empty') as HTMLElement;
    expect(screen.queryByRole('button', { name: 'Download registry' })).toBeNull();
    // The empty page says what to do: an icon, a title with no period, one sentence and one action, the page's
    // filled button.
    expect(none.querySelector('.empty-i svg')).toBeTruthy();
    expect(none.textContent).toContain('The file holds every vendor, model, operation and budget once the project has one.');
    expect(within(none).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([['Open Operations', '#/operations', 'btn pri']]);
    expect(document.querySelectorAll('.view .btn.pri')).toHaveLength(1);
  });

  it('downloads every prompt variable as CSV from its own card', async () => {
    const { names, blobs } = stubDownload();
    const { user, calls } = renderWithApp({ routes: [exportRoute(), ...promptFixtures()], hash: '#/export' });
    const card = (await screen.findByRole('heading', { name: 'Prompt variables' })).closest('.card') as HTMLElement;
    expect(within(card).getByText('Every template variable across prompts, one line per variable and prompt, as CSV.')).toBeTruthy();
    await user.click(within(card).getByRole('button', { name: 'Download prompt variables' }));
    await waitFor(() => expect(names).toEqual(['prompt-variables.csv']));
    expect(blobs[0].type).toBe('text/csv');
    const lines = (await blobs[0].text()).split('\r\n');
    expect(lines.pop()).toBe('');
    expect(lines).toHaveLength(9); // the header, then 7 variables with product on 2 prompts
    expect(lines[0]).toBe('variable,prompt,version,required,default,description');
    expect(lines[1]).toBe('customer_name,support/reply-system,3,yes,,');
    const read = calls.find((c) => c.path === '/admin/v1/prompt-variables')!;
    expect([...read.query.keys()]).toEqual([]);
  });

  it('reads the prompt variables only when asked, and still downloads the registry', async () => {
    const { names } = stubDownload();
    const { user, calls } = renderWithApp({ routes: [exportRoute(), ...promptFixtures()], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download registry' }));
    await waitFor(() => expect(names).toEqual(['demo-registry.yaml']));
    expect(calls.some((c) => c.path === '/admin/v1/prompt-variables')).toBe(false);
  });

  it('says when the prompt variables cannot be read', async () => {
    const { names } = stubDownload();
    const variablesDown: FixtureRoute = { method: 'GET', path: '/admin/v1/prompt-variables', reply: () => DOWN };
    const { user } = renderWithApp({ routes: [exportRoute(), variablesDown], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download prompt variables' }));
    // The card's own failing note (prompt-variables/Variables.test.tsx says how it is drawn).
    expect((await screen.findByRole('alert')).textContent).toBe('Could not download the prompt variables: the store is down');
    expect(screen.getByRole('button', { name: 'Download prompt variables' }).hasAttribute('disabled')).toBe(false);
    expect(names).toEqual([]);
  });

  // The stylesheet is read from disk: Vitest hands a test every stylesheet as an empty string.
  it('styles no table and no red line of its own', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/export.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).not.toMatch(/ex-err|ex-act|--red|\btd\b|\btr\b/);
  });

  it('lays the counts out across the width of the card, as many columns as fit, never one narrow column', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/export.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    expect(css).toMatch(/\.ex \.ex-kinds\{display:grid;grid-template-columns:repeat\(auto-fill,minmax\(124px,1fr\)\);/);
    expect(css).not.toMatch(/\.ex-kinds[^{]*\{[^}]*max-width/);
    // A count is a plain number in tabular figures, under its label.
    expect(css).toMatch(/\.ex \.ex-kind > dd\{[^}]*font-variant-numeric:tabular-nums/);
  });

  it('offers a retry when the counts cannot be read', async () => {
    renderWithApp({ routes: [exportRoute(DOCS, true)], hash: '#/export' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
