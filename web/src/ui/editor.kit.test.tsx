// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import { SessionProvider } from '../session/session';
import { kit } from './editor.kit';
import { ToastHost } from './Toast';

const entry = (title: RegExp) => kit.find((k) => title.test(k.title))!;

// The demo's fixtures answer a budget's write; here one route stands in for them: the object as it would be.
const put: FixtureRoute = {
  method: 'PUT', path: /^\/admin\/v1\/objects\/budget\/([^/?]+)$/,
  reply: (req, m) => {
    const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
    return { body: { object: { project: 'demo', kind: 'budget', name: m![1], version: body.expected_version, spec: body.spec }, change: { id: 0, before: { limit: 100, window: 'week' }, after: body.spec } } };
  },
};

function draw(title: RegExp, hash: string) {
  setTransport(fixtureTransport([put, ...baseFixtures()]));
  history.replaceState(null, '', `/${hash}`);
  // The toast host comes first, so it is there when an entry speaks as it mounts.
  render(<SessionProvider><ToastHost />{entry(title).render()}</SessionProvider>);
}

const bar = () => [...document.querySelectorAll('.sht > .ph-acts button')].map((b) => b.getAttribute('aria-label') ?? b.textContent);

describe('the editor kit entries', () => {
  it('show the editor in each state, then the bulk toast', () => {
    expect(kit.map((k) => k.title.split(/[:.]/)[0] + (k.title.includes(':') ? `:${k.title.split(':')[1].split('.')[0]}` : ''))).toEqual([
      'Editor: a new record', 'Editor: an edit with a change', 'Editor: the review step', 'Editor with a preview: the split sheet',
      'Editor whose form opens with a note: no rule between the note and the first section',
      "Editor: a stored object's place while it is read, and when the read failed", 'Bulk apply toast',
    ]);
  });

  it("open a stored object's place while it is read, and say what went wrong when the read failed", async () => {
    draw(/place while it is read/, '#/kit/editor?open=editor-place');
    const dialog = await screen.findByRole('dialog', { name: 'budget support-cap' });
    expect(within(dialog).getByRole('status').textContent).toBe('Loading the budget');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Close' }));
    await userEvent.click(screen.getByRole('button', { name: 'The read failed' }));
    expect(within(await screen.findByRole('dialog', { name: 'budget support-cap' })).getByText('budget support-cap was not found')).toBeTruthy();
  });

  it('wait for their button', async () => {
    draw(/a new record/, '#/kit/editor');
    expect(screen.queryByRole('dialog')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'New budget' }));
    expect(await screen.findByRole('dialog', { name: /^New budget/ })).toBeTruthy();
  });

  it('open a new record whose filled button waits for the name', async () => {
    draw(/a new record/, '#/kit/editor?open=editor');
    const dialog = await screen.findByRole('dialog', { name: /^New budget/ });
    // The More menu comes before these two where the browser gives the page a clipboard to copy to.
    expect(bar().slice(-2)).toEqual(['Cancel', 'Review and create']);
    const go = screen.getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    expect(go.disabled).toBe(true);
    await userEvent.type(screen.getByLabelText('Name'), 'support-cap');
    expect(go.disabled).toBe(false);
    // Every field is in a section of the sheet's grid, Name first, a field with its label at the left; an empty
    // select says Not set.
    expect([...dialog.querySelectorAll('.oe-name-sec > .field .field-t label, .fsec > .fsec-h h3')].map((h) => h.textContent)).toEqual(['Name', 'Limit', 'Alerts']);
    expect(dialog.querySelectorAll('.field').length).toBe(dialog.querySelectorAll('.fsec-body > .field, .oe-name-sec > .field').length);
    expect((screen.getByLabelText('Starts over') as HTMLSelectElement).selectedOptions[0].textContent).toBe('Not set');
  });

  it('open an edit with its change made, so Review changes is on', async () => {
    draw(/an edit with a change/, '#/kit/editor?open=editor-edit');
    await screen.findByRole('dialog', { name: 'budget new-one' });
    await waitFor(() => expect((screen.getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement).value).toBe('250'));
    expect((screen.getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(false);
    expect(document.querySelector('.sht-sub')!.textContent).toMatch(/^Version 1, changed /);
  });

  it('open on the review step, with its three controls', async () => {
    draw(/the review step/, '#/kit/editor?open=editor-review');
    await screen.findByRole('dialog', { name: 'Review changes' });
    expect(bar()).toEqual(['Back', 'Save budget']);
    expect(screen.getAllByRole('button', { name: 'Close' })).toHaveLength(1);
    expect(screen.getByText('What changes')).toBeTruthy();
  });

  it('open beside a preview on the split sheet, which a draft with nothing to preview leaves whole', async () => {
    draw(/with a preview/, '#/kit/editor?open=editor-preview');
    const dialog = await screen.findByRole('dialog', { name: /^New budget/ });
    expect(dialog.classList.contains('split')).toBe(true);
    expect(screen.getByText('Calls stop at $100.00 a month.')).toBeTruthy();
    // It came from a template, and says so beside its title, outside the dialog's name.
    expect(dialog.querySelector('.ph-t > .sht-sub')!.textContent).toBe('From the template Support cap');
    await userEvent.clear(screen.getByRole('spinbutton', { name: 'Limit' }));
    expect(dialog.classList.contains('split')).toBe(false);
  });

  it('show the bulk toast when the address asks', async () => {
    draw(/Bulk apply toast/, '#/kit/editor?open=bulk-toast');
    expect(await screen.findByRole('button', { name: 'Undo all 2' })).toBeTruthy();
  });
});
