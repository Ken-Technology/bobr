// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The project's settings are a form on a page, Settings > General (#/settings): its header's Save changes checks
// the change with a dry run and says it in a dialog, which saves. These are the steps a test of a section takes
// there, for the tests beside the files that draw the sections (screens/registry/ProjectForm.tsx and
// ProjectBlocks.tsx) and beside the page (screens/settings/General.tsx).
import { screen, waitFor, within } from '@testing-library/react';
import { expect } from 'vitest';
import type { UserEvent } from '@testing-library/user-event';
import { unfold } from './unfold';

export const GENERAL = '#/settings';
const REVIEW = 'Save the project settings?';

// openForm waits for the page and returns its form, with the groups that start folded open, so a test reaches the
// fields of all of them.
export async function openForm(): Promise<HTMLElement> {
  const form = await screen.findByRole('group', { name: 'Project settings' });
  unfold(form);
  return form;
}
export const saveChanges = (): HTMLButtonElement => screen.getByRole('button', { name: 'Save changes' }) as HTMLButtonElement;
// formAlert is the problem said over the form, when there is one.
export const formAlert = (): string | undefined => screen.queryByRole('alert')?.textContent ?? undefined;

// reviewForm presses Save changes, waits for the dry run's answer and returns the lines its dialog says.
export async function reviewForm(user: UserEvent): Promise<string[]> {
  await user.click(saveChanges());
  const dialog = await screen.findByRole('dialog', { name: REVIEW });
  await within(dialog).findByText(/dry run/);
  return within(within(dialog).getByRole('list', { name: 'What changes' })).getAllByRole('listitem').map((li) => li.textContent ?? '');
}

// backToForm closes the review without saving, so the form can be changed again.
export async function backToForm(user: UserEvent): Promise<void> {
  await user.click(within(screen.getByRole('dialog', { name: REVIEW })).getByRole('button', { name: 'Cancel' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
}

// saveForm types the note when one is given, saves from the review and waits for it to close: the form then
// stands on what was saved.
export async function saveForm(user: UserEvent, note?: string): Promise<void> {
  const dialog = screen.getByRole('dialog', { name: REVIEW });
  if (note) await user.type(within(dialog).getByLabelText('Note (optional)'), note);
  await user.click(within(dialog).getByRole('button', { name: 'Save project settings' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
}
