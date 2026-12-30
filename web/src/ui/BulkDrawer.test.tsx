// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, setTransport } from '../api/client';
import type { Change } from '../api/types';
import { baseFixtures } from '../fixtures/base';
import { fixtureTransport } from '../fixtures/transport';
import type { BulkResult, SendOptions } from '../lib/changeSets';
import { SessionProvider } from '../session/session';
import { BulkDrawer, BulkOne, ReviewList, reviewItems } from './BulkDrawer';
import { SetApplied } from './SetApplied';
import { ToastHost } from './Toast';

const change = (name: string, before: unknown, after: unknown, more: Partial<Change> = {}): Change => ({
  id: 0, project: 'demo', kind: 'operation', name, version: 5, before, after, reason: '',
  actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-12-15T10:00:00Z', ...more,
}) as Change;

const SET = { id: 0, project: 'demo', title: 'Move 2 operations to search', note: '', actor: 'ana@example.com', actor_kind: 'user' as const, size: 2, created_at: '2026-12-15T10:00:00Z' };

const DRY: BulkResult = {
  change_set: SET,
  changes: [
    change('support.reply', { group: 'support' }, { group: 'search' }),
    change('agents.plan', { group: 'agents' }, { group: 'search' }),
  ],
  unchanged: ['operation search.embed'],
  warnings: [
    { name: 'thinking_level', ok: false, advisory: true, message: 'operation support.reply asks for thinking max, but model small-1 has only low, medium and high: it is sent high' },
    { name: 'eval_gate', ok: false, advisory: true, message: 'operation agents.plan has no eval suite' },
    { name: 'privacy', ok: true },
  ],
};
const APPLIED: BulkResult = { ...DRY, change_set: { ...SET, id: 12 } };

type Send = (o: SendOptions) => Promise<BulkResult>;

function open(send: Send = vi.fn(async (o: SendOptions) => (o.dryRun ? DRY : APPLIED)), more: { danger?: boolean; problem?: string; footnote?: string; applyLabel?(n: number): string } = {}) {
  const onApplied = vi.fn();
  const onClose = vi.fn();
  render(
    <BulkDrawer title="Move to group" noun="2 operations" send={send} onClose={onClose} onApplied={onApplied} {...more}>
      <label>Group <input /></label>
    </BulkDrawer>,
  );
  return { send, onApplied, onClose, user: userEvent.setup() };
}

describe('BulkDrawer', () => {
  it('reviews from a dry run, then applies once with the note', async () => {
    const { send, onApplied, user } = open();
    expect(screen.getByRole('dialog', { name: 'Move to group · 2 operations' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(send).toHaveBeenNthCalledWith(1, { dryRun: true });
    const list = await screen.findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support.reply')).toBeTruthy();
    expect(within(list).getByText('agents.plan')).toBeTruthy();
    expect(screen.getByText(/Already as asked/).textContent).toContain('search.embed');
    expect(screen.getByRole('heading', { name: 'Thinking levels the model lacks' })).toBeTruthy();
    expect(screen.getByText(/it is sent high/)).toBeTruthy();
    expect(screen.getByRole('heading', { name: 'bobr warns' })).toBeTruthy();
    expect(screen.getByText(/has no eval suite/)).toBeTruthy();
    expect(screen.queryByText('privacy')).toBeNull();
    expect(screen.getByText('One entry in history, undone in one step')).toBeTruthy();
    await user.type(screen.getByLabelText('Note (optional)'), 'tidy groups');
    await user.click(screen.getByRole('button', { name: 'Apply 2 changes' }));
    // The apply carries the dry run's change count, which a title built from the count reads.
    expect(send).toHaveBeenNthCalledWith(2, { dryRun: false, reason: 'tidy groups', changes: 2 });
    expect(onApplied).toHaveBeenCalledWith(APPLIED);
  });

  it('sends no note when the field is empty', async () => {
    const { send, user } = open();
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    expect(send).toHaveBeenNthCalledWith(2, { dryRun: false, reason: undefined, changes: 2 });
  });

  it('says when nothing would change, and does not apply', async () => {
    const { user } = open(vi.fn(async (): Promise<BulkResult> => ({ change_set: null, changes: [], unchanged: ['operation support.reply'] })));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(await screen.findByText('Nothing to change: each one is already as asked.')).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Nothing to apply' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();
  });

  it('names one change in the singular', async () => {
    const one: BulkResult = { change_set: null, changes: [change('support.reply', { group: 'support' }, { group: 'search' })] };
    const { user } = open(vi.fn(async () => one));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(await screen.findByRole('button', { name: 'Apply 1 change' })).toBeTruthy();
    expect(screen.getByText('One entry in history, undone in one step')).toBeTruthy();
  });

  it('takes its own apply label and footnote', async () => {
    const { user } = open(undefined, { applyLabel: (n) => `Set ${n} quotas`, footnote: 'Each key keeps its own history' });
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(await screen.findByRole('button', { name: 'Set 2 quotas' })).toBeTruthy();
    expect(screen.getByText('Each key keeps its own history')).toBeTruthy();
  });

  it('shows a refusal and stays where it was', async () => {
    const refuse = vi.fn(async (): Promise<BulkResult> => { throw new ApiError(409, 'version_conflict', 'operation support.reply is at version 6, not 5'); });
    const { user } = open(refuse);
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toContain('operation support.reply is at version 6, not 5');
    expect(screen.getByRole('alert').textContent).toContain('Close this to read the list again');
    expect(screen.getByRole('button', { name: 'Review changes' })).toBeTruthy();
  });

  it('reads the server\'s own version conflict as one, and any other conflict as it is', async () => {
    const stale = new ApiError(409, 'conflict', 'operation support.reply is at version 6; the write expected version 5');
    const used = new ApiError(409, 'conflict', 'group support is still used by operation support.reply');
    const send = vi.fn<Send>().mockRejectedValueOnce(stale).mockRejectedValueOnce(used);
    const { user } = open(send);
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toContain('Close this to read the list again');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('alert')).textContent).toBe('group support is still used by operation support.reply');
  });

  it('lists the failed checks of a refused write', async () => {
    const refused = new ApiError(409, 'check_failed', 'checks failed: eval_gate: operation agents.plan has no passing eval run', undefined, [
      { name: 'eval_gate', ok: false, message: 'operation agents.plan has no passing eval run' },
      { name: 'privacy', ok: true, message: 'every vendor meets zdr' },
    ]);
    const { user } = open(vi.fn<Send>().mockRejectedValue(refused));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('Nothing was written: a check refused it.');
    expect(alert.textContent).not.toContain('eval_gate');
    expect(alert.textContent).toContain('operation agents.plan has no passing eval run');
    expect(alert.textContent).not.toContain('every vendor meets zdr');
  });

  it('shows a refusal at apply on the review', async () => {
    const send = vi.fn(async (o: SendOptions) => {
      if (o.dryRun) return DRY;
      throw new ApiError(403, 'forbidden', 'changing sensitive needs the admin role');
    });
    const { onApplied, user } = open(send);
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    expect((await screen.findByRole('alert')).textContent).toContain('changing sensitive needs the admin role');
    expect(screen.getByRole('list', { name: 'What changes' })).toBeTruthy();
    expect(onApplied).not.toHaveBeenCalled();
  });

  it('holds Apply while the note cannot travel', async () => {
    const { user } = open();
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.click(await screen.findByLabelText('Note (optional)'));
    await user.paste('x'.repeat(1001));
    expect((screen.getByRole('button', { name: 'Apply 2 changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText(/Too long/)).toBeTruthy();
  });

  it('holds the review while the fields have a problem', () => {
    open(undefined, { problem: 'Pick a group.' });
    expect((screen.getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText('Pick a group.')).toBeTruthy();
  });

  it('goes back to the fields as they were', async () => {
    const { user } = open();
    await user.type(screen.getByLabelText('Group'), 'search');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.click(await screen.findByRole('button', { name: 'Back' }));
    expect((screen.getByLabelText('Group') as HTMLInputElement).value).toBe('search');
  });

  it('keeps focus in the dialog when the step changes', async () => {
    const { user } = open();
    const dialog = screen.getByRole('dialog');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByRole('list', { name: 'What changes' });
    expect(dialog.contains(document.activeElement)).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(document.activeElement).toBe(screen.getByLabelText('Group'));
  });

  it('is a sheet: Cancel and the filled button are in its title bar, not at the foot of the form', async () => {
    const { user } = open();
    const dialog = screen.getByRole('dialog', { name: 'Move to group · 2 operations' });
    const panel = dialog.closest('.panel')!;
    expect(panel.className).toContain('sht');
    const bar = panel.querySelector('.ph-acts')!;
    const inBar = () => [...bar.querySelectorAll('button')].map((b) => `${b.textContent}${b.className.includes('pri') ? ' (filled)' : ''}`);
    expect(inBar()).toEqual(['Cancel', 'Review changes (filled)']);
    // The body holds the fields and no button row of its own.
    expect(panel.querySelector('.pbody .bulk-ft')).toBeNull();
    expect(within(panel.querySelector<HTMLElement>('.pbody')!).queryByRole('button')).toBeNull();
    // The review: Back and Apply take their places in the bar, and the line about history stays in view at the
    // sheet's foot.
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByRole('list', { name: 'What changes' });
    expect(inBar()).toEqual(['Back', 'Apply 2 changes (filled)']);
    expect(panel.querySelector('.sht-foot')!.textContent).toBe('One entry in history, undone in one step');
    expect(panel.querySelector('.pbody .bulk-ft')).toBeNull();
    // Back returns to the fields, and the sheet's foot has nothing to say there.
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(inBar()).toEqual(['Cancel', 'Review changes (filled)']);
    expect(panel.querySelector('.sht-foot')).toBeNull();
  });

  it('on a phone keeps Review and Back in the bar, and leaves closing to the corner, which says Cancel', async () => {
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener: () => undefined, removeEventListener: () => undefined }));
    try {
      const { user, onClose } = open();
      const dialog = screen.getByRole('dialog', { name: 'Move to group · 2 operations' });
      const inBar = () => [...dialog.querySelectorAll('.ph-acts button')].map((b) => b.textContent);
      expect(inBar()).toEqual(['Review changes']);
      await user.click(screen.getByRole('button', { name: 'Review changes' }));
      await screen.findByRole('list', { name: 'What changes' });
      // Back does what the chevron does not, so it stays.
      expect(inBar()).toEqual(['Back', 'Apply 2 changes']);
      // The corner says the sheet's way out as a wide screen does: Cancel, beside a submit button.
      await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
      expect(onClose).toHaveBeenCalledTimes(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('titles one row by its name, and several by their count', () => {
    const send = vi.fn(async () => DRY);
    const none = () => undefined;
    const { rerender } = render(<BulkDrawer title="Revoke" noun="1 key" name="support-bot" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer>);
    // A verb and the name read as one phrase.
    expect(screen.getByRole('dialog', { name: 'Revoke support-bot' })).toBeTruthy();
    // A longer title keeps the dot, with the name where the count was.
    rerender(<BulkDrawer title="Edit settings" noun="1 alert" name="support-errors" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer>);
    expect(screen.getByRole('dialog', { name: 'Edit settings · support-errors' })).toBeTruthy();
    // Several rows, or no name: the count, as before.
    rerender(<BulkDrawer title="Revoke" noun="3 keys" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer>);
    expect(screen.getByRole('dialog', { name: 'Revoke · 3 keys' })).toBeTruthy();
    rerender(<BulkDrawer title="Revoke" noun="1 key" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer>);
    expect(screen.getByRole('dialog', { name: 'Revoke · 1 key' })).toBeTruthy();
  });

  it('reads a noun that is the one ticked row\'s name as that name, not as a count', () => {
    const send = vi.fn(async () => DRY);
    const none = () => undefined;
    // A screen that wrote the name where the count goes gets the same phrase as one that counts one row.
    const { rerender } = render(<BulkOne.Provider value="ci-deploy"><BulkDrawer title="Revoke" noun="ci-deploy" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer></BulkOne.Provider>);
    expect(screen.getByRole('dialog', { name: 'Revoke ci-deploy' })).toBeTruthy();
    // Words that are neither a count of one nor that name are kept as they are.
    rerender(<BulkOne.Provider value="ci-deploy"><BulkDrawer title="Rename" noun="3 operations" send={send} onClose={none} onApplied={none}><p>Fields</p></BulkDrawer></BulkOne.Provider>);
    expect(screen.getByRole('dialog', { name: 'Rename · 3 operations' })).toBeTruthy();
  });

  it('closes from Cancel', async () => {
    const { onClose, user } = open();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('colours Apply red for a danger action', async () => {
    const { user } = open(undefined, { danger: true });
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect((await screen.findByRole('button', { name: 'Apply 2 changes' })).className).toContain('danger');
  });
});

describe('BulkDrawer and the focus after Apply', () => {
  // A list page with a bulk bar: the bar and its button leave the page when the apply clears the selection.
  // held: the button that opened the drawer stays in the page after the apply, turned off, so it takes no focus back.
  function Page({ rows = true, held = false }: { rows?: boolean; held?: boolean }) {
    const [picked, setPicked] = useState(true);
    const [open, setOpen] = useState(false);
    return (
      <main>
        <h1>Operations</h1>
        <table><tbody>{rows && <><tr tabIndex={0}><td>support.reply</td></tr><tr tabIndex={0}><td>agents.plan</td></tr></>}</tbody></table>
        {(picked || held) && <button type="button" disabled={!picked} onClick={() => setOpen(true)}>Move to group</button>}
        {open && (
          <BulkDrawer title="Move to group" noun="2 operations" send={async (o) => (o.dryRun ? DRY : APPLIED)} onClose={() => setOpen(false)}
            onApplied={() => {
              setOpen(false);
              setPicked(false);
            }}>
            <label>Group <input /></label>
          </BulkDrawer>
        )}
      </main>
    );
  }
  const apply = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await user.click(await screen.findByRole('button', { name: 'Apply 2 changes' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  };

  it('puts the focus on the first row of the table, never on the body, when what opened the drawer is gone', async () => {
    const user = userEvent.setup();
    render(<Page />);
    await apply(user);
    await waitFor(() => expect(document.activeElement).toBe(screen.getAllByRole('row')[0]));
  });

  it('puts it on the page heading where no row takes the focus', async () => {
    const user = userEvent.setup();
    render(<Page rows={false} />);
    await apply(user);
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Operations' })));
  });

  it('lands the focus as the drawer leaves, in an effect and on no timer: a turned-off button that opened it takes none, so the first row does', async () => {
    const user = userEvent.setup();
    render(<Page held />);
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    const applies = await screen.findByRole('button', { name: 'Apply 2 changes' });
    // No timer runs from here: a landing that waited on one could run after React drew something else, or never.
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      await act(async () => {
        fireEvent.click(applies);
      });
      expect(screen.queryByRole('dialog')).toBeNull();
      expect((screen.getByRole('button', { name: 'Move to group' }) as HTMLButtonElement).disabled).toBe(true);
      expect(document.activeElement).toBe(screen.getAllByRole('row')[0]);
    } finally {
      vi.useRealTimers();
    }
  });

  it('leaves the focus on what opened the drawer when that is still there, and after Cancel', async () => {
    const user = userEvent.setup();
    function Stays() {
      const [open, setOpen] = useState(false);
      return (
        <main>
          <h1>Operations</h1>
          <button type="button" onClick={() => setOpen(true)}>Move to group</button>
          {open && (
            <BulkDrawer title="Move to group" noun="2 operations" send={async (o) => (o.dryRun ? DRY : APPLIED)} onClose={() => setOpen(false)} onApplied={() => setOpen(false)}>
              <label>Group <input /></label>
            </BulkDrawer>
          )}
        </main>
      );
    }
    render(<Stays />);
    await apply(user);
    await new Promise((r) => setTimeout(r, 30));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Move to group' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await new Promise((r) => setTimeout(r, 30));
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Move to group' }));
  });
});

describe('ReviewList', () => {
  it('shows the first 50 objects, then the rest on request', async () => {
    const many: BulkResult = { changes: Array.from({ length: 53 }, (_, i) => change(`op-${i}`, { group: 'support' }, { group: 'search' })) };
    render(<ReviewList result={many} />);
    const list = screen.getByRole('list', { name: 'What changes' });
    expect(within(list).queryByText('op-50')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Show 3 more' }));
    expect(within(list).getByText('op-52')).toBeTruthy();
  });

  it('sets every name in the text face (the object, a former name, a model a line names, one left as it is) and an id or a value in the code font', () => {
    const result: BulkResult = {
      changes: [
        change('support.answer', { model: 'small-1' }, { model: 'large-1' }, { renamed_from: 'support.reply' } as Partial<Change>),
        change('ci-bot', { role: 'change' }, { role: 'read' }, { kind: 'key' } as Partial<Change>),
      ],
      unchanged: ['operation search.embed'],
    };
    const { container } = render(<ReviewList result={result} describe={(c) => (c.kind === 'key' ? ['Role `change` → `read`.'] : undefined)} />);
    const items = within(screen.getByRole('list', { name: 'What changes' })).getAllByRole('listitem').filter((li) => li.parentElement!.className === 'bulk-items');
    expect(items[0].textContent).toBe('support.answeroperationRenames it from support.reply.Changes the model to large-1 (was small-1).');
    expect([...items[0].querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['support.answer', 'support.reply', 'large-1', 'small-1']);
    // A review is a step of a drawer: a name in it is no link, which would leave the drawer.
    expect(container.querySelector('a')).toBeNull();
    // A screen's own words for a key's role are values: the code font.
    expect([...items[1].querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['ci-bot']);
    expect([...items[1].querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['change', 'read']);
    expect([...container.querySelectorAll('.bulk-same .nm')].map((e) => e.textContent)).toEqual(['search.embed']);
    expect([...container.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['change', 'read']);
  });
});

describe('ReviewList: a name of any kind', () => {
  it("sets a group's name in the text face, and a key's own name: the kind of the changed object says whose name its spec holds", () => {
    const result: BulkResult = { changes: [
      change('support.reply', { group: 'support' }, { group: 'search' }),
      // A key's spec holds the key's own name: only the kind says that name is one.
      change('support-bot', { name: 'helper-old', role: 'change' }, { name: 'support-bot', role: 'change' }, { kind: 'key' } as Partial<Change>),
    ] };
    const { container } = render(<ReviewList result={result} />);
    const items = within(screen.getByRole('list', { name: 'What changes' })).getAllByRole('listitem').filter((li) => li.parentElement!.className === 'bulk-items');
    const lines = items.map((it) => it.querySelector('.bulk-lines')!);
    expect(lines.map((l) => l.textContent)).toEqual(['Changes the group to search (was support).', 'Changes the name to support-bot (was helper-old).']);
    expect([...lines[0].querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['search', 'support']);
    expect([...lines[1].querySelectorAll('.nm')].map((e) => e.textContent)).toEqual(['support-bot', 'helper-old']);
    expect(container.querySelector('.mono, a')).toBeNull();
  });
});

describe('reviewItems', () => {
  it('says what the write will do, and of a set the history shows what it did', () => {
    const set = { changes: [change('support.reply', { group: 'support' }, { group: 'sales' })] };
    expect(reviewItems(set)[0].lines).toEqual(['Changes the group to `sales` (was `support`).']);
    expect(reviewItems(set, undefined, true)[0].lines).toEqual(['Changed the group to `sales` (was `support`).']);
  });

  it('lists each object with its sentences', () => {
    const items = reviewItems(DRY);
    expect(items.map((i) => [i.kind, i.name])).toEqual([['operation', 'support.reply'], ['operation', 'agents.plan']]);
    expect(items[0].lines.length).toBeGreaterThan(0);
    expect(items[0].lines.join(' ')).toContain('search');
  });

  it('puts a rename first', () => {
    const [item] = reviewItems({ changes: [change('support.answer', { group: 'support' }, { group: 'support' }, { renamed_from: 'support.reply' } as Partial<Change>)] });
    expect(item.lines[0]).toBe('Renames it from `support.reply`.');
    expect(item.lines).toHaveLength(1);
  });

  it('says deleted and created when there are no fields to compare', () => {
    const items = reviewItems({ changes: [change('old.op', { group: 'support' }, null), change('new.op', null, {})] });
    expect(items[0].lines).toEqual(['Deletes the operation.']);
    expect(items[1].lines.length).toBeGreaterThan(0);
  });

  it('uses describe for a change describeChange does not know', () => {
    const [item] = reviewItems({ changes: [change('ci-bot', { role: 'change' }, { role: 'read' }, { kind: 'key' } as Partial<Change>)] },
      (c) => (c.kind === 'key' ? ['Role `change` → `read`.'] : undefined));
    expect(item.lines).toEqual(['Role `change` → `read`.']);
  });

  it('keeps what describe says of a deleted object', () => {
    const [item] = reviewItems({ changes: [change('ci-bot', { name: 'ci-bot', role: 'change' }, null, { kind: 'key' } as Partial<Change>)] },
      (c) => (c.kind === 'key' && c.after === null ? ['Revoked.'] : undefined));
    expect(item.lines).toEqual(['Revokes it.']);
  });
});

describe('BulkDrawer on behalf of', () => {
  it("asks a change key on whose behalf, sends the app's word with the dry run and the name with the write", async () => {
    setTransport(fixtureTransport([
      { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' } }) },
      ...baseFixtures(),
    ]));
    const send = vi.fn(async (o: SendOptions) => (o.dryRun ? DRY : APPLIED));
    render(
      <SessionProvider>
        <BulkDrawer title="Move" noun="2 operations" send={send} onClose={vi.fn()} onApplied={vi.fn()}><p>fields</p></BulkDrawer>
      </SessionProvider>,
    );
    const user = userEvent.setup();
    await screen.findByLabelText('On behalf of');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(send).toHaveBeenLastCalledWith(expect.objectContaining({ dryRun: true, onBehalfOf: 'Checked from the app' }));
    const apply = await screen.findByRole('button', { name: 'Apply 2 changes' });
    await user.click(apply);
    expect(send).toHaveBeenCalledTimes(1); // the field is empty: nothing is sent
    expect(document.activeElement).toBe(screen.getByLabelText('On behalf of'));
    await user.type(screen.getByLabelText('On behalf of'), 'OPS-142');
    await user.click(apply);
    expect(send).toHaveBeenLastCalledWith(expect.objectContaining({ dryRun: false, onBehalfOf: 'OPS-142' }));
  });

  it('shows no field to a person, and renders with no session at all', () => {
    open();
    expect(screen.queryByLabelText('On behalf of')).toBeNull();
  });
});

describe('SetApplied', () => {
  it('says one entry in history only when the write made a change set', async () => {
    const none = () => undefined;
    const { rerender } = render(<><ToastHost /><SetApplied message="Moved `support.reply` to `search`." result={{ change_set: null, changes: [] }} onClose={none} /></>);
    expect((await screen.findByText(/^Moved/)).textContent).toBe('Moved support.reply to search.');
    rerender(<><ToastHost /><SetApplied message="Moved 2 operations." result={{ ...APPLIED }} onClose={none} /></>);
    expect((await screen.findByText(/^Moved 2/)).textContent).toBe('Moved 2 operations. One entry in history.');
  });
});
