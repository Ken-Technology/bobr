// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The clients a key can be made for: what a key's `client` holds, the words and the icon a list shows for it,
// and what Connect an agent hands each one: its card in the grid, its config files and the sentences of its
// sheet. A key made elsewhere (the CLI, the API) may hold any other slug.
import type { Role4Key } from '../../api/types';
import { lookup } from '../../lib/lookup';
import type { IconName } from '../../ui/Icon';

export const CLIENT_LABEL: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  cursor: 'Cursor',
  opencode: 'opencode',
  mcp: 'MCP client',
  'openai-sdk': 'OpenAI SDK',
};

// clientLabel is a client's words; an unknown one reads as its slug, and none as nothing. The slug is any the
// server takes, so the table is read by its own entries only: a client named constructor is that name.
export function clientLabel(client: string | undefined): string | undefined {
  return client ? lookup(CLIENT_LABEL, client) ?? client : undefined;
}

// CLIENT_ICON is the icon before a client's words; a client bobr does not know has the plug of any connection.
// Each client has a mark of its own from the kit's set, so no two cards of the grid and no two rows of the list
// tell their clients apart by words alone: the terminal is Claude Code's, the one client connected by a command,
// and opencode, an agent with no one place it runs in, has the agent's mark.
const CLIENT_ICON: Record<string, IconName> = {
  'claude-code': 'terminal', codex: 'code', cursor: 'cursor', opencode: 'bot', mcp: 'plug', 'openai-sdk': 'braces',
};

export function clientIcon(client: string): IconName {
  return lookup(CLIENT_ICON, client) ?? 'plug';
}

// The presets of `bobr skills install --agent`, in their order: skillset.Agents in internal/skillset/skillset.go.
export const PRESETS = ['claude', 'codex', 'cursor', 'opencode', 'gemini'] as const;
export type Preset = (typeof PRESETS)[number];

// presetClient is a preset's words and icon: those of the client it is for, and the command's own for the one agent
// that is no client a key is made for. The presets are the command's list, not the grid's: it has no MCP client and
// no SDK, and it has Gemini CLI.
export function presetClient(p: Preset): { title: string; icon: IconName } {
  const slug = p === 'claude' ? 'claude-code' : p;
  return { title: lookup(CLIENT_LABEL, slug) ?? 'Gemini CLI', icon: clientIcon(slug) };
}

export interface ConnectClient {
  slug: string;
  title: string; // its card in the grid
  sheet: string; // its sheet's title
  hint: string;
  icon: IconName;
  role: Role4Key; // the role the sheet starts on
  where?: string; // the sentence over the config; a client without one has no Config section
  // The tabs after the first. filename is the file's path, only where the tab's label is not the whole of it.
  tabs: { value: string; label: string; filename?: string; code: string }[];
  // The client's own command that adds the server, on one line, for a client that has one. The first tab is then
  // "Command": the line that sets the key, then this, joined as one command, so one copy connects the client. It
  // never holds the key.
  command?: string;
  skills?: Preset; // a client that speaks MCP installs the skills with this preset
  start: string; // the sentence over the wait
}

// The first tab of every config: the one place the key is filled in. Each file below reads it from BOBR_KEY
// where the agent runs, so the key is never in a file of the project or on a command line that a shell or a
// client keeps (docs/mcp.md).
export const ENV_TAB = { value: 'env', label: 'Shell', code: 'export BOBR_KEY={{key}}' } as const;

// firstTab is the first tab of a client's config. With a command of its own it is "Command": one command of two
// lines to copy, the line that sets the key and, after its &&, the client's command, which reads the key from
// BOBR_KEY. The second line is indented as the rest of the first, and neither ends in a backslash: where the
// sheet is too narrow for a line it wraps it, and the copy still has two. The tab keeps the Shell tab's value, so
// it is still the one tab that holds the key.
export function firstTab(c: Pick<ConnectClient, 'command'>): { value: string; label: string; code: string } {
  return c.command ? { value: ENV_TAB.value, label: 'Command', code: `${ENV_TAB.code} &&\n  ${c.command}` } : ENV_TAB;
}

const json = (o: unknown) => JSON.stringify(o, null, 2);
const ask = (who: string) => `Start ${who} and ask it for anything that goes through bobr.`;

// One client per card of the grid, in its order. {{mcp}} is the MCP server's address and {{base}} the
// gateway's. Each MCP file is the HTTP form of the client's section in docs/mcp.md.
export const CLIENTS: ConnectClient[] = [
  // https://code.claude.com/docs/en/mcp. Not `claude mcp add --header "Authorization: Bearer <key>"`: that puts
  // the key on the command line and in ~/.claude.json in plain text (docs/mcp.md). The command here is the
  // project-scope form, which writes the .mcp.json entry of the file tab: the header holds ${BOBR_KEY} as
  // written (the single quotes keep the shell from expanding it), and Claude Code expands it itself.
  {
    slug: 'claude-code', title: 'Claude Code', sheet: 'Connect Claude Code', icon: clientIcon('claude-code'), role: 'change', skills: 'claude',
    hint: 'A key and the MCP server, as one command or in .mcp.json.',
    where: 'Run the command at the project root, or put the file there. The address and the key are filled in.',
    command: "claude mcp add --transport http --scope project bobr {{mcp}} --header 'Authorization: Bearer ${BOBR_KEY}'",
    tabs: [{ value: 'file', label: '.mcp.json', code: json({ mcpServers: { bobr: { type: 'http', url: '{{mcp}}', headers: { Authorization: 'Bearer ${BOBR_KEY}' } } } }) }],
    start: ask('Claude Code'),
  },
  // https://developers.openai.com/codex/mcp
  {
    slug: 'codex', title: 'Codex', sheet: 'Connect Codex', icon: clientIcon('codex'), role: 'change', skills: 'codex',
    hint: 'A key and the MCP server, in ~/.codex/config.toml.',
    where: 'Set the key where Codex runs, and add the block to its config.',
    tabs: [{ value: 'file', label: 'config.toml', filename: '~/.codex/config.toml', code: '[mcp_servers.bobr]\nurl = "{{mcp}}"\nbearer_token_env_var = "BOBR_KEY"' }],
    start: ask('Codex'),
  },
  // https://cursor.com/docs/mcp
  {
    slug: 'cursor', title: 'Cursor', sheet: 'Connect Cursor', icon: clientIcon('cursor'), role: 'change', skills: 'cursor',
    hint: 'A key and the MCP server, in .cursor/mcp.json.',
    where: 'Set the key where Cursor runs, and put the file in the project.',
    tabs: [{ value: 'file', label: 'mcp.json', filename: '.cursor/mcp.json', code: json({ mcpServers: { bobr: { url: '{{mcp}}', headers: { Authorization: 'Bearer ${env:BOBR_KEY}' } } } }) }],
    start: ask('Cursor'),
  },
  // https://opencode.ai/docs/mcp-servers/
  {
    slug: 'opencode', title: 'opencode', sheet: 'Connect opencode', icon: clientIcon('opencode'), role: 'change', skills: 'opencode',
    hint: 'A key and the MCP server, in opencode.json.',
    where: 'Set the key where opencode runs, and put the file in the project.',
    tabs: [{
      value: 'file', label: 'opencode.json',
      code: json({ $schema: 'https://opencode.ai/config.json', mcp: { servers: { bobr: { type: 'remote', url: '{{mcp}}', oauth: false, headers: { Authorization: 'Bearer {env:BOBR_KEY}' } } } } }),
    }],
    start: ask('opencode'),
  },
  {
    slug: 'mcp', title: 'Any MCP client', sheet: 'Connect an MCP client', icon: clientIcon('mcp'), role: 'change', skills: 'claude',
    hint: "A key and the MCP server's address to paste where the client asks.",
    where: 'The server speaks Streamable HTTP and takes the key as a static header.',
    tabs: [{ value: 'http', label: 'HTTP', code: 'POST {{mcp}}\nAuthorization: Bearer $BOBR_KEY' }],
    start: 'Connect the client and ask it for anything that goes through bobr.',
  },
  {
    slug: 'openai-sdk', title: 'OpenAI-compatible SDK', sheet: 'Connect an OpenAI-compatible SDK', icon: clientIcon('openai-sdk'), role: 'call',
    hint: 'A key and the gateway address to set as the base URL.',
    where: 'Set the key where the app runs, and point the SDK at the gateway.',
    tabs: [
      { value: 'python', label: 'Python', code: 'import os\nfrom openai import OpenAI\n\nclient = OpenAI(base_url="{{base}}/v1", api_key=os.environ["BOBR_KEY"])' },
      { value: 'ts', label: 'TypeScript', code: 'import OpenAI from "openai";\n\nconst client = new OpenAI({ baseURL: "{{base}}/v1", apiKey: process.env.BOBR_KEY });' },
    ],
    start: 'Run the app and make one call.',
  },
];

// JUST_A_KEY is the grid's scratch card: a key with no client, used wherever its owner likes.
export const JUST_A_KEY: ConnectClient = {
  slug: 'key', title: 'Just a key', sheet: 'New key', icon: 'key', role: 'call', tabs: [],
  hint: 'Name it, pick its role and use it where you like.', start: 'Make one call with the key.',
};

// clientOf is the client an address names, or undefined for none: the grid alone.
export function clientOf(slug: string | null): ConnectClient | undefined {
  return [...CLIENTS, JUST_A_KEY].find((c) => c.slug === slug);
}

// suggestName is the name a new agent's sheet starts with: the client and who connects it, "claude-code-ana".
export function suggestName(slug: string, principal: string): string {
  if (slug === JUST_A_KEY.slug) return 'agent-key';
  const who = principal.split('@')[0].toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '');
  return who ? `${slug}-${who}` : slug;
}
