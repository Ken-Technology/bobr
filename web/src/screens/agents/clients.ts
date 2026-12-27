// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The clients a key can be made for: what a key's `client` holds, and the words a list shows for it. Connect an
// agent offers these; a key made elsewhere (the CLI, the API) may hold any other slug.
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
