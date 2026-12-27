// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useRoute } from '../shell/route';
import { Toast, ToastHost, toast, useToast } from './Toast';

// Where says the address the app draws, so a test can wait for a change of it to arrive.
function Where() {
  const r = useRoute();
  return <span data-testid="where">{[r.path, ...r.rest].join('/')}?{r.query.toString()}</span>;
}
const where = () => screen.getByTestId('where').textContent;

function host(hash = '#/operations') {
  history.replaceState(null, '', `/${hash}`);
  return render(<><ToastHost /><Where /></>);
}
const undo = (run: () => void = () => undefined) => ({ label: 'Undo', run });

describe('a toast and the clock', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('says what happened, as a status, and leaves after 4 seconds', () => {
    host();
    act(() => toast('Alert created'));
    const el = screen.getByRole('status');
    expect(el.textContent).toBe('Alert created');
    expect(el.className).toBe('toast');
    expect(el.parentElement!.className).toBe('toasts');
    act(() => {
      vi.advanceTimersByTime(3999);
    });
    expect(screen.getByText('Alert created')).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(screen.queryByText('Alert created')).toBeNull();
  });

  it('keeps to the time it is given, with an action too', () => {
    host();
    act(() => toast({ message: 'Copied', ms: 1000 }));
    act(() => toast({ message: 'Moved to Done', action: undo(), ms: 2000 }));
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByText('Copied')).toBeNull();
    expect(screen.getByText('Moved to Done')).toBeTruthy();
    act(() => {
      vi.advanceTimersByTime(1000);
    });
    expect(screen.queryByText('Moved to Done')).toBeNull();
  });

  it('stops the clock while the pointer is on it or the focus is in it', () => {
    host();
    act(() => toast('Alert created'));
    const el = screen.getByRole('status');
    fireEvent.mouseEnter(el);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText('Alert created')).toBeTruthy();
    fireEvent.mouseLeave(el);
    fireEvent.focus(screen.getByRole('button', { name: 'Dismiss' }));
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText('Alert created')).toBeTruthy();
    fireEvent.blur(screen.getByRole('button', { name: 'Dismiss' }));
    act(() => {
      vi.advanceTimersByTime(4000);
    });
    expect(screen.queryByText('Alert created')).toBeNull();
  });

  it('keeps the clock stopped while the focus is in it, though the pointer leaves', () => {
    host();
    act(() => toast('Alert created'));
    const el = screen.getByRole('status');
    fireEvent.focus(screen.getByRole('button', { name: 'Dismiss' }));
    fireEvent.mouseEnter(el);
    fireEvent.mouseLeave(el);
    act(() => {
      vi.advanceTimersByTime(60_000);
    });
    expect(screen.getByText('Alert created')).toBeTruthy();
  });

  it('stays when it has an action, and the action runs once and takes it away', () => {
    const run = vi.fn();
    host();
    act(() => toast({ message: '5 operations now use small-1', action: undo(run) }));
    act(() => {
      vi.advanceTimersByTime(600_000);
    });
    const el = screen.getByRole('status');
    expect(el.textContent).toBe('5 operations now use small-1Undo');
    fireEvent.click(screen.getByRole('button', { name: 'Undo' }));
    expect(run).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('5 operations now use small-1')).toBeNull();
  });

  it('goes when it is dismissed, and its action does not run', () => {
    const run = vi.fn();
    host();
    act(() => toast({ message: '5 operations now use small-1', action: undo(run) }));
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText('5 operations now use small-1')).toBeNull();
    expect(run).not.toHaveBeenCalled();
  });

  it('is an alert that stays when something failed', () => {
    host();
    act(() => toast({ message: 'The key was not revoked: the server answered 409.', tone: 'fail' }));
    act(() => {
      vi.advanceTimersByTime(600_000);
    });
    expect(screen.getByRole('alert').className).toBe('toast err');
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('shows the last three, newest last', () => {
    host();
    act(() => {
      for (const m of ['one', 'two', 'three', 'four']) toast(m);
    });
    expect(screen.getAllByRole('status').map((t) => t.textContent)).toEqual(['two', 'three', 'four']);
  });
});

describe('a toast and the page', () => {
  it('leaves with the page when it waits for the person, and a filter is not another page', async () => {
    host('#/operations');
    act(() => toast({ message: '5 operations now use small-1', action: undo() }));
    act(() => toast({ message: 'The export did not start.', tone: 'fail' }));
    act(() => {
      location.hash = '#/operations?q=support';
    });
    await waitFor(() => expect(where()).toBe('operations?q=support'));
    expect(screen.getByText('5 operations now use small-1')).toBeTruthy();
    expect(screen.getByText('The export did not start.')).toBeTruthy();
    act(() => {
      location.hash = '#/models';
    });
    await waitFor(() => expect(where()).toBe('models?'));
    await waitFor(() => expect(screen.queryByText('5 operations now use small-1')).toBeNull());
    expect(screen.queryByText('The export did not start.')).toBeNull();
  });

  it('belongs to the page the address names when it is shown, and a plain one outlives a change of page', async () => {
    host('#/operations');
    act(() => toast('Saved'));
    act(() => {
      location.hash = '#/operations/support.classify';
      toast({ message: 'Operation created', action: undo() });
    });
    await waitFor(() => expect(where()).toBe('operations/support.classify?'));
    expect(screen.getByText('Operation created')).toBeTruthy();
    expect(screen.getByText('Saved')).toBeTruthy();
  });

  it('goes with its host, so the next host starts with none', () => {
    const first = host();
    act(() => toast({ message: 'One', action: undo() }));
    first.unmount();
    host();
    expect(screen.queryByText('One')).toBeNull();
  });
});

describe('the parts', () => {
  it('gives a component the same function', () => {
    function Save() {
      const say = useToast();
      return <button type="button" onClick={() => say('Budget saved')}>Save</button>;
    }
    history.replaceState(null, '', '/#/budgets');
    render(<><Save /><ToastHost /></>);
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(screen.getByRole('status').textContent).toBe('Budget saved');
  });

  it('draws one item by itself, for a page that shows what a toast looks like', () => {
    const onDismiss = vi.fn();
    render(<Toast message="Alert created" onDismiss={onDismiss} data-testid="t" />);
    expect(screen.getByTestId('t').getAttribute('role')).toBe('status');
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });
});
