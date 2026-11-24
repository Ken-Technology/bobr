// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { ErrorState, Field, Mark, Panel, Segmented } from './kit';

describe('kit', () => {
  it('closes a panel on Escape and on its close button', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Panel title="Call" onClose={onClose}>body</Panel>);
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('says what went wrong', () => {
    const { rerender } = render(<ErrorState error={new ApiError(404, 'not_found', 'GET /admin/v1/spend is not built yet')} />);
    expect(screen.getByText('This server does not have this yet.')).toBeTruthy();
    rerender(<ErrorState error={new ApiError(503, 'unavailable', 'bobr cannot check keys right now; try again')} />);
    expect(screen.getByText('bobr cannot check keys right now; try again')).toBeTruthy();
    rerender(<ErrorState error={new TypeError('Failed to fetch')} onRetry={() => undefined} />);
    expect(screen.getByText('Something went wrong.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('labels a field and describes its error', () => {
    render(<Field label="Reason" error="Say why."><input className="input" /></Field>);
    const input = screen.getByLabelText('Reason');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(input.getAttribute('aria-describedby')!)?.textContent).toBe('Say why.');
  });

  it('marks the chosen segment', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Segmented label="Break down by" value="group" onChange={onChange}
      options={[{ value: 'group', label: 'Group' }, { value: 'model', label: 'Model' }]} />);
    expect(screen.getByRole('button', { name: 'Group' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Model' }));
    expect(onChange).toHaveBeenCalledWith('model');
  });

  it('gives each mark its own mask id', () => {
    const { container } = render(<><Mark size={20} /><Mark size={18} /></>);
    const ids = [...container.querySelectorAll('mask')].map((m) => m.id);
    expect(new Set(ids).size).toBe(2);
    expect(ids.every((id) => /^[A-Za-z0-9_-]+$/.test(id))).toBe(true);
  });
});
