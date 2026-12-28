// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { type Column, DataTable } from './DataTable';

interface Op { name: string; model: string; vendor: string; caller: string; ms: string; usd: string }

const OPS: Op[] = [{ name: 'support.reply', model: 'large-1', vendor: 'fake-a', caller: 'ci-bot', ms: '820 ms', usd: '$0.02' }];
const key = (r: Op) => r.name;
const NAME: Column<Op> = { key: 'name', header: 'Operation', cell: (r) => r.name };
const col = (k: keyof Op, header: string, more: Partial<Column<Op>> = {}): Column<Op> => ({ key: k, header, cell: (r) => r[k], ...more });

// jsdom lays nothing out, so a test of the look reads the rules, without their comments.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/datatable.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}
const phoneOf = (css: string) => css.slice(css.indexOf('@media (max-width:767px)'));
const wideOf = (css: string) => css.slice(0, css.indexOf('@media (max-width:767px)'));

describe("a phone card's labels and first line", () => {
  it('wraps a label wider than its 124px column, so it never runs under its value', async () => {
    const phone = phoneOf(await sheet());
    // The label is one line only where no eye reads it (the clipped box a screen reader gets); shown, it wraps.
    expect(phone).toContain('.dtbl .dtbl-named > .dtbl-lbl{position:static;width:auto;height:auto;overflow:visible;clip-path:none;white-space:normal;overflow-wrap:anywhere;');
    // An inline cell's label stays whole beside its value, and its rule comes after.
    const inline = '.dtbl .dtbl-inl > .dtbl-lbl{white-space:nowrap}';
    expect(phone.indexOf(inline)).toBeGreaterThan(phone.indexOf('.dtbl .dtbl-named > .dtbl-lbl{'));
  });

  it('ends a labelled value at the card\'s right edge, under the first line\'s end value: the label at the left, nothing mid-row', async () => {
    const phone = phoneOf(await sheet());
    const VALUE = '.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named:not(.dtbl-nil):not(.dtbl-inl):not(:has([role="meter"])) > .dtbl-v';
    // The value is as wide as what it holds and stands at the end of its line; a value of several lines ends each
    // at that edge. It started at the label column's end, 136px in, in line with nothing on the card.
    expect(phone).toContain(`${VALUE}{justify-self:end;text-align:right}`);
    // A bar keeps the whole line, and a cell that rides in the line of chips keeps its value after its label.
    expect(phone).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > td:has([role="meter"]) > .dtbl-v > *{display:block;width:100%;max-width:none}');
    // The rule comes after the line's grid, which it places the value in.
    expect(phone.indexOf(`${VALUE}{`)).toBeGreaterThan(phone.indexOf('.dtbl-row > .dtbl-named:not(.dtbl-nil){display:grid;'));
  });

  it('keeps the first line as tall as the name when its end cell or what follows the name holds a button', async () => {
    const phone = phoneOf(await sheet());
    // The cell is the name's 21px line and the button is centred on it, over the line's edges.
    expect(phone).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-aside:has(:is(.btn,.ibtn)){height:21px}');
    expect(phone).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-has-after{overflow:visible}');
    expect(phone).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row .dtbl-name:has(> .dtbl-after :is(.btn,.ibtn)){height:21px}');
  });
});

describe("a phone card's options", () => {
  it('puts a column that says first on the title line, after the name, with no label shown', async () => {
    const cols = [NAME, col('caller', 'Caller', { phone: 'first' }), col('ms', 'Duration', { phone: 'end' }), col('model', 'Model')];
    const { container } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" />);
    const [title, caller, end, model] = container.querySelector('tbody tr')!.children;
    expect(title.className).toBe('dtbl-title dtbl-cut');
    expect(caller.className).toBe('dtbl-first');
    // Its header is still there for a screen reader, as every cell's is.
    expect(caller.querySelector('.dtbl-lbl')!.textContent).toBe('Caller');
    expect([end.className, model.className]).toEqual(['dtbl-aside', 'dtbl-named']);

    const css = await sheet();
    const phone = phoneOf(css);
    // The name takes its own width at most and the cell what the line has left. Both start with no width, so a
    // long name never sends the cell to a line of its own, and the name takes the room first: the cell is the
    // part that gives way, cut with an ellipsis. The end cell stays at the right.
    expect(phone).toContain('.dtbl .dtbl-row:has(> .dtbl-first:not(.dtbl-nil)) > .dtbl-title{flex:999 1 0;max-width:max-content}');
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-first{order:1;flex:1 1 0;max-width:max-content;overflow:hidden;white-space:nowrap;font-size:12.5px;color:var(--muted)}');
    expect(phone).toContain('.dtbl .dtbl-row > .dtbl-first > .dtbl-v{overflow:hidden;text-overflow:ellipsis}');
    expect(phone).toContain('.dtbl .dtbl-row:has(> .dtbl-first:not(.dtbl-nil)) > .dtbl-aside{margin-left:auto}');
    // Nothing about it reaches a wide screen.
    expect(wideOf(css)).not.toContain('dtbl-first');
  });

  it('lets more than one column ride on the title line, and an empty one is left out as any empty cell is', () => {
    const cols = [NAME, col('caller', 'Caller', { phone: 'first' }), { ...col('vendor', 'Vendor', { phone: 'first' }), cell: () => null }, col('model', 'Model')];
    const { container } = render(<DataTable rows={OPS} columns={cols} rowKey={key} label="Operations" />);
    const [, caller, vendor] = container.querySelector('tbody tr')!.children;
    expect([caller.className, vendor.className]).toEqual(['dtbl-first', 'dtbl-first dtbl-nil']);
  });

  it('keeps the second line on one row with phoneOneLine: no cell shows its label, and a number is never cut', async () => {
    const cols = [NAME, col('model', 'Model'), col('vendor', 'Vendor', { phoneInline: true }), col('ms', 'Duration', { align: 'right' }), col('usd', 'Cost', { align: 'right' })];
    const { container } = render(<DataTable phoneOneLine rows={OPS} columns={cols} rowKey={key} label="Operations" />);
    const table = container.querySelector('table')!;
    expect(table.classList.contains('one-line')).toBe(true);
    // A labelled cell takes a line of its own, so the one line has none: the header is a screen reader's alone.
    expect(table.querySelector('.dtbl-named,.dtbl-inl')).toBeNull();
    expect(table.classList.contains('has-inl')).toBe(false);
    expect([...container.querySelectorAll('tbody tr .dtbl-lbl')].map((l) => l.textContent)).toEqual(['Model', 'Vendor', 'Duration', 'Cost']);

    const css = await sheet();
    const phone = phoneOf(css);
    const cell = '.dtbl.one-line .dtbl-row > td:not(.dtbl-ic):not(.dtbl-ck):not(.dtbl-aside):not(.dtbl-first)';
    // A cell starts with no width, so the row keeps them all on one line, and grows to what it holds and no
    // further; what does not fit is cut inside its own cell.
    expect(phone).toContain(`${cell}{flex:1 1 0;min-width:0;max-width:max-content;overflow:hidden;white-space:nowrap}`);
    // A right-aligned column holds a number (a duration, a cost): always whole.
    expect(phone).toContain(`${cell}.r{flex:none}`);
    expect(phone).toContain('.dtbl.one-line .dtbl-row{column-gap:6px}');
    expect(wideOf(css)).not.toContain('one-line');
  });

  it('draws a table that sets neither as it always was', () => {
    const { container } = render(<DataTable rows={OPS} columns={[NAME, col('model', 'Model'), col('ms', 'Duration', { phone: 'end' })]} rowKey={key} label="Operations" />);
    expect(container.querySelector('table')!.className).toBe('dtbl nohd');
    expect(container.querySelector('.dtbl-first')).toBeNull();
    expect(container.querySelector('tbody tr')!.children[1].className).toBe('dtbl-named');
  });
});

describe('a brief table on a phone', () => {
  it('puts the cells after the name under it where the line has no room, in a row with no end cell', async () => {
    const phone = phoneOf(await sheet());
    // The row may wrap, the name keeps its own width (never more than the line), and a cell that does not fit
    // beside it starts the next line, under the name. The mark stays on the first line.
    const row = '.dtbl.brief:not(.two) .dtbl-row:not(:has(> .dtbl-aside,.dtbl-after))';
    expect(phone).toContain(`${row}{flex-wrap:wrap;row-gap:2px;padding-top:11px;padding-bottom:11px}`);
    expect(phone).toContain(`${row} > .dtbl-title{flex:1 1 auto;max-width:100%}`);
    expect(phone).toContain(`${row} > .dtbl-ic{top:11px;bottom:auto;height:22px}`);
    // A row with an end cell keeps its one line: the number that ranks it stays beside the name.
    expect(phone).toContain('.dtbl.brief .dtbl-row{flex-wrap:nowrap;min-height:44px;padding:0 12px 0 14px;gap:6px}');
  });
});
