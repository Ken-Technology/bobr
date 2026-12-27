// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useRoute } from '../shell/route';
import { landing, Panel } from './kit';
import { dismissToast, Toast, ToastHost, toast, toastShown, useToast } from './Toast';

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

  it('draws a link after its sentence, before Undo, and waits for the person as it does with an action', () => {
    const run = vi.fn();
    host();
    let id = '';
    act(() => {
      id = toast({ message: 'Dismissed the item.', link: { label: 'Review switch', href: '#/replace?from=small-1' }, action: undo(run) });
    });
    const el = screen.getByRole('status');
    const link = within(el).getByRole('link', { name: 'Review switch' });
    expect([link.className, link.getAttribute('href')]).toEqual(['toast-l', '#/replace?from=small-1']);
    // In the toast's order: the sentence, the link, the button, Dismiss.
    expect([...el.children].map((c) => c.className || c.tagName.toLowerCase()).slice(1)).toEqual(['toast-m', 'toast-l', 'btn out sm', 'ibtn']);
    expect(run).not.toHaveBeenCalled();
    // A link alone keeps the toast too: four seconds is no time to read where it leads.
    act(() => dismissToast(id));
    act(() => {
      toast({ message: 'Added the model small-2.', link: { label: 'Open the model', href: '#/models/small-2' } });
    });
    act(() => {
      vi.advanceTimersByTime(600_000);
    });
    expect(screen.getByRole('link', { name: 'Open the model' })).toBeTruthy();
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
    // A plain one still shows among five that wait, as a sixth, and pushes none of them out.
    act(() => {
      toast('late');
    });
    expect(shown()).toEqual(['w2', 'w3', 'w4', 'w5', 'w6', 'late']);
  });
});

describe('the newest toast', () => {
  it('shows though five toasts wait: a plain one is a sixth for its four seconds, and pushes none of them out', () => {
    vi.useFakeTimers();
    try {
      host();
      act(() => {
        for (const m of ['w1', 'w2', 'w3', 'w4', 'w5']) toast({ message: m, action: undo() });
      });
      act(() => toast('Saved the view failed-traces.'));
      expect(shown()).toEqual(['w1', 'w2', 'w3', 'w4', 'w5', 'Saved the view failed-traces.']);
      // The next plain one takes the place of the first plain one, not of a toast that waits.
      act(() => toast('Copied the project name.'));
      expect(shown()).toEqual(['w1', 'w2', 'w3', 'w4', 'w5', 'Copied the project name.']);
      act(() => {
        vi.advanceTimersByTime(4000);
      });
      expect(shown()).toEqual(['w1', 'w2', 'w3', 'w4', 'w5']);
    } finally {
      vi.useRealTimers();
    }
  });

  it.each([Number.NaN, 0, -5])('shows for the usual four seconds when its time is %s', (ms) => {
    vi.useFakeTimers();
    try {
      host();
      act(() => toast({ message: 'Copied the project name.', ms }));
      expect(shown()).toEqual(['Copied the project name.']);
      act(() => {
        vi.advanceTimersByTime(3999);
      });
      expect(shown()).toEqual(['Copied the project name.']);
      act(() => {
        vi.advanceTimersByTime(1);
      });
      expect(shown()).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });

  it('waits when it has an action and a time that is no time', () => {
    vi.useFakeTimers();
    try {
      host();
      act(() => toast({ message: 'Moved 5 operations to small-1.', action: undo(), ms: Number.NaN }));
      act(() => {
        vi.advanceTimersByTime(60_000);
      });
      expect(shown()).toEqual(['Moved 5 operations to small-1.']);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('a toast over an open sheet', () => {
  // jsdom lays nothing out: the sheet's scrolling body is given the box a browser would give it.
  function sheet(bodyBottom: number) {
    const el = document.createElement('div');
    el.innerHTML = '<div class="panel modal sht" role="dialog"><div class="pbody"><div class="sht-body"></div><div class="sht-foot">Name is required.</div></div></div>';
    el.querySelector<HTMLElement>('.sht-body')!.getBoundingClientRect = () => ({ bottom: bodyBottom } as DOMRect);
    return el;
  }
  const stack = () => document.querySelector<HTMLElement>('.toasts')!;

  it('sits over what the sheet holds under its scrolling body, so it never covers the error line or the footer', async () => {
    host();
    act(() => toast({ message: 'Edited 2 alerts.', action: undo() }));
    expect(stack().style.bottom).toBe('');
    // The window is 768px tall: a body that ends at 680 leaves 88px of footer and gap under it.
    const el = sheet(680);
    act(() => {
      document.body.append(el);
    });
    await waitFor(() => expect(stack().style.bottom).toBe('100px'));
    // The footer grows by a line of error.
    el.querySelector<HTMLElement>('.sht-body')!.getBoundingClientRect = () => ({ bottom: 640 } as DOMRect);
    act(() => {
      el.querySelector('.sht-foot')!.append(' Limit is required.');
    });
    await waitFor(() => expect(stack().style.bottom).toBe('140px'));
    act(() => el.remove());
    await waitFor(() => expect(stack().style.bottom).toBe(''));
  });

  it('is placed as the toast is shown when the sheet was open already, and takes the topmost sheet', () => {
    host();
    const under = sheet(700);
    const over = sheet(760);
    document.body.append(under, over);
    try {
      act(() => toast('Saved the view failed-traces.'));
      // 768 - 760 is the 8px a sheet keeps from the window, and 12px more is the usual 20px.
      expect(stack().style.bottom).toBe('20px');
    } finally {
      under.remove();
      over.remove();
    }
  });
});

describe('what a toast\'s action opens', () => {
  function page(row = true) {
    history.replaceState(null, '', '/#/alerts');
    return render(
      <>
        <main>
          <h1>Alerts</h1>
          <table><tbody>{row && <tr tabIndex={0}><td>old-check</td></tr>}</tbody></table>
        </main>
        <ToastHost />
        <Where />
      </>,
    );
  }
  const opens = (close: () => void) => <Panel modal title="Undo the edit" onClose={close}><button type="button" onClick={close}>Put it back</button></Panel>;

  it('is drawn by the host, so it opens in place whoever showed the toast, and the toast goes', async () => {
    const run = vi.fn();
    const user = userEvent.setup();
    page();
    act(() => toast({ message: 'Edited 2 alerts.', action: { label: 'Undo all 2', run, opens } }));
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    expect(run).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('dialog', { name: 'Undo the edit' })).toBeTruthy();
    expect(shown()).toEqual([]);
    expect(location.hash).toBe('#/alerts');
  });

  it('gives the focus to the first row of the page when it closes and nothing else had it', async () => {
    const user = userEvent.setup();
    page();
    act(() => toast({ message: 'Edited 2 alerts.', action: { label: 'Undo all 2', run: () => undefined, opens } }));
    await user.keyboard('{F6}{Enter}');
    const dialog = screen.getByRole('dialog', { name: 'Undo the edit' });
    await user.click(within(dialog).getByRole('button', { name: 'Put it back' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('row'));
  });

  it('gives it to the main heading of a page with no row to take it', async () => {
    const user = userEvent.setup();
    page(false);
    act(() => toast({ message: 'Edited 2 alerts.', action: { label: 'Undo all 2', run: () => undefined, opens } }));
    await user.keyboard('{F6}{Enter}');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Alerts' }));
  });

  it('lands where a closing panel lands: on the link of a kit table\'s first row, and past a row that is hidden', async () => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/alerts');
    render(
      <>
        <main>
          <header className="hdr"><h1 className="title">Alerts</h1></header>
          <table className="dtbl">
            <tbody>
              <tr className="dtbl-row" hidden><td><a className="dtbl-link" href="#/alerts/gone">gone-check</a></td></tr>
              <tr className="dtbl-row"><td><a className="dtbl-link" href="#/alerts/old-check">old-check</a></td></tr>
            </tbody>
          </table>
        </main>
        <ToastHost />
      </>,
    );
    act(() => toast({ message: 'Edited 2 alerts.', action: { label: 'Undo all 2', run: () => undefined, opens } }));
    await user.keyboard('{F6}{Enter}');
    await user.click(within(screen.getByRole('dialog', { name: 'Undo the edit' })).getByRole('button', { name: 'Put it back' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    // The kit's rows take no focus themselves: the row's link does, as when a side panel closes over this page.
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'old-check' }));
    expect(landing()).toBe(screen.getByRole('link', { name: 'old-check' }));
  });

  it('closes with the screen it was opened on', async () => {
    const user = userEvent.setup();
    page();
    act(() => toast({ message: 'Edited 2 alerts.', action: { label: 'Undo all 2', run: () => undefined, opens } }));
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    act(() => {
      location.hash = '#/models';
    });
    await waitFor(() => expect(where()).toBe('models?'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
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

  it('gives the focus back to where it was when Escape dismisses the toast it is in', async () => {
    const user = userEvent.setup();
    page();
    const name = screen.getByRole('textbox', { name: 'Name' });
    name.focus();
    act(() => {
      toast({ message: 'The export did not start.', tone: 'fail' });
    });
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Dismiss' }));
    await user.keyboard('{Escape}');
    expect(shown()).toEqual([]);
    expect(document.activeElement).toBe(name);
  });

  it('never leaves the focus on the body after Escape: with nowhere to give it back to, it goes to the page', async () => {
    const user = userEvent.setup();
    history.replaceState(null, '', '/#/operations');
    function Page({ rows }: { rows: boolean }) {
      return (
        <>
          <main>
            <h1>Operations</h1>
            <table><tbody>{rows && <tr tabIndex={0}><td>support.reply</td></tr>}</tbody></table>
          </main>
          <ToastHost />
        </>
      );
    }
    const { rerender } = render(<Page rows />);
    // The focus is on nothing when the key takes it to the toast, as after a bulk apply.
    expect(document.activeElement).toBe(document.body);
    act(() => {
      toast({ message: 'Moved 5 operations to small-1.', action: undo() });
    });
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));
    await user.keyboard('{Escape}');
    expect(shown()).toEqual([]);
    expect(document.activeElement).toBe(screen.getByRole('row'));
    // What had the focus is gone by the time the toast is dismissed: the page's heading takes it.
    rerender(<Page rows={false} />);
    act(() => (document.activeElement as HTMLElement | null)?.blur());
    act(() => {
      toast({ message: 'Moved 5 operations to small-1.', action: undo() });
    });
    await user.keyboard('{F6}{Escape}');
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Operations' }));
    // F6 back from a toast with nowhere to go back to lands on the page too.
    act(() => (document.activeElement as HTMLElement | null)?.blur());
    act(() => {
      toast({ message: 'Moved 5 operations to small-1.', action: undo() });
    });
    await user.keyboard('{F6}{F6}');
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Operations' }));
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

  it('keeps a letter typed with the focus in it from the page: J on Undo moves no peek', async () => {
    const user = userEvent.setup();
    page();
    const heard: string[] = [];
    const onKey = (e: KeyboardEvent) => heard.push(e.key);
    document.addEventListener('keydown', onKey);
    try {
      act(() => {
        toast({ message: 'Moved 5 operations to small-1.', action: undo() });
      });
      await user.keyboard('{F6}');
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));
      await user.keyboard('jK');
      expect(heard).toEqual(['F6']);
      // A key with Ctrl or Cmd is the app's: the palette still opens from a toast.
      await user.keyboard('{Control>}k{/Control}');
      expect(heard).toContain('k');
      expect(shown()).toEqual(['Moved 5 operations to small-1.']);
    } finally {
      document.removeEventListener('keydown', onKey);
    }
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

  it('stays while a row of the same screen opens and closes, and leaves with the screen', async () => {
    host('#/alerts');
    act(() => toast({ message: 'Edited 2 alerts.', action: undo() }));
    act(() => {
      location.hash = '#/alerts/old-check';
    });
    await waitFor(() => expect(where()).toBe('alerts/old-check?'));
    expect(screen.getByText('Edited 2 alerts.')).toBeTruthy();
    act(() => {
      location.hash = '#/alerts';
    });
    await waitFor(() => expect(where()).toBe('alerts?'));
    expect(screen.getByRole('button', { name: 'Undo' })).toBeTruthy();
    act(() => {
      location.hash = '#/history';
    });
    await waitFor(() => expect(where()).toBe('history?'));
    await waitFor(() => expect(screen.queryByText('Edited 2 alerts.')).toBeNull());
  });

  it('waits for the person without an action when its caller says so, and leaves with the screen', async () => {
    vi.useFakeTimers();
    try {
      host('#/operations/support.answer');
      act(() => toast({ message: 'Operation support.reply is now called support.answer.', wait: true }));
      act(() => {
        vi.advanceTimersByTime(60_000);
      });
      expect(screen.getByRole('status').textContent).toContain('is now called');
      // A time of its own still wins.
      act(() => toast({ message: 'Saved the view failed-traces.', wait: true, ms: 1000 }));
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(shown()).toEqual(['Operation support.reply is now called support.answer.']);
    } finally {
      vi.useRealTimers();
    }
    act(() => {
      location.hash = '#/models';
    });
    await waitFor(() => expect(where()).toBe('models?'));
    await waitFor(() => expect(shown()).toEqual([]));
  });

  it('leaves at the address its caller names, though the screen is the same: a line about one object, at the list', async () => {
    host('#/operations/support.answer');
    const leaves = vi.fn((r: { rest: string[] }) => r.rest[0] !== 'support.answer');
    act(() => toast({ message: 'Renamed operation support.reply to support.answer.', action: undo(), leaves }));
    act(() => toast({ message: 'Edited 2 operations.', action: undo() }));
    // A tab of the object's page is still its page.
    act(() => {
      location.hash = '#/operations/support.answer/changes';
    });
    await waitFor(() => expect(where()).toBe('operations/support.answer/changes?'));
    expect(shown()).toEqual(['Renamed operation support.reply to support.answer.', 'Edited 2 operations.']);
    act(() => {
      location.hash = '#/operations';
    });
    await waitFor(() => expect(where()).toBe('operations?'));
    await waitFor(() => expect(shown()).toEqual(['Edited 2 operations.']));
    expect(leaves).toHaveBeenLastCalledWith(expect.objectContaining({ path: 'operations', rest: [] }));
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

  it('says whether a toast is still on screen', () => {
    host();
    let id = '';
    act(() => {
      id = toast('Copied the project name.');
    });
    expect(toastShown(id)).toBe(true);
    act(() => dismissToast(id));
    expect(toastShown(id)).toBe(false);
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
