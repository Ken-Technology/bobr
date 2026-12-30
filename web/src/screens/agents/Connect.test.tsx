// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { navigate } from '../../shell/route';
import { renderSettled } from '../../test/render';
import { analyticsFixtures } from '../analytics/fixtures';
import { fixtures as spendFixtures } from '../spend/fixtures';
import { CLIENTS } from './clients';
import { agentFixtures, DEMO_KEY } from './fixtures';

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// No call arrives unless a test answers one: the sheet's wait asks for the made key's calls every 3 seconds.
const noCall: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [], next_cursor: '' } }) };

// agentFixtures is the key store and the skills; the rest is what the Agents list reads after Done. The
// signed-in person of the base fixtures is the admin ana@example.com.
const routes = () => [...agentFixtures(), ...spendFixtures, ...analyticsFixtures(), noCall];

const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys');
const sentKey = (calls: ApiRequest[]) => JSON.parse(posts(calls)[0].body!) as unknown;
// para finds the paragraph whose whole text is text, across the code spans in it.
const para = (root: HTMLElement, text: string) => within(root).getByText((_, el) => el?.tagName === 'P' && el.textContent === text);
// roleMade is the sentence of the card that says a made key's role: its line and what the role may do.
const roleMade = (sheet: HTMLElement) => [...sheet.querySelectorAll('.rp-made p')].map((el) => el.textContent).join(' ');
// The sections of a sheet, by their titles, in the order they show. Each is a numbered step of the kit.
const sections = (sheet: HTMLElement) => [...sheet.querySelectorAll('section.fsec')].map((s) => [s.querySelector('h3')!.textContent, s.classList.contains('numbered')]);

describe('connect an agent: the grid', () => {
  it('opens as a page with a grid of clients', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    const side = screen.getByRole('navigation', { name: 'Sections' });
    expect(within(side).getByRole('link', { name: 'Agents' }).getAttribute('aria-current')).toBe('page');
    expect(screen.getByRole('heading', { level: 1, name: 'Connect an agent' })).toBeTruthy();
    // The line over the title reads "demo / Agents / Connect an agent".
    const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(within(crumbs).getByRole('link', { name: 'Agents' }).getAttribute('href')).toBe('#/agents');
    expect(crumbs.textContent).toMatch(/demo.*Agents.*Connect an agent/);
    expect(screen.getByRole('heading', { level: 2, name: 'What is connecting?' })).toBeTruthy();
    expect(screen.getByText('Pick the client. bobr makes its key, fills in its config and waits for its first call.')).toBeTruthy();

    const grid = screen.getByRole('group', { name: 'Start from a client' });
    expect(within(grid).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual([
      'Claude Code', 'Codex', 'Cursor', 'opencode', 'Any MCP client', 'OpenAI-compatible SDK',
    ]);
    // A card is named by its title and described by its hint.
    expect(within(grid).getByRole('button', { name: 'Codex' }).textContent).toContain('A key and the MCP server, in ~/.codex/config.toml.');
    const scratch = within(screen.getByRole('group', { name: 'Start from scratch' })).getByRole('button', { name: 'Just a key' });
    expect(scratch.textContent).toContain('Name it, pick its role and use it where you like.');

    // A pick is the page's action: its one button is the outline link back, and nothing is filled.
    const header = document.querySelector('header.hdr') as HTMLElement;
    const cancel = within(header).getByRole('link', { name: 'Cancel' });
    expect([cancel.getAttribute('href'), cancel.className]).toEqual(['#/agents', 'btn out sm']);
    expect(document.querySelector('.btn.pri')).toBeNull();
    // The page's column is the kit's, and no sheet is open.
    expect(grid.closest('.content')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The grid lists nothing: it reads no keys.
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('is where the old panel\'s address lands, with what else the address held', async () => {
    await renderSettled({ routes: routes(), hash: '#/keys/connect?from=mail' });
    expect(location.hash).toBe('#/agents?from=mail&connect=');
    expect(screen.getByRole('heading', { level: 1, name: 'Connect an agent' })).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Start from a client' })).toBeTruthy();
  });

  it('shows the grid alone for a client it does not know', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=nope' });
    expect(screen.getByRole('group', { name: 'Start from a client' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('picks a client from the grid and opens its sheet at its own address', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    const grid = screen.getByRole('group', { name: 'Start from a client' });
    expect(within(grid).getAllByRole('button').map((b) => b.querySelector('b')?.textContent)).toEqual(CLIENTS.map((c) => c.title));
    await user.click(within(grid).getByRole('button', { name: 'Cursor' }));
    expect(location.hash).toBe('#/agents?connect=cursor');
    expect(await screen.findByRole('dialog', { name: 'Connect Cursor' })).toBeTruthy();
  });

  it('rings the card whose sheet is open, and none while only the grid shows', async () => {
    const cards = () => [...document.querySelectorAll<HTMLElement>('.tcard')];
    const on = () => cards().filter((c) => c.classList.contains('on')).map((c) => [c.querySelector('b')!.textContent, c.getAttribute('aria-current')]);
    await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    await screen.findByRole('group', { name: 'Start from a client' });
    expect(on()).toEqual([]);
    act(() => navigate('#/agents?connect=cursor'));
    await screen.findByRole('dialog', { name: 'Connect Cursor' });
    expect(on()).toEqual([['Cursor', 'true']]);
    // "Just a key" is the outlined card: picked the same way.
    act(() => navigate('#/agents?connect=key'));
    await screen.findByRole('dialog', { name: 'New key' });
    expect(on()).toEqual([['Just a key', 'true']]);
  });

  it('puts the first focus on the name, the first field of the sheet, as New key does', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: /^Connect / });
    expect(document.activeElement).toBe(within(sheet).getByRole('textbox', { name: 'Key name' }));
    // The role's cards come after it, the client's own role picked: Tab from the name's fields lands on that one.
    const picked = within(within(sheet).getByRole('radiogroup', { name: 'Role' })).getAllByRole<HTMLInputElement>('radio').find((r) => r.checked)!;
    expect(picked.value).not.toBe('call');
    expect(within(sheet).getByRole('textbox', { name: 'Key name' }).compareDocumentPosition(picked) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('draws "Just a key" with the border of the cards beside it at rest: the ring is for the picked one', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    const key = within(await screen.findByRole('group', { name: 'Start from scratch' })).getByRole('button', { name: 'Just a key' });
    expect([key.className, key.getAttribute('aria-current')]).toEqual(['tcard scratch', null]);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const sheet = (file: string) => fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // The kit's card "from scratch" takes no edge and no fill of its own at rest or under the pointer, so it has
    // the ones every card has, and this screen's sheet gives it none either: only the picked card is ringed.
    const kit = sheet('../../styles/cards.css');
    const own = [...kit.matchAll(/([^{}]*)\{([^}]*)\}/g)].filter((m) => /\.tcard\.scratch(:hover)?\s*$/.test(m[1].trim()) && !m[1].includes(','));
    expect(own.map((m) => m[2]).join(';')).not.toMatch(/box-shadow|background|border/);
    expect(kit).toMatch(/\.tcard\.scratch\.on[^{]*\{box-shadow:0 0 0 1\.5px var\(--violet\)\}/);
    expect(sheet('agents.css')).not.toMatch(/\.tcard/);
  });

  it('opens "Just a key" from the scratch card', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    await user.click(screen.getByRole('button', { name: 'Just a key' }));
    expect(location.hash).toBe('#/agents?connect=key');
    expect(await screen.findByRole('dialog', { name: 'New key' })).toBeTruthy();
  });

  it('is the same page for someone who is not an admin', async () => {
    const { calls } = await renderSettled({ routes: [me('read'), ...routes()], hash: '#/agents?connect=' });
    expect(within(screen.getByRole('group', { name: 'Start from a client' })).getAllByRole('button')).toHaveLength(6);
    expect(screen.getByRole('button', { name: 'Just a key' })).toBeTruthy();
    expect(calls.some((c) => c.path === '/admin/v1/keys')).toBe(false);
  });
});

describe('connect an agent: the sheet', () => {
  afterEach(() => vi.restoreAllMocks());

  it.each(CLIENTS.map((c) => [c.slug, c] as const))('%s: its config holds the address and reads the key from BOBR_KEY', async (_slug, c) => {
    const { user } = await renderSettled({ routes: routes(), hash: `#/agents?connect=${c.slug}` });
    const sheet = await screen.findByRole('dialog', { name: c.sheet });
    const config = within(sheet).getByRole('region', { name: 'Config' });
    expect(within(config).getByText(c.where!)).toBeTruthy();
    const snippet = within(config).getByRole('group', { name: 'Config' });
    // The first tab is the shell's, the one place a key goes; the rest are the client's files. A client with a
    // command of its own has it there, after the line that sets the key: the tab is then the Command, two lines.
    expect(within(snippet).getAllByRole('tab').map((t) => t.textContent)).toEqual([c.command ? 'Command' : 'Shell', ...c.tabs.map((t) => t.label)]);
    expect(within(snippet).getByRole('tabpanel').textContent!.split('\n')[0]).toBe(c.command ? 'export BOBR_KEY=<your key> &&' : 'export BOBR_KEY=<your key>');
    expect(within(snippet).getByRole('tabpanel').textContent!.split('\n')).toHaveLength(c.command ? 2 : 1);
    for (const t of c.tabs) {
      await user.click(within(snippet).getByRole('tab', { name: t.label }));
      const text = within(snippet).getByRole('tabpanel').textContent!;
      expect(text).toContain(c.slug === 'openai-sdk' ? `${location.origin}/v1` : `${location.origin}/mcp`);
      expect(text).toContain('BOBR_KEY');
      expect(text).not.toMatch(/bobr_[A-Za-z0-9]/);
      expect(text).not.toContain('{{');
      // The filled address is marked as bobr's own.
      expect(within(snippet).getByRole('tabpanel').querySelector('mark')!.textContent).toBe(c.slug === 'openai-sdk' ? location.origin : `${location.origin}/mcp`);
    }
    // The wait's sentence is the client's own. Before the key exists the step holds the wait's box, not started.
    const first = within(sheet).getByRole('region', { name: 'First call' });
    expect(within(first).getByText(c.start)).toBeTruthy();
    expect(first.querySelector('.fsec-body .qs-wait')!.textContent).toBe('Not waiting yetCreate the key, and this checks every 3 seconds for its first call.');
  });

  it('says "the config", not snippet, where a key the person already has is read', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    const key = within(sheet).getByRole('region', { name: 'Name and key' });
    expect(await within(key).findByText('A key you already have works too: the config reads it from $BOBR_KEY.')).toBeTruthy();
    expect(within(key).getByText('Made here, for this agent. bobr keeps only its hash.')).toBeTruthy();
    expect(sheet.textContent).not.toMatch(/snippet/i);
  });

  it('"Just a key" speaks of a key, not of an agent, and of no config it does not have', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=key' });
    const sheet = await screen.findByRole('dialog', { name: 'New key' });
    await within(sheet).findByRole('button', { name: 'Create key' });
    expect(within(within(sheet).getByRole('region', { name: 'Role' })).getByText('What the key may do.')).toBeTruthy();
    expect(within(within(sheet).getByRole('region', { name: 'Name and key' })).getByText('Made here. bobr keeps only its hash.')).toBeTruthy();
    // Its hints: every sentence over a section, and the line under the button.
    const hints = [...sheet.querySelectorAll('.fsec-d, .qs-key-line, .note')].map((e) => e.textContent).join(' ');
    expect(hints).not.toMatch(/agent|snippet|config/i);
    expect(within(sheet).queryByText(/A key you already have/)).toBeNull();
  });

  it('gives Claude Code the .mcp.json form, at the project root', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    await user.click(within(sheet).getByRole('tab', { name: '.mcp.json' }));
    // The .mcp.json form docs/mcp.md gives: the key stays off the command line and out of ~/.claude.json.
    expect(JSON.parse(within(sheet).getByRole('tabpanel').textContent!)).toEqual({
      mcpServers: { bobr: { type: 'http', url: `${location.origin}/mcp`, headers: { Authorization: 'Bearer ${BOBR_KEY}' } } },
    });
    expect(within(sheet).getByText('Run the command at the project root, or put the file there. The address and the key are filled in.')).toBeTruthy();
  });

  it.each([
    ['claude-code', 'Connect Claude Code', '.mcp.json', undefined], ['opencode', 'Connect opencode', 'opencode.json', undefined],
    ['codex', 'Connect Codex', 'config.toml', '~/.codex/config.toml'], ['cursor', 'Connect Cursor', 'mcp.json', '.cursor/mcp.json'],
  ])("%s's config names its file once, by the tab, and shows a path beside it only where the tab leaves one out", async (slug, title, tab, path) => {
    const { user } = await renderSettled({ routes: routes(), hash: `#/agents?connect=${slug}` });
    const snippet = within(await screen.findByRole('dialog', { name: title })).getByRole('group', { name: 'Config' });
    await user.click(within(snippet).getByRole('tab', { name: tab }));
    expect(within(snippet).getAllByText(tab)).toEqual([within(snippet).getByRole('tab', { name: tab })]);
    expect(snippet.querySelector('.snip-file')?.textContent).toBe(path);
  });

  it('gives Claude Code one command of two lines to copy: it sets the key and adds the server, and the key is never an argument of claude', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const snippet = within(sheet).getByRole('group', { name: 'Config' });
    // The command is the tab that shows, before the file it writes.
    expect(within(snippet).getAllByRole('tab').map((t) => [t.textContent, t.getAttribute('aria-selected')])).toEqual([['Command', 'true'], ['.mcp.json', 'false']]);
    const lines = () => within(snippet).getByRole('tabpanel').textContent!.split('\n');
    expect(lines()).toEqual([
      'export BOBR_KEY=<your key> &&',
      `  claude mcp add --transport http --scope project bobr ${location.origin}/mcp --header 'Authorization: Bearer \${BOBR_KEY}'`,
    ]);
    expect(within(snippet).getByRole('button', { name: /^Copy/ })).toBeTruthy();
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    // Filled in: the key on the line that sets it, marked as shown once. The command reads it from there, in single
    // quotes, so no shell puts the key on claude's command line and .mcp.json holds no key (docs/mcp.md).
    expect(lines()).toHaveLength(2);
    expect(lines()[0]).toBe(`export BOBR_KEY=${DEMO_KEY} &&`);
    expect(lines()[1]).not.toContain(DEMO_KEY);
    expect(within(snippet).getByRole('tabpanel').querySelector('mark.once')!.textContent).toBe(DEMO_KEY);
    expect(within(snippet).getByText('Shown once')).toBeTruthy();
  });

  it('shows the made key once on the sheet: in the command to copy where the client has a config, else in its own field', async () => {
    const times = (sheet: HTMLElement) => sheet.textContent!.split(DEMO_KEY).length - 1 + [...sheet.querySelectorAll('input')].filter((i) => i.value === DEMO_KEY).length;
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    const step = within(sheet).getByRole('region', { name: 'Name and key' });
    // The step says what was made, copies the key and warns that it is not shown again; the key itself is in the
    // command under it, and in no field beside.
    expect(await within(step).findByRole('button', { name: 'Copy key' })).toBeTruthy();
    expect(within(step).getByText('This key is shown once. Copy it now.')).toBeTruthy();
    expect(within(sheet).queryByRole('textbox', { name: 'Key' })).toBeNull();
    expect(step.textContent).not.toContain(DEMO_KEY);
    expect(times(sheet)).toBe(1);
    expect(within(sheet).getByRole('tabpanel').querySelector('mark.once')!.textContent).toBe(DEMO_KEY);
    cleanup();
    // "Just a key" has no config to hold it: the key is in the step's field.
    const bare = await renderSettled({ routes: routes(), hash: '#/agents?connect=key' });
    const plain = await screen.findByRole('dialog', { name: 'New key' });
    await bare.user.click(within(plain).getByRole('button', { name: 'Create key' }));
    expect(((await within(plain).findByRole('textbox', { name: 'Key' })) as HTMLInputElement).value).toBe(DEMO_KEY);
    expect(times(plain)).toBe(1);
  });

  it('says what was made in a card of its own once the key exists: a check, the role and what it may do', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    const card = within(sheet).getByRole('region', { name: 'Role' }).querySelector('.rp-made') as HTMLElement;
    // Not the grey note of a hint: a card with the passing mark first, said once.
    expect(card.classList.contains('note')).toBe(false);
    expect(card.firstElementChild).toBe(within(card).getByRole('img', { name: 'Role set' }));
    expect([...card.querySelectorAll('p')].map((el) => el.textContent)).toEqual([
      "This key's role is Change.", 'Also change the registry: models, operations, prompts, experiments, evals and alerts.',
    ]);
    // The role is said once: no tag repeats its word.
    expect(card.querySelector('.chip')).toBeNull();
  });

  it('gives any MCP client the address as the whole of its HTTP tab', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=mcp' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect an MCP client' });
    await user.click(within(sheet).getByRole('tab', { name: 'HTTP' }));
    expect(within(sheet).getByRole('tabpanel').textContent).toBe(`POST ${location.origin}/mcp\nAuthorization: Bearer $BOBR_KEY`);
  });

  it("takes a note where the key's name is and sends it as the reason the history keeps", async () => {
    const { user, calls } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const step = within(sheet).getByRole('region', { name: 'Name and key' });
    const note = within(step).getByRole('textbox', { name: 'Note (optional)' });
    expect(within(step).getByRole('textbox', { name: 'Key name' }).compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await user.type(note, 'the docs build agent');
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    expect(posts(calls)).toHaveLength(1);
    expect(posts(calls)[0].headers['X-Bobr-Reason']).toBe('the docs build agent');
    expect(sentKey(calls)).toEqual({ name: 'claude-code-ana', role: 'change', client: 'claude-code' });
    cleanup();
    // Just a key takes one too.
    await renderSettled({ routes: routes(), hash: '#/agents?connect=key' });
    expect(within(await screen.findByRole('dialog', { name: 'New key' })).getByRole('textbox', { name: 'Note (optional)' })).toBeTruthy();
  });

  it('makes the key for its client with the picked role, and fills it into the first tab only', async () => {
    const { user, calls } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const name = within(sheet).getByRole('textbox', { name: 'Key name' }) as HTMLInputElement;
    expect(name.value).toBe('claude-code-ana');
    const roles = within(sheet).getByRole('radiogroup', { name: 'Role' });
    // The four roles, least to most, each its word over its sentence; an MCP client starts on change.
    expect(within(roles).getAllByRole('radio').map((r) => [(r as HTMLInputElement).value, (r as HTMLInputElement).checked])).toEqual([
      ['call', false], ['read', false], ['change', true], ['admin', false],
    ]);
    expect(within(roles).getAllByRole('radio').map((r) => r.getAttribute('aria-labelledby')).map((id) => document.getElementById(id!)!.textContent)).toEqual(['Call', 'Read', 'Change', 'Admin']);
    expect(within(roles).getByRole('radio', { name: 'Change' }).getAttribute('aria-describedby')).toBe(
      within(roles).getByText('Also change the registry: models, operations, prompts, experiments, evals and alerts.').id,
    );
    // The cards are the kit's, stacked: each sentence has the width of the form, not a quarter of it.
    expect(roles.className).toBe('rcards');
    expect(sheet.textContent).toContain('export BOBR_KEY=<your key> &&');
    expect(within(sheet).queryByText('Shown once')).toBeNull();
    // Nothing is made yet: the one filled button is the step that makes the key, in the sheet's bar after Cancel.
    expect(within(sheet).queryByRole('button', { name: 'Done' })).toBeNull();
    expect([...sheet.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Create key']);
    expect([...sheet.querySelectorAll('.ph-acts .btn')].map((b) => b.textContent)).toEqual(['Cancel', 'Create key']);
    expect(within(within(sheet).getByRole('region', { name: 'Name and key' })).queryByRole('button', { name: 'Create key' })).toBeNull();
    await user.click(within(roles).getByRole('radio', { name: 'Read' }));
    await user.clear(name);
    await user.type(name, 'claude-code-bo');
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    const secret = within(sheet).getByRole('tabpanel').querySelector('mark.once')!.textContent!;
    expect(secret).toBe(DEMO_KEY);
    expect(posts(calls)).toHaveLength(1);
    expect(sentKey(calls)).toEqual({ name: 'claude-code-bo', role: 'read', client: 'claude-code' });
    // The note under the name was left empty, so no reason travels with the request. Its field went with the form.
    expect(posts(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(within(sheet).queryByRole('textbox', { name: 'Note (optional)' })).toBeNull();
    // Shown once, with its copy button and the warning.
    expect(within(sheet).getByRole('button', { name: 'Copy key' })).toBeTruthy();
    expect(within(sheet).getByText('This key is shown once. Copy it now.')).toBeTruthy();
    expect(sheet.textContent).toContain(`export BOBR_KEY=${secret} &&`);
    // In the first tab the key is marked as the value shown once, and the tab says so.
    expect(within(sheet).getByRole('tabpanel').querySelector('mark.once')!.textContent).toBe(secret);
    expect(within(sheet).getByText('Shown once')).toBeTruthy();
    // The role is locked to what the key was made with, and the file still reads the key from the environment.
    expect(within(sheet).queryByRole('radiogroup', { name: 'Role' })).toBeNull();
    expect(roleMade(sheet)).toBe("This key's role is Read. Also read everything: the registry, spend, calls and the audit trail.");
    await user.click(within(sheet).getByRole('tab', { name: '.mcp.json' }));
    expect(within(sheet).getByRole('tabpanel').textContent).not.toContain(secret);
    expect(within(sheet).getByRole('tabpanel').textContent).toContain('Bearer ${BOBR_KEY}');
    expect(within(sheet).queryByText('Shown once')).toBeNull();
    // Once the key exists the outline button closes. It is the one button named Close: the chevron is for the
    // pointer. Done is the one filled button, in Create key's place.
    expect(within(sheet).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(within(sheet).getAllByRole('button', { name: 'Close' }).map((b) => b.className)).toEqual(['btn out']);
    expect([...sheet.querySelectorAll('.btn.pri')].map((b) => b.textContent)).toEqual(['Done']);
    // The key lives in the sheet only: not in a storage, not in the address.
    const stored = [localStorage, sessionStorage].flatMap((s) => Object.keys(s).map((k) => s.getItem(k) ?? ''));
    expect(stored.some((v) => v.includes(secret))).toBe(false);
    expect(location.href).not.toContain(secret);
  });

  it('numbers the sections a client has, as steps of the kit', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    // The name comes before the role, as in New key.
    expect(sections(await screen.findByRole('dialog', { name: 'Connect Claude Code' }))).toEqual([
      ['Name and key', true], ['Role', true], ['Config', true], ['First call', true], ['Skills', true],
    ]);
  });

  it('keeps the wait for the first call right under the config: the skills follow it', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const [config, first, skills] = ['Config', 'First call', 'Skills'].map((name) => within(sheet).getByRole('region', { name }));
    expect(config.compareDocumentPosition(first) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(first.compareDocumentPosition(skills) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('gives an SDK no skills, and starts it on call', async () => {
    await renderSettled({ routes: routes(), hash: '#/agents?connect=openai-sdk' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect an OpenAI-compatible SDK' });
    expect(sections(sheet)).toEqual([['Name and key', true], ['Role', true], ['Config', true], ['First call', true]]);
    expect(within(sheet).getByRole('radio', { name: 'Call' })).toHaveProperty('checked', true);
    expect(within(sheet).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Shell', 'Python', 'TypeScript']);
  });

  it('leaves the client out of a key made from "Just a key", which starts on call', async () => {
    const { user, calls } = await renderSettled({ routes: routes(), hash: '#/agents?connect=key' });
    const sheet = await screen.findByRole('dialog', { name: 'New key' });
    expect(sections(sheet)).toEqual([['Name and key', true], ['Role', true], ['First call', true]]);
    expect(within(sheet).getByText('Make one call with the key.')).toBeTruthy();
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('textbox', { name: 'Key' });
    expect(sentKey(calls)).toEqual({ name: 'agent-key', role: 'call' });
    expect(within(sheet).queryByRole('region', { name: 'Config' })).toBeNull();
    expect(within(sheet).queryByRole('region', { name: 'Skills' })).toBeNull();
    // A key that only calls, made for no client, is an API key: Done lands on the list that holds it.
    await user.click(within(sheet).getByRole('button', { name: 'Done' }));
    expect(location.hash).toBe('#/keys');
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Created the key agent-key.')).toBeTruthy();
    expect(await within(await screen.findByRole('table', { name: 'API keys' })).findByText('agent-key')).toBeTruthy();
  });

  it('says a taken name under the field, and makes nothing', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const name = within(sheet).getByRole('textbox', { name: 'Key name' });
    await user.clear(name);
    await user.type(name, 'support-bot');
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    const note = await within(sheet).findByText('A key named support-bot already exists. Choose another name.');
    expect(name.getAttribute('aria-describedby')).toContain(note.id);
    expect(name.getAttribute('aria-invalid')).toBe('true');
    expect(within(sheet).queryByRole('button', { name: 'Done' })).toBeNull();
    expect(within(sheet).getByRole('radiogroup', { name: 'Role' })).toBeTruthy();
  });

  it('waits for the key it made, and says Connected once the key was used', async () => {
    const stored = { id: 'key-new', project: 'demo', name: 'codex-ana', role: 'change', prefix: 'bobr_x', created_at: '2026-12-27T10:00:00Z', client: 'codex' };
    const makes: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 201, body: { key: 'bobr_secret', api_key: stored } }) };
    let used = false;
    const list: FixtureRoute = { method: 'GET', path: '/admin/v1/keys', reply: () => ({ body: [used ? { ...stored, last_used_at: '2026-12-27T10:00:05Z' } : stored] }) };
    const { user, calls } = await renderSettled({ routes: [makes, list, ...routes()], hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    const first = within(sheet).getByRole('region', { name: 'First call' });
    // Before the key the step is its sentence and the wait's box, which says the wait has not begun.
    expect(within(first).getByText('Start Codex and ask it for anything that goes through bobr.')).toBeTruthy();
    expect(within(first).getByText('Not waiting yet')).toBeTruthy();
    expect([first.querySelector('.qs-pulse'), first.querySelector('.cn-live')!.textContent]).toEqual([null, '']);
    // Nothing is asked before there is a key to wait for.
    expect(calls.some((c) => c.path === '/admin/v1/calls' || c.path === '/admin/v1/keys')).toBe(false);
    used = true;
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    const said = await within(first).findByText('Connected. The key was used.');
    // The kit's status mark, in a live line: no dot-and-word of this screen's own.
    expect(said.classList.contains('si-w')).toBe(true);
    expect(said.getAttribute('data-tone')).toBe('ok');
    expect(said.closest('[role="status"]')!.classList.contains('cn-live')).toBe(true);
    // Beside it, the wait for the first call of that key.
    await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/calls' && c.query.get('q') === 'caller:codex-ana')).toBe(true));
    expect(within(first).getByText('Waiting for the first call...')).toBeTruthy();
    expect(within(first).getByText('Checks every 3 seconds for a call from codex-ana.')).toBeTruthy();
    expect(within(first).queryByText('Not waiting yet')).toBeNull();
  });

  it('draws the live line empty until the key was used, and then the first call that arrived', async () => {
    const call = { id: 'c-1', call_id: 'c-1', operation: 'support.reply', status: 'ok', model: 'large-1', vendor: 'fake-a', caller: 'codex-ana', started_at: '2026-12-27T10:00:06Z', latency_ms: 420, cost_usd: 0.0012 };
    const arrives: FixtureRoute = { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: [call], next_cursor: '' } }) };
    const { user } = await renderSettled({ routes: [arrives, ...routes()], hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    const first = within(sheet).getByRole('region', { name: 'First call' });
    expect(await within(first).findByText('The first call arrived')).toBeTruthy();
    expect(within(first).getByRole('link', { name: 'Open the call' }).getAttribute('href')).toBe('#/calls/c-1');
    // The demo's key list gives a made key no last use: the line is on the page, with nothing said.
    const live = first.querySelector('.cn-live') as HTMLElement;
    expect([live.getAttribute('role'), live.textContent]).toEqual(['status', '']);
  });

  it('Done goes to Agents, says the key was created, and the list holds it with its client', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    const done = await within(sheet).findByRole('button', { name: 'Done' });
    expect(done.classList.contains('pri')).toBe(true);
    await user.click(done);
    expect(location.hash).toBe('#/agents');
    // A list's footer count is a status too: the toast is the one in the toasts' own box. One sentence, as every
    // other create says it: nothing about when the key lists as active.
    const toasts = document.querySelector('.toasts') as HTMLElement;
    expect((await within(toasts).findByRole('status')).textContent).toContain('Created the key codex-ana.');
    expect(toasts.textContent).not.toMatch(/active|Saved/);
    const table = await screen.findByRole('table', { name: 'Agents' });
    const row = (await within(table).findByText('codex-ana')).closest('tr')!;
    expect(within(row).getByText('Codex')).toBeTruthy();
    // Leaving dropped the key: the list shows its first characters only.
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.body.innerHTML).not.toContain(DEMO_KEY);
  });

  // A sheet a link on the list opened (Keys' Connect an agent, a row's client) leaves by going back to that list: the
  // history holds the list once, so one Back then leaves it.
  it('goes back to the list a link on it opened the sheet from: one Back then leaves the list', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/keys' });
    for (const to of ['#/agents', '#/agents?connect=codex']) {
      await act(async () => {
        location.hash = to;
      });
    }
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    const entries = history.length;
    await user.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(location.hash).toBe('#/agents'));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(history.length).toBe(entries);
    act(() => history.back());
    await waitFor(() => expect(location.hash).toBe('#/keys'));
    expect(history.length).toBe(entries);
  });

  // Opened from the grid, the sheet's entry of the history becomes the list's, so Back goes to what was open before
  // the sheet: the grid.
  it.each(['Done', 'Close', 'Cancel', 'Escape'])('Back after %s goes to the grid, and never reopens the sheet', async (leave) => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=' });
    await user.click(within(screen.getByRole('group', { name: 'Start from a client' })).getByRole('button', { name: 'Codex' }));
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    if (leave === 'Done' || leave === 'Close') {
      await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
      await within(sheet).findByRole('button', { name: 'Copy key' });
    }
    if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(sheet).getByRole('button', { name: leave }));
    await waitFor(() => expect(location.hash).toBe('#/agents'));
    expect(await screen.findByRole('table', { name: 'Agents' })).toBeTruthy();
    act(() => history.back());
    await waitFor(() => expect(location.hash).toBe('#/agents?connect='));
    expect(await screen.findByRole('group', { name: 'Start from a client' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.body.innerHTML).not.toContain(DEMO_KEY);
  });

  // Before a key is made the outline button is Cancel and the chevron is the one button named Close.
  it.each(['Cancel', 'Close', 'Escape'])('%s goes to Agents and says nothing', async (leave) => {
    const { user, calls } = await renderSettled({ routes: routes(), hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    if (leave === 'Escape') await user.keyboard('{Escape}');
    else await user.click(within(sheet).getByRole('button', { name: leave }));
    await waitFor(() => expect(location.hash).toBe('#/agents'));
    expect(await screen.findByRole('table', { name: 'Agents' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.querySelector('.toasts')!.textContent).toBe('');
    expect(posts(calls)).toHaveLength(0);
  });

  it('Close after the key is made keeps the key and says it was created, as Done does', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=cursor' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Cursor' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    // The outline button, the one named Close.
    await user.click(within(sheet).getByRole('button', { name: 'Close' }));
    await waitFor(() => expect(location.hash).toBe('#/agents'));
    expect(await within(await screen.findByRole('table', { name: 'Agents' })).findByText('cursor-ana')).toBeTruthy();
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Created the key cursor-ana.')).toBeTruthy();
    expect(document.body.innerHTML).not.toContain(DEMO_KEY);
  });

  it('holds Create key while the request runs, and waits for a name', async () => {
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }) };
    const { user, calls } = await renderSettled({ routes: [held, ...store], hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    const button = within(sheet).getByRole('button', { name: 'Create key' }) as HTMLButtonElement;
    const name = within(sheet).getByRole('textbox', { name: 'Key name' });
    await user.clear(name);
    expect(button.disabled).toBe(true);
    await user.type(name, 'codex-bo');
    expect(button.disabled).toBe(false);
    await user.click(button);
    await waitFor(() => expect(answer).toBeDefined());
    expect(button.getAttribute('aria-disabled')).toBe('true');
    await user.click(button);
    expect(posts(calls)).toHaveLength(1);
    await act(async () => answer!());
    expect(await within(sheet).findByRole('button', { name: 'Done' })).toBeTruthy();
  });

  it('names the role the key was made with, and turns the cards and the name off while the create runs', async () => {
    let answer: (() => void) | undefined;
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    const held: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: (req, m) => new Promise((r) => { answer = () => r(create.reply(req, m)); }) };
    const { user, calls } = await renderSettled({ routes: [held, ...store], hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    const name = within(sheet).getByRole('textbox', { name: 'Key name' }) as HTMLInputElement;
    // The role's cards alone: the install command's agents are radios too.
    const cards = () => within(within(sheet).getByRole('radiogroup', { name: 'Role' })).getAllByRole('radio').map((r) => (r as HTMLInputElement).disabled);
    await user.click(within(sheet).getByRole('radio', { name: 'Admin' }));
    expect([name.readOnly, cards()]).toEqual([false, [false, false, false, false]]);
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await waitFor(() => expect(answer).toBeDefined());
    await waitFor(() => expect(cards()).toEqual([true, true, true, true]));
    expect(name.readOnly).toBe(true);
    // The request is on its way with the role it was sent with: a press on another card changes nothing.
    await user.click(within(sheet).getByRole('radio', { name: 'Call' }));
    expect((within(sheet).getByRole('radio', { name: 'Admin' }) as HTMLInputElement).checked).toBe(true);
    await act(async () => answer!());
    expect(sentKey(calls)).toEqual({ name: 'claude-code-ana', role: 'admin', client: 'claude-code' });
    await waitFor(() => expect(roleMade(sheet)).toBe("This key's role is Admin. Everything, including vendors, keys, secrets, project settings and members."));
    expect(within(sheet).queryByText(/This key's role is Call/)).toBeNull();
  });

  it('names the role the server answered for the key, and leaves for the list that role puts it in', async () => {
    const store = routes();
    const create = store.find((r) => r.method === 'POST' && r.path === '/admin/v1/keys')!;
    // A server that made the key with another role than the one asked for: the line says what the key is.
    const asRead: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: async (req, m) => {
        const made = await create.reply(req, m);
        const body = made.body as { key: string; api_key: Record<string, unknown> };
        return { ...made, body: { ...body, api_key: { ...body.api_key, role: 'read' } } };
      },
    };
    const { user } = await renderSettled({ routes: [asRead, ...store], hash: '#/agents?connect=key' });
    const sheet = await screen.findByRole('dialog', { name: 'New key' });
    expect((within(sheet).getByRole('radio', { name: 'Call' }) as HTMLInputElement).checked).toBe(true);
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await waitFor(() => expect(roleMade(sheet)).toBe("This key's role is Read. Also read everything: the registry, spend, calls and the audit trail."));
    // A key that may do more than call is an agent's: Done leaves for Agents, not for API keys.
    await user.click(within(sheet).getByRole('button', { name: 'Done' }));
    expect(location.hash).toBe('#/agents');
  });

  it('starts another client\'s sheet with its own name and role, and never this one\'s key', async () => {
    const { user } = await renderSettled({ routes: routes(), hash: '#/agents?connect=codex' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Codex' });
    await user.click(within(sheet).getByRole('button', { name: 'Create key' }));
    await within(sheet).findByRole('button', { name: 'Copy key' });
    act(() => navigate('#/agents?connect=openai-sdk'));
    const next = await screen.findByRole('dialog', { name: 'Connect an OpenAI-compatible SDK' });
    expect((within(next).getByRole('textbox', { name: 'Key name' }) as HTMLInputElement).value).toBe('openai-sdk-ana');
    expect(within(next).getByRole('radio', { name: 'Call' })).toHaveProperty('checked', true);
    expect(document.body.innerHTML).not.toContain(DEMO_KEY);
  });

  it('shows someone who is not an admin the config and the skills, and no way to make a key', async () => {
    const { calls } = await renderSettled({ routes: [me('change'), ...routes()], hash: '#/agents?connect=claude-code' });
    const sheet = await screen.findByRole('dialog', { name: 'Connect Claude Code' });
    expect(within(sheet).getByText('Ask an admin for a key, then set it as $BOBR_KEY.')).toBeTruthy();
    // Three steps, numbered 1 to 3: no role to pick and no wait.
    expect(sections(sheet)).toEqual([['Name and key', true], ['Config', true], ['Skills', true]]);
    expect(within(sheet).queryByRole('region', { name: 'Role' })).toBeNull();
    expect(within(sheet).queryByRole('region', { name: 'First call' })).toBeNull();
    expect(within(sheet).queryByRole('textbox', { name: 'Key name' })).toBeNull();
    expect(within(sheet).queryByRole('button', { name: 'Create key' })).toBeNull();
    expect(within(sheet).queryByRole('button', { name: 'Done' })).toBeNull();
    expect(within(sheet).getByRole('button', { name: 'Cancel' })).toBeTruthy();
    // The command is theirs to read too, with the place of the key an admin gives them.
    expect(within(sheet).getByRole('tabpanel').textContent!.split('\n').map((l) => l.trim().split(' ')[0])).toEqual(['export', 'claude']);
    expect(within(sheet).getByRole('tabpanel').textContent).toContain('export BOBR_KEY=<your key> &&\n');
    expect(await within(sheet).findByText('bobr-model-switch')).toBeTruthy();
    // The keys stay an admin's: the sheet reads none, and waits for nothing.
    expect(calls.some((c) => c.path === '/admin/v1/keys' || c.path === '/admin/v1/calls')).toBe(false);
  });
});

describe('connect an agent: the skills', () => {
  afterEach(() => vi.restoreAllMocks());

  const open = async (extra: FixtureRoute[] = [], slug = 'codex', title = 'Connect Codex') => {
    const app = await renderSettled({ routes: [...extra, ...routes()], hash: `#/agents?connect=${slug}` });
    const sheet = await screen.findByRole('dialog', { name: title });
    return { ...app, skills: within(sheet).getByRole('region', { name: 'Skills' }) };
  };

  it("lists the skills with the install command, the client's own preset picked first", async () => {
    const { user, skills } = await open();
    expect(await within(skills).findByText('bobr-model-switch')).toBeTruthy();
    expect(within(skills).getByText('bobr-spend-review')).toBeTruthy();
    expect(within(skills).getByText(/^Move one operation to another model/)).toBeTruthy();
    expect(within(skills).getByText(/^Read a month of spend/)).toBeTruthy();
    // A skill's version is the kit's chip, in the code font.
    expect(within(skills).getAllByText('0.0.0-demo').map((v) => v.className)).toEqual(['chip mono', 'chip mono']);
    expect(within(skills).getByText('bobr skills install --agent codex')).toBeTruthy();

    // The agents are picked as a caller is in the quickstart: the kit's pills, each the client's icon and its words.
    // The list is the command's own, which is not the grid's, and the line beside the heading says so.
    const agents = within(skills).getByRole('radiogroup', { name: 'Agent' });
    expect(agents.classList.contains('rcards-pill')).toBe(true);
    expect(within(agents).getAllByRole('radio').map((r) => r.closest('.rcard')!.textContent)).toEqual(['Claude Code', 'Codex', 'Cursor', 'opencode', 'Gemini CLI']);
    expect(agents.querySelectorAll('.rcard-h > svg')).toHaveLength(5);
    expect(within(skills).getByText('Install them').parentElement!.textContent).toBe('Install themThe agents bobr skills install knows.');
    expect((within(agents).getByRole('radio', { name: 'Codex' }) as HTMLInputElement).checked).toBe(true);
    await user.click(within(agents).getByRole('radio', { name: 'Gemini CLI' }));
    expect(within(skills).getByText('bobr skills install --agent gemini')).toBeTruthy();
    await user.click(within(agents).getByRole('radio', { name: 'opencode' }));
    expect(within(skills).getByText('bobr skills install --agent opencode')).toBeTruthy();
    expect(within(skills).queryByText('bobr skills install --agent codex')).toBeNull();
    expect(para(skills, 'Run it in the project the agent works in, or add --global for every project.')).toBeTruthy();
    expect(para(skills, 'An agent that only has MCP reads a skill with the skills_list and skills_show tools.')).toBeTruthy();
  });

  it('starts any MCP client on the claude preset', async () => {
    const { skills } = await open([], 'mcp', 'Connect an MCP client');
    expect(within(skills).getByText('bobr skills install --agent claude')).toBeTruthy();
  });

  it('draws the install command as the kit\'s snippet, and copies it', async () => {
    const { user, skills } = await open();
    const snippet = within(skills).getByRole('group', { name: 'Install command' });
    expect(snippet.classList.contains('snip')).toBe(true);
    // user-event puts its own clipboard on navigator; watch its writeText.
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined);
    await user.click(within(snippet).getByRole('button', { name: 'Copy code' }));
    expect(write).toHaveBeenCalledWith('bobr skills install --agent codex');
    // A screen reader hears what a sighted person sees.
    expect(await within(snippet).findByRole('button', { name: 'Copied' })).toBeTruthy();
  });

  it('says the copy failed when the browser refuses', async () => {
    const { user, skills } = await open();
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
    await user.click(within(skills).getByRole('button', { name: 'Copy code' }));
    expect(await within(skills).findByRole('button', { name: 'Copy failed' })).toBeTruthy();
  });

  it('says when the server carries no skills', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/skills', reply: () => ({ body: { skills: [] } }) };
    const { skills } = await open([none]);
    const empty = (await within(skills).findByText('This server carries no skills')).closest('.empty') as HTMLElement;
    expect(within(empty).getByRole('link', { name: 'How skills reach an agent' }).getAttribute('target')).toBe('_blank');
    expect(within(skills).getByText('bobr skills install --agent codex')).toBeTruthy();
  });

  it('shows an error and retries when the skills do not load', async () => {
    let fail = true;
    const flaky: FixtureRoute = {
      method: 'GET',
      path: '/admin/v1/skills',
      reply: () => (fail
        ? { status: 500, body: { error: { code: 'internal', message: 'the skills did not load' } } }
        : { body: { skills: [{ name: 'bobr-one', description: 'One skill.', version: '1.0.0', sha256: 'ab' }] } }),
    };
    const { calls, user, skills } = await open([flaky]);
    expect(await within(skills).findByText('the skills did not load')).toBeTruthy();
    fail = false;
    await user.click(within(skills).getByRole('button', { name: 'Try again' }));
    expect(await within(skills).findByText('bobr-one')).toBeTruthy();
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/skills')).toHaveLength(2);
  });

  it.each([['openai-sdk', 'Connect an OpenAI-compatible SDK'], ['key', 'New key']])('%s has no skills, and reads none', async (slug, title) => {
    const { calls } = await renderSettled({ routes: routes(), hash: `#/agents?connect=${slug}` });
    const sheet = await screen.findByRole('dialog', { name: title });
    expect(within(sheet).queryByRole('region', { name: 'Skills' })).toBeNull();
    expect(calls.some((c) => c.path === '/admin/v1/skills')).toBe(false);
  });
});
