// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../api/client';
import { fixtureTransport } from '../fixtures/transport';
import { Field } from './kit';
import { LEVEL_WORDS, ThinkingSelect } from './ThinkingSelect';

const optionsOf = (select: HTMLElement) => [...select.querySelectorAll('option')].map((o) => [o.value, o.textContent]);

describe('ThinkingSelect', () => {
  it('offers Not set, then the six levels lowest first, in words', () => {
    render(<Field label="Thinking"><ThinkingSelect value={undefined} onChange={() => undefined} /></Field>);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    expect(select.tagName).toBe('SELECT');
    expect(optionsOf(select)).toEqual([
      ['', 'Not set'], ['none', 'None'], ['minimal', 'Minimal'], ['low', 'Low'], ['medium', 'Medium'], ['high', 'High'], ['max', 'Max'],
    ]);
    expect(select.value).toBe('');
  });

  it('writes Not set in the placeholder tone, as a combobox with nothing picked beside it, and a level in the text tone', async () => {
    const user = userEvent.setup();
    function Harness() {
      const [v, setV] = useState<string | undefined>();
      return <Field label="Thinking"><ThinkingSelect value={v} onChange={setV} /></Field>;
    }
    render(<Harness />);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    // sel-ph is the tone of a select with nothing picked (styles/form.css); the list under it keeps the text tone.
    expect(select.className).toBe('input sel-in sel-ph');
    await user.selectOptions(select, 'High');
    expect(select.className).toBe('input sel-in');
    await user.selectOptions(select, 'Not set');
    expect(select.className).toBe('input sel-in sel-ph');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/form.css`, 'utf8');
    expect(css).toContain('.sel-in.sel-ph{color:var(--faint)}');
    expect(css).toContain('.sel-in.sel-ph option{color:var(--text)}');
  });

  it('reports a pick, and Not set as undefined', async () => {
    const user = userEvent.setup();
    const onPick = vi.fn();
    function Harness() {
      const [v, setV] = useState<string | undefined>('low');
      return <Field label="Thinking"><ThinkingSelect value={v} onChange={(x) => { onPick(x); setV(x); }} /></Field>;
    }
    render(<Harness />);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    expect(select.value).toBe('low');
    await user.selectOptions(select, 'High');
    expect(onPick).toHaveBeenLastCalledWith('high');
    expect(select.value).toBe('high');
    await user.selectOptions(select, 'Not set');
    expect(onPick).toHaveBeenLastCalledWith(undefined);
    expect(select.value).toBe('');
  });

  it('shows a stored level it does not list as itself', () => {
    render(<ThinkingSelect value="xhigh" onChange={() => undefined} id="th" />);
    const select = document.getElementById('th') as HTMLSelectElement;
    expect(select.value).toBe('xhigh');
    expect(select.options[select.selectedIndex].textContent).toBe('xhigh (not in this list)');
  });

  it('names the six levels in LEVEL_WORDS', () => {
    expect(LEVEL_WORDS).toEqual({ none: 'None', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' });
  });
});

// The rows of GET /admin/v1/thinking/levels: fake-a is sent OpenAI's words, so large-1's top level reads Xhigh;
// small-1 has low and high only; small-2 has no thinking control.
const LEVELS = {
  models: [
    { name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high', 'max'], vendors: [
      { vendor: 'fake-a', vendor_model: 'fake-a/large-1', tier: 0, lane: 'sync', sends: [
        { level: 'none', sent: 'low', word: 'Low', wire: '' }, { level: 'minimal', sent: 'low', word: 'Low', wire: '' },
        { level: 'low', sent: 'low', word: 'Low', wire: '' }, { level: 'medium', sent: 'medium', word: 'Medium', wire: '' },
        { level: 'high', sent: 'high', word: 'High', wire: '' }, { level: 'max', sent: 'max', word: 'Xhigh', wire: '' },
      ] },
    ] },
    { name: 'small-1', model: 'small-1', levels: ['low', 'high'], vendors: [
      { vendor: 'fake-a', vendor_model: 'fake-a/small-1', tier: 0, lane: 'sync', sends: [
        { level: 'none', sent: 'low', word: 'Low', wire: '' }, { level: 'minimal', sent: 'low', word: 'Low', wire: '' },
        { level: 'low', sent: 'low', word: 'Low', wire: '' }, { level: 'medium', sent: 'high', word: 'High', wire: '' },
        { level: 'high', sent: 'high', word: 'High', wire: '' }, { level: 'max', sent: 'high', word: 'High', wire: '' },
      ] },
    ] },
    { name: 'small-2', model: 'small-2', levels: [], vendors: [] },
  ],
};

function answerLevels() {
  setTransport(fixtureTransport([{
    method: 'GET', path: '/admin/v1/thinking/levels',
    reply: (req) => {
      const one = LEVELS.models.filter((m) => m.name === req.query.get('model'));
      return one.length ? { body: { models: one } } : { status: 404, body: { error: { code: 'not_found', message: 'no such model' } } };
    },
  }]));
}

describe('ThinkingSelect for a model', () => {
  beforeEach(answerLevels);

  it('offers only the model\'s levels, in its vendor\'s words, and says what is sent', async () => {
    render(<Field label="Thinking"><ThinkingSelect model="large-1" value="max" onChange={() => undefined} /></Field>);
    const select = (await screen.findByRole('combobox', { name: 'Thinking' })) as HTMLSelectElement;
    await waitFor(() => expect([...select.options].map((o) => o.text)).toEqual(['Not set', 'Low', 'Medium', 'High', 'Xhigh']));
    expect(select.value).toBe('max');
    expect(screen.getByText('Sent as Xhigh')).toBeTruthy();
  });

  it('keeps a level the model lacks, says what calls send and proposes it', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Field label="Thinking"><ThinkingSelect model="small-1" value="max" onChange={onChange} /></Field>);
    expect(await screen.findByText(/does not have Max\. Calls send High\./)).toBeTruthy();
    const select = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect(select.value).toBe('max');
    expect([...select.options].map((o) => o.text)).toContain('Max (not on small-1)');
    expect(screen.queryByText(/^Sent as/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Use High' }));
    expect(onChange).toHaveBeenCalledWith('high');
  });

  it('shows no select for a model with no thinking control, and clears a level it holds', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Field label="Thinking"><ThinkingSelect model="small-2" value="low" onChange={onChange} /></Field>);
    expect(await screen.findByText(/has no thinking control\./)).toBeTruthy();
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.getByText(/takes no thinking level\. Calls send none\./)).toBeTruthy();
    // The model is a name: the text face, never the code font.
    expect([...document.querySelectorAll('.th-pick .nm')].map((n) => n.textContent)).toEqual(['small-2', 'small-2']);
    expect(document.querySelector('.th-pick .mono')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(onChange).toHaveBeenCalledWith(undefined);
  });

  it('falls back to the six levels for a model the server does not know', async () => {
    render(<Field label="Thinking"><ThinkingSelect model="new-9" value={undefined} onChange={() => undefined} /></Field>);
    const select = (await screen.findByRole('combobox', { name: 'Thinking' })) as HTMLSelectElement;
    await waitFor(() => expect(select.options).toHaveLength(7));
  });

  it('offers the six levels while the levels load, and keeps the same select, focus and all, once they come', async () => {
    let answer: () => void = () => undefined;
    setTransport(async (req) => {
      await new Promise<void>((done) => { answer = done; });
      return fixtureTransport([{ method: 'GET', path: '/admin/v1/thinking/levels', reply: () => ({ body: { models: [LEVELS.models[0]] } }) }])(req);
    });
    render(<Field label="Thinking"><ThinkingSelect model="large-1" value="high" onChange={() => undefined} /></Field>);
    const select = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect(select.options).toHaveLength(7);
    select.focus();
    answer();
    await waitFor(() => expect(select.options).toHaveLength(5));
    expect(screen.getByRole('combobox', { name: 'Thinking' })).toBe(select);
    expect(document.activeElement).toBe(select);
  });

  it('when drawn disabled, draws the button disabled, and for a model with no thinking control only its line', async () => {
    const { unmount } = render(<Field label="Thinking"><ThinkingSelect model="small-1" value="max" onChange={() => undefined} disabled /></Field>);
    const use = await screen.findByRole('button', { name: 'Use High' });
    expect((use as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement).disabled).toBe(true);
    unmount();

    render(<Field label="Thinking"><ThinkingSelect model="small-2" value="low" onChange={() => undefined} disabled /></Field>);
    expect(await screen.findByText(/has no thinking control\./)).toBeTruthy();
    expect(screen.queryByText(/takes no thinking level/)).toBeNull();
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('keeps the id on the line of a model with no thinking control, so its label still points at it', async () => {
    render(<Field label="Thinking"><ThinkingSelect model="small-2" value={undefined} onChange={() => undefined} id="th" /></Field>);
    const line = await screen.findByText(/has no thinking control\./);
    expect(line.id).toBe('th');
    expect(document.querySelector('label')!.htmlFor).toBe('th');
    expect(screen.queryByText(/takes no thinking level/)).toBeNull();
  });

  it('keeps only its button when the form says the refusal itself', async () => {
    render(<Field label="Thinking"><ThinkingSelect model="small-1" value="max" mustFix said onChange={() => undefined} /></Field>);
    expect(await screen.findByRole('button', { name: 'Use High' })).toBeTruthy();
    expect(screen.queryByText(/does not have Max/)).toBeNull();
    // The button stands alone: no amber box around nothing but it, as the warning is the form's.
    expect(document.querySelector('.th-note')).toBeNull();
    cleanup();
    render(<Field label="Thinking"><ThinkingSelect model="small-2" value="low" mustFix said onChange={() => undefined} /></Field>);
    expect(await screen.findByRole('button', { name: 'Clear' })).toBeTruthy();
    expect(screen.queryByText(/clear the level to save/)).toBeNull();
    expect(document.querySelector('.th-note')).toBeNull();
  });

  it('draws no note at all when the form says the refusal and there is no level to use', async () => {
    // embed-1 has only none: low has no nearest level, so there is no Use button either.
    setTransport(fixtureTransport([{
      method: 'GET', path: '/admin/v1/thinking/levels',
      reply: () => ({ body: { models: [{ name: 'embed-1', model: 'embed-1', levels: ['none'], vendors: [] }] } }),
    }]));
    render(<Field label="Thinking"><ThinkingSelect model="embed-1" value="low" mustFix said onChange={() => undefined} /></Field>);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    await waitFor(() => expect([...select.options].map((o) => o.value)).toEqual(['', 'none', 'low']));
    expect(screen.queryByRole('button')).toBeNull();
    expect(document.querySelector('[id$="-note"]')).toBeNull();
    expect(select.getAttribute('aria-describedby') ?? '').not.toMatch(/-note/);
  });

  it('names the empty choice as the form asks', () => {
    render(<Field label="Thinking"><ThinkingSelect value={undefined} unsetLabel="the operation's" onChange={() => undefined} /></Field>);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    expect(select.options[0].text).toBe("the operation's");
  });

  it('says so and proposes the nearest level when the model changes under a level it lacks', async () => {
    const onChange = vi.fn();
    const { rerender } = render(<Field label="Thinking"><ThinkingSelect model="large-1" value="max" onChange={onChange} /></Field>);
    expect(await screen.findByText('Sent as Xhigh')).toBeTruthy();
    expect(screen.queryByText(/does not have/)).toBeNull();
    rerender(<Field label="Thinking"><ThinkingSelect model="small-1" value="max" onChange={onChange} /></Field>);
    const note = await screen.findByText(/does not have Max\. Calls send High\./);
    expect(note.textContent).toBe('small-1 does not have Max. Calls send High.');
    expect(screen.queryByText(/^Sent as/)).toBeNull();
    const select = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    expect(select.value).toBe('max');
    expect([...select.options].map((o) => o.text)).toEqual(['Not set', 'Low', 'High', 'Max (not on small-1)']);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Use High' }));
    expect(onChange).toHaveBeenCalledWith('high');
  });
});

describe('ThinkingSelect with no model', () => {
  it('asks for no model\'s levels and offers the six, as before', async () => {
    const asked: string[] = [];
    setTransport(async (req) => {
      asked.push(req.path);
      return { status: 404, body: '{}' };
    });
    render(<Field label="Thinking"><ThinkingSelect value="medium" onChange={() => undefined} /></Field>);
    const select = screen.getByRole('combobox', { name: 'Thinking' }) as HTMLSelectElement;
    await new Promise((done) => setTimeout(done, 20));
    expect(asked).toEqual([]);
    expect([...select.options].map((o) => o.text)).toEqual(['Not set', 'None', 'Minimal', 'Low', 'Medium', 'High', 'Max']);
    expect(select.value).toBe('medium');
    expect(document.querySelector('.field-hint, .th-note')).toBeNull();
  });
});
