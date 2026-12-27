// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../api/client';
import type { Change, ChangeSet } from '../api/types';
import { type BulkResult, undoable } from '../lib/changeSets';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import { SessionProvider } from '../session/session';
import { replaceHash } from '../shell/route';
import { formerWords, leaveNotice, NO_RESULT, renamedWords, usePageNotice } from '../lib/renames';
import { dismissApplied, SetApplied } from './SetApplied';
import { Sheet } from './Sheet';
import { ToastHost } from './Toast';
import { UndoSetDialog } from './UndoSet';

const change = (name: string, before: unknown, after: unknown, more: Partial<Change> = {}): Change => ({
  id: 0, project: 'demo', kind: 'operation', name, version: 6, before, after, reason: '',
  actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z', ...more,
}) as Change;

const SET: ChangeSet = { id: 12, project: 'demo', title: 'Move 2 operations to search', note: '', actor: 'ana@example.com', actor_kind: 'user', size: 2, created_at: '2026-12-15T10:00:00Z' };
const APPLIED: BulkResult = {
  change_set: SET,
  changes: [
    change('support.classify', { group: 'support' }, { group: 'search' }, { id: 201, change_set: 12 }),
    change('agents.plan', { group: 'agents' }, { group: 'search' }, { id: 202, change_set: 12 }),
  ],
};
// undo is what the revert route answers: a dry run with ids 0, else set 15.
const undo = (dry: boolean): BulkResult => ({
  change_set: { ...SET, id: dry ? 0 : 15, title: 'Undo: Move 2 operations to search', revert_of: 12 },
  changes: [
    change('support.classify', { group: 'search' }, { group: 'support' }, { id: dry ? 0 : 301, revert_of: 201 }),
    change('agents.plan', { group: 'search' }, { group: 'agents' }, { id: dry ? 0 : 302, revert_of: 202 }),
  ],
  unchanged: [], warnings: [],
});
const CONFLICT = 'change set 12 cannot be undone as it is: operation agents.plan changed after it (now version 7). Undo with force=true to write their state from before the set anyway.';

let calls: ApiRequest[] = [];
function serve(routes: FixtureRoute[]) {
  calls = [];
  const answer = fixtureTransport(routes);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
}
// changeKey answers GET /admin/v1/me as a change key: the server asks it on whose behalf it writes.
const changeKey: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }),
};
const behalfOf = (r: ApiRequest) => r.headers['X-Bobr-On-Behalf-Of'];
const revert = (reply: FixtureRoute['reply']): FixtureRoute => ({ method: 'POST', path: '/admin/v1/change-sets/12/revert', reply });
const undoes = revert((req) => ({ body: undo(req.query.get('dry_run') === 'true') }));

function open() {
  const onUndone = vi.fn();
  const onClose = vi.fn();
  render(<UndoSetDialog id={12} title="Move 2 operations to search" onClose={onClose} onUndone={onUndone} />);
  return { onUndone, onClose, user: userEvent.setup() };
}

beforeEach(() => serve([undoes]));

describe('UndoSetDialog', () => {
  it('lists what the undo puts back from a dry run, then undoes once with the note', async () => {
    const { onUndone, user } = open();
    expect(screen.getByRole('dialog', { name: 'Undo · Move 2 operations to search' })).toBeTruthy();
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.classify')).toBeTruthy();
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(screen.getByText('Each object goes back to how it was before this change set.')).toBeTruthy();
    expect(screen.getByText('One entry in history')).toBeTruthy();
    expect(calls[0].query.get('dry_run')).toBe('true');
    expect(calls[0].query.get('force')).toBeNull();
    await user.type(screen.getByLabelText('Note (optional)'), 'wrong group');
    await user.click(screen.getByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(onUndone).toHaveBeenCalledTimes(1));
    expect(calls).toHaveLength(2);
    expect(calls[1].query.get('dry_run')).toBeNull();
    expect(calls[1].headers['X-Bobr-Reason']).toBe('wrong group');
    expect(onUndone).toHaveBeenCalledWith(expect.objectContaining({ change_set: expect.objectContaining({ id: 15 }) }));
  });

  it('is a sheet, as the bulk drawer is: Cancel and the filled button are in its title bar, the line about history at its foot', async () => {
    open();
    const dialog = screen.getByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    const panel = dialog.closest('.panel')!;
    expect(panel.classList.contains('sht')).toBe(true);
    const undo = await within(dialog).findByRole('button', { name: 'Undo 2 changes' });
    const bar = panel.querySelector('.ph-acts')!;
    expect(bar.contains(undo)).toBe(true);
    expect(bar.contains(within(dialog).getByRole('button', { name: 'Cancel' }))).toBe(true);
    expect(panel.querySelector('.sht-foot')!.textContent).toBe('One entry in history');
    // No row of buttons under the step.
    expect(panel.querySelector('.bulk-ft')).toBeNull();
  });

  it('names what changed after the set, and Undo anyway asks again with force', async () => {
    serve([revert((req) => (req.query.get('force') === 'true'
      ? { body: undo(req.query.get('dry_run') === 'true') }
      : { status: 409, body: { error: { code: 'conflict', message: CONFLICT } } }))]);
    const { onUndone, user } = open();
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('operation agents.plan changed after it (now version 7).');
    expect(alert.textContent).not.toContain('force=true');
    expect(alert.textContent).toContain('Undo anyway puts them back to how they were before the set, and loses what changed since.');
    expect(screen.queryByRole('button', { name: /^Undo \d/ })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Undo anyway' }));
    await screen.findByRole('list', { name: 'What changes' });
    expect(calls[1].query.get('force')).toBe('true');
    expect(calls[1].query.get('dry_run')).toBe('true');
    expect(screen.getByText('This writes over what changed after the set.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(onUndone).toHaveBeenCalledTimes(1));
    expect(calls[2].query.get('force')).toBe('true');
    expect(calls[2].query.get('dry_run')).toBeNull();
  });

  it('shows any other refusal with nothing to apply', async () => {
    serve([revert(() => ({ status: 400, body: { error: { code: 'invalid', message: 'change set 12 cannot be undone: it holds a key change, which cannot be reverted' } } }))]);
    open();
    expect((await screen.findByRole('alert')).textContent).toBe('change set 12 cannot be undone: it holds a key change, which cannot be reverted');
    expect(screen.queryByRole('button', { name: 'Undo anyway' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Close' })).toBeTruthy();
  });

  it('offers no Undo anyway for a refusal that force does not change', async () => {
    serve([revert(() => ({ status: 409, body: { error: { code: 'conflict', message: 'model large-2 is still used by operation support.reply' } } }))]);
    open();
    expect((await screen.findByRole('alert')).textContent).toBe('model large-2 is still used by operation support.reply');
    expect(screen.queryByRole('button', { name: 'Undo anyway' })).toBeNull();
  });

  it('says when every object is already as it was', async () => {
    serve([revert(() => ({ body: { change_set: null, changes: [], unchanged: ['operation support.classify', 'operation agents.plan'], warnings: [] } }))]);
    open();
    expect(await screen.findByText('Nothing to change: each one is already as asked.')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Nothing to undo' }) as HTMLButtonElement).disabled).toBe(true);
  });
});

describe('undoable', () => {
  it('is false for a set that holds a change the server never reverts', () => {
    expect(undoable(APPLIED.changes)).toBe(true);
    expect(undoable([...APPLIED.changes, change('ci-bot', null, {}, { kind: 'key' })])).toBe(false);
    expect(undoable([change('fake-a-key', 1, 2, { kind: 'secret' })])).toBe(false);
    expect(undoable([change('support', 1, 2, { kind: 'dataset' })])).toBe(false);
    expect(undoable([])).toBe(false);
  });
});

// List draws the banner the way a list does: while it has a result, and not while it reads itself again.
// The toast host comes first, so it is there when the banner speaks.
function List({ result, onUndone }: { result: BulkResult; onUndone?(res: BulkResult): void }) {
  const [reading, setReading] = useState(false);
  return (
    <>
      <ToastHost />
      <button type="button" onClick={() => setReading(!reading)}>{reading ? 'Read' : 'Read again'}</button>
      {!reading && <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => {}} onUndone={onUndone} />}
    </>
  );
}
// applied is a new answer for the set: a result is said once, so each test brings its own.
const applied = (): BulkResult => ({ ...APPLIED, change_set: { ...SET } });

describe('SetApplied', () => {
  beforeEach(() => history.replaceState(null, '', '/#/operations'));

  it('says what was applied in a toast with Undo all, and draws no line of its own', async () => {
    render(<List result={applied()} />);
    const said = await screen.findByText(/^Moved 2 operations to/);
    expect(said.textContent).toBe('Moved 2 operations to search. One entry in history.');
    expect(said.classList.contains('set-done-t')).toBe(true);
    expect(document.querySelector('.set-done')).toBeNull();
    expect(screen.getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
  });

  it('undoes from the toast through the dialog, then says what the undo did', async () => {
    const onUndone = vi.fn();
    render(<List result={applied()} onUndone={onUndone} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Undo all 2' }));
    await screen.findByRole('list', { name: 'What changes' });
    await user.click(screen.getByRole('button', { name: 'Undo 2 changes' }));
    expect((await screen.findByText(/^Undid 2 changes\./)).textContent).toBe('Undid 2 changes. One entry in history.');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(onUndone).toHaveBeenCalledTimes(1);
    expect(onUndone).toHaveBeenCalledWith(expect.objectContaining({ change_set: expect.objectContaining({ id: 15 }) }));
    // The toast went when its Undo was pressed, so nothing offers the undo a second time.
    expect(screen.queryByRole('button', { name: 'Undo all 2' })).toBeNull();
    expect(screen.queryByText(/^Moved 2 operations to/)).toBeNull();
  });

  it('says it once when the list around it is drawn again, and Undo finds the banner that is there now', async () => {
    render(<List result={applied()} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    await user.click(screen.getByRole('button', { name: 'Read again' }));
    await user.click(screen.getByRole('button', { name: 'Read' }));
    expect(screen.getAllByText(/^Moved 2 operations to/)).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    expect(await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' })).toBeTruthy();
  });

  it('offers Undo again when the undo is cancelled', async () => {
    render(<List result={applied()} />);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Undo all 2' }));
    const dialog = await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(await screen.findByRole('button', { name: 'Undo all 2' })).toBeTruthy();
    expect(screen.getAllByText(/^Moved 2 operations to/)).toHaveLength(1);
  });

  it('opens the same dialog in place when no list is there to undo it from, and the address stays', async () => {
    render(<List result={applied()} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    await user.click(screen.getByRole('button', { name: 'Read again' }));
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    expect(await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' })).toBeTruthy();
    expect(location.hash).toBe('#/operations');
    await user.click(await screen.findByRole('button', { name: 'Undo 2 changes' }));
    expect((await screen.findByText(/^Undid 2 changes\./)).textContent).toBe('Undid 2 changes. One entry in history.');
    expect(location.hash).toBe('#/operations');
  });

  it("opens an older toast's Undo in place too, and the newer toast stays", async () => {
    const older = applied();
    const newer: BulkResult = { ...APPLIED, change_set: { ...SET, id: 13, title: 'Edit 2 operations' } };
    const user = userEvent.setup();
    // The list holds only its last answer: the first one's SetApplied is gone when the second is said.
    const list = render(<><ToastHost /><SetApplied key="a" message="Moved 2 operations to `search`." result={older} onClose={() => {}} /></>);
    await screen.findByText(/^Moved 2 operations to/);
    list.rerender(<><ToastHost /><SetApplied key="b" message="Edited 2 operations." result={newer} onClose={() => {}} /></>);
    await screen.findByText(/^Edited 2 operations\./);
    await user.click(screen.getAllByRole('button', { name: 'Undo all 2' })[0]);
    expect(await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' })).toBeTruthy();
    expect(location.hash).toBe('#/operations');
    expect(screen.getByText(/^Edited 2 operations\./)).toBeTruthy();
  });

  it('tells every list drawn for the result that it was undone', async () => {
    const result = applied();
    const first = vi.fn();
    const second = vi.fn();
    const user = userEvent.setup();
    render(
      <>
        <ToastHost />
        <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => {}} onUndone={first} />
        <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => {}} onUndone={second} />
      </>,
    );
    expect(await screen.findAllByText(/^Moved 2 operations to/)).toHaveLength(1);
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    await user.click(await screen.findByRole('button', { name: 'Undo 2 changes' }));
    await screen.findByText(/^Undid 2 changes\./);
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(1);
  });

  // Page is a list page: its heading, a table whose rows take the focus, and the banner.
  function Page({ result, rows = true }: { result: BulkResult; rows?: boolean }) {
    return (
      <>
        <main>
          <h1>Operations</h1>
          <table><tbody>{rows && <tr tabIndex={0}><td>support.classify</td></tr>}</tbody></table>
          <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => {}} />
        </main>
        <ToastHost />
      </>
    );
  }

  it('puts the focus on the first row, never on the body, when the undo is cancelled by key', async () => {
    render(<Page result={applied()} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    expect(document.activeElement).toBe(document.body);
    await user.keyboard('{F6}');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo all 2' }));
    await user.keyboard('{Enter}');
    await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('row'));
  });

  it('puts the focus on the main heading after the undo on a page whose rows take no focus', async () => {
    render(<Page result={applied()} rows={false} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    await user.keyboard('{F6}{Enter}');
    await user.click(await screen.findByRole('button', { name: 'Undo 2 changes' }));
    await screen.findByText(/^Undid 2 changes\./);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Operations' }));
  });

  // WithSheet is the list page with an edit sheet open over it, as an alert's editor is over the alerts.
  function WithSheet({ result, field = true }: { result: BulkResult; field?: boolean }) {
    return (
      <div className="app">
        <main>
          <h1>Operations</h1>
          <table><tbody><tr tabIndex={0}><td>support.classify</td></tr></tbody></table>
          <SetApplied message="Moved 2 operations to `search`." result={result} onClose={() => {}} />
          <Sheet title="Edit operation support.reply" initialFocus={field ? 'field' : 'title'} onClose={() => {}}>
            {field ? <input aria-label="Note" /> : <p>Nothing to fill in.</p>}
          </Sheet>
        </main>
        <ToastHost />
      </div>
    );
  }
  const inSheet = () => screen.getByRole('dialog', { name: 'Edit operation support.reply' }).contains(document.activeElement);

  it('puts the focus back into the open sheet, never on the body, when the undo over it is cancelled by key', async () => {
    render(<WithSheet result={applied()} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    expect(document.activeElement).toBe(screen.getByLabelText('Note'));
    await user.keyboard('{F6}{Enter}');
    await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Undo/ })).toBeNull());
    expect(document.activeElement).toBe(screen.getByLabelText('Note'));
  });

  it('puts the focus into the sheet when the undo was opened by a press that came from nowhere, and after the undo', async () => {
    render(<WithSheet result={applied()} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    // The focus on nothing, as after a press on the sheet's own text: the press on Undo has nowhere to go back to.
    act(() => (document.activeElement as HTMLElement).blur());
    expect(document.activeElement).toBe(document.body);
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Undo/ })).toBeNull());
    expect(inSheet()).toBe(true);
    // And after the undo itself, from the toast said again.
    act(() => (document.activeElement as HTMLElement).blur());
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    await user.click(await screen.findByRole('button', { name: 'Undo 2 changes' }));
    await screen.findByText(/^Undid 2 changes\./);
    expect(inSheet()).toBe(true);
  });

  it('puts the focus on the title of a sheet with no field to take it', async () => {
    render(<WithSheet result={applied()} field={false} />);
    const user = userEvent.setup();
    await screen.findByText(/^Moved 2 operations to/);
    act(() => (document.activeElement as HTMLElement).blur());
    await user.click(screen.getByRole('button', { name: 'Undo all 2' }));
    await screen.findByRole('dialog', { name: 'Undo · Move 2 operations to search' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: /^Undo/ })).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('dialog', { name: 'Edit operation support.reply' }).querySelector('.ph-t'));
  });

  it('takes its toast away when a list asks, as a new bulk action starts', async () => {
    const result = applied();
    render(<List result={result} />);
    await screen.findByText(/^Moved 2 operations to/);
    act(() => dismissApplied(result));
    expect(screen.queryByText(/^Moved 2 operations to/)).toBeNull();
    // An answer that was never said changes nothing.
    act(() => dismissApplied(applied()));
  });

  it('says each sentence of an answer that holds nothing, which pages share, and says one again on the next visit', async () => {
    const NONE: BulkResult = { changes: [] };
    const line = (message: string) => <><ToastHost /><SetApplied message={message} result={NONE} onClose={() => {}} /></>;
    const first = render(line('Vendor `fake-c` is now called `fake-d`.'));
    expect(await screen.findByText(/is now called/)).toBeTruthy();
    first.rerender(line('Renamed vendor `fake-d` back to `fake-c`.'));
    expect(await screen.findByText(/^Renamed vendor/)).toBeTruthy();
    // Drawn again on the same page, it says nothing new.
    first.rerender(<ToastHost />);
    first.rerender(line('Renamed vendor `fake-d` back to `fake-c`.'));
    expect(screen.getAllByText(/^Renamed vendor/)).toHaveLength(1);
    // The person leaves the page (the toasts go with this test's host): the next visit says its line again.
    history.replaceState(null, '', '/#/models');
    first.unmount();
    render(line('Renamed vendor `fake-d` back to `fake-c`.'));
    expect(await screen.findByText(/^Renamed vendor/)).toBeTruthy();
  });

  it('says a sentence of the shared empty answer again once its toast has gone', async () => {
    const NONE: BulkResult = { changes: [] };
    const line = (on: boolean) => <><ToastHost />{on && <SetApplied message="Vendor `fake-c` is now called `fake-d`." result={NONE} onClose={() => {}} />}</>;
    const user = userEvent.setup();
    const page = render(line(true));
    await screen.findByText(/is now called/);
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText(/is now called/)).toBeNull();
    // The same sentence comes a second time, on the same page.
    page.rerender(line(false));
    page.rerender(line(true));
    expect(await screen.findByText(/is now called/)).toBeTruthy();
  });

  describe('and the clock', () => {
    beforeEach(() => {
      vi.useFakeTimers();
    });
    afterEach(() => {
      vi.useRealTimers();
    });
    // Line is the line the page before left for the page of the operation called name, and Left a page that shows it.
    function Line({ name }: { name: string }) {
      const [notice] = usePageNotice('operation', name);
      return notice ? <SetApplied message={notice.message} result={notice.result} onClose={() => {}} /> : null;
    }
    const Left = ({ name }: { name: string }) => <><ToastHost /><Line name={name} /></>;
    const later = (ms: number) => act(() => {
      vi.advanceTimersByTime(ms);
    });

    it("keeps a page's line with no Undo until it is dismissed: a former name's new name, a rename made alone", () => {
      history.replaceState(null, '', '/#/operations/support.answer');
      leaveNotice('operation', 'support.answer', { message: formerWords('operation', 'support.reply', 'support.answer'), result: NO_RESULT });
      const first = render(<Left name="support.answer" />);
      later(60_000);
      expect(screen.getByRole('status').textContent).toBe('Operation support.reply is now called support.answer. Calls to support.reply still run here.');
      expect(screen.queryByRole('button', { name: /^Undo/ })).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
      expect(screen.queryByRole('status')).toBeNull();
      first.unmount();

      const alone: BulkResult = { change_set: null, changes: [change('support.answer', {}, {}, { renamed_from: 'support.reply' })] };
      leaveNotice('operation', 'support.answer', { message: renamedWords('operation', 'support.reply', 'support.answer', alone, 'on the Changes tab'), result: alone });
      render(<Left name="support.answer" />);
      later(60_000);
      expect(screen.getByRole('status').textContent).toContain('To undo it, revert the rename on the Changes tab.');
    });

    it("takes a page's line away when the object's page is left, with Undo or without, though the list is the same screen", () => {
      history.replaceState(null, '', '/#/operations/support.answer');
      leaveNotice('operation', 'support.answer', { message: formerWords('operation', 'support.reply', 'support.answer'), result: NO_RESULT });
      const renamed = applied();
      leaveNotice('operation', 'support.answer.2', { message: 'Renamed operation `support.reply` to `support.answer`.', result: renamed });
      render(<><ToastHost /><Line name="support.answer" /><Line name="support.answer.2" /></>);
      expect(screen.getAllByRole('status')).toHaveLength(2);
      expect(screen.getByRole('button', { name: 'Undo all 2' })).toBeTruthy();
      // A tab of the object's page is still its page.
      act(() => replaceHash('#/operations/support.answer/changes'));
      expect(screen.getAllByRole('status')).toHaveLength(2);
      // The page shows only its header while it moves on: the lines stay until the address has changed.
      act(() => replaceHash('#/operations'));
      expect(screen.queryByRole('status')).toBeNull();
    });

    it('lets a plain confirmation leave after 4 seconds: an apply with no Undo, and what an undo did', () => {
      render(<List result={{ change_set: null, changes: [APPLIED.changes[0]] }} />);
      expect(screen.getByRole('status').textContent).toBe('Moved 2 operations to search.');
      later(4000);
      expect(screen.queryByRole('status')).toBeNull();
    });
  });

  it.each([
    ['a write that made no set', { change_set: null, changes: [APPLIED.changes[0]] }],
    ['a dry run', { ...APPLIED, change_set: { ...SET, id: 0 } }],
    ['a set with a key change', { change_set: { ...SET }, changes: [change('ci-bot', {}, {}, { kind: 'key' }), change('ci-runner', {}, {}, { kind: 'key' })] }],
  ] as [string, BulkResult][])('offers no undo for %s', async (_what, result) => {
    render(<List result={result} />);
    await screen.findByText(/^Moved 2 operations to/);
    expect(screen.queryByRole('button', { name: /^Undo/ })).toBeNull();
  });
});

describe('UndoSetDialog on behalf of', () => {
  it('asks a change key on whose behalf it undoes, and sends the name with the undo', async () => {
    serve([changeKey, undoes, ...baseFixtures()]);
    render(<SessionProvider><UndoSetDialog id={12} onClose={vi.fn()} onUndone={vi.fn()} /></SessionProvider>);
    const user = userEvent.setup();
    const field = await screen.findByLabelText('On behalf of');
    await screen.findByRole('button', { name: 'Undo 2 changes' });
    const reverts = () => calls.filter((c) => c.path === '/admin/v1/change-sets/12/revert');
    // The first dry run may go before the session has read who is signed in; the last one names the app.
    await waitFor(() => expect(behalfOf(reverts().at(-1)!)).toBe('Checked from the app'));
    expect(reverts().every((c) => c.query.get('dry_run') === 'true')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Undo 2 changes' }));
    expect(reverts().every((c) => c.query.get('dry_run') === 'true')).toBe(true); // the field is empty: no undo is sent
    expect(document.activeElement).toBe(field);
    await user.type(field, 'OPS-142');
    await user.click(screen.getByRole('button', { name: 'Undo 2 changes' }));
    await waitFor(() => expect(reverts().filter((c) => c.query.get('dry_run') === null)).toHaveLength(1));
    expect(behalfOf(reverts().find((c) => c.query.get('dry_run') === null)!)).toBe('OPS-142');
  });
});
