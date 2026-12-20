// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { CLIENTS } from './Agents';
import { agentFixtures, DEMO_KEY } from './fixtures';

const me = (role: string): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// para finds the paragraph whose whole text is text, across the code spans in it.
const para = (text: string) => screen.getByText((_, el) => el?.tagName === 'P' && el.textContent === text);

const posts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/keys');

describe('agents', () => {
  afterEach(() => vi.restoreAllMocks());

  it('opens as a panel over Spend > Keys and agents', async () => {
    renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    const side = await screen.findByRole('navigation', { name: 'Sections' });
    expect(within(side).getByRole('link', { name: 'Spend' }).getAttribute('aria-current')).toBe('page');
    // The header is the section's, with Keys and agents lit; the panel sits over the table, and its first card
    // says what it is for.
    expect(screen.getByRole('heading', { level: 1, name: 'Spend' })).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect(within(header).getByRole('link', { name: 'Keys and agents' }).getAttribute('aria-current')).toBe('page');
    const panel = await screen.findByRole('complementary', { name: 'Connect an agent' });
    expect(within(panel).getByRole('heading', { level: 2, name: 'Connect an agent' })).toBeTruthy();
    expect(await screen.findByRole('table', { name: 'Keys and agents' })).toBeTruthy();
  });

  it('shows the MCP URL and a setup block per client', async () => {
    renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    const url = `${location.origin}/mcp`;
    expect(await screen.findByText(url)).toBeTruthy();
    expect(para('An agent connects with a change key, set as BOBR_KEY where the agent runs and sent as Authorization: Bearer <key>.')).toBeTruthy();
    expect(CLIENTS.map((c) => c.name)).toEqual(['Claude Code', 'Codex', 'Cursor', 'opencode', 'Any HTTP MCP client']);
    for (const c of CLIENTS) {
      const block = within(screen.getByRole('region', { name: c.name })).getByText((_, el) => el?.tagName === 'PRE');
      expect(block.textContent).toContain(url);
      expect(block.textContent).toMatch(/BOBR_KEY/);
      expect(block.textContent).not.toMatch(/bobr_[A-Za-z0-9]/);
    }
    const claude = within(screen.getByRole('region', { name: 'Claude Code' })).getByText((_, el) => el?.tagName === 'PRE');
    // The .mcp.json form docs/mcp.md gives: the key stays off the command line and out of ~/.claude.json.
    expect(JSON.parse(claude.textContent!)).toEqual({ mcpServers: { bobr: { type: 'http', url, headers: { Authorization: 'Bearer ${BOBR_KEY}' } } } });
    expect(within(screen.getByRole('region', { name: 'Claude Code' })).getByText('.mcp.json at the project root')).toBeTruthy();
  });

  it('copies the MCP URL', async () => {
    const { user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    const url = `${location.origin}/mcp`;
    await screen.findByText(url);
    // user-event puts its own clipboard on navigator; watch its writeText.
    const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined);
    const button = screen.getByRole('button', { name: 'Copy the MCP URL' });
    await user.click(button);
    expect(write).toHaveBeenCalledWith(url);
    expect(button.textContent).toBe('Copied');
    // A screen reader hears what a sighted person sees.
    expect(button.getAttribute('aria-label')).toBe('Copied the MCP URL');
  });

  it('asks the person to copy by hand when the browser refuses', async () => {
    const { user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await screen.findByText(`${location.origin}/mcp`);
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
    await user.click(screen.getByRole('button', { name: 'Copy the Codex setup' }));
    const codex = screen.getByRole('region', { name: 'Codex' });
    expect(await within(codex).findByText('Select the text and copy it.')).toBeTruthy();
  });

  it('lists the skills with the install command', async () => {
    const { user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    expect(await screen.findByText('bobr-model-switch')).toBeTruthy();
    expect(screen.getByText('bobr-spend-review')).toBeTruthy();
    expect(screen.getByText(/^Move one operation to another model/)).toBeTruthy();
    expect(screen.getByText(/^Read a month of spend/)).toBeTruthy();
    expect(screen.getAllByText('0.0.0-demo')).toHaveLength(2);
    expect(screen.getByText('bobr skills install --agent claude')).toBeTruthy();

    const agents = screen.getByRole('group', { name: 'Agent' });
    expect(within(agents).getAllByRole('button').map((b) => b.textContent)).toEqual(['claude', 'codex', 'cursor', 'opencode', 'gemini']);
    await user.click(within(agents).getByRole('button', { name: 'opencode' }));
    expect(screen.getByText('bobr skills install --agent opencode')).toBeTruthy();
    expect(screen.queryByText('bobr skills install --agent claude')).toBeNull();
    expect(para('An agent that only has MCP reads a skill with the skills_list and skills_show tools.')).toBeTruthy();
  });

  it('says when the server carries no skills', async () => {
    const none: FixtureRoute = { method: 'GET', path: '/admin/v1/skills', reply: () => ({ body: { skills: [] } }) };
    renderWithApp({ routes: [none, ...agentFixtures()], hash: '#/keys/connect' });
    expect(await screen.findByText('This server carries no skills.')).toBeTruthy();
    expect(screen.getByText('bobr skills install --agent claude')).toBeTruthy();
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
    const { calls, user } = renderWithApp({ routes: [flaky, ...agentFixtures()], hash: '#/keys/connect' });
    expect(await screen.findByText('the skills did not load')).toBeTruthy();
    fail = false;
    // The panel's own Try again: the table under it has its own reads.
    const panel = screen.getByRole('complementary', { name: 'Connect an agent' });
    await user.click(within(panel).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('bobr-one')).toBeTruthy();
    expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/skills')).toHaveLength(2);
  });

  it('an admin creates a change key and sees it once', async () => {
    const { calls, user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'agent-1');
    await user.type(screen.getByLabelText('Note (optional)'), 'for the release agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));

    expect(await screen.findByText(DEMO_KEY)).toBeTruthy();
    expect(screen.getByText('bobr shows a key once. Copy it now.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Copy the new key' })).toBeTruthy();
    const sent = posts(calls);
    expect(sent).toHaveLength(1);
    expect(sent[0].body).toBe('{"name":"agent-1","role":"change"}');
    expect(sent[0].headers['X-Bobr-Reason']).toBe('for the release agent');
    const stored = [localStorage, sessionStorage].flatMap((s) => Object.keys(s).map((k) => s.getItem(k) ?? ''));
    expect(stored.some((v) => v.includes(DEMO_KEY))).toBe(false);
    expect(window.location.href).not.toContain(DEMO_KEY);

    await user.click(screen.getByRole('button', { name: 'Done' }));
    expect(screen.queryByText(DEMO_KEY)).toBeNull();
    expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('');
    expect((screen.getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('');
    expect(document.body.textContent).not.toContain(DEMO_KEY);
  });

  it('disables Create key while the request runs', async () => {
    // answer is set when the request reaches the route, which can be after the click returns.
    let answer: ((v: { status: number; body: unknown }) => void) | undefined;
    const slow: FixtureRoute = { method: 'POST', path: '/admin/v1/keys', reply: () => new Promise((r) => { answer = r; }) };
    const { user } = renderWithApp({ routes: [slow, ...agentFixtures()], hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'agent-2');
    await user.type(screen.getByLabelText('Note (optional)'), 'a second agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(screen.getByRole('button', { name: 'Creating...' }).hasAttribute('disabled')).toBe(true);
    await waitFor(() => expect(answer).toBeDefined());
    expect(screen.getByRole('button', { name: 'Creating...' }).hasAttribute('disabled')).toBe(true); // still while it is held
    answer!({ status: 201, body: { key: DEMO_KEY, api_key: { id: 'k2', project: 'demo', name: 'agent-2', role: 'change', prefix: DEMO_KEY.slice(0, 12), created_at: '2026-11-25T00:00:00Z' } } });
    expect(await screen.findByText(DEMO_KEY)).toBeTruthy();
  });

  it('a taken name shows its own message', async () => {
    const taken: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'key "agent-1" exists' } } }),
    };
    const { user } = renderWithApp({ routes: [taken, ...agentFixtures()], hash: '#/keys/connect' });
    const name = await screen.findByLabelText('Name');
    await user.type(name, 'agent-1');
    await user.type(screen.getByLabelText('Note (optional)'), 'for the release agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    const note = await screen.findByText('A key named agent-1 already exists. Choose another name.');
    expect(name.getAttribute('aria-describedby')).toBe(note.id);
    expect(name.getAttribute('aria-invalid')).toBe('true');
  });

  it("a former name of another key says whose it is", async () => {
    const former: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys',
      reply: () => ({ status: 409, body: { error: { code: 'conflict', message: 'key ci is a former name of key ci-2, and its calls count there; pick another name' } } }),
    };
    const { user } = renderWithApp({ routes: [former, ...agentFixtures()], hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'ci');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(await screen.findByText('Key ci is a former name of key ci-2, and its calls count there. Choose another name.')).toBeTruthy();
  });

  it('shows any other error in the form', async () => {
    const refused: FixtureRoute = {
      method: 'POST', path: '/admin/v1/keys', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key cannot create keys' } } }),
    };
    const { user } = renderWithApp({ routes: [refused, ...agentFixtures()], hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'agent-1');
    await user.type(screen.getByLabelText('Note (optional)'), 'for the release agent');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect((await screen.findByRole('alert')).textContent).toBe('this key cannot create keys');
    expect(screen.getByRole('button', { name: 'Create key' }).hasAttribute('disabled')).toBe(false);
  });

  it('creates a key with an empty note, sent as no header', async () => {
    const { calls, user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'agent-1');
    expect(screen.getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(await screen.findByText(DEMO_KEY)).toBeTruthy();
    const sent = posts(calls);
    expect(sent).toHaveLength(1);
    expect(sent[0].headers).not.toHaveProperty('X-Bobr-Reason');
  });

  it('a bad name or a bad note sends nothing', async () => {
    const { calls, user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'Agent 1');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(screen.getByText(/^Use 1 to 128 lowercase letters/)).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);

    await user.clear(screen.getByLabelText('Name'));
    await user.type(screen.getByLabelText('Name'), 'agent-1');
    await user.type(screen.getByLabelText('Note (optional)'), 'line one');
    // A control character cannot travel in the X-Bobr-Reason header.
    (screen.getByLabelText('Note (optional)') as HTMLInputElement).focus();
    await user.paste('\u0007');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(screen.queryByText(/^Use 1 to 128 lowercase letters/)).toBeNull();
    expect(screen.getByText(/^A request header cannot carry/)).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it('a tab in the note sends nothing, since the server refuses it', async () => {
    const { calls, user } = renderWithApp({ routes: agentFixtures(), hash: '#/keys/connect' });
    await user.type(await screen.findByLabelText('Name'), 'agent-1');
    await user.type(screen.getByLabelText('Note (optional)'), 'line one');
    (screen.getByLabelText('Note (optional)') as HTMLInputElement).focus();
    await user.paste('\tline two');
    await user.click(screen.getByRole('button', { name: 'Create key' }));
    expect(screen.getByText(/^A request header cannot carry/)).toBeTruthy();
    expect(posts(calls)).toHaveLength(0);
  });

  it('a change member sees no key form', async () => {
    renderWithApp({ routes: [me('change'), ...agentFixtures()], hash: '#/keys/connect' });
    expect(await screen.findByText(`${location.origin}/mcp`)).toBeTruthy();
    expect(para('Ask an admin for a change key for your agent.')).toBeTruthy();
    expect(screen.queryByText('Create an agent key')).toBeNull();
    expect(screen.queryByLabelText('Name')).toBeNull();
  });
});
