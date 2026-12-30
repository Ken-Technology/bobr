// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Field, Panel } from './kit';
import {
  ButtonTabs,
  ConfirmDialog,
  Dialog,
  KeyValueRows,
  NOT_SET,
  NumberField,
  RowList,
  Section,
  Select,
  Switch,
  Term,
  TextArea,
} from './form';

// jsdom lays nothing out, so a layout rule is read from its stylesheet, without the comments.
async function sheetCss(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('Switch', () => {
  it('toggles by click, by its label and by Space', async () => {
    const user = userEvent.setup();
    function Harness() {
      const [on, setOn] = useState(false);
      return <Switch checked={on} onChange={setOn} label="Cache answers" hint="Reuse an answer for the same request." />;
    }
    render(<Harness />);
    const sw = screen.getByRole('switch', { name: 'Cache answers' });
    expect(sw.getAttribute('aria-checked')).toBe('false');
    expect(document.getElementById(sw.getAttribute('aria-describedby')!)?.textContent).toBe('Reuse an answer for the same request.');
    await user.click(sw);
    expect(sw.getAttribute('aria-checked')).toBe('true');
    await user.click(screen.getByText('Cache answers'));
    expect(sw.getAttribute('aria-checked')).toBe('false');
    sw.focus();
    await user.keyboard(' ');
    expect(sw.getAttribute('aria-checked')).toBe('true');
  });

  it('does nothing when disabled', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Switch checked={false} onChange={onChange} label="Capture" disabled />);
    await user.click(screen.getByRole('switch', { name: 'Capture' }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it('takes the id and the note from Field', () => {
    render(<Field label="Sensitive" hint="Never stored."><Switch checked onChange={() => undefined} label="On" hint="Text is dropped." /></Field>);
    const sw = screen.getByRole('switch');
    expect(screen.getByLabelText('Sensitive')).toBe(sw);
    const notes = sw.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)?.textContent);
    expect(notes).toEqual(['Never stored.', 'Text is dropped.']);
  });
});

describe('Select', () => {
  it('draws options that name a group under that group, in the order given', async () => {
    const onChange = vi.fn();
    render(<Select aria-label="Settings section" value="keys" onChange={onChange} options={[
      { value: 'general', label: 'General' },
      { value: 'keys', label: 'API keys', group: 'Access' },
      { value: 'people', label: 'People', group: 'Access' },
      { value: 'vendors', label: 'Vendors', group: 'Models' },
    ]} />);
    const select = screen.getByLabelText('Settings section') as HTMLSelectElement;
    // An option with no group stands alone; the ones that follow each other under one name share its group.
    expect([...select.children].map((c) => (c instanceof HTMLOptGroupElement ? `${c.label}: ${[...c.children].map((o) => o.textContent).join(', ')}` : c.textContent)))
      .toEqual(['General', 'Access: API keys, People', 'Models: Vendors']);
    expect(select.value).toBe('keys');
    await userEvent.setup().selectOptions(select, 'vendors');
    expect(onChange).toHaveBeenCalledWith('vendors');
  });

  it('says Not set for an empty value when its caller names no placeholder', () => {
    render(<Field label="Lane"><Select value="" onChange={vi.fn()} options={[{ value: 'sync', label: 'Sync' }]} /></Field>);
    const select = screen.getByLabelText('Lane') as HTMLSelectElement;
    expect(select.selectedOptions[0].textContent).toBe('Not set');
    expect(select.selectedOptions[0].textContent).toBe(NOT_SET);
    // The words are a placeholder, drawn as one: no choice a person can pick.
    expect(select.classList.contains('sel-ph')).toBe(true);
    expect(select.selectedOptions[0].disabled).toBe(true);
  });

  it('shows the placeholder for an empty value and reports a pick', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(
      <Field label="Lane">
        <Select value="" placeholder="Pick a lane" onChange={onChange}
          options={[{ value: 'sync', label: 'Sync' }, { value: 'flex', label: 'Flex' }, { value: 'batch', label: 'Batch', disabled: true }]} />
      </Field>,
    );
    const select = screen.getByLabelText('Lane') as HTMLSelectElement;
    expect(select.tagName).toBe('SELECT');
    expect(select.classList.contains('input')).toBe(true);
    expect(select.selectedOptions[0].textContent).toBe('Pick a lane');
    await user.selectOptions(select, 'flex');
    expect(onChange).toHaveBeenCalledWith('flex');
    expect((screen.getByRole('option', { name: 'Batch' }) as HTMLOptionElement).disabled).toBe(true);
  });

  it('drops the placeholder once a value is set', () => {
    render(<Select aria-label="Lane" value="sync" placeholder="Pick a lane" onChange={() => undefined}
      options={[{ value: 'sync', label: 'Sync' }]} />);
    expect([...(screen.getByLabelText('Lane') as HTMLSelectElement).options].map((o) => o.textContent)).toEqual(['Sync']);
  });

  it('draws a value that is not among its options as an extra option, and reports a pick of the first option', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Select aria-label="Type" value="embedding" onChange={onChange}
      options={[{ value: 'chat', label: 'Chat' }, { value: 'rerank', label: 'Rerank' }]} />);
    const select = screen.getByLabelText('Type') as HTMLSelectElement;
    expect(select.value).toBe('embedding');
    expect(select.selectedOptions[0].textContent).toBe('embedding (not in this list)');
    await user.selectOptions(select, 'chat');
    expect(onChange).toHaveBeenCalledWith('chat');
  });

  it("shows an option whose value is '' as itself, with no placeholder", async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Select aria-label="Vendor model" value="" placeholder="Pick one" onChange={onChange}
      options={[{ value: '', label: 'All of them (2)' }, { value: 'm-1', label: 'm-1' }, { value: 'm-2', label: 'm-2' }]} />);
    const select = screen.getByLabelText('Vendor model') as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(['All of them (2)', 'm-1', 'm-2']);
    expect(select.selectedOptions[0].textContent).toBe('All of them (2)');
    expect(select.classList.contains('sel-ph')).toBe(false);
    await user.selectOptions(select, 'm-2');
    expect(onChange).toHaveBeenCalledWith('m-2');
  });
});

describe('NumberField', () => {
  function Harness(props: Partial<Parameters<typeof NumberField>[0]> & { seen: (number | null)[]; start?: number | null }) {
    const { seen, start = null, ...rest } = props;
    const [v, setV] = useState<number | null>(start);
    return (
      <Field label="Limit">
        <NumberField {...rest} value={v} onChange={(n) => { seen.push(n); setV(n); }} />
      </Field>
    );
  }

  it('gives null when empty and never NaN', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} unit="tokens" />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    await user.type(input, '12');
    expect(seen.at(-1)).toBe(12);
    await user.clear(input);
    expect(seen.at(-1)).toBeNull();
    await user.type(input, 'abc-.5e');
    await user.type(input, '{Backspace}{Backspace}{Backspace}');
    expect(seen.some((n) => Number.isNaN(n))).toBe(false);
    expect(seen.every((n) => n === null || Number.isFinite(n))).toBe(true);
    expect(screen.getByText('tokens')).toBeTruthy();
  });

  it('reads a decimal and leaves out what is not a number', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    await user.type(input, '1x.5');
    expect(input.value).toBe('1.5');
    expect(seen.at(-1)).toBe(1.5);
    await user.clear(input);
    await user.type(input, '-');
    expect(seen.at(-1)).toBeNull();
    expect(input.value).toBe('-');
  });

  it('takes only whole numbers when integer', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} integer />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    await user.type(input, '2.5');
    expect(input.value).toBe('25');
    expect(seen.at(-1)).toBe(25);
  });

  it('marks a value outside min..max invalid and keeps it', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} min={1} max={100} />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    await user.type(input, '500');
    expect(seen.at(-1)).toBe(500);
    expect(input.value).toBe('500');
    expect(input.getAttribute('aria-invalid')).toBe('true');
    await user.clear(input);
    await user.type(input, '50');
    expect(input.getAttribute('aria-invalid')).toBeNull();
  });

  it('marks a value at or below an exclusive lower bound invalid, and asks for a number pad', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} above={0} unit="USD" />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    expect(input.getAttribute('inputmode')).toBe('decimal');
    await user.type(input, '0');
    expect(seen.at(-1)).toBe(0);
    expect(input.getAttribute('aria-invalid')).toBe('true');
    await user.type(input, '.5');
    expect(seen.at(-1)).toBe(0.5);
    expect(input.getAttribute('aria-invalid')).toBeNull();
    // Down stops above the bound, never on it.
    await user.clear(input);
    await user.type(input, '1');
    await user.keyboard('{ArrowDown}');
    expect(seen.at(-1)).toBe(1);
  });

  it('follows a value set from outside', () => {
    const { rerender } = render(<NumberField aria-label="Limit" value={3} onChange={() => undefined} />);
    rerender(<NumberField aria-label="Limit" value={42} onChange={() => undefined} />);
    expect((screen.getByLabelText('Limit') as HTMLInputElement).value).toBe('42');
    rerender(<NumberField aria-label="Limit" value={null} onChange={() => undefined} />);
    expect((screen.getByLabelText('Limit') as HTMLInputElement).value).toBe('');
  });

  it('focuses the input on a press on its unit, and asks for a number pad only when it cannot be negative', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<NumberField aria-label="Limit" value={null} unit="tokens" min={0} integer onChange={() => undefined} />);
    await user.click(screen.getByText('tokens'));
    expect(document.activeElement).toBe(screen.getByLabelText('Limit'));
    expect(screen.getByLabelText('Limit').getAttribute('inputmode')).toBe('numeric');
    rerender(<NumberField aria-label="Limit" value={null} unit="tokens" onChange={() => undefined} />);
    expect(screen.getByLabelText('Limit').getAttribute('inputmode')).toBeNull();
  });

  it('steps a value with more decimals than its step', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={0.15} step={0.1} />);
    screen.getByLabelText('Limit').focus();
    await user.keyboard('{ArrowUp}');
    expect(seen.at(-1)).toBe(0.25);
  });

  // String(0.0000001) is "1e-7": a price per token opened as that, and the field took no key in it.
  it('writes a tiny or a huge value without an exponent, steps it and takes typing in it', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={0.0000001} step={0.0000001} />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    expect(input.value).toBe('0.0000001');
    expect(input.getAttribute('aria-valuenow')).toBe('1e-7');
    input.focus();
    await user.keyboard('{ArrowUp}');
    expect(seen.at(-1)).toBe(0.0000002);
    expect(input.value).toBe('0.0000002');
    await user.type(input, '5');
    expect(seen.at(-1)).toBe(0.00000025);
    await user.tab();
    expect(input.value).toBe('0.00000025');
    render(<NumberField aria-label="Tokens" value={1e21} onChange={() => undefined} />);
    expect((screen.getByLabelText('Tokens') as HTMLInputElement).value).toBe('1000000000000000000000');
  });

  it('steps with the arrow keys and stops at the bounds', async () => {
    const seen: (number | null)[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={0.4} step={0.1} max={0.5} />);
    const input = screen.getByLabelText('Limit') as HTMLInputElement;
    input.focus();
    await user.keyboard('{ArrowUp}');
    expect(input.value).toBe('0.5');
    await user.keyboard('{ArrowUp}');
    expect(input.value).toBe('0.5');
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(seen.at(-1)).toBe(0.3);
  });
  it('draws a prefix inside the field before the number, and says it with the unit', () => {
    render(<Field label="Monthly quota"><NumberField value={5000} prefix="$" unit="a month" onChange={() => undefined} /></Field>);
    const input = screen.getByRole('spinbutton', { name: 'Monthly quota' });
    const box = input.closest('.numf')!;
    // The mock's order: [ $ | 5000 | a month ].
    expect([...box.children].map((el) => (el === input ? 'input' : `${el.className}:${el.textContent}`))).toEqual(['numf-u pre:$', 'input', 'numf-u:a month']);
    expect(input.getAttribute('aria-describedby')!.split(' ').map((id) => document.getElementById(id)?.textContent)).toEqual(['$', 'a month']);
  });

  it('draws no prefix when none is given', () => {
    render(<Field label="Limit"><NumberField value={5} unit="USD" onChange={() => undefined} /></Field>);
    expect(document.querySelector('.numf-u.pre')).toBeNull();
  });

  it('only shows its value when readOnly: the text can be selected, no key changes it', async () => {
    const user = userEvent.setup();
    const seen: (number | null)[] = [];
    render(<Harness seen={seen} start={5} readOnly />);
    const input = screen.getByRole('spinbutton', { name: 'Limit' }) as HTMLInputElement;
    expect(input.readOnly).toBe(true);
    expect(input.disabled).toBe(false);
    expect(input.closest('.numf')!.classList.contains('ro')).toBe(true);
    await user.click(input);
    await user.keyboard('9{ArrowUp}{ArrowDown}{ArrowDown}');
    expect(input.value).toBe('5');
    expect(seen).toEqual([]);
  });
});

describe('TextArea', () => {
  it('reports its text and sets the code font', async () => {
    const onChange = vi.fn();
    const user = userEvent.setup();
    render(<Field label="Notes"><TextArea value="" onChange={onChange} mono rows={2} /></Field>);
    const area = screen.getByLabelText('Notes');
    expect(area.tagName).toBe('TEXTAREA');
    expect(area.classList.contains('mono')).toBe(true);
    expect(area.getAttribute('rows')).toBe('2');
    await user.type(area, 'a');
    expect(onChange).toHaveBeenCalledWith('a');
  });
});

describe('Section', () => {
  it('is a region named by its title', () => {
    render(<Section title="Limits" hint="What one call may spend." aside={<button type="button">Reset</button>}><p>fields</p></Section>);
    const region = screen.getByRole('region', { name: 'Limits' });
    expect(within(region).getByRole('heading', { name: 'Limits' })).toBeTruthy();
    expect(within(region).getByText('What one call may spend.')).toBeTruthy();
    expect(within(region).getByRole('button', { name: 'Reset' })).toBeTruthy();
    expect(within(region).getByText('fields')).toBeTruthy();
  });

  it('folds: its title is a button that hides and shows its fields and its hint', async () => {
    const user = userEvent.setup();
    render(<Section fold title="Input" hint="What the step was sent." aside={<button type="button">Copy</button>}><p>fields</p></Section>);
    const region = screen.getByRole('region', { name: 'Input' });
    const toggle = within(region).getByRole('button', { name: 'Input' });
    const body = within(region).getByText('fields').parentElement!;
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(toggle.getAttribute('aria-controls')).toBe(body.id);
    expect(body.hasAttribute('hidden')).toBe(false);
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(body.hasAttribute('hidden')).toBe(true);
    expect(within(region).getByText('What the step was sent.').hasAttribute('hidden')).toBe(true);
    expect(region.classList.contains('closed')).toBe(true);
    // The slot at the right of the title stays, open or closed.
    expect(within(region).getByRole('button', { name: 'Copy' })).toBeTruthy();
    await user.keyboard('{Enter}');
    expect(body.hasAttribute('hidden')).toBe(false);
  });

  it('starts closed with defaultOpen false, and keeps what was typed while closed', async () => {
    const user = userEvent.setup();
    render(<Section fold defaultOpen={false} title="Attributes"><input aria-label="Note" defaultValue="kept" /></Section>);
    const toggle = screen.getByRole('button', { name: 'Attributes' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    await user.click(toggle);
    expect((screen.getByRole('textbox', { name: 'Note' }) as HTMLInputElement).value).toBe('kept');
  });

  it('is open or closed as its caller says when open is given', async () => {
    const onOpenChange = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<Section fold open={false} onOpenChange={onOpenChange} title="Output"><p>fields</p></Section>);
    const toggle = screen.getByRole('button', { name: 'Output' });
    await user.click(toggle);
    expect(onOpenChange).toHaveBeenCalledWith(true);
    // The caller did not change open, so it stays closed.
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    rerender(<Section fold open onOpenChange={onOpenChange} title="Output"><p>fields</p></Section>);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
  });

  it('lets a folding title wrap: its button has a least height, not a fixed one, so a long title pushes its hint down', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const read = (name: string) => fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const decls = (css: string, selector: string) => [...css.matchAll(/([^{}]*)\{([^}]*)\}/g)]
      .filter((m) => m[1].split(',').map((x) => x.trim()).includes(selector)).flatMap((m) => m[2].split(';'));
    const toggle = decls(read('form.css'), '.fsec-tg');
    expect(toggle).toContain('min-height:28px');
    // One line is as tall as it was: 4px, a 20px line, 4px.
    expect(toggle).toEqual(expect.arrayContaining(['padding:4px 8px 4px 4px', 'line-height:20px', 'align-items:flex-start', 'overflow-wrap:anywhere']));
    expect(toggle.filter((d) => /^(height|max-height|white-space):/.test(d))).toEqual([]);
    // The arrow stays on the first line.
    expect(decls(read('form.css'), '.fsec-tg svg')).toEqual(expect.arrayContaining(['flex:none', 'margin-top:3px']));
    // In a sheet the title's row takes the height its text needs, and nothing gives the button a height there.
    const inSheet = read('sheet.css');
    expect(inSheet).toContain('grid-template-rows:auto 1fr');
    expect(decls(inSheet, '.panel.sht .fsec-tg').filter((d) => /^(height|max-height|white-space):/.test(d))).toEqual([]);
  });

  it('has no button and no fold classes without fold', () => {
    render(<Section title="Limits"><p>fields</p></Section>);
    const region = screen.getByRole('region', { name: 'Limits' });
    expect(within(region).queryByRole('button')).toBeNull();
    expect(region.className).toBe('fsec');
  });
  it('takes a node as its title, and is still named by its text', () => {
    render(<Section title={<>Model <code>large-1</code></>}><p>fields</p></Section>);
    const region = screen.getByRole('region', { name: 'Model large-1' });
    expect(within(region).getByRole('heading', { name: 'Model large-1' }).querySelector('code')!.textContent).toBe('large-1');
  });

  it('numbers a step with a CSS counter: no digit is written into the page', async () => {
    render(<><Section number title="How you call"><p>one</p></Section><Section number title="Key"><p>two</p></Section></>);
    const regions = screen.getAllByRole('region');
    expect(regions.map((r) => r.className)).toEqual(['fsec numbered', 'fsec numbered']);
    // The heading holds the title only: the stylesheet counts.
    expect(screen.getAllByRole('heading').map((h) => h.textContent)).toEqual(['How you call', 'Key']);
    const css = await sheetCss('form.css');
    expect(css).toContain('.fsec.numbered{counter-increment:fsec-n}');
    expect(css).toMatch(/\.fsec\.numbered > \.fsec-h h3::before\{content:counter\(fsec-n\);[^}]*width:20px;height:20px;[^}]*border-radius:99px;background:var\(--hover\)/);
    // The count starts over in each box that holds steps: a dialog's body, a drawer's and a sheet's (both are a
    // panel's body), a page's own wrapper.
    expect(css).toContain('.dlg-b,.pbody,.fsec-steps{counter-reset:fsec-n}');
  });

  it('says what a closed fold holds in a small chip after its title, which describes the button and is not its name', async () => {
    const user = userEvent.setup();
    render(<Section fold defaultOpen={false} title="Cache" foldNote="2 set"><p>fields</p></Section>);
    const toggle = screen.getByRole('button', { name: 'Cache' });
    const note = screen.getByText('2 set');
    expect(note.className).toBe('chip sm fsec-note');
    expect(toggle.getAttribute('aria-describedby')).toBe(note.id);
    // After the title, before whatever sits at the right of the line.
    expect(toggle.closest('h3')!.nextElementSibling).toBe(note);
    expect(screen.getByRole('heading', { name: 'Cache' })).toBeTruthy();
    // Open, the fields say it themselves.
    await user.click(toggle);
    expect(screen.queryByText('2 set')).toBeNull();
    expect(toggle.hasAttribute('aria-describedby')).toBe(false);
    await user.click(toggle);
    expect(screen.getByText('2 set')).toBeTruthy();
  });

  it('draws no chip for a fold with nothing to say, or for a section that does not fold', () => {
    render(<><Section fold defaultOpen={false} title="Cache" foldNote=""><p>a</p></Section><Section title="Limits" foldNote="2 set"><p>b</p></Section></>);
    expect(document.querySelector('.fsec-note')).toBeNull();
  });

  it('opens inside a read-only form: a disabled fieldset turns its fields off, never the fold that shows them', () => {
    render(
      <fieldset disabled>
        <Section fold defaultOpen={false} title="Privacy" hint="What is kept."><input aria-label="Days" defaultValue="30" /></Section>
      </fieldset>,
    );
    const toggle = screen.getByRole('button', { name: 'Privacy' });
    // A button in a disabled fieldset is off, whatever it is for: here the title is a button by role.
    expect(toggle.matches(':disabled')).toBe(false);
    expect(toggle.className).toBe('fsec-tg');
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    // A browser sends this click: a fieldset disables form controls only. (user-event sends none inside one.)
    fireEvent.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText('What is kept.').hasAttribute('hidden')).toBe(false);
    // The field inside stays off.
    expect((screen.getByLabelText('Days') as HTMLInputElement).matches(':disabled')).toBe(true);
    // By keyboard too: Tab reaches it, Enter and Space press it, and Space does not scroll the form.
    expect(toggle.tabIndex).toBe(0);
    fireEvent.keyDown(toggle, { key: 'Enter' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(fireEvent.keyDown(toggle, { key: ' ' })).toBe(false);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    fireEvent.keyDown(toggle, { key: 'a' });
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
  });

  it('stays a real button in a form that can be edited', () => {
    render(<fieldset><Section fold title="Privacy"><p>fields</p></Section></fieldset>);
    expect(screen.getByRole('button', { name: 'Privacy' }).tagName).toBe('BUTTON');
  });

  it('takes the design\'s 8px above and below when closed in a sheet, not the 22px of a section with fields', async () => {
    const css = await sheetCss('sheet.css');
    expect(css).toContain('.panel.sht .fsec{display:grid;grid-template-columns:200px minmax(0,1fr);grid-template-rows:auto 1fr;gap:3px 32px;padding:22px 0}');
    // One row, so no gap is kept for the hint's; the title's button is not pulled up, so the line is 44px.
    expect(css).toMatch(/\.panel\.sht \.fsec\.fold\.closed\{[^}]*grid-template-rows:auto;padding:8px 0\}/);
    expect(css).toContain('.panel.sht .fsec.fold.closed .fsec-tg{margin-top:0}');
    // On a phone too: the rule outranks the phone's 18px.
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).not.toMatch(/\.fsec\.fold\.closed\{[^}]*padding:18px/);
  });

  it('gives a closed fold in a sheet the whole width, so a long title stays on one line, with its chip on the title\'s centre line', async () => {
    const css = await sheetCss('sheet.css');
    // A closed fold is its title row alone: it has no fields to keep the 200px title column for. Beside a preview
    // too, where the column is 176px: the rule is a class heavier than that one.
    expect(css).toContain('.panel.sht .fsec.fold.closed{grid-template-columns:minmax(0,1fr);grid-template-rows:auto;padding:8px 0}');
    expect(css).toContain('.panel.sht.split .fsec{grid-template-columns:176px minmax(0,1fr);column-gap:24px}');
    // A sheet's title line starts at the top, for a title that wraps over its hint. A closed fold has one line,
    // and the 20px chip after the 28px title is centred on it, as it is outside a sheet.
    expect(css).toContain('.panel.sht .fsec-h{grid-column:1;grid-row:1;align-items:flex-start;flex-wrap:wrap;gap:4px 10px;min-height:0}');
    expect(css).toContain('.panel.sht .fsec.fold.closed .fsec-h{align-items:center}');
    expect(css.indexOf('.panel.sht .fsec.fold.closed .fsec-h{align-items:center}')).toBeGreaterThan(css.indexOf('.panel.sht .fsec-h{grid-column:1'));
    expect(await sheetCss('form.css')).toMatch(/\.fsec-h\{display:flex;align-items:center;/);
  });

  it('draws no line over the first section of a form, and keeps the line of a first section whose wrapper follows a section', async () => {
    const css = await sheetCss('form.css');
    expect(css).toContain('.fsec{display:flex;flex-direction:column;min-width:0;padding:20px 0;border-top:1px solid var(--line)}');
    // The first section of a form has nothing above it to be divided from. A section that is first only inside a
    // wrapper (a fieldset of settings after the form's own first section) is not the form's first: it keeps its
    // line and its space. The :where keeps the rule as light as it was, so a sheet's own padding still wins.
    expect(css).toContain('.fsec:first-child:not(:where(.fsec ~ * > .fsec)){padding-top:4px;border-top:0}');
    expect(css).not.toContain('.fsec:first-child{');
  });

  it('opens a fold on a problem, in the same draw, and keeps it open while the problem is set', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<Section fold defaultOpen={false} title="Cache"><input aria-label="Keep for" /></Section>);
    const toggle = screen.getByRole('button', { name: 'Cache' });
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByLabelText('Keep for').closest('[hidden]')).toBeTruthy();
    // A problem in one of its fields: the fold opens by itself, so the field can be seen and take the focus.
    rerender(<Section fold defaultOpen={false} problem title="Cache"><input aria-label="Keep for" /></Section>);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByLabelText('Keep for').closest('[hidden]')).toBeNull();
    // A press does not close it over the problem.
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    // Once the problem is gone it stays open, and closes on a press again.
    rerender(<Section fold defaultOpen={false} title="Cache"><input aria-label="Keep for" /></Section>);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    await user.click(toggle);
    expect(toggle.getAttribute('aria-expanded')).toBe('false');
  });

  it('opens on a problem from its first draw, and draws no chip over it', () => {
    render(<Section fold defaultOpen={false} problem foldNote="2 set" title="Cache"><input aria-label="Keep for" /></Section>);
    expect(screen.getByRole('button', { name: 'Cache' }).getAttribute('aria-expanded')).toBe('true');
    expect(document.querySelector('.fsec-note')).toBeNull();
  });

  it('says a problem that is text over its fields, as an alert, and nothing for one that is only true', () => {
    const { rerender } = render(<Section fold defaultOpen={false} problem="Two variants share the name default." title="Variants"><p>rows</p></Section>);
    const said = screen.getByRole('alert');
    expect(said.textContent).toBe('Two variants share the name default.');
    expect(said.className).toBe('field-err fsec-err');
    // Inside the fold's body, before the fields.
    expect(said.parentElement!.className).toBe('fsec-body');
    expect(said.nextElementSibling!.textContent).toBe('rows');
    rerender(<Section fold defaultOpen={false} problem title="Variants"><p>rows</p></Section>);
    expect(screen.queryByRole('alert')).toBeNull();
    // A section that does not fold says the text too, and has nothing to open.
    rerender(<Section problem="Two variants share the name default." title="Variants"><p>rows</p></Section>);
    expect(screen.getByRole('alert').textContent).toBe('Two variants share the name default.');
    expect(screen.queryByRole('button', { name: 'Variants' })).toBeNull();
  });

  it('opens a fold its caller keeps on a problem, and tells the caller', () => {
    const onOpenChange = vi.fn();
    const { rerender } = render(<Section fold open={false} onOpenChange={onOpenChange} title="Cache"><p>fields</p></Section>);
    const toggle = screen.getByRole('button', { name: 'Cache' });
    rerender(<Section fold open={false} onOpenChange={onOpenChange} problem title="Cache"><p>fields</p></Section>);
    expect(toggle.getAttribute('aria-expanded')).toBe('true');
    expect(onOpenChange).toHaveBeenCalledWith(true);
    expect(onOpenChange).toHaveBeenCalledTimes(1);
  });
});

describe('a Segmented in a field', () => {
  it('keeps its own width: the field does not stretch it', async () => {
    const css = await sheetCss('kit.css');
    expect(css).toContain('.field{display:flex;flex-direction:column;gap:6px;min-width:0}');
    // A column stretches its children: a switch of two choices would be drawn as wide as the inputs under it.
    expect(css).toContain('.field > .seg{align-self:flex-start;max-width:100%}');
  });
});

describe('ButtonTabs', () => {
  it('picks a tab by click and by the arrow keys', async () => {
    const user = userEvent.setup();
    function Harness() {
      const [v, setV] = useState<'form' | 'json' | 'history'>('form');
      return <ButtonTabs label="View" value={v} onChange={setV}
        tabs={[{ value: 'form', label: 'Form' }, { value: 'json', label: 'JSON' }, { value: 'history', label: 'History' }]} />;
    }
    render(<Harness />);
    expect(screen.getByRole('tablist', { name: 'View' })).toBeTruthy();
    const form = screen.getByRole('tab', { name: 'Form' });
    expect(form.getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('tab', { name: 'JSON' }).tabIndex).toBe(-1);
    await user.click(screen.getByRole('tab', { name: 'History' }));
    expect(screen.getByRole('tab', { name: 'History' }).getAttribute('aria-selected')).toBe('true');
    await user.keyboard('{ArrowRight}');
    expect(form.getAttribute('aria-selected')).toBe('true');
    expect(document.activeElement).toBe(form);
    await user.keyboard('{End}');
    expect(screen.getByRole('tab', { name: 'History' }).getAttribute('aria-selected')).toBe('true');
    await user.keyboard('{ArrowLeft}');
    expect(screen.getByRole('tab', { name: 'JSON' }).getAttribute('aria-selected')).toBe('true');
  });

  it('draws a tab\'s count after its label, as a page tab does: none for a zero or for a tab that gives none', async () => {
    render(<ButtonTabs label="Parts" value="input" onChange={() => undefined}
      tabs={[{ value: 'input', label: 'Input', count: 1204 }, { value: 'feedback', label: 'Feedback', count: 0 }, { value: 'attributes', label: 'Attributes' }]} />);
    const tabs = screen.getAllByRole('tab');
    expect(tabs.map((t) => t.querySelector('.n')?.textContent)).toEqual(['1,204', undefined, undefined]);
    // The count is part of the tab's name, after a space.
    expect(tabs.map((t) => t.textContent)).toEqual(['Input 1,204', 'Feedback', 'Attributes']);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/form.css`, 'utf8');
    // Faint and lighter than the label, and in the tab's own color on the picked tab, as a page tab's count is.
    expect(css).toContain('.btabs .tab .n{font-size:12.5px;font-weight:400;color:var(--faint);font-variant-numeric:tabular-nums}');
    expect(css).toContain('.btabs .tab.on .n{color:inherit;opacity:.75}');
  });

  it('scrolls inside itself to keep the picked tab in view', () => {
    const tabs = [{ value: 'overview', label: 'Overview' }, { value: 'send', label: 'Send traces out' }, { value: 'notify', label: 'Notify people' }];
    const { rerender } = render(<ButtonTabs label="Settings" value="overview" onChange={() => undefined} tabs={tabs} />);
    const strip = screen.getByRole('tablist', { name: 'Settings' });
    // A phone: the strip shows 300px of its 520, from its scrollLeft, and each tab sits 20px after the last.
    const left = { overview: 0, send: 100, notify: 280 } as Record<string, number>;
    const width = { overview: 80, send: 160, notify: 120 } as Record<string, number>;
    Object.defineProperty(strip, 'clientWidth', { configurable: true, value: 300 });
    Object.defineProperty(strip, 'scrollWidth', { configurable: true, value: 520 });
    strip.getBoundingClientRect = () => DOMRect.fromRect({ x: 0, y: 0, width: 300, height: 36 });
    for (const t of tabs) {
      const el = screen.getByRole('tab', { name: t.label });
      el.getBoundingClientRect = () => DOMRect.fromRect({ x: left[t.value] - strip.scrollLeft, y: 0, width: width[t.value], height: 36 });
    }
    rerender(<ButtonTabs label="Settings" value="notify" onChange={() => undefined} tabs={tabs} />);
    // Notify people ends at 400: the strip scrolls so it ends inside it, with room after it.
    expect(strip.scrollLeft).toBeGreaterThanOrEqual(100);
    expect(strip.scrollLeft).toBeLessThanOrEqual(220);
    // It is cut at the start only, and says so for the fade, as a page's tabs do.
    expect(strip.getAttribute('data-more')).toBe('both');
    rerender(<ButtonTabs label="Settings" value="overview" onChange={() => undefined} tabs={tabs} />);
    expect(strip.scrollLeft).toBe(0);
    expect(strip.getAttribute('data-more')).toBe('end');
  });

  it('names the panel each tab controls when given controls', async () => {
    render(
      <>
        <ButtonTabs label="View" value="form" onChange={() => undefined} controls="ed"
          tabs={[{ value: 'form', label: 'Form' }, { value: 'json', label: 'JSON' }]} />
        <div role="tabpanel" id="ed-form" aria-labelledby="ed-form-tab">The form</div>
      </>,
    );
    const form = screen.getByRole('tab', { name: 'Form' });
    expect(form.id).toBe('ed-form-tab');
    expect(form.getAttribute('aria-controls')).toBe('ed-form');
    expect(screen.getByRole('tab', { name: 'JSON' }).getAttribute('aria-controls')).toBe('ed-json');
    expect(screen.getByRole('tabpanel', { name: 'Form' }).textContent).toBe('The form');
  });

  it('keeps the first tab reachable by Tab when the value is no tab', async () => {
    const user = userEvent.setup();
    render(<ButtonTabs label="View" value={'gone' as 'form' | 'json'} onChange={() => undefined}
      tabs={[{ value: 'form', label: 'Form' }, { value: 'json', label: 'JSON' }]} />);
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('tab', { name: 'Form' }));
  });
});

describe('Dialog', () => {
  function Harness({ onClose }: { onClose?: () => void }) {
    const [open, setOpen] = useState(false);
    return (
      <>
        <button type="button" onClick={() => setOpen(true)}>Open</button>
        {open && (
          <Dialog title="Rename" onClose={() => { onClose?.(); setOpen(false); }}
            actions={<button type="button">Save</button>}>
            <input aria-label="Name" />
          </Dialog>
        )}
      </>
    );
  }

  it('moves focus in, traps it, closes on Escape and returns focus', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Harness onClose={onClose} />);
    const opener = screen.getByRole('button', { name: 'Open' });
    await user.click(opener);
    const dialog = screen.getByRole('dialog', { name: 'Rename' });
    expect(dialog.getAttribute('aria-modal')).toBe('true');
    expect(document.activeElement).toBe(screen.getByLabelText('Name'));
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Save' }));
    await user.tab();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Close' }));
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Save' }));
    await user.keyboard('{Escape}');
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it('closes by its close button', async () => {
    const onClose = vi.fn();
    const user = userEvent.setup();
    render(<Harness onClose={onClose} />);
    await user.click(screen.getByRole('button', { name: 'Open' }));
    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes on Escape without closing the panel under it', async () => {
    const onPanel = vi.fn();
    const onDialog = vi.fn();
    const user = userEvent.setup();
    render(
      <Panel title="Edit" onClose={onPanel}>
        <Dialog title="Discard changes?" onClose={onDialog}><p>The form has changes.</p></Dialog>
      </Panel>,
    );
    await user.keyboard('{Escape}');
    expect(onDialog).toHaveBeenCalledTimes(1);
    expect(onPanel).not.toHaveBeenCalled();
  });

  it('is not made inert by a modal panel under it, and takes the focus', async () => {
    const user = userEvent.setup();
    function Page() {
      const [asking, setAsking] = useState(false);
      return (
        <div className="app">
          <main>
            <Panel title="New budget" modal onClose={() => undefined}>
              <input aria-label="Name" />
              <button type="button" onClick={() => setAsking(true)}>Ask</button>
              {asking && <Dialog title="Discard your changes?" onClose={() => setAsking(false)}><input aria-label="Why" /></Dialog>}
            </Panel>
          </main>
        </div>
      );
    }
    const { unmount } = render(<Page />);
    await user.click(screen.getByRole('button', { name: 'Ask' }));
    const ask = screen.getByRole('dialog', { name: 'Discard your changes?' });
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
    expect(ask.closest('[inert]')).toBeNull();
    expect(document.activeElement).toBe(screen.getByLabelText('Why'));
    unmount();
    expect(document.querySelector('[inert]')).toBeNull();
  });
});

describe('ConfirmDialog', () => {
  it('takes an optional note, never waits on it, and passes it trimmed', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup();
    render(<ConfirmDialog title="Delete support.reply?" confirmLabel="Delete" danger note onConfirm={onConfirm} onClose={() => undefined}>
      Calls to it will fail.
    </ConfirmDialog>);
    const confirm = screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(false);
    expect(confirm.classList.contains('danger')).toBe(true);
    const note = screen.getByLabelText('Note (optional)') as HTMLInputElement;
    expect(note.placeholder).toBe('Why, for whoever reads the history');
    expect(note.getAttribute('aria-required')).toBeNull();
    expect(document.activeElement).toBe(note);
    await user.click(confirm);
    expect(onConfirm).toHaveBeenLastCalledWith('');
    await user.type(note, '  retired ');
    await user.click(confirm);
    expect(onConfirm).toHaveBeenLastCalledWith('retired');
    await user.type(note, '{Enter}');
    expect(onConfirm).toHaveBeenCalledTimes(3);
    expect(screen.queryByText(/reason/i)).toBeNull();
  });

  it('confirms with no note field, shows the server answer and waits while busy', async () => {
    const onConfirm = vi.fn();
    const onClose = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<ConfirmDialog title="Pause?" confirmLabel="Pause" onConfirm={onConfirm} onClose={onClose}>
      Calls to the <Term help="A queue that runs calls when capacity is free.">flex lane</Term> wait.
    </ConfirmDialog>);
    expect(screen.queryByLabelText('Note (optional)')).toBeNull();
    // Not the term in the text: its tip would open with the dialog.
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
    const pause = screen.getByRole('button', { name: 'Pause' }) as HTMLButtonElement;
    await user.click(pause);
    expect(onConfirm).toHaveBeenCalledWith('');
    rerender(<ConfirmDialog title="Pause?" confirmLabel="Pause" busy error="version 4 is not the newest: reload" onConfirm={onConfirm} onClose={onClose} />);
    expect(screen.getByRole('alert').textContent).toBe('version 4 is not the newest: reload');
    // While busy the button waits, and keeps the focus: a disabled one would drop it on the body.
    expect(pause.disabled).toBe(false);
    expect(pause.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(pause);
    await user.click(pause);
    expect(onConfirm).toHaveBeenCalledTimes(1);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('keeps the action off while disabled, with a note typed', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<ConfirmDialog title="Delete support/reply?" confirmLabel="Delete" danger note disabled
      error="prompt support/reply still has labels production; remove them first" onConfirm={onConfirm} onClose={() => undefined} />);
    await user.type(screen.getByLabelText('Note (optional)'), 'Not used');
    const confirm = screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    // Not busy: the dialog is not waiting on anything.
    expect(screen.getByRole('dialog').getAttribute('aria-busy')).toBeNull();
    await user.keyboard('{Enter}');
    expect(onConfirm).not.toHaveBeenCalled();
    rerender(<ConfirmDialog title="Delete support/reply?" confirmLabel="Delete" danger note onConfirm={onConfirm} onClose={() => undefined} />);
    expect(confirm.disabled).toBe(false);
  });

  it('keeps the note typed while busy, and Enter in it waits too', async () => {
    const onConfirm = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<ConfirmDialog title="Delete support.reply?" confirmLabel="Delete" note onConfirm={onConfirm} onClose={() => undefined} />);
    const note = screen.getByLabelText('Note (optional)') as HTMLInputElement;
    await user.type(note, 'Cheaper');
    rerender(<ConfirmDialog title="Delete support.reply?" confirmLabel="Delete" note busy onConfirm={onConfirm} onClose={() => undefined} />);
    await user.type(note, '{Enter}');
    expect(onConfirm).not.toHaveBeenCalled();
    rerender(<ConfirmDialog title="Delete support.reply?" confirmLabel="Delete" note error="version 4 is not the newest: reload" onConfirm={onConfirm} onClose={() => undefined} />);
    // The answer comes back: the note is still there to send again.
    expect(note.value).toBe('Cheaper');
    await user.type(note, '{Enter}');
    expect(onConfirm).toHaveBeenCalledWith('Cheaper');
  });

  it('draws below under the note, after the text', () => {
    render(<ConfirmDialog title="Unbind support/reply?" confirmLabel="Unbind" note onConfirm={() => undefined} onClose={() => undefined}
      below={<Field label="On behalf of"><input className="input" /></Field>}>
      support.reply sends no prompt after this.
    </ConfirmDialog>);
    const text = screen.getByText('support.reply sends no prompt after this.');
    const note = screen.getByLabelText('Note (optional)');
    const behalf = screen.getByLabelText('On behalf of');
    expect(text.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(note.compareDocumentPosition(behalf) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // Not inside the text block: a field is not part of the dialog's words.
    expect(text.contains(behalf)).toBe(false);
    // The note still takes the focus first.
    expect(document.activeElement).toBe(note);
  });
});

describe('KeyValueRows', () => {
  function Harness({ seen, start = {} }: { seen: Record<string, string>[]; start?: Record<string, string> }) {
    const [v, setV] = useState(start);
    return <KeyValueRows value={v} onChange={(x) => { seen.push(x); setV(x); }} keyLabel="Header" valueLabel="Value" addLabel="Add header" />;
  }

  it('adds, edits and removes rows', async () => {
    const seen: Record<string, string>[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} />);
    await user.click(screen.getByRole('button', { name: 'Add header' }));
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Header 1' }));
    await user.type(screen.getByRole('textbox', { name: 'Header 1' }), 'x-team');
    await user.type(screen.getByRole('textbox', { name: 'Value 1' }), 'demo');
    expect(seen.at(-1)).toEqual({ 'x-team': 'demo' });
    await user.click(screen.getByRole('button', { name: 'Remove row 1' }));
    expect(seen.at(-1)).toEqual({});
    expect(screen.queryByRole('textbox', { name: 'Header 1' })).toBeNull();
  });

  it('keeps the row order while typing and flags a repeated key', async () => {
    const seen: Record<string, string>[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={{ zeta: '1', alpha: '2' }} />);
    expect((screen.getByRole('textbox', { name: 'Header 1' }) as HTMLInputElement).value).toBe('zeta');
    await user.clear(screen.getByRole('textbox', { name: 'Header 1' }));
    await user.type(screen.getByRole('textbox', { name: 'Header 1' }), 'alpha');
    const first = screen.getByRole('textbox', { name: 'Header 1' }) as HTMLInputElement;
    const second = screen.getByRole('textbox', { name: 'Header 2' }) as HTMLInputElement;
    expect(first.value).toBe('alpha');
    expect(second.value).toBe('alpha');
    expect(second.getAttribute('aria-invalid')).toBe('true');
    const said = '"alpha" is in row 1 already. Remove row 2, or change it.';
    expect(document.getElementById(second.getAttribute('aria-describedby')!)?.textContent).toBe(said);
    // The key carries the line for the editor, which holds its review on it, as on text typed but not added.
    expect(second.dataset.pending).toBe(said);
    expect(first.dataset.pending).toBeUndefined();
    expect(first.getAttribute('aria-invalid')).toBeNull();
    expect(seen.at(-1)).toEqual({ alpha: '1' });
    await user.type(second, '-2');
    expect(second.getAttribute('aria-invalid')).toBeNull();
    expect(second.dataset.pending).toBeUndefined();
    expect(seen.at(-1)).toEqual({ alpha: '1', 'alpha-2': '2' });
  });

  it('flags a value with no key', async () => {
    const seen: Record<string, string>[] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} />);
    await user.click(screen.getByRole('button', { name: 'Add header' }));
    await user.type(screen.getByRole('textbox', { name: 'Value 1' }), 'demo');
    const key = screen.getByRole('textbox', { name: 'Header 1' });
    expect(key.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(key.getAttribute('aria-describedby')!)?.textContent).toBe('Row 1 has a value but no header. Add a header, or remove the row.');
    expect(key.dataset.pending).toBe('Row 1 has a value but no header. Add a header, or remove the row.');
    expect(seen).toEqual([]);
    await user.type(key, 'x-team');
    expect(key.getAttribute('aria-invalid')).toBeNull();
    expect(key.dataset.pending).toBeUndefined();
    expect(seen.at(-1)).toEqual({ 'x-team': 'demo' });
  });

  it('keeps the focus in a key the parent rewrites', async () => {
    const user = userEvent.setup();
    function Lower() {
      const [v, setV] = useState<Record<string, string>>({});
      return <KeyValueRows value={v} keyLabel="Label" valueLabel="Value" addLabel="Add label"
        onChange={(x) => setV(Object.fromEntries(Object.entries(x).map(([k, val]) => [k.toLowerCase(), val])))} />;
    }
    render(<Lower />);
    await user.click(screen.getByRole('button', { name: 'Add label' }));
    await user.keyboard('TeAm');
    const key = screen.getByRole('textbox', { name: 'Label 1' }) as HTMLInputElement;
    expect(key.value).toBe('team');
    expect(document.activeElement).toBe(key);
  });

  it('follows a new value from outside', () => {
    const { rerender } = render(<KeyValueRows value={{ a: '1' }} onChange={() => undefined} keyLabel="Label" valueLabel="Value" addLabel="Add label" />);
    rerender(<KeyValueRows value={{ b: '2' }} onChange={() => undefined} keyLabel="Label" valueLabel="Value" addLabel="Add label" />);
    expect((screen.getByRole('textbox', { name: 'Label 1' }) as HTMLInputElement).value).toBe('b');
  });
});

describe('RowList', () => {
  function Harness({ seen, start, min, max }: { seen: string[][]; start: string[]; min?: number; max?: number }) {
    const [rows, setRows] = useState(start);
    return (
      <RowList label="Steps" addLabel="Add step" reorder min={min} max={max} blank={() => ''} rows={rows}
        onChange={(r) => { seen.push(r); setRows(r); }}
        render={(row, set, i) => <input aria-label={`Step ${i + 1}`} value={row} onChange={(e) => set(e.target.value)} />} />
    );
  }

  it('adds, edits and removes rows', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={['large-2']} />);
    expect(screen.getByRole('group', { name: 'Steps' })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Add step' }));
    expect(seen.at(-1)).toEqual(['large-2', '']);
    await user.type(screen.getByLabelText('Step 2'), 'small-1');
    expect(seen.at(-1)).toEqual(['large-2', 'small-1']);
    await user.click(screen.getByRole('button', { name: 'Remove row 1' }));
    expect(seen.at(-1)).toEqual(['small-1']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove row 1' }));
  });

  it('moves rows up and down and keeps focus on the moved row', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={['a', 'b', 'c']} />);
    expect((screen.getByRole('button', { name: 'Move row 1 up' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Move row 3 down' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Move row 3 up' }));
    expect(seen.at(-1)).toEqual(['a', 'c', 'b']);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Move row 2 up' }));
    await user.click(screen.getByRole('button', { name: 'Move row 1 down' }));
    expect(seen.at(-1)).toEqual(['c', 'a', 'b']);
    expect((screen.getByLabelText('Step 2') as HTMLInputElement).value).toBe('a');
  });

  it('honours min and max', async () => {
    const seen: string[][] = [];
    const user = userEvent.setup();
    render(<Harness seen={seen} start={['a', 'b']} min={1} max={2} />);
    expect((screen.getByRole('button', { name: 'Add step' }) as HTMLButtonElement).disabled).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Remove row 2' }));
    expect(seen.at(-1)).toEqual(['a']);
    expect((screen.getByRole('button', { name: 'Remove row 1' }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: 'Add step' }) as HTMLButtonElement).disabled).toBe(false);
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add step' }));
  });

  it('keeps each row\'s own state with the row when a row above it is removed', async () => {
    const user = userEvent.setup();
    function Counter() {
      const [n, setN] = useState(0);
      return <button type="button" onClick={() => setN(n + 1)}>{`clicked ${n}`}</button>;
    }
    function Rows() {
      const [rows, setRows] = useState(['a', 'b']);
      return <RowList rows={rows} label="Rows" addLabel="Add" blank={() => ''} onChange={setRows} render={(row) => <span>{row}<Counter /></span>} />;
    }
    render(<Rows />);
    await user.click(screen.getAllByRole('button', { name: 'clicked 0' })[1]);
    await user.click(screen.getByRole('button', { name: 'Remove row 1' }));
    expect(screen.getByRole('button', { name: 'clicked 1' })).toBeTruthy();
  });

  it('keeps the focus in its own rows when a RowList sits inside a row of another', async () => {
    const user = userEvent.setup();
    function Nested() {
      const [groups, setGroups] = useState([['a1', 'a2'], ['b1', 'b2']]);
      return (
        <RowList label="Groups" addLabel="Add group" reorder min={1} blank={() => ['']} rows={groups} onChange={setGroups}
          render={(items, setItems, i) => (
            <RowList label={`Items of group ${i + 1}`} addLabel="Add item" reorder min={1} blank={() => ''} rows={items} onChange={setItems}
              render={(item) => <span>{item}</span>} />
          )} />
      );
    }
    render(<Nested />);
    const outer = screen.getByRole('group', { name: 'Groups' });
    const own = (name: string) => within(outer).getAllByRole('button', { name }).find((b) => b.closest('.rowlist') === outer)!;
    await user.click(own('Move row 2 up'));
    expect(screen.getByRole('group', { name: 'Items of group 1' }).textContent).toContain('b1');
    // Row 1 cannot go further up, so the focus is on its Down, not on an Up inside the row.
    expect(document.activeElement).toBe(own('Move row 1 down'));
    await user.click(own('Remove row 1'));
    expect((own('Remove row 1') as HTMLButtonElement).disabled).toBe(true);
    // At min, the focus goes to this list's Add, not to the Add of the list inside.
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Add group' }));
  });
});

describe('Term', () => {
  it('explains a word on hover, and keeps the tip while the word has the focus', async () => {
    const user = userEvent.setup();
    render(<p>One <Term help="A bucket is one count inside a budget.">bucket</Term> each.</p>);
    const word = screen.getByText('bucket');
    expect(screen.queryByRole('tooltip')).toBeNull();
    await user.hover(word);
    expect(screen.getByRole('tooltip').textContent).toBe('A bucket is one count inside a budget.');
    expect(word.textContent).toBe('bucket');
    await user.unhover(word);
    expect(screen.queryByRole('tooltip')).toBeNull();
    await user.tab();
    await user.hover(word);
    await user.unhover(word);
    expect(screen.getByRole('tooltip')).toBeTruthy();
  });

  it('waits for the pointer to move over the word: a word drawn under a still pointer stays quiet', () => {
    // A drawer that opens under the pointer (Edit, then a section's mark lands where Edit was) makes the
    // browser send mouseenter with no move. Only a move over the word itself opens the tip.
    render(<p>Saving <Term help="Saving a change here makes bobr count the window again.">recounts</Term> it.</p>);
    const word = screen.getByText('recounts');
    fireEvent.mouseOver(word);
    fireEvent.mouseEnter(word);
    fireEvent.mouseEnter(word.parentElement!);
    expect(screen.queryByRole('tooltip')).toBeNull();
    fireEvent.mouseMove(word);
    expect(screen.getByRole('tooltip').textContent).toBe('Saving a change here makes bobr count the window again.');
    fireEvent.mouseLeave(word);
    expect(screen.queryByRole('tooltip')).toBeNull();
  });

  it('explains a word on a press alone, as on a phone, where no pointer moves over it', () => {
    const under = vi.fn();
    // A row that opens on a press: the press on the word is the word's own.
    render(<div onClick={under}><Term help="Picked large-1; small-1 ran.">stale</Term></div>);
    const word = screen.getByText('stale');
    fireEvent.click(word);
    expect(screen.getByRole('tooltip').textContent).toBe('Picked large-1; small-1 ran.');
    expect(under).not.toHaveBeenCalled();
    // A second press leaves it open: a tap also sends the move and the focus that opened it.
    fireEvent.click(word);
    expect(screen.getByRole('tooltip')).toBeTruthy();
  });

  it('lets a press on a word inside a button reach the button, and explains the word too', () => {
    const sort = vi.fn();
    render(<button type="button" onClick={sort}><Term help="What the call cost.">Cost</Term></button>);
    fireEvent.click(screen.getByText('Cost'));
    expect(sort).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('tooltip').textContent).toBe('What the call cost.');
  });

  it('leaves a press on a word that is a link to the link', () => {
    const under = vi.fn();
    render(<div onClick={(e) => { e.preventDefault(); under(); }}><Term help="The report of this run." href="#/evals/runs/r1">report</Term></div>);
    fireEvent.click(screen.getByRole('link', { name: 'report' }));
    expect(under).toHaveBeenCalledTimes(1);
  });

  it('explains a word on focus, and Escape hides it', async () => {
    const user = userEvent.setup();
    render(<p>Set a <Term help="The most a call may cost before bobr refuses it.">cap</Term> here.</p>);
    await user.tab();
    const term = screen.getByText('cap');
    expect(document.activeElement).toBe(term);
    const tip = screen.getByRole('tooltip', { hidden: true });
    expect(term.getAttribute('aria-describedby')).toBe(tip.id);
    expect(tip.textContent).toBe('The most a call may cost before bobr refuses it.');
    expect(tip.hidden).toBe(false);
    await user.keyboard('{Escape}');
    expect(tip.hidden).toBe(true);
  });

  it('is a link with href, explained on focus as a word is', async () => {
    const user = userEvent.setup();
    render(<Term href="#/drift" help="How each vendor's verdicts move against its own last 14 days.">Verdict drift</Term>);
    const link = screen.getByRole('link', { name: 'Verdict drift' });
    expect(link.getAttribute('href')).toBe('#/drift');
    expect(link.hasAttribute('tabindex')).toBe(false);
    await user.tab();
    expect(document.activeElement).toBe(link);
    expect(screen.getByRole('tooltip').textContent).toBe("How each vendor's verdicts move against its own last 14 days.");
    expect(link.getAttribute('aria-describedby')).toBe(screen.getByRole('tooltip').id);
  });
});

describe('form.css', () => {
  // The stylesheet as the browser reads it, without its comments.
  async function formCss(): Promise<string> {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    return fs.readFileSync(`${dir}/../styles/form.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
  }
  const HALO = '0 0 0 3px color-mix(in srgb,var(--violet) 22%,transparent)';

  it('draws a field at rest with the hairline, the ring of the buttons and pickers beside it', async () => {
    const css = await formCss();
    // An input, a select, a text area and a date field are .input; the combobox and the number field are boxes around theirs.
    expect(css).toContain(':root :is(.input,.combo-box,.combo-multi){box-shadow:inset 0 0 0 1px var(--line)}');
    expect(css).toContain(':root .numf::after{box-shadow:inset 0 0 0 1px var(--line)}');
    // No field box of this sheet is on the strong line at rest: beside a hairline button it read as the field
    // with the focus (styles/kit.test.ts holds the one ring of a control at rest, and the focus ring's strength).
    expect(css).not.toMatch(/(\.input|\.combo-box|\.combo-multi|\.numf(::after)?)\{[^}]*box-shadow:inset 0 0 0 1px var\(--line-strong\)/);
  });

  it("ends a dialog's footer where its body's fields end", async () => {
    const css = await formCss();
    expect(css).toContain('.dlg-b{display:flex;flex:1;flex-direction:column;gap:16px;min-height:0;padding:16px 20px 20px;overflow:auto}');
    expect(css).toContain('.dlg-f{display:flex;flex:none;flex-wrap:wrap;align-items:center;justify-content:flex-end;gap:8px;padding:12px 20px;border-top:1px solid var(--line)}');
  });

  it("starts a row list's add button at the fields' left edge: the ghost button's own padding hangs outside", async () => {
    const css = await formCss();
    // A ghost button is 10px of padding before its icon, and 12px on a phone (kit.css).
    expect(css).toContain('.kvr-add,.rowlist-add{align-self:flex-start;margin-left:-10px}');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.kvr-add,.rowlist-add{margin-left:-12px}');
  });

  it('rings the field that has the focus in violet, never in near-black', async () => {
    const css = await formCss();
    expect(css).toContain(`:root :is(.input:focus,.combo-box:focus-within,.combo-multi:focus-within){box-shadow:inset 0 0 0 1px var(--violet),${HALO}}`);
    expect(css).toContain(`:root .numf:focus-within{box-shadow:${HALO}}`);
    expect(css).toContain(':root .numf:focus-within::after{box-shadow:inset 0 0 0 1px var(--violet)}');
    expect(css).not.toMatch(/focus[^{}]*\{[^}]*var\(--text-2\)/);
  });

  it('keeps the red outline of a field with a problem while it has the focus, inside the violet halo', async () => {
    const css = await formCss();
    expect(css).toContain(':root :is(.input[aria-invalid="true"],.combo-box.bad,.combo-multi.bad){box-shadow:inset 0 0 0 1.5px var(--red)}');
    expect(css).toContain(`:root :is(.input[aria-invalid="true"]:focus,.combo-box.bad:focus-within,.combo-multi.bad:focus-within){box-shadow:inset 0 0 0 1.5px var(--red),${HALO}}`);
    expect(css).toContain(':root .numf.bad::after{box-shadow:inset 0 0 0 1.5px var(--red)}');
    // Each of these outranks the one rule of the field's own sheet (.input:focus, .combo-box.bad), whichever
    // sheet the page loads last, and the later of two of them wins: rest, focus, problem, problem with the focus.
    const at = (text: string) => css.indexOf(text);
    expect(at(':root :is(.input,')).toBeLessThan(at(':root :is(.input:focus,'));
    expect(at(':root :is(.input:focus,')).toBeLessThan(at(':root :is(.input[aria-invalid="true"],'));
    expect(at(':root :is(.input[aria-invalid="true"],')).toBeLessThan(at(':root :is(.input[aria-invalid="true"]:focus,'));
  });

  it('draws a field that only shows a value on the well, with the hairline, and keeps the focus ring on it', async () => {
    const css = await formCss();
    expect(css).toContain(':root .input[readonly]{background:var(--well);box-shadow:inset 0 0 0 1px var(--line);color:var(--text-2)}');
    expect(css).toContain(':root .numf.ro{background:var(--well)}');
    expect(css).toContain(':root .numf.ro::after{box-shadow:inset 0 0 0 1px var(--line)}');
    expect(css).toContain(':root .numf.ro input{color:var(--text-2)}');
    // After the rule at rest and before the focus and the problem, so those two still draw over it.
    const at = (text: string) => css.indexOf(text);
    expect(at(':root :is(.input,')).toBeLessThan(at(':root .input[readonly]'));
    expect(at(':root .input[readonly]')).toBeLessThan(at(':root :is(.input:focus,'));
    expect(at(':root .numf.ro::after')).toBeLessThan(at(':root .numf:focus-within::after'));
    // Nothing changes under the pointer, and nothing stops the text being selected.
    expect(css).not.toMatch(/\[readonly\][^{}]*:hover/);
    expect(css).not.toMatch(/(\[readonly\]|\.numf\.ro)[^{}]*\{[^}]*user-select:none/);
  });

  it('draws a number field\'s prefix as its unit, with the dividing line on the other side', async () => {
    expect(await formCss()).toContain('.numf-u.pre{border-left:0;border-right:1px solid var(--line)}');
  });

  it('clips the drawer box, so only its body scrolls, whatever asks to scroll it', async () => {
    // overflow:hidden still lets a script or the browser scroll a box (scrollIntoView, a focus); clip does not.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/form.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
    const valueOf = (selector: string, prop: string) => [...css.matchAll(/([^{}]*)\{([^}]*)\}/g)]
      .filter((m) => m[1].split(',').map((x) => x.trim()).includes(selector))
      .map((m) => new RegExp(`(?:^|;)${prop}:([^;]+)`).exec(m[2])?.[1]).filter(Boolean).at(-1);
    expect(valueOf('.panel.modal', 'overflow')).toBe('clip');
    // The combobox, the pickers and the object editor style themselves, each in its own file. The one thing
    // this sheet says of the combobox is the ring of its box, which every field shares.
    expect(css).not.toMatch(/\.secf|\.oe-|\.panel\.oe/);
    expect([...new Set(css.match(/\.combo-[a-z-]+/g))].sort()).toEqual(['.combo-box', '.combo-multi']);
    expect(css.split('\n').filter((l) => l.includes('.combo-')).every((l) => l.startsWith(':root :is(.input'))).toBe(true);
  });

  it('underlines a link in a hint, so it looks like a link (tokens.css takes the underline off every link)', async () => {
    // Vitest hands a test every stylesheet as an empty string, so this one is read from disk. The app's
    // types leave Node's out, hence the module name in a variable and the one function named.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
    const css = fs.readFileSync(`${dir}/../styles/form.css`, 'utf8');
    const rule = /([^{}]*)\{([^}]*text-decoration:underline[^}]*)\}/.exec(css.replace(/\/\*[\s\S]*?\*\//g, ''));
    expect(rule).not.toBeNull();
    const selectors = rule![1].split(',').map((s) => s.trim());
    expect(selectors).toEqual(expect.arrayContaining(['.field-hint a', '.fsec-d a']));
  });
});
