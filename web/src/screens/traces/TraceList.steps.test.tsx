// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the list itself does when the open trace says a step was picked. The trace beside the list is a
// stand-in here that only says so, as the real one (TracePeek.test.tsx) also moves the address itself.
import { describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { summary } from './fixtures_list';

vi.mock('./TracePeek', () => ({
  TracePeek: ({ onStep }: { onStep(id: string): void }) => (
    <div role="group" aria-label="Open trace">
      {['s1', 's2', 's3'].map((id) => <button key={id} type="button" onClick={() => onStep(id)}>{`pick ${id}`}</button>)}
    </div>
  ),
}));

const T1 = summary(1, { name: 'invoke_agent support-bot' });
const routes = [
  { method: 'GET' as const, path: '/admin/v1/traces', reply: () => ({ body: { traces: [T1] } }) },
  { method: 'GET' as const, path: '/admin/v1/views', reply: () => ({ body: { views: [] } }) },
];
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');

describe('trace list: a step of the open trace', () => {
  it('a step pick replaces the address: three picks add no history entry, and Back closes the trace', async () => {
    // The list first, then the trace as a row press opens it: one entry each.
    const { user } = renderWithApp({ routes, hash: '#/traces' });
    await screen.findByText('invoke_agent support-bot');
    window.location.hash = `#/traces?peek=${T1.trace_id}&tab=output`;
    const open = within(await screen.findByRole('group', { name: 'Open trace' }));
    const before = history.length;
    for (const id of ['s1', 's2', 's3']) {
      await user.click(open.getByRole('button', { name: `pick ${id}` }));
      await waitFor(() => expect(hashQuery().get('span')).toBe(id));
      // The trace stays open at the new step, and the step starts at its first tab.
      expect(hashQuery().get('peek')).toBe(T1.trace_id);
      expect(hashQuery().get('tab')).toBeNull();
      expect(history.length, id).toBe(before);
    }
    history.back();
    await waitFor(() => expect(location.hash).toBe('#/traces'));
    expect(screen.queryByRole('group', { name: 'Open trace' })).toBeNull();
  });
});
