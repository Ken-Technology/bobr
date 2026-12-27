// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { fixtureTransport } from '../fixtures/transport';
import { SessionProvider } from '../session/session';
import { kit } from './editor.kit';
import { ToastHost } from './Toast';

const entry = (title: string) => kit.find((k) => k.title === title)!;

function draw(title: string, hash: string) {
  setTransport(fixtureTransport(baseFixtures()));
  history.replaceState(null, '', `/${hash}`);
  // The toast host comes first, so it is there when an entry speaks as it mounts.
  render(<SessionProvider><ToastHost />{entry(title).render()}</SessionProvider>);
}

describe('the editor kit entries', () => {
  it('have three entries', () => {
    expect(kit.map((k) => k.title)).toEqual(['Editor on a sheet', 'Editor with a preview', 'Bulk apply toast']);
  });

  it('wait for their button', async () => {
    draw('Editor on a sheet', '#/kit/editor');
    expect(screen.queryByRole('dialog')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'New budget' }));
    expect(await screen.findByRole('dialog', { name: /^New budget/ })).toBeTruthy();
    expect((screen.getByLabelText('Name') as HTMLInputElement).value).toBe('support-cap');
  });

  it('open by themselves when the address asks', async () => {
    draw('Editor with a preview', '#/kit/editor?open=editor-preview');
    expect(await screen.findByRole('dialog', { name: /^New budget/ })).toBeTruthy();
    expect(screen.getByText(/^Calls stop at/)).toBeTruthy();
  });

  it('show the bulk toast when the address asks', async () => {
    draw('Bulk apply toast', '#/kit/editor?open=bulk-toast');
    expect(await screen.findByRole('button', { name: 'Undo all 2' })).toBeTruthy();
  });
});
