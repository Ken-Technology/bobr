// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, within } from '@testing-library/react';
import { renderWithApp } from '../../test/render';
import { AGENT_TRACE, fixtures } from './fixtures';

describe('trace view', () => {
  it('draws the six spans as a tree, the failed one marked', async () => {
    renderWithApp({ routes: fixtures, hash: `#/traces/t/${AGENT_TRACE}` });
    const tree = await screen.findByRole('list', { name: 'Spans' });
    const rows = within(tree).getAllByRole('listitem');
    expect(rows.map((r) => r.querySelector('.tv-name')?.textContent)).toEqual([
      'invoke_agent support-bot', 'chat', 'execute_tool lookup_order', 'retrieval', 'execute_tool refund', 'chat',
    ]);
    expect(rows.map((r) => r.style.getPropertyValue('--depth'))).toEqual(['0', '1', '1', '1', '1', '1']);
    expect(rows.map((r) => r.classList.contains('failed'))).toEqual([false, false, false, false, true, false]);
    expect(within(rows[4]).getByText('error').className).toContain('fail');
    expect(within(rows[1]).getByText('generation')).toBeTruthy();
    expect(within(rows[1]).getByText('800 ms')).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'invoke_agent support-bot' })).toBeTruthy();
    const meta = document.querySelector<HTMLElement>('.tv-meta')!;
    expect(within(meta).getByText('6 spans')).toBeTruthy();
    expect(within(meta).getByText('2.0 s')).toBeTruthy();
    expect(within(meta).getByText('error').className).toContain('fail');
  });

  it('shows the 404 of a trace that is not stored', async () => {
    renderWithApp({ routes: fixtures, hash: '#/traces/t/1af7651916cd43dd8448eb211c80319c' });
    expect(await screen.findByText('trace 1af7651916cd43dd8448eb211c80319c is not stored')).toBeTruthy();
  });

  it('opens a trace by its id', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/traces' });
    const open = await screen.findByRole('button', { name: 'Open' });
    expect((open as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByLabelText('Trace id'), AGENT_TRACE.toUpperCase());
    await user.click(open);
    expect(location.hash).toBe(`#/traces/t/${AGENT_TRACE}`);
    expect(await screen.findByRole('list', { name: 'Spans' })).toBeTruthy();
  });
});
