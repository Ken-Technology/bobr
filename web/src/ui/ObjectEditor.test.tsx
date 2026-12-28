// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { type ReactNode, useState } from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError, type ApiRequest, setTransport } from '../api/client';
import type { ApiObject, Principal } from '../api/types';
import { baseFixtures } from '../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../fixtures/transport';
import { asReview, describeChange } from '../lib/describeChange';
import { patch } from '../lib/objects';
import { SessionProvider } from '../session/session';
import { navigate, useRoute } from '../shell/route';
import { expectFormFirst } from '../test/formFirst';
import { ChangeLine } from './ChangeLine';
import { MultiSelect } from './Combobox';
import { KeyValueRows, NumberField, Section, Select } from './form';
import { Field } from './kit';
import { EditorPlace, type FormContext, ObjectEditor, type ObjectEditorProps, type Problem, ProblemScope, scrollBox, useFormProblem } from './ObjectEditor';
import { ToastHost } from './Toast';

interface Spec { limit: number | null; window?: 'day' | 'month'; note?: string; match?: { vendor: string[] }; hosts?: string[]; headers?: Record<string, string> }

const STORED: ApiObject = {
  project: 'demo', kind: 'budget', name: 'support-cap', version: 3,
  spec: { limit: 100, window: 'month', note: 'Kept by the form', match: { vendor: ['fake-a'] } } as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
};

const ADMIN: Principal = { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' };

const conflict = (message: string) => ({ status: 409, body: { error: { code: 'conflict', message } } });
const invalid = (message: string, status = 400) => ({ status, body: { error: { code: status === 403 ? 'forbidden' : 'invalid', message } } });

// echo answers a PUT as the server does: the object as it would be, and the change, id 0 on a dry run.
const echo: FixtureRoute['reply'] = (req, m) => {
  const body = JSON.parse(req.body!) as { spec: unknown; expected_version: number };
  const dry = req.query.get('dry_run') === 'true';
  const created = body.expected_version === 0;
  return {
    body: {
      object: { ...STORED, kind: m![1], name: decodeURIComponent(m![2]), spec: body.spec, version: dry ? body.expected_version : body.expected_version + 1 },
      change: { id: dry ? 0 : 41, before: created ? null : STORED.spec, after: body.spec },
    },
  };
};

function BudgetForm({ draft, set, ctx }: { draft: Spec; set(next: Spec): void; ctx?: FormContext<Spec> }) {
  return (
    <>
      <Field label="Limit" data-field="limit" error={ctx?.errorFor('limit')}>
        <NumberField value={draft.limit} unit="USD" min={0} onChange={(v) => set(patch(draft, { limit: v }))} />
      </Field>
      <Field label="Window" data-field="window" error={ctx?.errorFor('window')}>
        <Select value={draft.window ?? ''} placeholder="Pick a window" onChange={(w) => set(patch(draft, { window: w }))}
          options={[{ value: 'day', label: 'A day' }, { value: 'month', label: 'A month' }]} />
      </Field>
    </>
  );
}

interface Setup {
  me?: Principal;
  put?: FixtureRoute['reply'];
  del?: FixtureRoute['reply'];
  get?: FixtureRoute['reply'];
  props?: Partial<ObjectEditorProps<Spec>>;
  form?(draft: Spec, set: (next: Spec) => void, ctx: FormContext<Spec>): ReactNode;
  // routed opens the editor from the address, as most panels of the app do: #/budgets?edit=<name> opens
  // it, and closing, saving or deleting goes back to #/budgets.
  routed?: boolean;
}

// outside is the editor's draft and set as the form last saw them, for a test that changes the draft the
// way an effect of a form would.
const outside: { draft?: Spec; set?(next: Spec): void } = {};

// Routed draws the editor while the address says so, and closes it by changing the address.
function Routed({ children }: { children: ReactNode }) {
  const r = useRoute();
  return r.query.get('edit') ? <>{children}</> : <p>The list</p>;
}

async function setup({ me = ADMIN, put = echo, del, get, props = {}, form, routed }: Setup = {}) {
  const calls: ApiRequest[] = [];
  const answer = fixtureTransport([
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: me }) },
    ...(get ? [{ method: 'GET', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/?]+)$/, reply: get }] : []),
    { method: 'PUT', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/?]+)$/, reply: put },
    { method: 'DELETE', path: /^\/admin\/v1\/objects\/([a-z_]+)\/([^/?]+)$/, reply: del ?? ((_req, m) => ({ body: { object: { ...STORED, name: m![2] }, change: { id: 42 } } })) },
    ...baseFixtures(),
  ]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  const onSaved = vi.fn<(saved: ApiObject) => void>(routed ? () => navigate('#/budgets') : undefined);
  const onClose = vi.fn<() => void>(routed ? () => navigate('#/budgets') : undefined);
  const user = userEvent.setup();
  const editor = (
    <ObjectEditor<Spec> kind="budget" noun="budget" object={STORED} initial={{ limit: null }} onClose={onClose} onSaved={onSaved} {...props}>
      {(draft, set, ctx) => {
        outside.draft = draft;
        outside.set = set;
        return form ? form(draft, set, ctx) : <BudgetForm draft={draft} set={set} ctx={ctx} />;
      }}
    </ObjectEditor>
  );
  const view = render(<SessionProvider>{routed ? <Routed>{editor}</Routed> : editor}<ToastHost /></SessionProvider>);
  // Wait until the session has asked who is signed in and taken the answer.
  await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/me')).toBe(true));
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
  return { calls, user, onSaved, onClose, ...view };
}

const limit = () => screen.getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement;
const footer = () => document.querySelector('.oe-foot') as HTMLElement;
// sheet is the editor's dialog: its bar holds the More menu, Cancel and the step's filled button. The footer is
// in the page from the start, hidden while it has nothing to say.
const sheet = () => footer().closest('[role="dialog"]') as HTMLElement;
// goButton is the form's filled button, Review changes or Review and create: off while it has nothing to review.
const goButton = () => sheet().querySelector<HTMLButtonElement>('.oe-go')!;
// held answers a request only when release is called.
function held() {
  let release: () => void = () => undefined;
  const gate = new Promise<void>((r) => {
    release = r;
  });
  return { gate, release: () => release() };
}
const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const specOf = (req: ApiRequest) => (JSON.parse(req.body!) as { spec: unknown }).spec;

async function setLimit(user: ReturnType<typeof userEvent.setup>, v: string) {
  await user.clear(limit());
  await user.type(limit(), v);
}

// review presses the form's filled button: Review changes for a stored object, Review and create for a new one.
async function review(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: /^Review (changes|and create)$/ }));
}

const BUDGET = STORED.spec as unknown as Spec;
// reviewLines is what the review says, line by line.
const reviewLines = () => [...document.querySelectorAll('.oe-lines li')].map((l) => l.textContent);
// linesFor is how the review draws describeChange's sentences for a budget change: each through ChangeLine,
// drawn apart from the page, so the test does not depend on how ChangeLine marks a name. It renders, so call it
// outside waitFor: work out the lines first, then wait for them.
function linesFor(before: Spec | null, after: Spec): string[] {
  const { container, unmount } = render(
    <>{asReview(describeChange('budget', before, after)).map((l, i) => <p key={i}><ChangeLine text={l} /></p>)}</>,
    { container: document.createElement('div') },
  );
  const out = [...container.querySelectorAll('p')].map((p) => p.textContent ?? '');
  unmount();
  return out;
}
// moreItems opens the bar's More menu, reads the names of its rows and closes it again.
async function moreItems(user: ReturnType<typeof userEvent.setup>): Promise<string[]> {
  await user.click(within(sheet()).getByRole('button', { name: 'More' }));
  const rows = within(await screen.findByRole('menu', { name: 'More' })).getAllByRole('menuitem');
  const names = rows.map((r) => document.getElementById(r.getAttribute('aria-labelledby')!)!.textContent!);
  await user.keyboard('{Escape}');
  return names;
}
// openDelete picks Delete in the More menu and returns its confirm.
async function openDelete(user: ReturnType<typeof userEvent.setup>, noun = 'budget'): Promise<HTMLElement> {
  await user.click(within(sheet()).getByRole('button', { name: 'More' }));
  await user.click(await screen.findByRole('menuitem', { name: `Delete ${noun}` }));
  return screen.findByRole('dialog', { name: `Delete ${noun} support-cap?` });
}

describe('ObjectEditor', () => {
  it('opens on the form, titled with the noun and the name', async () => {
    const { container } = await setup();
    expectFormFirst(container);
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    // Editing a stored object puts the focus on its title.
    expect(document.activeElement?.querySelector('.sht-t')?.textContent).toBe('budget support-cap');
    expect(screen.queryByRole('tab')).toBeNull();
    expect(document.querySelector('[data-json-editor]')).toBeNull();
    expect(within(sheet()).getByRole('button', { name: 'More' })).toBeTruthy();
    expect(limit().value).toBe('100');
    expect(screen.getByText(/Version 3/)).toBeTruthy();
  });

  it('lets a long name in the title break after a dot, a dash or a slash, and nowhere else', async () => {
    await setup({ props: { object: { ...STORED, name: 'quota.caller/ana-example_com.f13e92a8' } } });
    const name = sheet().querySelector('.sht-t .oe-title > .oe-name')!;
    // The text is the name, whole: a reader and a copy get it as it is.
    expect(name.textContent).toBe('quota.caller/ana-example_com.f13e92a8');
    expect(name.innerHTML).toBe('quota.<wbr>caller/<wbr>ana-<wbr>example_com.<wbr>f13e92a8');
    // A name is in the text face in a title too: the code font is for an id.
    expect(sheet().querySelector('.sht-t .mono')).toBeNull();
    const css = (await import('node:fs' as string) as { readFileSync(p: string, e: 'utf8'): string })
      .readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/object-editor.css`, 'utf8');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // On a phone the kind keeps the first line when the name needs the second: the name moves there whole.
    expect(phone).toContain('.oe-sheet .ph-t .oe-title{display:inline}');
    expect(phone).toContain('.oe-sheet .ph-t .oe-title > .oe-name{display:inline-block;max-width:100%;overflow:visible;vertical-align:top}');
    // The name's box carries the title's focus mark itself: a line under a box's parent is not drawn under the box.
    expect(phone).toContain('.oe-sheet .ph-t:focus-visible .oe-title > .oe-name{text-decoration:underline;text-decoration-color:var(--focus);text-decoration-thickness:2px;text-underline-offset:3px}');
  });

  it('takes a title in place of the noun and the name, and keeps the review title', async () => {
    const { user } = await setup({ props: { title: 'Trace link' } });
    const dialog = screen.getByRole('dialog', { name: 'Trace link' });
    expect(dialog.querySelector('.sht-t')!.textContent).toBe('Trace link');
    // The version line says whose version it is, as the title names only the part.
    expect(dialog.querySelector('.oe-meta')!.textContent).toMatch(/^Budget support-cap, version 3, changed/);
    // The rest is as it was: the buttons use the noun.
    expect(goButton().disabled).toBe(true);
    await setLimit(user, '120');
    await review(user);
    expect(await screen.findByRole('dialog', { name: 'Review changes' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save budget' })).toBeTruthy();
  });

  it('draws a tag beside the name, outside the name of the drawer, and not in the review', async () => {
    const { user } = await setup({ props: { tag: <span className="pill">team billing</span> } });
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    expect(dialog.querySelector('.sht-t')!.textContent).toBe('budget support-capteam billing');
    await setLimit(user, '120');
    await review(user);
    await screen.findByText(/dry run/);
    expect(within(dialog).queryByText('team billing')).toBeNull();
  });

  it('copies the stored spec as JSON from the More menu, and puts no JSON on screen', async () => {
    const { user, container } = await setup();
    await setLimit(user, '150');
    await user.click(within(sheet()).getByRole('button', { name: 'More' }));
    const copy = await screen.findByRole('menuitem', { name: 'Copy as JSON' });
    expect(document.getElementById(copy.getAttribute('aria-describedby')!)!.textContent).toBe('A read-only copy, for the API');
    await user.click(copy);
    // The copy is what bobr stores, not the draft; the page never shows it.
    expect(await navigator.clipboard.readText()).toBe(JSON.stringify(STORED.spec, null, 2));
    expect((await within(footer()).findByRole('status')).textContent).toBe('Copied the budget as JSON.');
    expect(document.body.textContent).not.toContain('"limit"');
    expectFormFirst(container);
    expect(limit().value).toBe('150');
  });

  it('says so in the footer when nothing lets bobr copy, and copies by a field where the browser has no clipboard', async () => {
    const { user } = await setup({ props: { onDeleted: vi.fn() } });
    const refuse = vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
    const clipboard = vi.spyOn(navigator, 'clipboard', 'get');
    const exec = (document as { execCommand?: unknown }).execCommand;
    try {
      // The clipboard refused, and this browser copies no selected text either.
      await user.click(within(sheet()).getByRole('button', { name: 'More' }));
      await user.click(await screen.findByRole('menuitem', { name: 'Copy as JSON' }));
      expect((await within(footer()).findByRole('alert')).textContent).toBe('The browser did not let bobr copy it.');
      // A browser that gives the page no clipboard (plain http): the menu still offers the copy, and a field
      // nobody sees takes the JSON.
      clipboard.mockReturnValue(undefined as unknown as Clipboard);
      const copied: string[] = [];
      (document as { execCommand?: unknown }).execCommand = vi.fn(() => {
        copied.push((document.activeElement as HTMLTextAreaElement).value);
        return true;
      });
      await setLimit(user, '150');
      expect(await moreItems(user)).toEqual(['Copy as JSON', 'Delete budget']);
      await user.click(within(sheet()).getByRole('button', { name: 'More' }));
      await user.click(await screen.findByRole('menuitem', { name: 'Copy as JSON' }));
      expect((await within(footer()).findByRole('status')).textContent).toBe('Copied the budget as JSON.');
      expect(copied).toEqual([JSON.stringify(STORED.spec, null, 2)]);
    } finally {
      refuse.mockRestore();
      clipboard.mockRestore();
      (document as { execCommand?: unknown }).execCommand = exec;
    }
  });

  it('checks with a dry run, lists the change, and saves the whole spec, with the fields the form does not show', async () => {
    const { user, calls, onSaved } = await setup();
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(screen.getByText(/dry run/)).toBeTruthy();
    expect(reviewLines()).toEqual(linesFor(BUDGET, { ...BUDGET, limit: 150 }));
    for (const l of reviewLines()) expect(l).not.toMatch(/[{}[\]"]/);

    const [dry] = puts(calls);
    expect(dry.path).toBe('/admin/v1/objects/budget/support-cap');
    expect(dry.query.get('dry_run')).toBe('true');
    // A dry run sends no note.
    expect(dry.headers['X-Bobr-Reason']).toBeUndefined();
    expect(JSON.parse(dry.body!)).toEqual({
      spec: { limit: 150, window: 'month', note: 'Kept by the form', match: { vendor: ['fake-a'] } }, expected_version: 3,
    });

    await user.type(screen.getByLabelText('Note (optional)'), 'Support grew');
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    const save = puts(calls)[1];
    expect(save.query.has('dry_run')).toBe(false);
    expect(save.headers['X-Bobr-Reason']).toBe('Support grew');
    expect(JSON.parse(save.body!)).toEqual({
      spec: { limit: 150, window: 'month', note: 'Kept by the form', match: { vendor: ['fake-a'] } }, expected_version: 3,
    });
    expect((onSaved.mock.calls[0][0] as ApiObject).version).toBe(4);
  });

  it('names the object in the review, a new one too', async () => {
    const { user, unmount } = await setup();
    await setLimit(user, '150');
    await review(user);
    expect((await screen.findByText(/version 3$/)).textContent).toBe('Budget support-cap, version 3');
    unmount();
    const second = await setup({ props: { object: undefined, initial: { limit: 50 } } });
    await second.user.type(screen.getByLabelText('Name'), 'ny-total');
    await review(second.user);
    expect((await screen.findByText(/^New budget/, { selector: '.oe-which' })).textContent).toBe('New budget ny-total');
  });

  it('says the change in the form\'s words, with the notice first', async () => {
    const { user } = await setup({
      props: {
        describe: (before, after) => [`Limit: ${before?.limit} USD to ${after.limit} USD`],
        notice: () => <p>Saving starts a recount.</p>,
      },
    });
    await setLimit(user, '150');
    await review(user);
    const line = await screen.findByText('Limit: 100 USD to 150 USD');
    const notice = screen.getByText('Saving starts a recount.');
    expect(notice.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(reviewLines()).toEqual(['Limit: 100 USD to 150 USD']);
  });

  it('says nothing in its settings changes when the change the dry run gives reads as none', async () => {
    const { user } = await setup({
      put: (req, m) => {
        const out = echo(req, m) as { body: { change: { before: unknown; after: unknown } } };
        out.body.change.after = STORED.spec; // the server's defaults fill the draft back to the stored spec
        return out;
      },
    });
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(reviewLines()).toEqual(['Nothing in its settings changes.']);
  });

  it('passes notice the version the draft is based on: the stored one, the latest after Load the latest version', async () => {
    const latest = { ...STORED, version: 7, spec: { ...(STORED.spec as object), window: 'day' } as unknown as ApiObject['spec'] };
    let first = true;
    const notice = vi.fn((_b: Spec | undefined, _a: Spec, version: number) => <p>Based on version {version}.</p>);
    const { user } = await setup({
      props: { notice },
      put: (req, m) => {
        if (first) {
          first = false;
          return conflict('budget support-cap is at version 7, not 3');
        }
        return echo(req, m);
      },
      get: () => ({ body: latest }),
    });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    await screen.findByText(/Loaded version 7/);
    await review(user);
    expect(await screen.findByText('Based on version 7.')).toBeTruthy();
    expect(notice.mock.calls.at(-1)?.[2]).toBe(7);
  });

  it('passes notice the stored version', async () => {
    const notice = vi.fn((_b: Spec | undefined, _a: Spec, version: number) => <p>Based on version {version}.</p>);
    const { user } = await setup({ props: { notice } });
    await setLimit(user, '150');
    await review(user);
    expect(await screen.findByText('Based on version 3.')).toBeTruthy();
    expect(notice.mock.calls.at(-1)?.[2]).toBe(3);
  });

  it('passes notice 0 for a new object', async () => {
    const notice = vi.fn((_b: Spec | undefined, _a: Spec, version: number) => <p>Based on version {version}.</p>);
    const { user } = await setup({ props: { object: undefined, name: 'support-cap', initial: { limit: 50 }, notice } });
    await setLimit(user, '150');
    await review(user);
    expect(await screen.findByText('Based on version 0.')).toBeTruthy();
  });

  it('draws extra in the review, under the change lines and above the note, with the draft', async () => {
    const seen: [Spec | undefined, Spec][] = [];
    const { user } = await setup({
      props: {
        extra: (before, after) => {
          seen.push([before, after]);
          return <p>Would have used {after.limit} USD</p>;
        },
      },
    });
    expect(screen.queryByText(/Would have used/)).toBeNull();
    await setLimit(user, '150');
    await review(user);
    const extra = await screen.findByText('Would have used 150 USD');
    const line = document.querySelector('.oe-lines') as HTMLElement;
    expect(line.compareDocumentPosition(extra) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(extra.compareDocumentPosition(screen.getByLabelText('Note (optional)')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(seen.at(-1)).toEqual([STORED.spec, { ...(STORED.spec as unknown as Spec), limit: 150 }]);
  });

  it('runs the form\'s own check before the dry run', async () => {
    const { user, calls } = await setup({ props: { problem: (d) => (d.limit === null ? 'Set a limit.' : undefined) } });
    await user.clear(limit());
    await review(user);
    expect(screen.getByText('Set a limit.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  it('passes the form\'s own check the stored spec, the latest one after a conflict', async () => {
    const seen: (Spec | undefined)[] = [];
    const latest = { ...STORED, version: 4, spec: { ...(STORED.spec as object), window: 'day' } as unknown as ApiObject['spec'] };
    let first = true;
    const { user } = await setup({
      props: {
        problem: (_d, _name, stored) => {
          seen.push(stored);
          return undefined;
        },
      },
      put: (req, m) => {
        if (first) {
          first = false;
          return conflict('budget support-cap is at version 4, not 3');
        }
        return echo(req, m);
      },
      get: () => ({ body: latest }),
    });
    await setLimit(user, '150');
    await review(user);
    expect(seen.at(-1)).toEqual(STORED.spec);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    await screen.findByText(/Loaded version 4/);
    await review(user);
    expect(seen.at(-1)).toEqual(latest.spec);
  });

  it('draws summary above the form, with the draft', async () => {
    const { user } = await setup({ props: { summary: (d) => <p>Caps at {d.limit} USD</p> } });
    const words = screen.getByText('Caps at 100 USD');
    expect(words.compareDocumentPosition(limit()) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await setLimit(user, '150');
    expect(screen.getByText('Caps at 150 USD')).toBeTruthy();
    // The review shows what changes instead: the summary stays drawn, with the form, under it.
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(screen.getByText('Caps at 150 USD').closest('[hidden]')).not.toBeNull();
  });

  it('enables Save on a fresh review, with or without a note', async () => {
    const { user } = await setup();
    expect(screen.queryByRole('button', { name: 'Save budget' })).toBeNull();
    await setLimit(user, '150');
    await review(user);
    const save = (await screen.findByRole('button', { name: 'Save budget' })) as HTMLButtonElement;
    expect(save.disabled).toBe(false);
    await user.type(screen.getByLabelText('Note (optional)'), 'Support grew');
    expect(save.disabled).toBe(false);
    act(() => outside.set!(patch(outside.draft!, { limit: 170 })));
    expect(save.disabled).toBe(true);
  });

  it('saves with no note: neither the dry run nor the save sends X-Bobr-Reason', async () => {
    const { user, calls, onSaved } = await setup();
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    const note = screen.getByLabelText('Note (optional)');
    expect(note.getAttribute('aria-required')).toBeNull();
    // The review puts the focus in the note, so Enter saves.
    expect(document.activeElement).toBe(note);
    await user.keyboard('{Enter}');
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(puts(calls).map((c) => c.headers['X-Bobr-Reason'])).toEqual([undefined, undefined]);
  });

  it('checks a note that is given: one that cannot travel in a header is refused under the field', async () => {
    const { user, calls } = await setup();
    await setLimit(user, '150');
    await review(user);
    const note = await screen.findByLabelText('Note (optional)');
    await user.click(note);
    await user.paste('x'.repeat(1001));
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    expect(screen.getByText(/^Too long: a request header holds at most 1,000 bytes/)).toBeTruthy();
    expect(note.getAttribute('aria-invalid')).toBe('true');
    expect(puts(calls)).toHaveLength(1);
  });

  it('says a change to a list as a sentence, never as JSON', async () => {
    const { user } = await setup();
    act(() => outside.set!(patch(outside.draft!, { match: { vendor: ['fake-a', 'fake-b'] } })));
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    const lines = reviewLines();
    expect(lines.length).toBeGreaterThan(0);
    expect(lines).toEqual(linesFor(BUDGET, { ...BUDGET, match: { vendor: ['fake-a', 'fake-b'] } }));
    for (const l of lines) expect(l).not.toMatch(/[{}[\]"]/);
  });

  it('marks the review stale after a draft edit, and checks again', async () => {
    const { user, calls, onSaved } = await setup();
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    await user.type(screen.getByLabelText('Note (optional)'), 'Support grew');
    await user.click(screen.getByRole('button', { name: 'Back' }));

    expect(screen.queryByText(/Changed since your review/)).toBeNull();
    await setLimit(user, '175');
    expect(screen.getByText(/Changed since your review/)).toBeTruthy();
    await review(user);
    const want = linesFor(BUDGET, { ...BUDGET, limit: 175 });
    await waitFor(() => expect(reviewLines()).toEqual(want));
    // The second dry run sends no note either; the note typed stays in its field.
    expect(puts(calls)[1].headers['X-Bobr-Reason']).toBeUndefined();
    expect((screen.getByLabelText('Note (optional)') as HTMLInputElement).value).toBe('Support grew');
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(specOf(puts(calls)[2])).toMatchObject({ limit: 175 });
  });

  it('says "Nothing to change" when the server says so, in words that fit a plural noun too', async () => {
    const same = { put: () => ({ body: { changed: false, object: STORED, error: { code: 'no_change', message: 'the spec equals the stored one' } } }) };
    const { user, unmount } = await setup(same);
    await setLimit(user, '150');
    await review(user);
    expect(await screen.findByText('Nothing to change: this matches the stored budget.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Save budget' })).toBeNull();
    unmount();
    const again = await setup({ ...same, props: { noun: 'settings' } });
    await setLimit(again.user, '150');
    await review(again.user);
    expect(await screen.findByText('Nothing to change: this matches the stored settings.')).toBeTruthy();
  });

  it('says the object changed since it was opened on a version conflict, and loads the latest version with the edits on top', async () => {
    const latest = { ...STORED, version: 4, spec: { ...(STORED.spec as object), window: 'day' } as unknown as ApiObject['spec'], updated_by: 'bo@example.com' };
    let first = true;
    const { user, calls } = await setup({
      put: (req, m) => {
        if (first) {
          first = false;
          return conflict('budget support-cap is at version 4, not 3');
        }
        return echo(req, m);
      },
      get: () => ({ body: latest }),
    });
    await setLimit(user, '150');
    await review(user);
    const alert = await screen.findByRole('alert');
    expect(footer().contains(alert)).toBe(true);
    expect(alert.textContent).toMatch(/Someone changed this budget since you opened it \(budget support-cap is at version 4, not 3\)/);
    // Review is off until the latest version is loaded: a second try would get the same answer.
    expect(within(sheet()).queryByRole('button', { name: 'Review changes' })).toBeNull();
    await user.click(within(sheet()).getByRole('button', { name: 'Load the latest version' }));
    expect(await screen.findByText(/Loaded version 4/)).toBeTruthy();
    expect(screen.getByText(/Version 4/)).toBeTruthy();
    // The person's edit stays; the other person's change comes in.
    expect(limit().value).toBe('150');
    expect((screen.getByRole('combobox', { name: 'Window' }) as HTMLSelectElement).value).toBe('day');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(JSON.parse(puts(calls).at(-1)!.body!)).toEqual({
      spec: { limit: 150, window: 'day', note: 'Kept by the form', match: { vendor: ['fake-a'] } }, expected_version: 4,
    });
  });

  it('says the latest version already holds the changes when it does, and puts the focus on the title, not on a button that is off', async () => {
    // Someone else saved the same limit meanwhile: on top of version 4 the draft changes nothing.
    const latest = { ...STORED, version: 4, spec: { ...(STORED.spec as object), limit: 150 } as unknown as ApiObject['spec'], updated_by: 'bo@example.com' };
    const { user } = await setup({ put: () => conflict('budget support-cap is at version 4, not 3'), get: () => ({ body: latest }) });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    const note = await within(footer()).findByText(/Loaded version 4/);
    expect(note.textContent).toMatch(/by bo@example\.com\. It already holds your changes: nothing is left to save\.$/);
    expect(note.textContent).not.toMatch(/review them again/);
    expect(limit().value).toBe('150');
    // Review changes has nothing to review, so it is off and cannot take the focus: the sheet's title does.
    expect(goButton().disabled).toBe(true);
    await waitFor(() => expect(document.activeElement).toBe(sheet().querySelector('.ph-t')));
    expect(sheet().querySelector('.ph-t')!.textContent).toMatch(/support-cap/);
    // A change after that is reviewed against version 4.
    await setLimit(user, '175');
    expect(goButton().disabled).toBe(false);
  });

  it('puts the focus on the title when Create it again leaves required fields to fill, not on a button that is off', async () => {
    const notFound = { status: 404, body: { error: { code: 'not_found', message: 'budget support-cap not found' } } };
    const { user } = await setup({ put: () => notFound, props: { ready: (d) => d.window === 'day' } });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Create it again' }));
    expect(screen.getByRole('dialog', { name: /New budget/ })).toBeTruthy();
    expect(goButton().disabled).toBe(true);
    await waitFor(() => expect(document.activeElement).toBe(sheet().querySelector('.ph-t')));
  });

  it('says an object someone deleted meanwhile is gone, and creates it again from the draft', async () => {
    const notFound = { status: 404, body: { error: { code: 'not_found', message: 'budget support-cap not found' } } };
    const { user, calls, onSaved } = await setup({
      put: (req, m) => (JSON.parse(req.body!).expected_version === 3
        ? conflict('budget support-cap was deleted at version 4; the write expected version 3')
        : echo(req, m)),
      get: () => notFound,
      props: { onDeleted: vi.fn() },
    });
    expect(await moreItems(user)).toEqual(['Copy as JSON', 'Delete budget']);
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    const alert = await within(footer()).findByRole('alert');
    expect(alert.textContent).toMatch(/Someone deleted this budget since you opened it/);
    await waitFor(() => expect(document.activeElement).toBe(within(sheet()).getByRole('button', { name: 'Create it again' })));
    expect(within(sheet()).queryByRole('button', { name: 'Load the latest version' })).toBeNull();
    // A budget that is gone cannot be deleted again: Delete would only answer that it is not found.
    expect(await moreItems(user)).toEqual(['Copy as JSON']);
    await user.click(within(sheet()).getByRole('button', { name: 'Create it again' }));
    expect(screen.getByRole('dialog', { name: /New budget/ })).toBeTruthy();
    expect(await moreItems(user)).toEqual(['Copy as JSON']);
    expect(limit().value).toBe('150');
    await review(user);
    await screen.findByRole('button', { name: 'Create budget' });
    await user.click(screen.getByRole('button', { name: 'Create budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(JSON.parse(puts(calls).at(-1)!.body!)).toEqual({
      spec: { limit: 150, window: 'month', note: 'Kept by the form', match: { vendor: ['fake-a'] } }, expected_version: 0,
    });
  });

  it('says the object is gone on a 404 to its review too', async () => {
    const { user } = await setup({ put: () => ({ status: 404, body: { error: { code: 'not_found', message: 'budget support-cap not found' } } }) });
    await setLimit(user, '150');
    await review(user);
    expect((await within(footer()).findByRole('alert')).textContent).toMatch(/Someone deleted this budget since you opened it/);
    expect(within(sheet()).getByRole('button', { name: 'Create it again' })).toBeTruthy();
    expect(within(sheet()).queryByRole('button', { name: 'Review changes' })).toBeNull();
  });

  it('shows a refused eval gate with its checks, not as a version conflict', async () => {
    const { user } = await setup({
      put: () => ({
        status: 409,
        body: { error: { code: 'check_failed', message: 'the eval gate of support.reply refused the change', checks: [
          { name: 'eval_gate', ok: false, message: 'variant default of support.reply: accuracy 0.62 is under 0.80' },
          { name: 'eval_gate', ok: true, message: 'variant default of support.reply: latency 900 ms is under 2,000 ms' },
        ] } },
      }),
    });
    await setLimit(user, '150');
    await review(user);
    const alert = await screen.findByRole('alert');
    expect(footer().contains(alert)).toBe(true);
    expect(alert.textContent).toContain('the eval gate of support.reply refused the change');
    expect(alert.textContent).toContain('variant default of support.reply: accuracy 0.62 is under 0.80');
    expect(alert.textContent).not.toContain('eval_gate');
    expect(alert.textContent).not.toContain('latency');
    expect(alert.textContent).not.toMatch(/since you opened it/);
    expect(within(sheet()).queryByRole('button', { name: 'Load the latest version' })).toBeNull();
  });

  it('shows the warnings of a dry run in the review, above the note', async () => {
    const { user } = await setup({
      put: (req, m) => {
        const res = echo(req, m) as { body: Record<string, unknown> };
        return { body: { ...res.body, warnings: [{
          name: 'thinking_level', ok: false, advisory: true,
          message: 'operation support.reply asks for thinking max, but model small-1 has no thinking control: no level is sent',
        }] } };
      },
    });
    await setLimit(user, '150');
    await review(user);
    const warn = await screen.findByText(/bobr warns/);
    expect(warn.closest('.oe-warn')!.textContent).toContain('operation support.reply asks for thinking max');
    expect(warn.closest('.oe-warn')!.textContent).not.toContain('thinking_level');
    expect(warn.compareDocumentPosition(screen.getByLabelText('Note (optional)')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows the server\'s message on a 400 or a 403', async () => {
    const first = await setup({ put: () => invalid('limit must be more than 0') });
    await setLimit(first.user, '150');
    await review(first.user);
    expect((await screen.findByRole('alert')).textContent).toBe('limit must be more than 0');
    first.unmount();

    const second = await setup({ put: () => invalid('budget writes need the admin role', 403) });
    await setLimit(second.user, '150');
    await review(second.user);
    expect((await screen.findByRole('alert')).textContent).toBe('budget writes need the admin role');
  });

  it('shows a 409 on save the same way, and turns Save off until the latest version is loaded', async () => {
    let n = 0;
    const { user, onSaved, calls } = await setup({ put: (req, m) => (n++ === 0 ? echo(req, m) : conflict('budget support-cap is at version 4, not 3')) });
    await setLimit(user, '150');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Save budget' }));
    expect((await screen.findByRole('alert')).textContent).toMatch(/changed this budget since you opened it/);
    expect(onSaved).not.toHaveBeenCalled();
    expect((screen.getByRole('button', { name: 'Save budget' }) as HTMLButtonElement).disabled).toBe(true);
    await user.type(screen.getByLabelText('Note (optional)'), '{Enter}');
    expect(puts(calls)).toHaveLength(2);
    expect(within(sheet()).getByRole('button', { name: 'Load the latest version' })).toBeTruthy();
  });

  it('creates a new object: a Name field, expected_version 0, and the server\'s message for a name in use', async () => {
    const { user, calls, container } = await setup({
      put: (req, m) => (req.query.get('dry_run') === 'true' && m![2] === 'taken' ? conflict('budget taken exists already') : echo(req, m)),
      props: { object: undefined, initial: { limit: 50 }, nameHint: 'For example support-cap' },
    });
    expectFormFirst(container);
    expect(screen.getByRole('dialog', { name: 'New budget' })).toBeTruthy();
    const name = screen.getByLabelText('Name');
    // A new object puts the focus in its first field.
    expect(document.activeElement).toBe(name);
    expect(screen.getByText('For example support-cap')).toBeTruthy();

    await user.type(name, 'Bad Name');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toMatch(/A name is 1 to 128 characters/);
    expect(name.getAttribute('aria-invalid')).toBe('true');
    expect(puts(calls)).toHaveLength(0);

    await user.clear(name);
    await user.type(name, 'taken');
    expect(name.getAttribute('aria-invalid')).toBeNull();
    await review(user);
    expect((await within(footer()).findByRole('alert')).textContent).toBe('budget taken exists already');
    expect(name.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(name);

    await user.clear(name);
    await user.type(name, 'new-cap');
    await review(user);
    // A new object's review lists every field that is set.
    await screen.findByRole('button', { name: 'Create budget' });
    expect(reviewLines()).toEqual(linesFor(null, { limit: 50 }));
    const dry = puts(calls).at(-1)!;
    expect(dry.path).toBe('/admin/v1/objects/budget/new-cap');
    expect(JSON.parse(dry.body!)).toEqual({ spec: { limit: 50 }, expected_version: 0 });
    expect(screen.getByRole('button', { name: 'Create budget' })).toBeTruthy();
  });

  it('keeps a fixed name for a new object and shows no Name field', async () => {
    const { user, calls } = await setup({ props: { object: undefined, name: 'project', initial: { limit: 10 } } });
    expect(screen.queryByLabelText('Name')).toBeNull();
    await review(user);
    await screen.findByRole('button', { name: 'Create budget' });
    expect(puts(calls)[0].path).toBe('/admin/v1/objects/budget/project');
  });

  it('asks before closing with unsaved changes', async () => {
    const { user, onClose } = await setup();
    await setLimit(user, '150');
    await user.click(screen.getAllByRole('button', { name: 'Close' })[0]);
    const dialog = await screen.findByRole('dialog', { name: 'Discard your changes?' });
    expect(onClose).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Discard your changes?' })).toBeNull();
    expect(limit().value).toBe('150');

    await user.keyboard('{Escape}');
    const again = await screen.findByRole('dialog', { name: 'Discard your changes?' });
    // Dropping edits nobody saved deletes nothing that is stored: the dialog's filled button, not a red one.
    expect(within(again).getByRole('button', { name: 'Discard changes' }).className).toBe('btn pri');
    await user.click(within(again).getByRole('button', { name: 'Discard changes' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes at once with no changes', async () => {
    const { user, onClose } = await setup();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog', { name: 'Discard your changes?' })).toBeNull();
  });

  it('asks before closing a new object when only its name is typed', async () => {
    const { user, onClose } = await setup({ props: { object: undefined, initial: { limit: 50 } } });
    await user.type(screen.getByLabelText('Name'), 'half');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByRole('dialog', { name: 'Discard your changes?' })).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('deletes from the More menu with an optional note, and shows a refusal as the server says it', async () => {
    let refuse = true;
    const onDeleted = vi.fn();
    const { user, calls } = await setup({
      del: () => (refuse ? conflict('budget support-cap is still used by operation support.reply') : { body: { object: STORED, change: { id: 43 } } }),
      props: { onDeleted },
    });
    const dialog = await openDelete(user);
    const confirm = within(dialog).getByRole('button', { name: 'Delete budget' }) as HTMLButtonElement;
    // The note is optional: Delete is on before anything is typed.
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);
    expect((await within(dialog).findByRole('alert')).textContent).toBe('budget support-cap is still used by operation support.reply');
    expect(onDeleted).not.toHaveBeenCalled();
    const [first] = calls.filter((c) => c.method === 'DELETE');
    expect(first.path).toBe('/admin/v1/objects/budget/support-cap');
    expect(first.query.get('expected_version')).toBe('3');
    expect(first.headers['X-Bobr-Reason']).toBeUndefined();

    refuse = false;
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'Not used any more');
    await user.click(confirm);
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect(calls.filter((c) => c.method === 'DELETE')[1].headers['X-Bobr-Reason']).toBe('Not used any more');
  });

  it('after a delete refused because the object changed, reads it again, says so, and the next press deletes the version now stored', async () => {
    const onDeleted = vi.fn();
    let at = 4;
    const del: FixtureRoute['reply'] = (req, m) => (req.query.get('expected_version') === String(at)
      ? { body: { object: { ...STORED, name: m![2], version: at }, change: { id: 42 } } }
      : conflict(`budget support-cap is at version ${at}, not ${req.query.get('expected_version')}`));
    const { user, calls } = await setup({ del, get: () => ({ body: { ...STORED, version: at, updated_by: 'bo@example.com' } }), props: { onDeleted } });
    const deletes = () => calls.filter((c) => c.method === 'DELETE').map((c) => c.query.get('expected_version'));
    const reads = () => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/budget/support-cap').length;
    const dialog = await openDelete(user);
    const press = () => user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await press();
    // The words of the Delete on an object's page (registry/DeleteObject.tsx), not the server's line about versions.
    expect((await within(dialog).findByRole('alert')).textContent)
      .toBe('This budget changed since the page read it, and is at version 4 now. Delete budget deletes that version.');
    expect([deletes(), reads()]).toEqual([['3'], 1]);
    expect(onDeleted).not.toHaveBeenCalled();
    // Changed once more before the second press: the editor reads again and names the newer version.
    at = 5;
    await press();
    await waitFor(() => expect(within(dialog).getByRole('alert').textContent).toMatch(/is at version 5 now/));
    expect([deletes(), reads()]).toEqual([['3', '4'], 2]);
    await press();
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect(deletes()).toEqual(['3', '4', '5']);
    expect(screen.queryByRole('dialog', { name: 'Delete budget support-cap?' })).toBeNull();
  });

  it('reads the changed object through the reload its caller passes, and through its own read when that answers nothing', async () => {
    const onDeleted = vi.fn();
    const del: FixtureRoute['reply'] = (req, m) => (req.query.get('expected_version') === '6'
      ? { body: { object: { ...STORED, name: m![2], version: 6 }, change: { id: 42 } } }
      : conflict('budget support-cap is at version 6, not 3'));
    // The caller's read answers the object: the editor asks the server nothing more.
    const reload = vi.fn(() => Promise.resolve<ApiObject | undefined>({ ...STORED, version: 6 }));
    const first = await setup({ del, get: () => ({ body: { ...STORED, version: 6 } }), props: { onDeleted, reload } });
    let dialog = await openDelete(first.user);
    await first.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/is at version 6 now/);
    expect(reload).toHaveBeenCalledTimes(1);
    expect(first.calls.filter((c) => c.method === 'GET' && c.path.startsWith('/admin/v1/objects/'))).toHaveLength(0);
    await first.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    first.unmount();
    // A page's own reload answers nothing (it only renews what the page shows): the editor reads the object itself.
    const renew = vi.fn(() => Promise.resolve());
    const second = await setup({ del, get: () => ({ body: { ...STORED, version: 6 } }), props: { onDeleted, reload: renew } });
    dialog = await openDelete(second.user);
    await second.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/is at version 6 now/);
    expect(renew).toHaveBeenCalledTimes(1);
    expect(second.calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/budget/support-cap')).toHaveLength(1);
  });

  it('a reload that fails leaves the server\'s own answer and a Delete that can be pressed again', async () => {
    const said = 'budget support-cap is at version 4, not 3';
    for (const reload of [() => { throw new Error('the page is gone'); }, () => Promise.reject(new Error('the read failed'))]) {
      const { user, calls, unmount } = await setup({ del: () => conflict(said), get: () => ({ body: { ...STORED, version: 4 } }), props: { onDeleted: vi.fn(), reload } });
      const dialog = await openDelete(user);
      const button = within(dialog).getByRole('button', { name: 'Delete budget' });
      await user.click(button);
      expect((await within(dialog).findByRole('alert')).textContent).toBe(said);
      await user.click(button);
      await waitFor(() => expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(2));
      unmount();
    }
  });

  it('keeps the server\'s own words for a delete refused at the same version, or when the object cannot be read again', async () => {
    const used = 'budget support-cap is still used by the alert Support spend';
    // Still used: the read answers the version the editor holds, so nothing changed and the refusal stands.
    const first = await setup({ del: () => conflict(used), get: () => ({ body: STORED }), props: { onDeleted: vi.fn() } });
    let dialog = await openDelete(first.user);
    await first.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe(used);
    await first.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(first.calls.filter((c) => c.method === 'DELETE').map((c) => c.query.get('expected_version'))).toEqual(['3', '3']));
    first.unmount();
    // The read fails: the server's answer to the delete is what the dialog says.
    const second = await setup({ del: () => conflict('budget support-cap is at version 4, not 3'), get: () => ({ status: 500, body: { error: { code: 'internal', message: 'boom' } } }), props: { onDeleted: vi.fn() } });
    dialog = await openDelete(second.user);
    await second.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('budget support-cap is at version 4, not 3');
    second.unmount();
    // A refusal that is no conflict is not read again.
    const third = await setup({ del: () => invalid('Only an admin can delete a budget.', 403), get: () => ({ body: STORED }), props: { onDeleted: vi.fn() } });
    dialog = await openDelete(third.user);
    await third.user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('Only an admin can delete a budget.');
    expect(third.calls.filter((c) => c.method === 'GET' && c.path.startsWith('/admin/v1/objects/'))).toHaveLength(0);
  });

  it('refuses a delete note that cannot travel in a header, and sends nothing', async () => {
    const onDeleted = vi.fn();
    const { user, calls } = await setup({ props: { onDeleted } });
    const dialog = await openDelete(user);
    await user.click(within(dialog).getByLabelText('Note (optional)'));
    await user.paste('x'.repeat(1001));
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/^Too long: a request header holds at most 1,000 bytes/);
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    expect(onDeleted).not.toHaveBeenCalled();
  });

  it('says how a deleted object comes back with the command that brings this one back', async () => {
    const { user } = await setup({ props: { onDeleted: vi.fn() } });
    const dialog = await openDelete(user);
    const word = within(dialog).getByText('reverted');
    const help = document.getElementById(word.getAttribute('aria-describedby')!)!.textContent!;
    expect(help).toContain('bobr revert budget support-cap');
    // A deleted object has no page, so no Changes tab to revert it from.
    expect(help).not.toMatch(/Changes tab/);
  });

  it('shows no Delete without onDeleted or for a new object', async () => {
    const first = await setup();
    expect(await moreItems(first.user)).toEqual(['Copy as JSON']);
    first.unmount();
    const { user } = await setup({ props: { object: undefined, onDeleted: () => undefined } });
    expect(await moreItems(user)).toEqual(['Copy as JSON']);
  });

  it('is read-only, with no Review or Save, for a role that cannot edit the kind', async () => {
    const { user, container } = await setup({ me: { ...ADMIN, role: 'change' }, props: { onDeleted: () => undefined } });
    // A budget needs admin.
    // The form sits in a disabled fieldset, which disables every control in it.
    expect(limit().matches(':disabled')).toBe(true);
    expect(screen.getByRole('combobox', { name: 'Window' }).matches(':disabled')).toBe(true);
    expect(screen.queryByRole('button', { name: 'Review changes' })).toBeNull();
    expect(screen.queryByRole('button', { name: /Save/ })).toBeNull();
    expect(await moreItems(user)).toEqual(['Copy as JSON']);
    expect(screen.getByText(/needs the admin role/)).toBeTruthy();
    expectFormFirst(container);
  });

  it('ignores set for a role that cannot edit, and says so in ctx.readOnly', async () => {
    const seen: boolean[] = [];
    await setup({
      me: { ...ADMIN, role: 'change' },
      form: (draft, set, ctx) => {
        seen.push(ctx.readOnly);
        // A control no fieldset disables, as a custom widget can be.
        return (
          <>
            <BudgetForm draft={draft} set={set} ctx={ctx} />
            <div role="button" tabIndex={0} onClick={() => set(patch(draft, { limit: 999 }))}>Set 999</div>
          </>
        );
      },
    });
    // A browser sends this click: only form controls are disabled by the fieldset.
    act(() => {
      fireEvent.click(screen.getByRole('button', { name: 'Set 999' }));
    });
    expect(limit().value).toBe('100');
    expect(seen.at(-1)).toBe(true);
  });

  it('lets the change role edit a kind it may write, and asks a change key who it acts for', async () => {
    const { user, calls, onSaved } = await setup({
      me: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' },
      props: { kind: 'group', noun: 'group' },
    });
    expect(limit().matches(':disabled')).toBe(false);
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save group' });
    // A dry run sends no note, but a change key's dry run still says on whose behalf.
    expect(puts(calls)[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(puts(calls)[0].headers['X-Bobr-On-Behalf-Of']).toBe('Checked from the app');
    const behalf = screen.getByLabelText('On behalf of');
    await user.click(screen.getByRole('button', { name: 'Save group' }));
    expect(screen.getByText(/Name the person or issue/)).toBeTruthy();
    expect(puts(calls)).toHaveLength(1);
    await user.type(behalf, 'OPS-142');
    await user.click(screen.getByRole('button', { name: 'Save group' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(puts(calls)[1].headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
  });

  it('shows the on-behalf-of field when the server asks for it', async () => {
    let n = 0;
    const { user } = await setup({
      put: (req, m) => (n++ === 1 && !req.headers['X-Bobr-On-Behalf-Of']
        ? invalid('X-Bobr-On-Behalf-Of is required for a change key: name the person or issue the change is for')
        : echo(req, m)),
    });
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(screen.queryByLabelText('On behalf of')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    expect((await screen.findByRole('alert')).textContent).toMatch(/X-Bobr-On-Behalf-Of is required/);
    expect(screen.getByLabelText('On behalf of')).toBeTruthy();
  });

  it('shows the form\'s problem in the footer, marks its field and puts the focus in it', async () => {
    const { user, calls } = await setup({
      props: { problem: (d) => (d.limit !== null && d.limit > 0 ? undefined : { field: 'limit', message: 'Enter a limit above 0.' }) },
    });
    await setLimit(user, '0');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toBe('Enter a limit above 0.');
    expect(limit().getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(limit());
    expect(puts(calls)).toHaveLength(0);
    await user.type(limit(), '5');
    expect(limit().getAttribute('aria-invalid')).toBeNull();
    expect(within(footer()).queryByRole('alert')).toBeNull();
  });

  it('scrolls only the drawer\'s body to the field with a problem, never the drawer box or the page around it', async () => {
    // scrollIntoView scrolls every box around the field, the drawer's own box too, which is meant not to scroll:
    // a field too near the end to be centred slid the header out of view. jsdom lays nothing out, so the body
    // sits at 100 to 500 and the field at 900 to 940.
    const into = vi.fn();
    Element.prototype.scrollIntoView = into;
    const tops = new WeakMap<Element, number>();
    vi.spyOn(Element.prototype, 'scrollTop', 'get').mockImplementation(function (this: Element) {
      return tops.get(this) ?? 0;
    });
    vi.spyOn(Element.prototype, 'scrollTop', 'set').mockImplementation(function (this: Element, v: number) {
      tops.set(this, v);
    });
    vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
      if (this.classList.contains('oe-scroll')) return new DOMRect(0, 100, 400, 400);
      if ((this as HTMLElement).dataset.field === 'limit') return new DOMRect(0, 900, 400, 40);
      return new DOMRect(0, 0, 0, 0);
    });
    try {
      const { user } = await setup({
        props: { problem: (d) => (d.limit !== null && d.limit > 0 ? undefined : { field: 'limit', message: 'Enter a limit above 0.' }) },
      });
      await setLimit(user, '0');
      await review(user);
      expect(document.activeElement).toBe(limit());
      expect(into).not.toHaveBeenCalled();
      // The field's middle comes to the body's middle: 900 - 100 - (400 - 40) / 2.
      expect(document.querySelector('.oe-scroll')!.scrollTop).toBe(620);
      expect(document.querySelector('.panel.modal')!.scrollTop).toBe(0);
    } finally {
      vi.restoreAllMocks();
      delete (Element.prototype as Partial<Element>).scrollIntoView;
    }
  });

  it('takes a list of problems: the footer shows the first and how many more, and marks every field named', async () => {
    const { user, calls } = await setup({
      props: {
        problem: (d) => (d.limit !== null && d.limit > 0 ? undefined : [
          { field: 'limit', message: 'Enter a limit above 0.' },
          { field: 'window', message: 'Pick how often it starts over.' },
          'Name a vendor or a model somewhere.',
        ]),
      },
    });
    await setLimit(user, '0');
    await review(user);
    const alert = within(footer()).getByRole('alert');
    expect(alert.textContent).toMatch(/^Enter a limit above 0\. 2 more problems to fix\./);
    // A problem that names no field shows in the footer's list, so none is out of sight.
    expect(within(alert).getByRole('listitem').textContent).toBe('Name a vendor or a model somewhere.');
    expect(limit().getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByRole('combobox', { name: 'Window' }).getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByText('Pick how often it starts over.')).toBeTruthy();
    expect(document.activeElement).toBe(limit());
    expect(puts(calls)).toHaveLength(0);
    await user.type(limit(), '5');
    expect(screen.getByRole('combobox', { name: 'Window' }).getAttribute('aria-invalid')).toBeNull();
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
  });

  it('holds the review while a part of the form holds a problem', async () => {
    function Pending() {
      useFormProblem({ field: 'window', message: 'Add the new alert, or cancel it.' });
      return null;
    }
    const { user, calls } = await setup({
      form: (draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} /><Pending /></>,
    });
    await setLimit(user, '150');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toBe('Add the new alert, or cancel it.');
    expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'Window' }));
    expect(puts(calls)).toHaveLength(0);
  });

  it('refuses to review while a multi-value field holds text not added: the problem shows under it, and the focus goes in', async () => {
    const { user, calls } = await setup({
      form: (draft, set, ctx) => (
        <>
          <BudgetForm draft={draft} set={set} ctx={ctx} />
          <Field label="Hosts" data-field="hosts" error={ctx.errorFor('hosts')}>
            <MultiSelect value={draft.hosts ?? []} options={[]} allowCustom placeholder="Type a host"
              onChange={(v) => set(patch(draft, { hosts: v.length ? v : undefined }))} />
          </Field>
        </>
      ),
    });
    const hosts = screen.getByRole('combobox', { name: 'Hosts' }) as HTMLInputElement;
    const said = 'Press Enter to add "eu-west", or clear it.';
    await user.type(hosts, 'eu-west');
    await user.tab();
    expect(hosts.value).toBe('eu-west');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toBe(said);
    // Under the field, once: the field's error says it now.
    const field = document.querySelector('[data-field="hosts"]') as HTMLElement;
    expect(within(field).getByText(said).className).toBe('field-err');
    expect(hosts.getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(hosts);
    expect(puts(calls)).toHaveLength(0);
    expect(screen.queryByRole('button', { name: 'Save budget' })).toBeNull();
    await user.keyboard('{Enter}');
    expect(hosts.value).toBe('');
    expect(within(field).queryByText(said)).toBeNull();
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(specOf(puts(calls)[0])).toMatchObject({ hosts: ['eu-west'] });
  });

  it('counts text not added among the other problems, and marks a field with no Field of its own', async () => {
    const { user, calls } = await setup({
      props: { problem: (d) => (d.limit !== null && d.limit > 0 ? undefined : { field: 'limit', message: 'Enter a limit above 0.' }) },
      form: (draft, set, ctx) => (
        <>
          <BudgetForm draft={draft} set={set} ctx={ctx} />
          <div data-field="hosts">
            <MultiSelect aria-label="Hosts" value={draft.hosts ?? ['eu-1']} options={[]} allowCustom
              onChange={(v) => set(patch(draft, { hosts: v }))} />
          </div>
        </>
      ),
    });
    const hosts = screen.getByRole('combobox', { name: 'Hosts' }) as HTMLInputElement;
    await setLimit(user, '0');
    await user.type(hosts, 'eu-west');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toBe('Press Enter to add "eu-west", or clear it. 1 more problem to fix.');
    expect(limit().getAttribute('aria-invalid')).toBe('true');
    // The focus goes to the text, not to the chip's remove button before it.
    expect(document.activeElement).toBe(hosts);
    // With no Field around it, the field's own line says it.
    expect(within(document.querySelector('[data-field="hosts"]') as HTMLElement).getByText('Press Enter to add "eu-west", or clear it.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  it('a ProblemScope keeps the problems of its parts from the review', async () => {
    const held = new Map<string, Problem>();
    const hold = (id: string, p: Problem | undefined) => {
      if (p === undefined) held.delete(id);
      else held.set(id, p);
    };
    function Pending() {
      useFormProblem({ field: 'inner.limit', message: 'The inner form has a problem.' });
      return null;
    }
    const { user, calls } = await setup({
      form: (draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} /><ProblemScope hold={hold}><Pending /></ProblemScope></>,
    });
    expect([...held.values()]).toEqual([{ field: 'inner.limit', message: 'The inner form has a problem.' }]);
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(puts(calls)).toHaveLength(1);
  });

  it('holds the form while bobr checks, and drops an answer for a draft that changed meanwhile', async () => {
    let gate = held();
    const { user, calls } = await setup({ put: async (req, m) => {
      await gate.gate;
      return echo(req, m);
    } });
    await setLimit(user, '150');
    await review(user);
    expect(limit().matches(':disabled')).toBe(true);
    expect(within(sheet()).getByRole('button', { name: 'Checking' })).toBeTruthy();
    // A form's own effect changes the draft while the check runs.
    act(() => outside.set!(patch(outside.draft!, { limit: 160 })));
    await act(async () => gate.release());
    expect(await within(footer()).findByText(/You changed the form while bobr checked it/)).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Save budget' })).toBeNull();
    expect(limit().matches(':disabled')).toBe(false);
    expect(limit().value).toBe('160');

    gate = held();
    await review(user);
    await act(async () => gate.release());
    await screen.findByRole('button', { name: 'Save budget' });
    expect(reviewLines()).toEqual(linesFor(BUDGET, { ...BUDGET, limit: 160 }));
    expect(puts(calls)).toHaveLength(2);
  });

  it('blocks Save on a draft that changed after its review, and keeps drawing what was reviewed', async () => {
    const { user, calls } = await setup({ props: { extra: (_b, after) => <p>Would have used {after.limit} USD</p> } });
    await setLimit(user, '150');
    await review(user);
    await screen.findByText('Would have used 150 USD');
    expect((screen.getByRole('button', { name: 'Save budget' }) as HTMLButtonElement).disabled).toBe(false);
    act(() => outside.set!(patch(outside.draft!, { limit: 170 })));
    expect(within(footer()).getByText(/Changed since your review/)).toBeTruthy();
    expect((screen.getByRole('button', { name: 'Save budget' }) as HTMLButtonElement).disabled).toBe(true);
    expect(screen.getByText('Would have used 150 USD')).toBeTruthy();
    await user.type(screen.getByLabelText('Note (optional)'), '{Enter}');
    expect(puts(calls)).toHaveLength(1);
  });

  it('titles the review and asks for no note before Save', async () => {
    const { user } = await setup();
    await setLimit(user, '150');
    await review(user);
    expect(await screen.findByRole('dialog', { name: 'Review changes' })).toBeTruthy();
    expect(within(footer()).queryByText(/reason|note/i)).toBeNull();
    expect((screen.getByRole('button', { name: 'Save budget' }) as HTMLButtonElement).disabled).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(limit().value).toBe('150');
  });

  it('keeps the form and what it holds while the review shows', async () => {
    const { user } = await setup({
      form: (draft, set, ctx) => (
        <>
          <BudgetForm draft={draft} set={set} ctx={ctx} />
          <input aria-label="Scratch" />
        </>
      ),
    });
    await user.type(screen.getByLabelText('Scratch'), 'typed but not in the spec');
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect((screen.getByLabelText('Scratch') as HTMLInputElement).value).toBe('typed but not in the spec');
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Review changes' }));
  });

  it('says in the form\'s place that it cannot show the stored budget, and Review still runs', async () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const odd: ApiObject = { ...STORED, spec: { ...(STORED.spec as object), match: { vendor: 'fake-a' } } as unknown as ApiObject['spec'] };
    const { user, calls, container } = await setup({
      props: { object: odd },
      form: (draft, set, ctx) => (
        <>
          <BudgetForm draft={draft} set={set} ctx={ctx} />
          <p>Vendors: {draft.match?.vendor.join(', ')}</p>
        </>
      ),
    });
    const said = screen.getByText(/^This form cannot show the stored budget as it is \(.+\)\. Press Review changes to let bobr say what is wrong, or copy it as JSON from the More menu\.$/);
    expect(said.className).toBe('oe-note err');
    // No JSON view and no tab: the drawer stays on the form, with its More menu and Review.
    expect(screen.queryByRole('tab')).toBeNull();
    expectFormFirst(container);
    expect(within(sheet()).getByRole('button', { name: 'More' })).toBeTruthy();
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(specOf(puts(calls)[0])).toEqual(odd.spec);
    quiet.mockRestore();
  });

  it('asks before the page goes elsewhere with unsaved changes', async () => {
    history.replaceState(null, '', '/#/budgets');
    const { user } = await setup();
    await setLimit(user, '150');
    act(() => {
      location.hash = '#/spend';
    });
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    // The address goes back with a step of the history, as Back would.
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(limit().value).toBe('150');

    act(() => {
      location.hash = '#/spend';
    });
    await user.click(within(await screen.findByRole('dialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave the page' }));
    await waitFor(() => expect(location.hash).toBe('#/spend'));
  });

  it('holds the new address back from the page, whose router hears of it first', async () => {
    history.replaceState(null, '', '/#/budgets?edit=support-cap');
    // The page draws the editor from the router (useRoute), which hears of a new address before the
    // editor does. A router that drew the new address before the guard answered, or while the address
    // goes back, would take the editor and its question away: here the page would draw "The list".
    const { user } = await setup({ routed: true });
    await setLimit(user, '150');
    act(() => {
      location.hash = '#/spend';
    });
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    expect(screen.queryByText('The list')).toBeNull();
    await waitFor(() => expect(location.hash).toBe('#/budgets?edit=support-cap'));
    expect(screen.queryByText('The list')).toBeNull();
    expect(limit().value).toBe('150');
    // As Discard changes: nothing stored is lost, so the button is the dialog's filled one, not a red one.
    expect(within(dialog).getByRole('button', { name: 'Leave the page' }).className).toBe('btn pri');
    await user.click(within(dialog).getByRole('button', { name: 'Leave the page' }));
    expect(await screen.findByText('The list')).toBeTruthy();
    expect(location.hash).toBe('#/spend');
  });

  it('keeps the focus on the button that waits for bobr, and puts it on the next step after the answer', async () => {
    let h = held();
    let answer: 'none' | 'echo' | 'fail' | 'conflict' = 'none';
    const latest = { ...STORED, version: 4 };
    const g = held();
    const { user } = await setup({
      put: async (req, m) => {
        await h.gate;
        if (answer === 'none') return { body: { changed: false } };
        if (answer === 'fail' && req.query.get('dry_run') !== 'true') return { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } };
        if (answer === 'conflict' && req.query.get('dry_run') !== 'true') return conflict('budget support-cap is at version 4, not 3');
        return echo(req, m);
      },
      get: async () => {
        await g.gate;
        return { body: latest };
      },
    });
    await setLimit(user, '150');
    const go = within(sheet()).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement;
    await user.click(go);
    // While bobr checks, the button says so and keeps the focus: a disabled button would drop it on the body.
    await within(sheet()).findByRole('button', { name: 'Checking' });
    expect(go.disabled).toBe(false);
    expect(go.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(go);
    h.release();
    await within(footer()).findByText(/Nothing to change/);
    expect(document.activeElement).toBe(go);

    answer = 'fail';
    await setLimit(user, '160');
    await user.click(go);
    const save = (await screen.findByRole('button', { name: 'Save budget' })) as HTMLButtonElement;
    h = held();
    await user.click(save);
    expect(save.disabled).toBe(false);
    expect(save.getAttribute('aria-disabled')).toBe('true');
    h.release();
    await within(footer()).findByText('the store is down');
    expect(document.activeElement).toBe(save);

    // A version conflict turns Save off: the focus goes to Load the latest version, and after it to Review.
    answer = 'conflict';
    await user.click(save);
    const load = await within(sheet()).findByRole('button', { name: 'Load the latest version' });
    await waitFor(() => expect(document.activeElement).toBe(load));
    await user.click(load);
    expect(load.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(load);
    g.release();
    await screen.findByText(/Loaded version 4/);
    await waitFor(() => expect(document.activeElement).toBe(within(sheet()).getByRole('button', { name: 'Review changes' })));
  });

  it('never asks a second time after Discard, Save or Delete in an editor the address opens', async () => {
    const open = () => act(() => {
      history.replaceState(null, '', '/#/budgets?edit=support-cap');
      window.dispatchEvent(new HashChangeEvent('hashchange', { oldURL: location.href, newURL: location.href }));
    });
    history.replaceState(null, '', '/#/budgets');
    const onDeleted = vi.fn(() => navigate('#/budgets'));
    const { user, onSaved } = await setup({ routed: true, props: { onDeleted } });
    const gone = async () => {
      await waitFor(() => expect(screen.queryByRole('spinbutton', { name: 'Limit' })).toBeNull());
      expect(location.hash).toBe('#/budgets');
      expect(screen.queryByRole('dialog', { name: 'Leave without saving?' })).toBeNull();
    };

    // Discard
    open();
    await setLimit(user, '150');
    await user.click(within(sheet()).getByRole('button', { name: 'Cancel' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Discard your changes?' })).getByRole('button', { name: 'Discard changes' }));
    await gone();

    // Save
    open();
    await setLimit(user, '150');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    await gone();

    // Delete
    open();
    await setLimit(user, '150');
    const dialog = await openDelete(user);
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    await gone();
  });

  it('holds the address without asking while a save runs, and the save still answers', async () => {
    history.replaceState(null, '', '/#/budgets');
    const h = held();
    const { user, onSaved } = await setup({
      put: async (req, m) => {
        if (req.query.get('dry_run') !== 'true') await h.gate;
        return echo(req, m);
      },
    });
    await setLimit(user, '150');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    act(() => {
      location.hash = '#/spend';
    });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    // The address goes back with a step of the history, as Back would.
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(screen.queryByRole('dialog', { name: 'Leave without saving?' })).toBeNull();
    h.release();
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
  });

  it('lets one address through after Leave the page, and asks again for the next', async () => {
    history.replaceState(null, '', '/#/budgets?state=ok');
    const { user } = await setup();
    await setLimit(user, '150');
    act(() => {
      location.hash = '#/budgets';
    });
    await user.click(within(await screen.findByRole('dialog', { name: 'Leave without saving?' })).getByRole('button', { name: 'Leave the page' }));
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    // The same screen draws the editor still, with the draft: the next address and a reload ask again.
    expect(limit().value).toBe('150');
    const unload = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(true);
    act(() => {
      location.hash = '#/spend';
    });
    expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
  });
});

// What the acceptance run and the review of the forms found in the shared editor (task 47h).
describe('ObjectEditor: what the acceptance run found', () => {
  const WITH_HEADERS: ApiObject = { ...STORED, spec: { ...(STORED.spec as object), headers: { 'X-A': '1' } } as unknown as ApiObject['spec'] };
  // headersForm is the budget form with a key-value field, as a vendor's static headers.
  const headersForm = (draft: Spec, set: (next: Spec) => void, ctx: FormContext<Spec>) => (
    <>
      <BudgetForm draft={draft} set={set} ctx={ctx} />
      <Field label="Headers" data-field="headers" error={ctx.errorFor('headers')}>
        <KeyValueRows value={draft.headers ?? {}} keyLabel="Header" valueLabel="Value" addLabel="Add header"
          onChange={(h) => set(patch(draft, { headers: h }))} />
      </Field>
    </>
  );
  const settings = (version: number, extra: Partial<ApiObject> = {}): ApiObject => ({ ...STORED, kind: 'settings', name: 'project', version, ...extra });

  it('holds the review on a key-value row it would not save, with the problem under the row, once', async () => {
    const { user, calls } = await setup({ props: { object: WITH_HEADERS }, form: headersForm });
    const value = screen.getByRole('textbox', { name: 'Value 1' });
    await user.clear(value);
    await user.type(value, '2');
    await user.click(screen.getByRole('button', { name: 'Add header' }));
    await user.type(screen.getByRole('textbox', { name: 'Header 2' }), 'X-A');
    await user.type(screen.getByRole('textbox', { name: 'Value 2' }), 'secret-route');
    await review(user);
    const said = '"X-A" is in row 1 already. Remove row 2, or change it.';
    expect(within(footer()).getByRole('alert').textContent).toBe(said);
    expect(puts(calls)).toHaveLength(0);
    // Under the row, and not again under the whole field; the focus is in the row's key.
    const field = document.querySelector('[data-field="headers"]') as HTMLElement;
    expect(within(field).getAllByText(said)).toHaveLength(1);
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Header 2' }));
    await user.type(screen.getByRole('textbox', { name: 'Header 2' }), '-2');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(specOf(puts(calls)[0])).toMatchObject({ headers: { 'X-A': '2', 'X-A-2': 'secret-route' } });
  });

  it('asks before closing when a key-value row holds a value with no key', async () => {
    const { user, onClose, calls } = await setup({ props: { object: WITH_HEADERS }, form: headersForm });
    await user.click(screen.getByRole('button', { name: 'Add header' }));
    await user.type(screen.getByRole('textbox', { name: 'Value 2' }), 'secret-route');
    await review(user);
    expect(within(footer()).getByRole('alert').textContent).toBe('Row 2 has a value but no header. Add a header, or remove the row.');
    expect(puts(calls)).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByRole('dialog', { name: 'Discard your changes?' })).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('shows a refusal that is no version conflict as the server says it, after Load the latest version reads the same version', async () => {
    const refused = 'experiment exp-1 is running: its control cannot change';
    const { user, calls } = await setup({ put: () => conflict(refused), get: () => ({ body: STORED }) });
    await setLimit(user, '150');
    await review(user);
    expect((await within(footer()).findByRole('alert')).textContent).toMatch(/^Someone changed this budget/);
    await user.click(within(sheet()).getByRole('button', { name: 'Load the latest version' }));
    const alert = await within(footer()).findByText(new RegExp(refused));
    expect(alert.textContent).toBe(`bobr refused this change: ${refused}`);
    expect(alert.textContent).not.toMatch(/Someone changed/);
    // Nothing to load: the conflict is over, the draft stays, and the next step is to change it and review.
    expect(within(sheet()).queryByRole('button', { name: 'Load the latest version' })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(within(sheet()).getByRole('button', { name: 'Review changes' })));
    expect(limit().value).toBe('150');
    expect(screen.getByText(/^Version 3/)).toBeTruthy();
    // The same refusal again is said as one at once, with nothing to load.
    await setLimit(user, '160');
    await review(user);
    expect(puts(calls)).toHaveLength(2);
    await waitFor(() => expect(within(footer()).getByRole('alert').textContent).toBe(`bobr refused this change: ${refused}`));
    expect(within(sheet()).queryByRole('button', { name: 'Load the latest version' })).toBeNull();
    expect(within(sheet()).getByRole('button', { name: 'Review changes' })).toBeTruthy();
  });

  it('still offers the latest version on a version conflict after a refusal', async () => {
    const refused = 'experiment exp-1 is running: its control cannot change';
    let n = 0;
    const { user } = await setup({
      put: () => conflict(++n === 1 ? refused : 'budget support-cap is at version 4, not 3'),
      get: () => ({ body: n === 1 ? STORED : { ...STORED, version: 4 } }),
    });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    await within(footer()).findByText(`bobr refused this change: ${refused}`);
    await setLimit(user, '160');
    await review(user);
    expect((await within(footer()).findByRole('alert')).textContent).toMatch(/^Someone changed this budget since you opened it \(budget support-cap is at version 4, not 3\)/);
    await user.click(within(sheet()).getByRole('button', { name: 'Load the latest version' }));
    expect(await screen.findByText(/^Loaded version 4/)).toBeTruthy();
  });

  it('asks before closing or leaving while a part of the form holds input it will not review', async () => {
    history.replaceState(null, '', '/#/budgets');
    function AddBox() {
      const [n, setN] = useState<number | null>(null);
      useFormProblem(n === null ? undefined : { field: 'new_alert', message: `Finish the new alert at ${n}%, or cancel it.` });
      return (
        <Field label="Alert at" data-field="new_alert">
          <NumberField value={n} unit="%" onChange={setN} />
        </Field>
      );
    }
    const { user, onClose } = await setup({ form: (draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} /><AddBox /></> });
    await user.type(screen.getByRole('spinbutton', { name: 'Alert at' }), '80');
    expect(goButton().disabled).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Discard your changes?' })).getByRole('button', { name: 'Cancel' }));
    await user.keyboard('{Escape}');
    await user.click(within(await screen.findByRole('dialog', { name: 'Discard your changes?' })).getByRole('button', { name: 'Cancel' }));
    act(() => {
      location.hash = '#/spend';
    });
    expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(onClose).not.toHaveBeenCalled();
  });

  it('asks before closing or leaving while a multi-value field holds text not added', async () => {
    history.replaceState(null, '', '/#/budgets');
    const { user, onClose } = await setup({
      form: (draft, set, ctx) => (
        <>
          <BudgetForm draft={draft} set={set} ctx={ctx} />
          <Field label="Hosts" data-field="hosts" error={ctx.errorFor('hosts')}>
            <MultiSelect value={draft.hosts ?? []} options={[]} allowCustom onChange={(v) => set(patch(draft, { hosts: v.length ? v : undefined }))} />
          </Field>
        </>
      ),
    });
    await user.type(screen.getByRole('combobox', { name: 'Hosts' }), 'eu-west');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await user.click(within(await screen.findByRole('dialog', { name: 'Discard your changes?' })).getByRole('button', { name: 'Cancel' }));
    act(() => {
      location.hash = '#/spend';
    });
    expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeTruthy();
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(onClose).not.toHaveBeenCalled();
  });

  it('keeps a pick in a select of the form: watching for typed input does not draw the old value back', async () => {
    const { user, calls } = await setup();
    const window = screen.getByRole('combobox', { name: 'Window' }) as HTMLSelectElement;
    await user.selectOptions(window, 'day');
    expect(window.value).toBe('day');
    await review(user);
    await screen.findByRole('button', { name: 'Save budget' });
    expect(specOf(puts(calls)[0])).toMatchObject({ window: 'day' });
  });

  it('closes at once when a part holds a problem of the stored object and nothing was typed', async () => {
    function Stored() {
      useFormProblem({ field: 'window', message: 'Pick a window this budget can count in.' });
      return null;
    }
    const { user, onClose } = await setup({ form: (draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} /><Stored /></> });
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog', { name: 'Discard your changes?' })).toBeNull();
  });

  it('asks before leaving when the person adds held input to a problem the stored object brought', async () => {
    history.replaceState(null, '', '/#/budgets');
    function Stored() {
      useFormProblem({ field: 'window', message: 'Pick a window this budget can count in.' });
      return null;
    }
    function AddBox() {
      const [n, setN] = useState<number | null>(null);
      useFormProblem(n === null ? undefined : { field: 'new_alert', message: `Finish the new alert at ${n}%, or cancel it.` });
      return (
        <Field label="Alert at" data-field="new_alert">
          <NumberField value={n} unit="%" onChange={setN} />
        </Field>
      );
    }
    const { user, onClose } = await setup({ form: (draft, set, ctx) => <><BudgetForm draft={draft} set={set} ctx={ctx} /><Stored /><AddBox /></> });
    // The stored object's own problem keeps the review open: pressing it says the problem.
    expect(goButton().disabled).toBe(false);
    await user.type(screen.getByRole('spinbutton', { name: 'Alert at' }), '80');
    act(() => {
      location.hash = '#/spend';
    });
    const leave = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    await waitFor(() => expect(location.hash).toBe('#/budgets'));
    expect(onClose).not.toHaveBeenCalled();
    // Cleared again, only the stored object's own problem is left: nothing of theirs to lose.
    await user.click(within(leave).getByRole('button', { name: 'Cancel' }));
    await user.clear(screen.getByRole('spinbutton', { name: 'Alert at' }));
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Discard your changes?' })).toBeNull();
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  // The summary and the review's extra read the draft too: a stored spec they cannot read ({} where they
  // expect a list) says so in their place, and the page stays.
  it('keeps the page when the summary or the extra cannot read the stored spec, and Review still works', async () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const CANNOT = /^This form cannot show the stored budget as it is \(.+\)\. Press Review changes to let bobr say what is wrong, or copy it as JSON from the More menu\.$/;
    const odd: ApiObject = { ...STORED, spec: { ...(STORED.spec as object), match: { vendor: {} } } as unknown as ApiObject['spec'] };
    const { user, calls } = await setup({
      props: {
        object: odd,
        summary: (d) => <p className="words">Counts the vendors {d.match?.vendor.join(', ')}</p>,
        extra: (_b, a) => <p>Would count {a.match?.vendor.map((v) => v.toUpperCase()).join(', ')}</p>,
      },
    });
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    expect(within(dialog).getByText(CANNOT)).toBeTruthy();
    expect(limit().value).toBe('100');

    // Review sends the dry run; the extra that cannot read the draft says so in its place.
    await setLimit(user, '150');
    await review(user);
    expect(await screen.findByText('bobr checked this with a dry run. Nothing is saved yet.')).toBeTruthy();
    expect(specOf(puts(calls)[0])).toEqual({ ...(odd.spec as object), limit: 150 });
    expect(within(document.querySelector('.oe-review') as HTMLElement).getByText(CANNOT)).toBeTruthy();

    // Back, and a draft the summary can read draws it again.
    await user.click(screen.getByRole('button', { name: 'Back' }));
    act(() => outside.set!(patch(outside.draft!, { match: { vendor: ['fake-b'] } })));
    expect(screen.getByText('Counts the vendors fake-b')).toBeTruthy();
    expect(screen.queryByText(CANNOT)).toBeNull();
    quiet.mockRestore();
  });

  it('goes on to the dry run when the form\'s own check throws on a spec it does not expect, so the server says what is wrong', async () => {
    // The suite form's check reads scorers as a Map; a spec the CLI wrote holds {} there.
    const odd: ApiObject = { ...STORED, spec: { ...(STORED.spec as object), scorers: {} } as unknown as ApiObject['spec'] };
    const { user, calls } = await setup({
      props: { object: odd, problem: (d) => ([...(d as unknown as { scorers: Map<string, number> }).scorers.entries()].length ? undefined : 'Add a scorer.') },
      put: () => invalid('scorers: an object of scorer names, not {}'),
    });
    await setLimit(user, '150');
    await review(user);
    expect((await within(footer()).findByRole('alert')).textContent).toBe('scorers: an object of scorer names, not {}');
    expect(puts(calls)).toHaveLength(1);
  });

  it('says the change in bobr\'s words when the form\'s describe throws', async () => {
    const { user } = await setup({ props: { describe: () => { throw new TypeError('x.map is not a function'); } } });
    await setLimit(user, '150');
    await review(user);
    const want = linesFor(BUDGET, { ...BUDGET, limit: 150 });
    await waitFor(() => expect(reviewLines()).toEqual(want));
  });

  it('sends On behalf of on a change key\'s delete', async () => {
    const onDeleted = vi.fn();
    const { user, calls } = await setup({
      me: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' },
      props: { kind: 'group', noun: 'group', onDeleted },
    });
    const dialog = await openDelete(user, 'group');
    await user.click(within(dialog).getByRole('button', { name: 'Delete group' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/Name the person or issue/);
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    await user.type(within(dialog).getByLabelText('On behalf of'), 'OPS-142');
    await user.click(within(dialog).getByRole('button', { name: 'Delete group' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect(calls.find((c) => c.method === 'DELETE')!.headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
  });

  it('deletes at the version it loaded after a version conflict', async () => {
    const latest = { ...STORED, version: 4, updated_by: 'bo@example.com' };
    const onDeleted = vi.fn();
    const { user, calls } = await setup({ put: () => conflict('budget support-cap is at version 4, not 3'), get: () => ({ body: latest }), props: { onDeleted } });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    await screen.findByText(/Loaded version 4/);
    const dialog = await openDelete(user);
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect(calls.find((c) => c.method === 'DELETE')!.query.get('expected_version')).toBe('4');
  });

  it('shows no version line for an object not stored yet, and names whose version it is for a part of a larger object', async () => {
    const first = await setup({ props: { object: undefined, initial: { limit: 50 } } });
    expect(screen.queryByText(/Version/)).toBeNull();
    first.unmount();
    // Settings the server reads as version 0 were never written: a channel added to them is their first write.
    const unwritten = await setup({ props: { kind: 'settings', noun: 'settings', name: 'project', title: 'Add a channel', object: settings(0, { updated_at: '0001-01-01T00:00:00Z', updated_by: undefined }) } });
    expect(screen.queryByText(/Version|version 0|Jan 1/)).toBeNull();
    unwritten.unmount();
    // A new part of stored settings is a new thing too: the version is the settings', not its own.
    const added = await setup({ props: { kind: 'settings', noun: 'settings', name: 'project', title: 'Add a destination', newPart: true, object: settings(12) } });
    expect(screen.queryByText(/Version|version 12/)).toBeNull();
    added.unmount();
    await setup({ props: { kind: 'settings', noun: 'settings', name: 'project', title: 'Edit otlp', object: settings(12) } });
    expect(document.querySelector('.oe-meta')!.textContent).toMatch(/^Project settings, version 12, changed \w+ \d+ by ana@example\.com$/);
  });

  it('names the settings a new part goes into in its review', async () => {
    const { user } = await setup({ props: { kind: 'settings', noun: 'settings', name: 'project', title: 'Add a channel', newPart: true, object: settings(12) } });
    await setLimit(user, '150');
    await review(user);
    expect((await screen.findByText(/version 12$/, { selector: '.oe-which' })).textContent).toBe('Project settings, version 12');
  });

  it('names the object in words in the review: the noun, then its name, or what settings are for', async () => {
    const { user, unmount } = await setup({ props: { kind: 'settings', noun: 'settings', name: 'project', title: 'Add a channel', object: settings(12) } });
    await setLimit(user, '150');
    await review(user);
    expect((await screen.findByText(/version 12$/, { selector: '.oe-which' })).textContent).toBe('Project settings, version 12');
    unmount();
    const whole = await setup({ props: { kind: 'settings', noun: 'project settings', name: 'project', object: settings(12) } });
    await setLimit(whole.user, '150');
    await review(whole.user);
    expect((await screen.findByText(/version 12$/, { selector: '.oe-which' })).textContent).toBe('Project settings, version 12');
  });

  it('shows the name\'s problem with the form\'s own, all at once', async () => {
    const { user, calls } = await setup({
      props: {
        object: undefined, initial: { limit: null },
        problem: (d) => (d.limit === null ? [{ field: 'limit', message: 'Enter a limit above 0.' }, { field: 'window', message: 'Pick how often it starts over.' }] : undefined),
      },
    });
    // With no name the button waits; a name bobr would refuse is said with the rest.
    await user.type(screen.getByLabelText('Name'), 'Team A');
    await review(user);
    const alert = within(footer()).getByRole('alert');
    expect(alert.textContent).toMatch(/^A name is 1 to 128 characters.* 2 more problems to fix\.$/);
    expect(screen.getByLabelText('Name').getAttribute('aria-invalid')).toBe('true');
    expect(limit().getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByRole('combobox', { name: 'Window' }).getAttribute('aria-invalid')).toBe('true');
    expect(document.activeElement).toBe(screen.getByLabelText('Name'));
    expect(puts(calls)).toHaveLength(0);
  });
});

describe('ObjectEditor: Copy as JSON and the note, at their edges', () => {
  it('copies a new object\'s draft as JSON, since nothing is stored yet', async () => {
    const { user } = await setup({ props: { object: undefined, initial: { limit: 50, window: 'day' } } });
    await setLimit(user, '60');
    await user.click(within(sheet()).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Copy as JSON' }));
    expect(await navigator.clipboard.readText()).toBe(JSON.stringify({ limit: 60, window: 'day' }, null, 2));
    expect((await within(footer()).findByRole('status')).textContent).toBe('Copied the budget as JSON.');
  });

  it('copies the latest stored version after Load the latest version, not the one the drawer opened at', async () => {
    const latest = { ...STORED, version: 4, spec: { ...(STORED.spec as object), window: 'day' } as unknown as ApiObject['spec'] };
    let first = true;
    const { user } = await setup({
      put: (req, m) => {
        if (first) {
          first = false;
          return conflict('budget support-cap is at version 4, not 3');
        }
        return echo(req, m);
      },
      get: () => ({ body: latest }),
    });
    await setLimit(user, '150');
    await review(user);
    await user.click(await within(sheet()).findByRole('button', { name: 'Load the latest version' }));
    await screen.findByText(/Loaded version 4/);
    await user.click(within(sheet()).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Copy as JSON' }));
    expect(await navigator.clipboard.readText()).toBe(JSON.stringify(latest.spec, null, 2));
  });

  it('keeps Copy as JSON, read only, for a role that cannot edit the kind', async () => {
    const { user } = await setup({ me: { ...ADMIN, role: 'read' }, props: { onDeleted: () => undefined } });
    await user.click(within(sheet()).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Copy as JSON' }));
    expect(await navigator.clipboard.readText()).toBe(JSON.stringify(STORED.spec, null, 2));
    // The sheet's own close button and the one in place of Cancel are both named Close.
    expect(within(sheet()).getAllByRole('button', { name: 'Close' }).length).toBeGreaterThan(0);
  });

  it('takes a note of only spaces as no note on a save', async () => {
    const { user, calls, onSaved } = await setup();
    await setLimit(user, '150');
    await review(user);
    await user.type(await screen.findByLabelText('Note (optional)'), '   ');
    await user.click(screen.getByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(puts(calls).map((c) => c.headers['X-Bobr-Reason'])).toEqual([undefined, undefined]);
  });

  it('takes a note of only spaces as no note on a delete', async () => {
    const onDeleted = vi.fn();
    const { user, calls } = await setup({ props: { onDeleted } });
    const dialog = await openDelete(user);
    await user.type(within(dialog).getByLabelText('Note (optional)'), '   ');
    await user.click(within(dialog).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect(calls.filter((c) => c.method === 'DELETE').map((c) => c.headers['X-Bobr-Reason'])).toEqual([undefined]);
  });

  it('sends what a change key typed in On behalf of on its dry run, not the stand-in', async () => {
    const { user, calls } = await setup({
      me: { project: 'demo', name: 'ci-bot', kind: 'key', role: 'change' },
      props: { kind: 'group', noun: 'group' },
    });
    await setLimit(user, '150');
    await review(user);
    await user.type(await screen.findByLabelText('On behalf of'), 'OPS-7');
    await user.click(screen.getByRole('button', { name: 'Back' }));
    await setLimit(user, '160');
    await review(user);
    await screen.findByRole('button', { name: 'Save group' });
    expect(puts(calls).map((c) => c.headers['X-Bobr-On-Behalf-Of'])).toEqual(['Checked from the app', 'OPS-7']);
    expect(puts(calls).map((c) => c.headers['X-Bobr-Reason'])).toEqual([undefined, undefined]);
  });
});

describe('EditorPlace', () => {
  it("holds a stored object's place while it is read: the editor's sheet and title, a line that says it loads, and Close", async () => {
    const onClose = vi.fn();
    render(<EditorPlace noun="budget" name="team-a.support-cap" onClose={onClose} />);
    const dialog = screen.getByRole('dialog', { name: 'budget team-a.support-cap' });
    const panel = dialog.closest('.panel')!;
    expect(['sht', 'oe', 'oe-sheet'].every((c) => panel.classList.contains(c))).toBe(true);
    // The title the editor gives the object once it is there, so nothing moves when it arrives.
    expect(panel.querySelector('.oe-title')!.innerHTML).toBe('<span class="oe-kind">budget</span> <span class="oe-name">team-<wbr>a.<wbr>support-<wbr>cap</span>');
    const wait = within(dialog).getByRole('status');
    expect([wait.className, wait.textContent]).toEqual(['oe-wait', 'Loading the budget']);
    expect(within(dialog).queryByRole('button', { name: 'Try again' })).toBeNull();
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('says what went wrong when the read failed, with Try again when the caller can read again', async () => {
    const onRetry = vi.fn();
    render(<EditorPlace noun="judge" name="tone" error={new ApiError(404, 'not_found', 'judge tone was not found')} onRetry={onRetry} onClose={() => undefined} />);
    const dialog = screen.getByRole('dialog', { name: 'judge tone' });
    expect(within(dialog).getByText('judge tone was not found')).toBeTruthy();
    expect(within(dialog).queryByRole('status')).toBeNull();
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });
});

describe('object-editor.css', () => {
  it("starts a stored object's title with a capital, the kind's first letter, on a wide screen and a phone", async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/object-editor.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // The title's text stays "operation support.reply" (the dialog's name, a link's words): the capital is drawn.
    expect(css).toContain('.oe-kind::first-letter{text-transform:uppercase}');
    // On a phone the title is inline text, where a first letter is styled only in a box of its own.
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.oe-sheet .ph-t .oe-kind{display:inline-block;font-size:inherit;font-weight:inherit}');
  });

  it('clips the drawer box and the editor\'s body, so only the form scrolls, whatever asks to scroll them', async () => {
    // Vitest hands a test every stylesheet as an empty string, so this one is read from disk. The app's types
    // leave Node's out, hence the module name in a variable and the one function named.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/object-editor.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const valueOf = (selector: string, prop: string) => [...css.matchAll(/([^{}]*)\{([^}]*)\}/g)]
      .filter((m) => m[1].split(',').map((x) => x.trim()).includes(selector))
      .map((m) => new RegExp(`(?:^|;)${prop}:([^;]+)`).exec(m[2])?.[1]).filter(Boolean).at(-1);
    expect(valueOf('.panel.oe', 'overflow')).toBe('clip');
    expect(valueOf('.panel.oe .pbody', 'overflow')).toBe('clip');
    // A clipped box is no scroll box, so the body's flex min-height would grow to the whole form and push the
    // footer out of the drawer.
    expect(valueOf('.panel.oe .pbody', 'min-height')).toBe('0');
    // In a sheet the editor adds no scroll box of its own, and its footer sits in the sheet's footer slot.
    expect(valueOf('.oe-sheet .oe-scroll', 'overflow')).toBe('visible');
    expect(valueOf('.oe-sheet .oe-foot', 'border-top')).toBe('0');
  });
});

describe('the editor on a sheet', () => {
  it('opens as a sheet, with the More menu, Cancel and the filled button in its bar', async () => {
    await setup();
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    expect(dialog.closest('.sht')).not.toBeNull();
    // oe is the editor's class, which the drawers of the screens share; oe-sheet marks the editor on its sheet.
    expect(dialog.classList.contains('oe')).toBe(true);
    expect(dialog.classList.contains('oe-sheet')).toBe(true);
    const foot = footer();
    expect(dialog.contains(foot)).toBe(true);
    // The footer carries a line when there is one, and no button of the form.
    expect(within(foot).queryByRole('button')).toBeNull();
    const bar = dialog.querySelector<HTMLElement>('.ph-acts')!;
    expect(within(bar).getByRole('button', { name: 'More' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Review changes' })).toBeTruthy();
    expect(within(bar).getByRole('button', { name: 'Cancel' })).toBeTruthy();
  });

  it('keeps Back and Save in the bar of the review', async () => {
    const { user } = await setup();
    await setLimit(user, '120');
    await review(user);
    const dialog = await screen.findByRole('dialog', { name: 'Review changes' });
    await within(dialog).findByText(/dry run/);
    const bar = dialog.querySelector<HTMLElement>('.ph-acts')!;
    expect(within(bar).getByRole('button', { name: 'Save budget' })).toBeTruthy();
    // Back puts the focus on the filled button of the form, wherever the sheet draws it.
    await user.click(within(bar).getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Review changes' })));
  });

  it('says Close to a reader, with no filled button', async () => {
    await setup({ me: { ...ADMIN, role: 'read' } });
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    // The bar's one outline button says Close. The sheet's own chevron is still drawn, for the pointer: a screen
    // reader and the Tab key get one Close, not two.
    const acts = [...dialog.querySelectorAll<HTMLElement>('.sht > .ph-acts > .btn')];
    expect(acts.map((b) => [b.textContent, b.className])).toEqual([['Close', 'btn out']]);
    expect(within(dialog).getAllByRole('button', { name: 'Close' })).toEqual(acts);
    expect(dialog.querySelector('.ph-x')).toBeTruthy();
    expect(within(dialog).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(within(dialog).queryByRole('button', { name: 'Review changes' })).toBeNull();
  });

  it('opens a new object with the suggested name, which the person can change', async () => {
    const { user, calls, onClose } = await setup({ props: { object: undefined, initial: { limit: 50 }, suggestedName: 'support-cap-2' } });
    const name = screen.getByLabelText('Name') as HTMLInputElement;
    expect(name.value).toBe('support-cap-2');
    expect(name.readOnly).toBe(false);
    // A form that only shows its suggestion is not changed: Cancel closes it without asking.
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('Discard your changes?')).toBeNull();
    await user.clear(name);
    await user.type(name, 'team-a');
    await review(user);
    await waitFor(() => expect(puts(calls).at(-1)?.path).toBe('/admin/v1/objects/budget/team-a'));
  });

  it('asks before closing once the suggested name is changed', async () => {
    const { user, onClose } = await setup({ props: { object: undefined, initial: { limit: 50 }, suggestedName: 'support-cap-2' } });
    await user.type(screen.getByLabelText('Name'), 'x');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByText('Discard your changes?')).toBeTruthy();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('ignores a suggested name for a stored object', async () => {
    await setup({ props: { suggestedName: 'other' } });
    expect(screen.getByRole('dialog', { name: 'budget support-cap' })).toBeTruthy();
    expect(screen.queryByLabelText('Name')).toBeNull();
  });

  it('draws the preview of the draft beside the form', async () => {
    const { user } = await setup({ props: { preview: (d) => <p data-testid="preview">The cap is {d.limit ?? 'not set'}</p> } });
    const dialog = screen.getByRole('dialog', { name: 'budget support-cap' });
    expect(within(dialog).getByTestId('preview').textContent).toBe('The cap is 100');
    expect(document.querySelector('.oe-scroll')!.contains(screen.getByTestId('preview'))).toBe(false);
    await setLimit(user, '120');
    expect(screen.getByTestId('preview').textContent).toBe('The cap is 120');
  });

  it('says in a toast that it saved', async () => {
    const { user, onSaved } = await setup();
    await setLimit(user, '120');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    // With the article, as every other toast in the app: "Saved the view failed-traces."
    expect((await screen.findByText(/^Saved the budget/)).textContent).toBe('Saved the budget support-cap.');
  });

  it('names what was saved as the page says, for a form that edits one part of the object', async () => {
    const { user, onSaved } = await setup({ props: { savedNoun: 'limit of the budget' } });
    await setLimit(user, '120');
    await review(user);
    // The title and the button keep the object's noun: only the toast names the part.
    await user.click(await screen.findByRole('button', { name: 'Save budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect((await screen.findByText(/^Saved the limit/)).textContent).toBe('Saved the limit of the budget support-cap.');
  });

  it('says in a toast that it created', async () => {
    const { user, onSaved } = await setup({ props: { object: undefined, initial: { limit: 50 } } });
    await user.type(screen.getByLabelText('Name'), 'team-a');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Create budget' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    // The review under the toast says "Created the budget.": the toast is the one that names it.
    // Its name and the full stop after it are one piece (ChangeLine), so the toast's own words end before the name.
    expect((await screen.findByText(/^Created the budget$/)).textContent).toBe('Created the budget team-a.');
  });

  it('says in a toast that it saved the settings, named for what they set', async () => {
    const stored: ApiObject = { ...STORED, kind: 'settings', name: 'project', version: 12 };
    const { user, onSaved } = await setup({ props: { kind: 'settings', noun: 'project settings', name: 'project', object: stored } });
    await setLimit(user, '120');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Save project settings' }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('Saved the project settings.')).toBeTruthy();
  });

  it('says in a toast that it deleted', async () => {
    const onDeleted = vi.fn();
    const { user } = await setup({ props: { onDeleted } });
    await user.click(within(sheet()).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete budget' }));
    const confirm = await screen.findByRole('dialog', { name: 'Delete budget support-cap?' });
    await user.click(within(confirm).getByRole('button', { name: 'Delete budget' }));
    await waitFor(() => expect(onDeleted).toHaveBeenCalledTimes(1));
    expect((await screen.findByText(/^Deleted the budget/)).textContent).toBe('Deleted the budget support-cap.');
  });

  it('shows no toast when the save is refused', async () => {
    const put: FixtureRoute['reply'] = (req, m) => (req.query.get('dry_run') === 'true' ? echo(req, m) : invalid('limit must be above 0'));
    const { user, onSaved } = await setup({ put });
    await setLimit(user, '120');
    await review(user);
    await user.click(await screen.findByRole('button', { name: 'Save budget' }));
    expect(await within(footer()).findByRole('alert')).toBeTruthy();
    expect(onSaved).not.toHaveBeenCalled();
    expect(screen.queryByText(/^Saved (the )?budget/)).toBeNull();
  });
});

describe('scrollBox', () => {
  it('is the nearest box around an element that scrolls, or the element where none does', () => {
    const outer = document.createElement('div');
    const mid = document.createElement('div');
    const inner = document.createElement('div');
    outer.append(mid);
    mid.append(inner);
    document.body.append(outer);
    try {
      expect(scrollBox(inner)).toBe(inner);
      outer.style.overflowY = 'auto';
      expect(scrollBox(inner)).toBe(outer);
      mid.style.overflowY = 'scroll';
      expect(scrollBox(inner)).toBe(mid);
      inner.style.overflowY = 'auto';
      expect(scrollBox(inner)).toBe(inner);
      expect(scrollBox(null)).toBeNull();
    } finally {
      outer.remove();
    }
  });
});

// What the design review and the verifier of the sheet found: the bar's chrome, the words and the state of the
// filled button, the review step's ways out, the fields' grid and the preview.
describe('the editor\'s bar and its filled button', () => {
  const bar = () => document.querySelector<HTMLElement>('.sht > .ph-acts')!;
  const barButtons = () => within(bar()).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent);
  const go = () => bar().querySelector<HTMLButtonElement>('.btn.pri')!;

  it('says Review and create for a new record, and waits for its name', async () => {
    const { user, calls } = await setup({ props: { object: undefined } });
    expect(go().textContent).toBe('Review and create');
    expect(go().disabled).toBe(true);
    expect(screen.queryByRole('button', { name: 'Review changes' })).toBeNull();
    // Enter in the empty Name field asks bobr nothing.
    await user.type(screen.getByLabelText('Name'), '{Enter}');
    expect(puts(calls)).toHaveLength(0);
    await user.type(screen.getByLabelText('Name'), 'team-a');
    expect(go().disabled).toBe(false);
    await user.clear(screen.getByLabelText('Name'));
    expect(go().disabled).toBe(true);
  });

  it('waits for the form\'s required fields too, when the form says which they are', async () => {
    const { user } = await setup({ props: { object: undefined, name: 'team-a', ready: (d) => d.limit !== null } });
    expect(go().textContent).toBe('Review and create');
    expect(go().disabled).toBe(true);
    await setLimit(user, '5');
    expect(go().disabled).toBe(false);
  });

  it('says in words what a new record\'s button waits for, not only in its tooltip', async () => {
    // No name yet: the footer says so, and the greyed button is described by it.
    const { user, unmount } = await setup({ props: { object: undefined, ready: (d) => d.limit !== null } });
    const said = () => document.getElementById(go().getAttribute('aria-describedby') ?? '')?.textContent;
    expect(go().disabled).toBe(true);
    expect(footer().hidden).toBe(false);
    expect(footer().textContent).toBe('Give it a name first.');
    expect(said()).toBe('Give it a name first.');
    expect(go().title).toBe('Give it a name first.');
    // Named, a required field of the form still empty: the editor's sentence where the form names no field.
    await user.type(screen.getByLabelText('Name'), 'team-a');
    expect(footer().textContent).toBe('Fill in the required fields first.');
    expect(said()).toBe('Fill in the required fields first.');
    // Filled: the button is on, and the footer has nothing left to say.
    await setLimit(user, '5');
    expect(go().disabled).toBe(false);
    expect(go().hasAttribute('aria-describedby')).toBe(false);
    expect(footer().hidden).toBe(true);
    unmount();

    // A form whose problem names the field: its own sentence, the first one.
    await setup({ props: {
      object: undefined, name: 'team-a', ready: (d) => d.limit !== null,
      problem: (d) => (d.limit === null ? [{ field: 'limit', message: 'Set a limit: a budget needs one.' }, 'Pick a window.'] : undefined),
    } });
    expect(footer().textContent).toBe('Set a limit: a budget needs one.');
    expect(document.getElementById(go().getAttribute('aria-describedby')!)!.textContent).toBe('Set a limit: a budget needs one.');
    // It is a line of plain text, not an alert: nothing went wrong yet, and no field is marked.
    expect(within(footer()).queryByRole('alert')).toBeNull();
    expect(document.querySelector('.field-err')).toBeNull();
  });

  it('says nothing in the footer for a stored record that waits for a change: its button says that', async () => {
    await setup();
    expect(go().disabled).toBe(true);
    expect(go().title).toBe('Nothing changed yet.');
    expect(footer().hidden).toBe(true);
    expect(go().hasAttribute('aria-describedby')).toBe(false);
  });

  it('marks the words of its filled button that a phone may leave out', async () => {
    const { unmount } = await setup({ props: { object: undefined, name: 'team-a' } });
    expect(go().textContent).toBe('Review and create');
    expect(go().querySelector('.sht-x')!.textContent).toBe('and create');
    unmount();
    const { user } = await setup();
    expect(go().querySelector('.sht-x')!.textContent).toBe('changes');
    await setLimit(user, '250');
    await user.click(go());
    const save = await screen.findByRole('button', { name: 'Save budget' });
    expect(save.querySelector('.sht-x')!.textContent).toBe('budget');
  });

  it('is ready at once for a new record that needs nothing more: a fixed name, or a suggested one', async () => {
    const fixed = await setup({ props: { object: undefined, name: 'team-a' } });
    expect(go().disabled).toBe(false);
    fixed.unmount();
    await setup({ props: { object: undefined, suggestedName: 'support-cap' } });
    expect(go().disabled).toBe(false);
  });

  it('says Review changes for a stored record, and waits for a change', async () => {
    const { user, calls } = await setup();
    expect(go().textContent).toBe('Review changes');
    expect(go().disabled).toBe(true);
    await setLimit(user, '250');
    expect(go().disabled).toBe(false);
    // Changed back, there is nothing to review again.
    await setLimit(user, '100');
    expect(go().disabled).toBe(true);
    expect(puts(calls)).toHaveLength(0);
  });

  it('does not wait for a change when the stored record came with a problem: the press says it', async () => {
    const { user, calls } = await setup({
      props: { problem: (d) => (d.limit !== null && d.limit < 500 ? { field: 'limit', message: 'Enter a limit of 500 or more.' } : undefined) },
    });
    expect(go().disabled).toBe(false);
    await user.click(go());
    expect(screen.getByRole('alert').textContent).toBe('Enter a limit of 500 or more.');
    expect(puts(calls)).toHaveLength(0);
  });

  it('holds the chevron, the more menu, an outline Cancel and one filled button, and no footer bar', async () => {
    await setup({ props: { onDeleted: vi.fn() } });
    expect(barButtons()).toEqual(['More', 'Cancel', 'Review changes']);
    expect(within(bar()).getByRole('button', { name: 'Cancel' }).className).toBe('btn out');
    expect(sheet().querySelectorAll('.btn.pri')).toHaveLength(1);
    // One way to close beside Cancel: the chevron. No cross, and no back arrow in the title.
    expect(within(sheet()).getAllByRole('button', { name: 'Close' })).toHaveLength(1);
    // With nothing to say the footer is not drawn: the more menu is no reason for a bar of its own.
    expect(footer().hidden).toBe(true);
    expect(footer().textContent).toBe('');
  });

  it('opens the more menu downward from the bar', async () => {
    const { user } = await setup({ props: { onDeleted: vi.fn() } });
    await user.click(within(bar()).getByRole('button', { name: 'More' }));
    const menu = await screen.findByRole('menu', { name: 'More' });
    expect(menu.classList.contains('up')).toBe(false);
    expect(bar().contains(menu)).toBe(true);
  });

  it('draws the footer when there is something to say: a problem, an answer, or that a reader cannot change it', async () => {
    const { user } = await setup({ props: { problem: () => 'The limit is too high.' } });
    await setLimit(user, '250');
    await user.click(go());
    expect(footer().hidden).toBe(false);
    expect(within(footer()).getByRole('alert').textContent).toBe('The limit is too high.');
  });

  it('has three controls in the review step: the chevron, Back and the filled Save', async () => {
    const { user, onClose } = await setup();
    await setLimit(user, '250');
    await user.click(go());
    await screen.findByText('What changes');
    expect(barButtons()).toEqual(['Back', 'Save budget']);
    expect(within(sheet()).getAllByRole('button', { name: 'Close' })).toHaveLength(1);
    for (const gone of ['Cancel', 'More', 'Back to the form']) expect(within(sheet()).queryByRole('button', { name: gone })).toBeNull();
    expect(sheet().querySelector('.sht-t')!.textContent).toBe('Review changes');
    expect(sheet().querySelectorAll('.ph .ibtn, .ph button')).toHaveLength(0);
    // The chevron closes, asking first since the change is not saved; Back goes to the form.
    await user.click(within(sheet()).getByRole('button', { name: 'Close' }));
    const ask = await screen.findByRole('dialog', { name: 'Discard your changes?' });
    expect(onClose).not.toHaveBeenCalled();
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }));
    await user.click(within(bar()).getByRole('button', { name: 'Back' }));
    expect(barButtons()).toEqual(['More', 'Cancel', 'Review changes']);
    expect(document.activeElement).toBe(go());
  });

  it('says Create and the kind on the filled button of a new record\'s review', async () => {
    const { user } = await setup({ props: { object: undefined } });
    await user.type(screen.getByLabelText('Name'), 'team-a');
    await setLimit(user, '5');
    await user.click(go());
    await screen.findByText('What it creates');
    expect(barButtons()).toEqual(['Back', 'Create budget']);
  });

  // The editor's sheet as the browser reads it, without its comments.
  const editorCss = async () => (await import('node:fs' as string) as { readFileSync(p: string, e: 'utf8'): string })
    .readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/object-editor.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');

  it('lays Name out as a settings field is: the label and one line of help at the left, the field at the right', async () => {
    await setup({ props: { object: undefined, nameHint: 'Like support-cap.' } });
    const input = screen.getByLabelText('Name');
    const field = input.closest('.oe-name')!;
    expect(field.parentElement!.className).toBe('fsec oe-name-sec');
    // Left: the label, then the help. Right: the field alone.
    expect([...field.children].map((c) => [c.className, c.textContent])).toEqual([['field-t', 'NameLike support-cap.'], ['field-c', '']]);
    expect(field.querySelector('.field-t label')!.textContent).toBe('Name');
    expect(document.getElementById(input.getAttribute('aria-describedby')!)!.textContent).toBe('Like support-cap.');
    // The row says Name once, in a label that names the field: no title beside it, and none hidden.
    expect(sheet().querySelectorAll('.oe-name-sec :is(h3, label)')).toHaveLength(1);
    expect(screen.getAllByLabelText('Name')).toHaveLength(1);
    const css = await editorCss();
    // Its columns are the sheet's, as every section's are, and the label is on the field's line.
    expect(css).toContain('.oe-sheet .oe-name-sec > .oe-name{grid-template-columns:200px minmax(0,1fr);gap:0 32px;align-items:baseline}');
    expect(css).toContain('.oe-sheet.split .oe-name-sec > .oe-name{grid-template-columns:176px minmax(0,1fr);column-gap:24px}');
    // The dividing line under the Name row is the row's own: the form's first section draws none above it.
    expect(css).toContain('.oe-sheet .oe-name-sec{border-bottom:1px solid var(--line)}');
    // One line between Name and the form's first section, not two: the kit keeps the line of a section that is
    // first in a wrapper after a section, and the Name row is one.
    expect(css).toContain('.oe-sheet .oe-name-sec ~ .oe-fields > .fsec:first-child{border-top:0}');
  });

  it("says a wrong name under the field, with the help still beside it", async () => {
    const { user } = await setup({ props: { object: undefined, nameHint: 'Like support-cap.' } });
    await user.type(screen.getByLabelText('Name'), 'Not A Name');
    await setLimit(user, '5');
    await user.click(go());
    await waitFor(() => expect(sheet().querySelector('.oe-name .field-err')).toBeTruthy());
    const input = screen.getByLabelText('Name');
    expect(sheet().querySelector('.oe-name .field-err')!.parentElement!.className).toBe('field-c');
    expect(input.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!.className)).toEqual(['field-hint', 'field-err']);
    expect(input.getAttribute('aria-invalid')).toBe('true');
  });

  it("takes a line for the Name row's left column, what the name is used for: the field's own help then goes under the field", async () => {
    await setup({ props: { object: undefined, nameRowHint: 'What the CLI, the API and alerts call it.', nameHint: 'Like support-cap.' } });
    const input = screen.getByLabelText('Name');
    const field = input.closest('.oe-name')!;
    expect(field.querySelector('.field-t .field-hint')!.textContent).toBe('What the CLI, the API and alerts call it.');
    expect(field.querySelector('.field-c')!.textContent).toBe('Like support-cap.');
    // The field is described by both.
    expect(input.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)!.textContent))
      .toEqual(['What the CLI, the API and alerts call it.', 'Like support-cap.']);
  });

  it('draws its caller\'s line beside a new object\'s title: where a template came from', async () => {
    const { user } = await setup({ props: { object: undefined, initial: { limit: 50 }, suggestedName: 'support-cap-2', sub: 'From the template Support reply' } });
    const sub = sheet().querySelector('.ph-t > .sht-sub')!;
    expect(sub.textContent).toBe('From the template Support reply');
    // Outside the dialog's name, as the version line is.
    expect(screen.getByRole('dialog', { name: 'New budget' })).toBe(sheet());
    // The review has its own short title: the line is the form's.
    await review(user);
    await screen.findByRole('dialog', { name: 'Review the budget' });
    expect(sheet().querySelector('.sht-sub')).toBeNull();
  });

  it('titles the review of a new object by what is made, and of a stored one by its changes', async () => {
    // Nothing of a new object changes: the step reviews the object, as its button says it creates one.
    const made = await setup({ props: { object: undefined, initial: { limit: 50 }, suggestedName: 'support-cap-2' } });
    await review(made.user);
    const dialog = await screen.findByRole('dialog', { name: 'Review the budget' });
    expect(dialog.querySelector('.sht-t')!.textContent).toBe('Review the budget');
    expect(screen.queryByRole('dialog', { name: 'Review changes' })).toBeNull();
    expect(within(dialog).getByRole('button', { name: 'Create budget' })).toBeTruthy();
    made.unmount();
    const stored = await setup();
    await setLimit(stored.user, '120');
    await review(stored.user);
    expect((await screen.findByRole('dialog', { name: 'Review changes' })).querySelector('.sht-t')!.textContent).toBe('Review changes');
  });

  it('draws its caller\'s line after a stored object\'s version, and no line when there is neither', async () => {
    const first = await setup({ props: { sub: <>In the group <b>search</b></> } });
    expect([...sheet().querySelectorAll('.ph-t > .sht-sub > span')].map((el) => [el.className, el.textContent])).toEqual([
      ['oe-meta', expect.stringMatching(/^Version 3, changed .* by ana@example\.com$/)], ['oe-sub', 'In the group search'],
    ]);
    first.unmount();
    await setup({ props: { object: undefined, initial: { limit: 50 }, sub: '' } });
    expect(sheet().querySelector('.sht-sub')).toBeNull();
  });

  it('lets a reader who may not edit open a closed fold of the form', async () => {
    await setup({
      me: { ...ADMIN, role: 'change' },
      form: (draft, set, ctx) => (
        <Section fold defaultOpen={false} title="Limits" foldNote="2 set"><BudgetForm draft={draft} set={set} ctx={ctx} /></Section>
      ),
    });
    expect(screen.getByText(/needs the admin role/)).toBeTruthy();
    const toggle = await waitFor(() => {
      const t = screen.getByRole('button', { name: 'Limits' });
      expect(t.matches(':disabled')).toBe(false);
      return t;
    });
    expect(screen.getByText('2 set')).toBeTruthy();
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    // A browser sends this click: only form controls are disabled by the fieldset.
    act(() => {
      fireEvent.click(toggle);
    });
    expect(screen.getByRole('button', { name: 'Limits' }).getAttribute('aria-expanded')).toBe('true');
    // What it holds can be read, and still not changed.
    expect(limit().value).toBe('100');
    expect(limit().matches(':disabled')).toBe(true);
  });

  it('keeps the Name field as it looks while a check runs: it takes no key then, and does not turn into a read-only field', async () => {
    const h = held();
    const { user } = await setup({
      props: { object: undefined, initial: { limit: 50 } },
      put: async (req, m) => {
        await h.gate;
        return echo(req, m);
      },
    });
    const name = screen.getByLabelText('Name') as HTMLInputElement;
    await user.type(name, 'team-a');
    await review(user);
    await within(sheet()).findByRole('button', { name: 'Checking' });
    // readonly is the look of a field that only shows a value (form.css): not this one, for half a second.
    expect(name.readOnly).toBe(false);
    await user.type(name, 'x');
    expect(name.value).toBe('team-a');
    h.release();
    await screen.findByRole('dialog', { name: 'Review the budget' });
  });

  it('says the stored version beside the title, not on a line across the form', async () => {
    await setup();
    const sub = sheet().querySelector('.ph-t > .sht-sub')!;
    expect(sub.textContent).toMatch(/^Version 3, changed .* by ana@example\.com$/);
    expect(sheet().querySelector('.oe-form .oe-meta')).toBeNull();
    // The line is no part of the dialog's name.
    expect(screen.getByRole('dialog', { name: 'budget support-cap' })).toBe(sheet());
  });

  it('keeps a form that starts with something other than a section off the bar and off the Name row\'s line', async () => {
    const css = (await import('node:fs' as string) as { readFileSync(p: string, e: 'utf8'): string })
      .readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/object-editor.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    // One rule gives the fields the space a section has above its title, when no section is first to bring it.
    const rule = /\n(\.oe-sheet \.oe-fields:not\(:has\([^{]*\)\))\{padding-top:22px\}/.exec(css);
    expect(rule).not.toBeNull();
    const padded = (form: ReactNode) => {
      const view = render(<div className="oe-sheet"><fieldset className="oe-fields">{form}</fieldset></div>);
      const is = view.container.querySelector('fieldset')!.matches(rule![1]);
      view.unmount();
      return is;
    };
    const section = <section className="fsec"><h3>Limit</h3></section>;
    // A summary in a well or a lede first, as the alert form and the route form have: padded.
    expect(padded(<div className="al-form-body"><p className="al-words">error rate above 5%</p>{section}</div>)).toBe(true);
    expect(padded(<><p>A route is the vendors a model is served by.</p>{section}</>)).toBe(true);
    expect(padded(<div><div><p>Read this first.</p></div>{section}</div>)).toBe(true);
    // No section at all, as before: padded.
    expect(padded(<label>Limit <input /></label>)).toBe(true);
    // A section first, bare or in the form's own box: it brings its own space.
    expect(padded(section)).toBe(false);
    expect(padded(<div className="mf">{section}<p>After it.</p></div>)).toBe(false);
    expect(padded(<div><div>{section}</div></div>)).toBe(false);
  });

  it('draws the summary in the fields\' column', async () => {
    await setup({ props: { summary: (d) => <p>In words: {String(d.limit)}</p> } });
    expect(screen.getByText('In words: 100').parentElement!.className).toBe('oe-sum');
  });
});

describe('the editor\'s preview', () => {
  it('does not split the sheet for a preview that returns nothing', async () => {
    for (const nothing of [null, undefined, false, '']) {
      const view = await setup({ props: { preview: () => nothing } });
      expect(sheet().classList.contains('split')).toBe(false);
      expect(screen.queryByRole('complementary', { name: 'Preview' })).toBeNull();
      view.unmount();
    }
  });

  it('splits once the draft gives the preview something to draw', async () => {
    const { user } = await setup({ props: { preview: (d) => (d.limit === null ? null : <p>Stops at {d.limit}</p>) } });
    expect(within(screen.getByRole('complementary', { name: 'Preview' })).getByText('Stops at 100')).toBeTruthy();
    await user.clear(limit());
    expect(sheet().classList.contains('split')).toBe(false);
  });

  it('says in a few words that a preview that throws could not be drawn, not the form\'s sentence', async () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    function Broken(): never {
      throw new Error('no series');
    }
    // Thrown by the function itself, and thrown by what it returns while that draws.
    for (const preview of [() => { throw new Error('no series'); }, () => <Broken />]) {
      const view = await setup({ props: { preview } });
      const aside = screen.getByRole('complementary', { name: 'Preview' });
      expect(aside.textContent).toBe('The preview could not be drawn.');
      expect(aside.textContent).not.toMatch(/This form cannot show/);
      // The form beside it still draws.
      expect(limit().value).toBe('100');
      view.unmount();
    }
    quiet.mockRestore();
  });
});
