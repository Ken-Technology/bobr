// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { fillSnippet } from '../../ui/Snippet';
import { CLIENT_LABEL, clientIcon, clientLabel, clientOf, CLIENTS, ENV_TAB, firstTab, JUST_A_KEY, PRESETS, presetClient, suggestName } from './clients';

describe('clients', () => {
  it('names the six clients a key can be made for', () => {
    expect(Object.keys(CLIENT_LABEL)).toEqual(['claude-code', 'codex', 'cursor', 'opencode', 'mcp', 'openai-sdk']);
    expect(clientLabel('claude-code')).toBe('Claude Code');
    expect(clientLabel('openai-sdk')).toBe('OpenAI SDK');
  });

  it('reads an unknown client as its slug, and no client as nothing', () => {
    expect(clientLabel('my-runner')).toBe('my-runner');
    expect(clientLabel(undefined)).toBeUndefined();
    expect(clientLabel('')).toBeUndefined();
  });

  it('keeps every slug inside what a key may store', () => {
    for (const slug of Object.keys(CLIENT_LABEL)) expect(slug).toMatch(/^[a-z0-9][a-z0-9._-]{0,63}$/);
  });
});

describe('the clients of the connect flow', () => {
  it("are the six a key can be made for, in the grid's order, each with its words and its icon", () => {
    expect(CLIENTS.map((c) => c.slug)).toEqual(Object.keys(CLIENT_LABEL));
    expect(CLIENTS.map((c) => c.title)).toEqual(['Claude Code', 'Codex', 'Cursor', 'opencode', 'Any MCP client', 'OpenAI-compatible SDK']);
    for (const c of CLIENTS) expect(c.hint.endsWith('.') && c.start.endsWith('.') && c.tabs.length > 0).toBe(true);
    // A card and a row of the Agents list draw the same mark for a client.
    for (const c of CLIENTS) expect(c.icon).toBe(clientIcon(c.slug));
  });

  it('give each card of the grid a mark of its own: no two clients share an icon, and none has the plug of an unknown one but the MCP client', () => {
    const icons = [...CLIENTS, JUST_A_KEY].map((c) => c.icon);
    expect(new Set(icons).size).toBe(icons.length);
    expect(icons).toEqual(['terminal', 'code', 'cursor', 'bot', 'plug', 'braces', 'key']);
    expect(clientIcon('my-runner')).toBe('plug');
  });

  it('start an MCP client on change with its skills, and an SDK on call without', () => {
    expect(CLIENTS.filter((c) => c.role === 'change').map((c) => c.slug)).toEqual(['claude-code', 'codex', 'cursor', 'opencode', 'mcp']);
    expect(CLIENTS.map((c) => c.skills)).toEqual(['claude', 'codex', 'cursor', 'opencode', 'claude', undefined]);
    expect(clientOf('openai-sdk')?.role).toBe('call');
  });

  it("name the agents the skills' install command takes by the client's own words and mark, and the one that is no client by its own", () => {
    expect(PRESETS.map((p) => [p, presetClient(p).title, presetClient(p).icon])).toEqual([
      ['claude', clientLabel('claude-code'), clientIcon('claude-code')], ['codex', clientLabel('codex'), clientIcon('codex')],
      ['cursor', clientLabel('cursor'), clientIcon('cursor')], ['opencode', clientLabel('opencode'), clientIcon('opencode')], ['gemini', 'Gemini CLI', 'plug'],
    ]);
  });

  it('make a key alone under the words New key has', () => {
    expect([JUST_A_KEY.title, JUST_A_KEY.sheet]).toEqual(['Just a key', 'New key']);
  });

  it('fill the address into every file and never the key', () => {
    const values = { mcp: 'https://bobr.example/mcp', base: 'https://bobr.example', key: 'bobr_secret' };
    for (const c of CLIENTS) {
      for (const t of c.tabs) {
        const text = fillSnippet(t.code, values);
        expect(text).toContain('https://bobr.example');
        expect(text).toContain('BOBR_KEY');
        expect(text).not.toContain('bobr_secret');
        expect(text).not.toContain('{{');
      }
    }
    expect(fillSnippet(ENV_TAB.code, values)).toBe('export BOBR_KEY=bobr_secret');
  });

  it("give Claude Code its one command, which reads the key from BOBR_KEY and never holds it", () => {
    const values = { mcp: 'https://bobr.example/mcp', base: 'https://bobr.example', key: 'bobr_secret' };
    // Project scope: the command writes the .mcp.json entry the file tab shows, where Claude Code expands
    // ${BOBR_KEY} itself. The single quotes keep the shell from expanding it onto the command line. It is one
    // line, with no backslash to break at.
    expect(fillSnippet(clientOf('claude-code')!.command!, values)).toBe("claude mcp add --transport http --scope project bobr https://bobr.example/mcp --header 'Authorization: Bearer ${BOBR_KEY}'");
    // The tab to copy is one command of two lines: the line that sets the key, then, after its &&, the command.
    // The key is in the first line alone.
    const tab = firstTab(clientOf('claude-code')!);
    expect([tab.value, tab.label]).toEqual([ENV_TAB.value, 'Command']);
    expect(fillSnippet(tab.code, values).split('\n')).toEqual([
      'export BOBR_KEY=bobr_secret &&',
      "  claude mcp add --transport http --scope project bobr https://bobr.example/mcp --header 'Authorization: Bearer ${BOBR_KEY}'",
    ]);
    // A client with no command of its own has the line that sets the key alone.
    expect(firstTab(clientOf('codex')!)).toBe(ENV_TAB);
    // What the command writes is what the file tab holds: the same server name, address and header.
    const file = JSON.parse(fillSnippet(clientOf('claude-code')!.tabs[0].code, values)) as { mcpServers: { bobr: { url: string; headers: { Authorization: string } } } };
    expect(file.mcpServers.bobr).toEqual({ type: 'http', url: 'https://bobr.example/mcp', headers: { Authorization: 'Bearer ${BOBR_KEY}' } });
    // No other client has a command today.
    expect(CLIENTS.filter((c) => c.command).map((c) => c.slug)).toEqual(['claude-code']);
  });

  it("keep each client's way of reading the key", () => {
    const file = (slug: string, tab = 0) => clientOf(slug)!.tabs[tab].code;
    expect(JSON.parse(file('claude-code'))).toEqual({ mcpServers: { bobr: { type: 'http', url: '{{mcp}}', headers: { Authorization: 'Bearer ${BOBR_KEY}' } } } });
    expect(file('codex')).toBe('[mcp_servers.bobr]\nurl = "{{mcp}}"\nbearer_token_env_var = "BOBR_KEY"');
    expect(JSON.parse(file('cursor')).mcpServers.bobr.headers.Authorization).toBe('Bearer ${env:BOBR_KEY}');
    expect(JSON.parse(file('opencode')).mcp.servers.bobr.headers.Authorization).toBe('Bearer {env:BOBR_KEY}');
    expect(file('mcp')).toBe('POST {{mcp}}\nAuthorization: Bearer $BOBR_KEY');
    expect(file('openai-sdk')).toContain('base_url="{{base}}/v1"');
  });

  it('know "Just a key", and nothing of an unknown or empty slug', () => {
    expect(clientOf('key')).toBe(JUST_A_KEY);
    expect(JUST_A_KEY.where).toBeUndefined();
    expect(clientOf('')).toBeUndefined();
    expect(clientOf(null)).toBeUndefined();
    expect(clientOf('nope')).toBeUndefined();
  });

  it('suggest a name from the client and the member', () => {
    expect(suggestName('claude-code', 'ana@example.com')).toBe('claude-code-ana');
    expect(suggestName('codex', 'Ana Lee')).toBe('codex-ana-lee');
    expect(suggestName('cursor', '')).toBe('cursor');
    expect(suggestName('key', 'ana@example.com')).toBe('agent-key');
  });
});
