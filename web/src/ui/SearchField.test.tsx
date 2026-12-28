// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { SEARCH_FORMS, SearchField } from './SearchField';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function look(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/toolbar.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// RING is the selector that lights the whole field: the focus is on its text or its picker, not on the help.
const RING = '.srch:has(.srch-in :focus)';

// Bound is a screen that keeps the text.
function Bound({ onChange, error }: { onChange?: (text: string) => void; error?: string }) {
  const [text, setText] = useState('');
  return <SearchField value={text} placeholder="Search traces" error={error} onChange={(t) => { setText(t); onChange?.(t); }} />;
}

describe('SearchField', () => {
  it('is named by its placeholder and sends each change', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Bound onChange={onChange} />);
    const input = screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
    expect(input.placeholder).toBe('Search traces');
    await user.type(input, 'refund');
    expect(onChange).toHaveBeenLastCalledWith('refund');
    expect(input.value).toBe('refund');
    expect(screen.queryByRole('combobox')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('offers what the text searches, in a picker a peek hides, and sends the pick', async () => {
    const onField = vi.fn();
    const user = userEvent.setup();
    render(<SearchField value="" onChange={() => {}} placeholder="Search traces" field="input" onField={onField}
      fields={[{ value: 'name', label: 'Name' }, { value: 'input', label: 'Input' }]} />);
    const pick = screen.getByRole('combobox', { name: 'Search in' }) as HTMLSelectElement;
    expect(pick.value).toBe('input');
    expect(pick.parentElement?.className).toBe('srch-field pk-hide');
    // The picker reads as the pick and a chevron, as wide as its word; the select lies over it.
    expect(pick.parentElement?.firstElementChild?.textContent).toBe('Input');
    expect(pick.parentElement?.firstElementChild?.getAttribute('aria-hidden')).toBe('true');
    await user.selectOptions(pick, 'name');
    expect(onField).toHaveBeenCalledWith('name');
    expect(screen.getByRole('textbox', { name: 'Search traces' })).toBeTruthy();
  });

  describe('the picker of a filter key', () => {
    const KEYS = [{ key: 'role', label: 'Role' }, { key: 'client', label: 'Client' }, { key: 'status', label: 'Status' }];
    function Keyed({ start = '', onChange, onCommit }: { start?: string; onChange?(t: string): void; onCommit?(t: string): void }) {
      const [text, setText] = useState(start);
      return <SearchField value={text} placeholder="Search agents" keyMenu={KEYS} onCommit={onCommit} onChange={(t) => { setText(t); onChange?.(t); }} />;
    }

    it('is a small menu before the field that writes the chosen key and a colon into it, and leaves the caret after them', async () => {
      const onChange = vi.fn();
      const onCommit = vi.fn();
      const user = userEvent.setup();
      const { container } = render(<Keyed onChange={onChange} onCommit={onCommit} />);
      const button = screen.getByRole('button', { name: 'Filter by a field' });
      // Before the field, inside the box, and gone beside a peek as the other picker is.
      expect(button.className).toBe('srch-key');
      expect(button.closest('.pop-wrap')!.className).toContain('pk-hide');
      const input = screen.getByRole('textbox', { name: 'Search agents' }) as HTMLInputElement;
      expect(button.compareDocumentPosition(input) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(container.querySelector('.srch')!.contains(button)).toBe(true);
      expect(screen.queryByRole('menu')).toBeNull();
      await user.click(button);
      const menu = screen.getByRole('menu', { name: 'Filter by a field' });
      // Each row says the field in words and shows what it writes.
      expect(within(menu).getAllByRole('menuitem').map((r) => r.textContent)).toEqual(['Rolerole:', 'Clientclient:', 'Statusstatus:']);
      await user.click(within(menu).getByRole('menuitem', { name: /Client/ }));
      expect(onChange).toHaveBeenLastCalledWith('client:');
      expect(screen.queryByRole('menu')).toBeNull();
      expect(input.value).toBe('client:');
      expect(document.activeElement).toBe(input);
      expect([input.selectionStart, input.selectionEnd]).toEqual([7, 7]);
      // The key alone is half a term: nothing is committed until the person settles the text.
      expect(onCommit).not.toHaveBeenCalled();
      await user.keyboard('fake-a{Enter}');
      expect(onCommit).toHaveBeenLastCalledWith('client:fake-a');
    });

    it('adds the key after the words already typed, a space apart, and not twice', async () => {
      const user = userEvent.setup();
      render(<Keyed start="support" />);
      const input = screen.getByRole('textbox', { name: 'Search agents' }) as HTMLInputElement;
      const pick = async (name: RegExp) => {
        await user.click(screen.getByRole('button', { name: 'Filter by a field' }));
        await user.click(screen.getByRole('menuitem', { name }));
      };
      await pick(/Role/);
      expect(input.value).toBe('support role:');
      await pick(/Role/);
      expect(input.value).toBe('support role:');
      await user.keyboard('admin ');
      await pick(/Status/);
      expect(input.value).toBe('support role:admin status:');
    });

    it('writes a key the last word only ends in: "subrole:" is not "role:"', async () => {
      const user = userEvent.setup();
      render(<Keyed start="subrole:" />);
      await user.click(screen.getByRole('button', { name: 'Filter by a field' }));
      await user.click(screen.getByRole('menuitem', { name: /Role/ }));
      expect((screen.getByRole('textbox', { name: 'Search agents' }) as HTMLInputElement).value).toBe('subrole: role:');
    });

    it('opens and picks by keyboard, and Escape gives the focus back to its button', async () => {
      const user = userEvent.setup();
      render(<Keyed />);
      const button = screen.getByRole('button', { name: 'Filter by a field' });
      button.focus();
      await user.keyboard('{Enter}');
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: /Role/ }));
      await user.keyboard('{Escape}');
      expect(screen.queryByRole('menu')).toBeNull();
      expect(document.activeElement).toBe(button);
      await user.keyboard('{Enter}{ArrowDown}{Enter}');
      expect((screen.getByRole('textbox', { name: 'Search agents' }) as HTMLInputElement).value).toBe('client:');
    });

    it('is drawn only for a list that passes the menu its keys', () => {
      render(<SearchField value="" onChange={() => {}} placeholder="Search traces" />);
      expect(screen.queryByRole('button', { name: 'Filter by a field' })).toBeNull();
      render(<SearchField value="" onChange={() => {}} placeholder="Search calls" keyMenu={[]} />);
      expect(screen.queryByRole('button', { name: 'Filter by a field' })).toBeNull();
    });
  });

  it('turns red and reads the error under it', () => {
    render(<Bound error="status takes ok, error or running." />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    const alert = screen.getByRole('alert');
    expect(alert.textContent).toBe('status takes ok, error or running.');
    expect(alert.className).toBe('field-err srch-err');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    expect(input.getAttribute('aria-describedby')).toBe(alert.id);
    expect(input.closest('.srch')?.className).toBe('srch err');
  });

  it('passes other props to the input', async () => {
    const onKeyDown = vi.fn();
    const user = userEvent.setup();
    render(<SearchField value="" onChange={() => {}} placeholder="Search calls" name="q" onKeyDown={onKeyDown} />);
    const input = screen.getByRole('textbox', { name: 'Search calls' }) as HTMLInputElement;
    expect(input.name).toBe('q');
    await user.type(input, '{Enter}');
    expect(onKeyDown).toHaveBeenCalledTimes(1);
  });

  it("keeps a caller's id, and reads the caller's description before the error", () => {
    const { rerender } = render(<><SearchField id="q" aria-describedby="hint" value="" onChange={() => {}} placeholder="Search calls" /><p id="hint">Hint</p></>);
    const input = screen.getByRole('textbox', { name: 'Search calls' });
    expect(input.id).toBe('q');
    expect(input.closest('label')?.htmlFor).toBe('q'); // a press on the magnifier still lands in the field
    expect(input.getAttribute('aria-describedby')).toBe('hint');
    rerender(<><SearchField id="q" aria-describedby="hint" value="" onChange={() => {}} placeholder="Search calls" error="No such key." /><p id="hint">Hint</p></>);
    const alert = screen.getByRole('alert');
    expect(alert.id).toBe('q-err');
    expect(input.getAttribute('aria-describedby')).toBe('hint q-err');
  });

  it('gives two fields on a page ids of their own', () => {
    render(<><SearchField value="" onChange={() => {}} placeholder="Search calls" error="a" /><SearchField value="" onChange={() => {}} placeholder="Search traces" error="b" /></>);
    const [a, b] = screen.getAllByRole('textbox');
    expect(a.id).not.toBe('');
    expect(a.id).not.toBe(b.id);
    expect(a.getAttribute('aria-describedby')).toBe(`${a.id}-err`);
  });

  it('rests on the hairline, as every form field and the buttons of its row do: only the focus draws a stronger ring', async () => {
    const sheet = await look();
    const rest = /(?:^|\n)\.srch\{([^}]*)\}/.exec(sheet)![1];
    // On the strong line the field read as the one with the focus beside Add filter and the pickers.
    expect(rest).toContain('box-shadow:inset 0 0 0 1px var(--line)');
    expect(rest).not.toContain('var(--line-strong)');
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const form = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/form.css`, 'utf8');
    expect(form).toContain(':root :is(.input,.combo-box,.combo-multi){box-shadow:inset 0 0 0 1px var(--line)}');
    // The focus and the error still outrank the rest: each rule comes after it and names one thing more.
    expect(sheet.indexOf(`${RING}{`)).toBeGreaterThan(sheet.indexOf('.srch{'));
    expect(sheet.indexOf('.srch.err{')).toBeGreaterThan(sheet.indexOf('.srch{'));
  });

  it('draws the violet focus ring outside the red one while it has an error', async () => {
    const sheet = await look();
    expect(sheet).toContain(`${RING}{box-shadow:inset 0 0 0 1px var(--violet),0 0 0 3px color-mix(in srgb,var(--violet) 22%,transparent)}`);
    expect(sheet).toContain('.srch.err{box-shadow:inset 0 0 0 1.5px var(--red)}');
    const both = `.srch.err${RING.slice('.srch'.length)}{box-shadow:inset 0 0 0 1.5px var(--red),0 0 0 3px color-mix(in srgb,var(--violet) 22%,transparent)}`;
    expect(sheet).toContain(both);
    // The rule for both comes last, and weighs more than either.
    expect(sheet.indexOf(both)).toBeGreaterThan(sheet.indexOf('.srch.err{'));
    expect(sheet.indexOf(both)).toBeGreaterThan(sheet.indexOf(`${RING}{`));
  });

  it('rings the field for the text and its picker only: the info button has the ring alone when the focus is on it', async () => {
    const user = userEvent.setup();
    const sheet = await look();
    // No rule lights the whole field for a focus anywhere inside it.
    expect(sheet).not.toContain('.srch:focus-within');
    expect(sheet).not.toContain('.srch.err:focus-within');
    expect(sheet).toContain('.srch-q:focus-visible{outline:2px solid var(--focus);outline-offset:1px}');
    render(<SearchField value="" placeholder="Search traces" onChange={() => undefined} help fields={[{ value: 'name', label: 'Name' }]} field="name" />);
    const box = document.querySelector<HTMLElement>('.srch')!;
    // The sheet's own selector, run against the field as drawn.
    const lit = () => box.matches(RING);
    expect(lit()).toBe(false);
    await user.click(screen.getByRole('textbox', { name: 'Search traces' }));
    expect(lit()).toBe(true);
    screen.getByRole('combobox', { name: 'Search in' }).focus();
    expect(lit()).toBe(true);
    screen.getByRole('button', { name: 'Search help' }).focus();
    expect(lit()).toBe(false);
    // Nor for a focus inside the open help.
    await user.keyboard('{Enter}');
    expect(screen.getByRole('dialog', { name: 'Search help' })).toBeTruthy();
    expect(box.contains(document.activeElement)).toBe(true);
    expect(lit()).toBe(false);
  });

  it('sends a settled value apart from the keystrokes: on Enter, and on leaving the field when it changed', async () => {
    const user = userEvent.setup();
    const typed: string[] = [];
    const onCommit = vi.fn();
    const onKeyDown = vi.fn();
    const onBlur = vi.fn();
    function Screen() {
      const [text, setText] = useState('');
      return (
        <>
          <SearchField value={text} placeholder="Search traces" onChange={(t) => { typed.push(t); setText(t); }} onCommit={onCommit}
            onKeyDown={onKeyDown} onBlur={onBlur} />
          <button type="button">Elsewhere</button>
        </>
      );
    }
    render(<Screen />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    await user.type(input, 'ref');
    // Each keystroke is a change, none of them a commit.
    expect(typed).toEqual(['r', 're', 'ref']);
    expect(onCommit).not.toHaveBeenCalled();
    await user.keyboard('{Enter}');
    expect(onCommit.mock.calls).toEqual([['ref']]);
    // Leaving with what Enter already sent says nothing new.
    await user.click(screen.getByRole('button', { name: 'Elsewhere' }));
    expect(onCommit).toHaveBeenCalledTimes(1);
    await user.type(input, 'und');
    await user.tab();
    expect(onCommit.mock.calls).toEqual([['ref'], ['refund']]);
    // Enter always commits, also what it sent before: a person asks for the list again.
    await user.type(input, '{Enter}');
    expect(onCommit).toHaveBeenCalledTimes(3);
    // The caller's own handlers still hear the keys and the blur.
    expect(onKeyDown).toHaveBeenCalled();
    expect(onBlur).toHaveBeenCalled();
  });

  it('commits nothing on leaving when the value changed under the focused field, and what was typed after it when something was', async () => {
    const user = userEvent.setup();
    const onCommit = vi.fn();
    let setText: (t: string) => void = () => undefined;
    function Screen() {
      const [text, set] = useState('refund');
      setText = set;
      return (
        <>
          <SearchField value={text} placeholder="Search traces" onChange={set} onCommit={onCommit} />
          <button type="button">Elsewhere</button>
        </>
      );
    }
    render(<Screen />);
    const input = screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
    await user.click(input);
    // The address changed while the field had the focus: a saved view opened by a shortcut, Back.
    act(() => setText('order 1042'));
    expect(input.value).toBe('order 1042');
    expect(document.activeElement).toBe(input);
    await user.click(screen.getByRole('button', { name: 'Elsewhere' }));
    expect(onCommit).not.toHaveBeenCalled();
    // The same, then the person types: what they typed is theirs to commit.
    await user.click(input);
    act(() => setText('late'));
    await user.type(input, 'r');
    await user.tab();
    expect(onCommit.mock.calls).toEqual([['later']]);
    // Typed, then replaced under the field: the replacement is not the person's.
    await user.click(input);
    await user.type(input, '!');
    act(() => setText('other'));
    await user.tab();
    expect(onCommit).toHaveBeenCalledTimes(1);
  });

  it('commits what was typed when the screen writes it another way: the typing is still the person\'s', async () => {
    const user = userEvent.setup();
    const onCommit = vi.fn();
    function Upper() {
      const [text, set] = useState('');
      return <SearchField value={text} placeholder="Search traces" onChange={(t) => set(t.toUpperCase())} onCommit={onCommit} />;
    }
    render(<Upper />);
    await user.type(screen.getByRole('textbox', { name: 'Search traces' }), 'ref');
    await user.tab();
    expect(onCommit.mock.calls).toEqual([['REF']]);
  });

  it('does not commit on the Enter that ends a composition', async () => {
    const user = userEvent.setup();
    const onCommit = vi.fn();
    const onKeyDown = vi.fn();
    render(<SearchField value="にほん" placeholder="Search traces" onChange={() => undefined} onCommit={onCommit} onKeyDown={onKeyDown} />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    await user.click(input);
    // Enter picks the candidate: the browser marks the key as part of the composition, or sends key code 229.
    fireEvent.keyDown(input, { key: 'Enter', isComposing: true });
    fireEvent.keyDown(input, { key: 'Enter', keyCode: 229 });
    expect(onCommit).not.toHaveBeenCalled();
    // The caller still hears the keys, and the next Enter is the person's.
    expect(onKeyDown).toHaveBeenCalledTimes(2);
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onCommit.mock.calls).toEqual([['にほん']]);
  });

  it('follows its value when the address changes under it, and commits nothing for a change it did not make', async () => {
    const user = userEvent.setup();
    const onCommit = vi.fn();
    const { rerender } = render(<SearchField value="refund" field="name" fields={[{ value: 'name', label: 'Name' }, { value: 'text', label: 'Text' }]}
      placeholder="Search traces" onChange={() => undefined} onCommit={onCommit} />);
    const input = screen.getByRole('textbox', { name: 'Search traces' }) as HTMLInputElement;
    // A saved view or Back: the screen passes what the address holds now, the text and the pick.
    rerender(<SearchField value="order 1042" field="text" fields={[{ value: 'name', label: 'Name' }, { value: 'text', label: 'Text' }]}
      placeholder="Search traces" onChange={() => undefined} onCommit={onCommit} />);
    expect(input.value).toBe('order 1042');
    expect((screen.getByRole('combobox', { name: 'Search in' }) as HTMLSelectElement).value).toBe('text');
    await user.click(input);
    await user.tab();
    expect(onCommit).not.toHaveBeenCalled();
  });

  it('explains the typed grammar behind an info button, with the keys the screen lists as typed only', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<Bound />);
    // No help asked for: a plain search field has no button.
    expect(screen.queryByRole('button', { name: 'Search help' })).toBeNull();
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search traces"
      help={<>Typed only: <code>type:</code> and <code>meta.&lt;key&gt;:</code></>} />);
    const button = screen.getByRole('button', { name: 'Search help' });
    expect([button.className, button.getAttribute('aria-haspopup'), button.parentElement!.className]).toEqual(['srch-q', 'dialog', 'pop-wrap srch-help pk-hide']);
    await user.click(button);
    const panel = screen.getByRole('dialog', { name: 'Search help' });
    expect(panel.className).toBe('pop end');
    const rows = [...panel.querySelectorAll('.srch-gram > div')].map((r) => [r.querySelector('dt')!.textContent, r.querySelector('dd')!.textContent]);
    expect(rows).toEqual([
      ['key:value', 'Only rows with that value'],
      ['-key:value', 'Leaves those rows out'],
      ['key:val*', 'Values that start with val'],
    ]);
    expect(within(panel).getByText(/Typed only:/).textContent).toBe('Typed only: type: and meta.<key>:');
    // The list's title is "Typed filters" unless the caller names it: a search of plain words has no typed filter.
    expect(panel.querySelector('.pop-lbl')!.textContent).toBe('Typed filters');
    await user.keyboard('{Escape}');
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search runs" helpTitle="What it searches"
      help={[{ term: 'words', says: 'Runs whose suite or note has them' }]} />);
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    expect(screen.getByRole('dialog', { name: 'Search help' }).querySelector('.pop-lbl')!.textContent).toBe('What it searches');
    // Escape closes it and gives the focus back to the button; the field keeps its text.
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(button);
    // help as true is the grammar alone.
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search traces" help />);
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    expect(screen.getByRole('dialog', { name: 'Search help' }).querySelector('.srch-more')).toBeNull();
  });

  it("names the list's own keys in the help, so key:value is not a riddle", async () => {
    const user = userEvent.setup();
    const { rerender } = render(<SearchField value="" onChange={() => undefined} placeholder="Search operations" help keys={['group', 'model', 'calls']} />);
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const panel = screen.getByRole('dialog', { name: 'Search help' });
    const keys = panel.querySelector('.srch-keys')!;
    expect(keys.textContent).toBe('Keys: group model calls');
    expect([...keys.querySelectorAll('code')].map((c) => c.textContent)).toEqual(['group', 'model', 'calls']);
    // The keys come after the forms and before what the screen adds itself.
    expect(keys.previousElementSibling!.className).toBe('srch-gram');
    await user.keyboard('{Escape}');
    // No keys, or none given: no line. Keys alone ask for no help button.
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search operations" help keys={[]} />);
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    expect(screen.getByRole('dialog', { name: 'Search help' }).querySelector('.srch-keys')).toBeNull();
    await user.keyboard('{Escape}');
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search operations" keys={['group']} />);
    expect(screen.queryByRole('button', { name: 'Search help' })).toBeNull();
    expect(screen.getByRole('textbox').getAttribute('keys')).toBeNull();
  });

  it('lists only the forms the list takes when help is a list of them, and has no help button when help is false', async () => {
    const user = userEvent.setup();
    // a server that takes one exact value per key: no "-key:value", no "key:val*"
    const { rerender } = render(<SearchField value="" onChange={() => undefined} placeholder="Search the catalog" help={[SEARCH_FORMS.exact]} />);
    await user.click(screen.getByRole('button', { name: 'Search help' }));
    const panel = screen.getByRole('dialog', { name: 'Search help' });
    expect([...panel.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['key:value']);
    expect(panel.querySelector('dd')!.textContent).toBe('Only rows with that value');
    expect(panel.querySelector('.srch-more')).toBeNull();
    // the three forms by name, and a form of the list's own
    expect([SEARCH_FORMS.exact.term, SEARCH_FORMS.not.term, SEARCH_FORMS.prefix.term]).toEqual(['key:value', '-key:value', 'key:val*']);
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search the catalog"
      help={[SEARCH_FORMS.exact, SEARCH_FORMS.prefix, { term: 'calls:>100', says: 'More than 100 calls' }]} />);
    expect([...screen.getByRole('dialog', { name: 'Search help' }).querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['key:value', 'key:val*', 'calls:>100']);
    // help as true is still all three
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search the catalog" help />);
    expect([...screen.getByRole('dialog', { name: 'Search help' }).querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['key:value', '-key:value', 'key:val*']);
    // help false: no button, as with no help at all; and a list of no forms explains nothing
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search the catalog" help={false} />);
    expect(screen.queryByRole('button', { name: 'Search help' })).toBeNull();
    rerender(<SearchField value="" onChange={() => undefined} placeholder="Search the catalog" help={[]} />);
    expect(screen.queryByRole('button', { name: 'Search help' })).toBeNull();
  });

  it('keeps the help out of the label, so a press in it does not land in the field', () => {
    render(<SearchField value="" onChange={() => undefined} placeholder="Search traces" help />);
    const input = screen.getByRole('textbox', { name: 'Search traces' });
    const box = input.closest('.srch')!;
    expect(box.tagName).toBe('DIV');
    expect(input.closest('label')!.className).toBe('srch-in');
    expect(screen.getByRole('button', { name: 'Search help' }).closest('label')).toBeNull();
  });

  it('has classes of its own: the settings form owns sf', async () => {
    const sheet = await look();
    expect(sheet).not.toMatch(/\.sf\b/);
    expect(sheet).not.toContain('.sf-');
  });
});
