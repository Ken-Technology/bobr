// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useRoute } from '../shell/route';
import { Panel } from './kit';
import { dismissToast, Toast, ToastHost, toast, useToast } from './Toast';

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
// shown is the messages on screen, oldest first.
const shown = () => [...document.querySelectorAll('.toasts .toast-m')].map((m) => m.textContent);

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

  it('stays when its time is Infinity, and keeps a time longer than a browser clock holds', () => {
    host();
    act(() => toast({ message: 'Still exporting', ms: Infinity }));
    act(() => toast({ message: 'A month from now', ms: 2 ** 31 + 5 }));
    act(() => {
      vi.advanceTimersByTime(600_000);
    });
    expect(screen.getByText('Still exporting')).toBeTruthy();
    expect(screen.getByText('A month from now')).toBeTruthy();
    fireEvent.click(within(screen.getByText('Still exporting').closest('.toast') as HTMLElement).getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText('Still exporting')).toBeNull();
  });
});

describe('toasts that wait for the person', () => {
  it('are never pushed out by plain ones: three plain toasts show beside them', () => {
    host();
    act(() => {
      toast({ message: 'undo', action: undo() });
      toast({ message: 'failed', tone: 'fail' });
      for (const m of ['one', 'two', 'three']) toast(m);
    });
    expect(shown()).toEqual(['undo', 'failed', 'one', 'two', 'three']);
    act(() => {
      toast('four');
    });
    expect(shown()).toEqual(['undo', 'failed', 'two', 'three', 'four']);
  });

  it('show five in all: past five the oldest plain one goes first, and the oldest waiting one only when no plain one is left', () => {
    host();
    const wait = (m: string) => act(() => {
      toast({ message: m, tone: 'fail' });
    });
    act(() => {
      for (const m of ['one', 'two', 'three']) toast(m);
    });
    wait('w1');
    wait('w2');
    expect(shown()).toEqual(['one', 'two', 'three', 'w1', 'w2']);
    wait('w3');
    expect(shown()).toEqual(['two', 'three', 'w1', 'w2', 'w3']);
    wait('w4');
    wait('w5');
    expect(shown()).toEqual(['w1', 'w2', 'w3', 'w4', 'w5']);
    wait('w6');
    expect(shown()).toEqual(['w2', 'w3', 'w4', 'w5', 'w6']);
    // A plain one finds no room among five that wait.
    act(() => {
      toast('late');
    });
    expect(shown()).toEqual(['w2', 'w3', 'w4', 'w5', 'w6']);
  });
});

describe('a toast and the keyboard', () => {
  function page() {
    history.replaceState(null, '', '/#/operations');
    return render(
      <>
        <button type="button">Save</button>
        <input aria-label="Name" />
        <ToastHost />
      </>,
    );
  }
  const save = () => screen.getByRole('button', { name: 'Save' });

  it('takes the focus to the first control of the newest toast on F6, and gives it back on F6 or Shift+F6', async () => {
    const user = userEvent.setup();
    page();
    save().focus();
    // With no toast the key is the browser's.
    expect(fireEvent.keyDown(save(), { key: 'F6' })).toBe(true);
    act(() => {
      toast({ message: 'The export did not start.', tone: 'fail' });
      toast({ message: '5 operations now use small-1', action: undo() });
    });
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));
    await user.keyboard('{Shift>}{F6}{/Shift}');
    expect(document.activeElement).toBe(save());
    await user.keyboard('{Shift>}{F6}{/Shift}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(save());
  });

  it('gives the focus back to where it was after Dismiss or the action by key', async () => {
    const run = vi.fn();
    const user = userEvent.setup();
    page();
    const name = screen.getByRole('textbox', { name: 'Name' });
    name.focus();
    act(() => {
      toast({ message: '5 operations now use small-1', action: undo(run) });
    });
    await user.keyboard('{F6}{Enter}');
    expect(run).toHaveBeenCalledTimes(1);
    expect(shown()).toEqual([]);
    expect(document.activeElement).toBe(name);
    act(() => {
      toast('Alert created');
    });
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Dismiss' }));
    await user.keyboard(' ');
    expect(shown()).toEqual([]);
    expect(document.activeElement).toBe(name);
  });

  it('leaves the focus where the action put it', async () => {
    const user = userEvent.setup();
    page();
    screen.getByRole('textbox', { name: 'Name' }).focus();
    act(() => {
      toast({ message: 'Key revoked', action: { label: 'Undo', run: () => save().focus() } });
    });
    await user.keyboard('{F6}{Enter}');
    expect(document.activeElement).toBe(save());
  });

  it('dismisses only the toast the focus is in on Escape, and the key stops there: a panel beside it stays open', async () => {
    const onPanelClose = vi.fn();
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/traces');
    render(
      <>
        <button type="button">Save</button>
        <Panel title="A trace" onClose={onPanelClose}>The panel</Panel>
        <ToastHost />
      </>,
    );
    save().focus();
    act(() => {
      toast({ message: 'The export did not start.', tone: 'fail' });
      toast({ message: '5 operations now use small-1', action: undo() });
    });
    await user.keyboard('{F6}');
    const sent = fireEvent.keyDown(document.activeElement!, { key: 'Escape' });
    expect(sent).toBe(false); // the toast took the key
    expect(shown()).toEqual(['The export did not start.']);
    expect(onPanelClose).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(save());
    // With the focus back on the page, Escape is the panel's again.
    await user.keyboard('{Escape}');
    expect(onPanelClose).toHaveBeenCalledTimes(1);
    expect(shown()).toEqual(['The export did not start.']);
  });

  it('leaves the focus where it is on F6 while a dialog covers the toasts', async () => {
    const user = userEvent.setup();
    page();
    const scrim = document.body.appendChild(document.createElement('div'));
    scrim.className = 'dlg-scrim';
    try {
      save().focus();
      act(() => {
        toast('Alert created');
      });
      await user.keyboard('{F6}');
      expect(document.activeElement).toBe(save());
    } finally {
      scrim.remove();
    }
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

  it('keeps a toast whose time is Infinity when the page changes: its caller takes it away', async () => {
    host('#/traces');
    let id = '';
    act(() => {
      id = toast({ message: 'Exporting 3 traces', ms: Infinity });
    });
    act(() => {
      location.hash = '#/models';
    });
    await waitFor(() => expect(where()).toBe('models?'));
    expect(screen.getByText('Exporting 3 traces')).toBeTruthy();
    // Plain toasts do not push it out either.
    act(() => {
      for (const m of ['one', 'two', 'three', 'four']) toast(m);
    });
    expect(shown()).toEqual(['Exporting 3 traces', 'two', 'three', 'four']);
    act(() => dismissToast(id));
    expect(shown()).toEqual(['two', 'three', 'four']);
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
  it('marks the host as the part of the page that stays live under a modal panel', () => {
    host();
    expect(document.querySelector('.toasts')!.hasAttribute('data-stays-live')).toBe(true);
  });

  it('answers with the id of the toast it showed, and dismissToast takes that one away', () => {
    host();
    let first = '';
    let second = '';
    act(() => {
      first = toast({ message: 'Exporting 3 traces', ms: Infinity });
      second = toast({ message: 'The export did not start.', tone: 'fail' });
    });
    expect(first).not.toBe(second);
    act(() => dismissToast(first));
    expect(screen.queryByText('Exporting 3 traces')).toBeNull();
    expect(screen.getByText('The export did not start.')).toBeTruthy();
    // An id that is gone, or never was, changes nothing.
    act(() => dismissToast(first));
    act(() => dismissToast('no such toast'));
    expect(screen.getByText('The export did not start.')).toBeTruthy();
  });

  it('dismisses a toast drawn by itself on Escape, after the handler its caller gave', () => {
    const onDismiss = vi.fn();
    const onKeyDown = vi.fn();
    render(<Toast message="Alert created" onDismiss={onDismiss} onKeyDown={onKeyDown} />);
    fireEvent.keyDown(screen.getByRole('button', { name: 'Dismiss' }), { key: 'Escape' });
    expect(onKeyDown).toHaveBeenCalledTimes(1);
    expect(onDismiss).toHaveBeenCalledTimes(1);
    fireEvent.keyDown(screen.getByRole('button', { name: 'Dismiss' }), { key: 'a' });
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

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
