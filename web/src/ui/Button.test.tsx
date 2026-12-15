// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Button } from './kit';

describe('Button held', () => {
  it('holds without a spinner, and leaves disabled to the button that is not allowed', async () => {
    const onClick = vi.fn();
    const user = userEvent.setup();
    const { container, rerender } = render(<Button held onClick={onClick}>Cancel</Button>);
    const button = screen.getByRole('button', { name: 'Cancel' });
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(button.hasAttribute('aria-busy')).toBe(false);
    expect(container.querySelector('.btn-spin')).toBeNull();
    await user.click(button);
    expect(onClick).not.toHaveBeenCalled();

    rerender(<Button held disabled onClick={onClick}>Cancel</Button>);
    expect((button as HTMLButtonElement).disabled).toBe(true);
  });

  it('keeps the focus while held, and does not send its form', async () => {
    const onSubmit = vi.fn((e: { preventDefault(): void }) => e.preventDefault());
    const user = userEvent.setup();
    render(
      <form onSubmit={onSubmit}>
        <input aria-label="Name" />
        <Button type="submit" held>Save</Button>
      </form>,
    );
    await user.click(screen.getByRole('textbox', { name: 'Name' }));
    await user.keyboard('{Enter}');
    const button = screen.getByRole('button', { name: 'Save' });
    await user.click(button);
    expect(onSubmit).not.toHaveBeenCalled();
    expect((button as HTMLButtonElement).disabled).toBe(false);
    expect(document.activeElement).toBe(button);
  });

  it('passes an aria-disabled of its own through when it is not held', () => {
    render(<Button aria-disabled>Move</Button>);
    expect(screen.getByRole('button', { name: 'Move' }).getAttribute('aria-disabled')).toBe('true');
    render(<Button>Stay</Button>);
    expect(screen.getByRole('button', { name: 'Stay' }).hasAttribute('aria-disabled')).toBe(false);
  });
});
