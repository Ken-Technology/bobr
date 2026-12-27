// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { CLIENT_LABEL, clientLabel } from './clients';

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
