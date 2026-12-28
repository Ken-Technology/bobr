// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// useBehalf: the object editor's On behalf of rule, field and problem, for a write outside the editor.
import { describe, expect, it } from 'vitest';
import { useState } from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, ApiError, setTransport } from '../api/client';
import type { Principal } from '../api/types';
import { baseFixtures } from '../fixtures/base';
import { fixtureTransport } from '../fixtures/transport';
import { SessionProvider } from '../session/session';
import { BEHALF_HINT, isChangeKey, NO_BEHALF, useBehalf } from './ObjectEditor';

const KEY: Principal = { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' };
const PERSON: Principal = { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'change' };
const ADMIN_KEY: Principal = { project: 'demo', name: 'deploy', kind: 'key', role: 'admin' };

// Write is a one-click write: Write checks the field and says what it would send, Refused answers as a
// server that asks for X-Bobr-On-Behalf-Of.
function Write() {
  const behalf = useBehalf();
  const [said, setSaid] = useState('');
  return (
    <>
      {behalf.field}
      <button type="button" onClick={() => setSaid(behalf.check() ? `sends ${behalf.value ?? 'none'}, dry run ${behalf.dry ?? 'none'}` : 'refused')}>Write</button>
      <button type="button" onClick={() => setSaid(String(behalf.failed(new ApiError(400, 'invalid', 'X-Bobr-On-Behalf-Of is required for a change key: name the person or issue the change is for'))))}>Refused</button>
      <button type="button" onClick={() => setSaid(String(behalf.failed(new ApiError(409, 'conflict', 'alert a is at version 8, not 7'))))}>Conflict</button>
      <button type="button" onClick={() => setSaid(String(behalf.failed(new ApiError(400, 'invalid', BAD_VALUE))))}>Bad value</button>
      <p role="status">{said}</p>
    </>
  );
}

async function setup(me: Principal) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([{ method: 'GET', path: '/admin/v1/me', reply: () => ({ body: me }) }, ...baseFixtures()]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  render(<SessionProvider><Write /></SessionProvider>);
  await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/me')).toBe(true));
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
  return userEvent.setup();
}

const BAD_VALUE = 'X-Bobr-On-Behalf-Of must be at most 1000 bytes of valid UTF-8, with no control characters';
const status = () => screen.getByRole('status').textContent;
const noteOf = (input: HTMLElement) => document.getElementById(input.getAttribute('aria-describedby')!)!.textContent;

describe('useBehalf', () => {
  it('isChangeKey is a change key alone: not a person, not an admin key', () => {
    expect(isChangeKey(KEY)).toBe(true);
    expect(isChangeKey(PERSON)).toBe(false);
    expect(isChangeKey(ADMIN_KEY)).toBe(false);
    expect(isChangeKey(undefined)).toBe(false);
  });

  it('asks a change key, refuses without it with the problem under the field, and sends it', async () => {
    const user = await setup(KEY);
    const field = screen.getByLabelText('On behalf of');
    expect(field.getAttribute('aria-required')).toBe('true');
    expect(noteOf(field)).toBe(BEHALF_HINT);
    await user.click(screen.getByRole('button', { name: 'Write' }));
    expect(status()).toBe('refused');
    expect(noteOf(field)).toBe(NO_BEHALF);
    expect(field.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(field);
    await user.type(field, ' OPS-142 ');
    // Typing clears the problem.
    expect(noteOf(field)).toBe(BEHALF_HINT);
    await user.click(screen.getByRole('button', { name: 'Write' }));
    expect(status()).toBe('sends OPS-142, dry run Checked from the app');
  });

  it('never breaks its example ticket id in two: a narrow dialog wraps the hint before "OPS-142", not inside it', () => {
    // A browser may break a line after a hyphen. A word joiner after it takes that break away and draws nothing,
    // so the id reads as it always did and stays on one line in a 380px dialog.
    expect(BEHALF_HINT).toBe('The person or issue you make this change for, such as OPS-\u2060142.');
    expect(BEHALF_HINT.replace('\u2060', '')).toBe('The person or issue you make this change for, such as OPS-142.');
    // No hyphen in it is followed by a place a line may break.
    expect(BEHALF_HINT).not.toMatch(/-(?!\u2060)\S/);
  });

  it('refuses a value that cannot travel in a header', async () => {
    const user = await setup(KEY);
    const field = screen.getByLabelText('On behalf of');
    await user.type(field, 'x'.repeat(1001));
    await user.click(screen.getByRole('button', { name: 'Write' }));
    expect(status()).toBe('refused');
    expect(noteOf(field)).not.toBe(BEHALF_HINT);
  });

  it('shows the server\'s word under a filled field it refused', async () => {
    const user = await setup(KEY);
    const field = screen.getByLabelText('On behalf of');
    await user.type(field, 'OPS-142');
    await user.click(screen.getByRole('button', { name: 'Bad value' }));
    expect(status()).toBe('true');
    expect(noteOf(field)).toBe(BAD_VALUE);
    expect(field.getAttribute('aria-invalid')).toBe('true');
    await waitFor(() => expect(document.activeElement).toBe(field));
  });

  it('asks a person nothing, until the server asks', async () => {
    const user = await setup(PERSON);
    expect(screen.queryByLabelText('On behalf of')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Write' }));
    expect(status()).toBe('sends none, dry run none');
    await user.click(screen.getByRole('button', { name: 'Conflict' }));
    expect(status()).toBe('false');
    expect(screen.queryByLabelText('On behalf of')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Refused' }));
    expect(status()).toBe('true');
    const field = screen.getByLabelText('On behalf of');
    expect(noteOf(field)).toBe(NO_BEHALF);
    await waitFor(() => expect(document.activeElement).toBe(field));
  });
});
