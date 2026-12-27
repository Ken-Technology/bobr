// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The clients a key can be made for: what a key's `client` holds, and the words and the icon a list shows for
// it. Connect an agent offers these; a key made elsewhere (the CLI, the API) may hold any other slug.
import type { IconName } from '../../ui/Icon';

export const CLIENT_LABEL: Record<string, string> = {
  'claude-code': 'Claude Code',
  codex: 'Codex',
  cursor: 'Cursor',
  opencode: 'opencode',
  mcp: 'MCP client',
  'openai-sdk': 'OpenAI SDK',
};

// clientLabel is a client's words; an unknown one reads as its slug, and none as nothing.
export function clientLabel(client: string | undefined): string | undefined {
  return client ? CLIENT_LABEL[client] ?? client : undefined;
}

// CLIENT_ICON is the icon before a client's words; a client bobr does not know has the plug of any connection.
const CLIENT_ICON: Record<string, IconName> = {
  'claude-code': 'terminal', codex: 'code', cursor: 'cursor', opencode: 'terminal', mcp: 'plug', 'openai-sdk': 'braces',
};

export function clientIcon(client: string): IconName {
  return CLIENT_ICON[client] ?? 'plug';
}
