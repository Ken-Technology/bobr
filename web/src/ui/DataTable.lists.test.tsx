// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What every list's table shares, whatever the screen: where the name starts, the room between a number's
// header and the text header after it, and the ring of a focused row.
import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type Column, DataTable } from './DataTable';

interface Op { name: string; calls: number }

const OPS: Op[] = [
  { name: 'support.reply', calls: 120 },
  { name: 'docs.summarize', calls: 40 },
  { name: 'search.rerank', calls: 900 },
];

const COLUMNS: Column<Op>[] = [
  { key: 'name', header: 'Operation', cell: (r) => r.name },
  { key: 'calls', header: 'Calls', cell: (r) => r.calls, align: 'right' },
];

const key = (r: Op) => r.name;

// sheet reads a stylesheet without its comments: jsdom applies none, so a test of the look reads the rules.
async function sheet(name: string): Promise<string> {
  const fsName = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

// wide is the part of a sheet for a wide screen: its min-width block.
function wide(css: string): string {
  const at = css.indexOf('@media (min-width:768px)');
  return css.slice(at, css.indexOf('@media (max-width:767px)', at));
}

describe('a focused row', () => {
  it('is ringed only when the keyboard gave it the focus: a row the program focused shows its tint and its bar alone', async () => {
    const user = userEvent.setup();
    render(<DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={key} onRowClick={() => undefined} activeKey="docs.summarize" />);
    const [first, open] = screen.getAllByRole('row').filter((r) => r.classList.contains('dtbl-row'));
    // A panel that opened from its address, or one closed with the pointer, gives the focus to the open row.
    open.focus();
    expect(document.activeElement).toBe(open);
    expect(open.hasAttribute('data-quiet')).toBe(true);
    // The mark leaves with the focus.
    open.blur();
    expect(open.hasAttribute('data-quiet')).toBe(false);
    // Tab is the keyboard: the row it lands on is ringed.
    await user.tab();
    expect(document.activeElement).toBe(first);
    expect(first.hasAttribute('data-quiet')).toBe(false);
    // And so is the row a key sent the focus to from a script (J and K move the open row).
    await user.keyboard('j');
    open.focus();
    expect(open.hasAttribute('data-quiet')).toBe(false);
    // A press of the pointer ends that: the next focus from a script is quiet again.
    await user.click(screen.getByRole('columnheader', { name: 'Calls' }));
    first.focus();
    expect(first.hasAttribute('data-quiet')).toBe(true);
    // A key pressed on a quiet row shows where the focus is.
    await user.keyboard('{Shift}');
    expect(first.hasAttribute('data-quiet')).toBe(false);
  });

  it('draws the ring for keyboard focus alone, over the open row too', async () => {
    const css = await sheet('datatable.css');
    expect(css).toContain('.dtbl .dtbl-row:focus-visible:not([data-quiet]){outline:2px solid var(--focus);outline-offset:-2px}');
    expect(css).toContain('.dtbl .dtbl-row[data-quiet]{outline:none}');
    // The ring has one rule: no other paints an outline on a row.
    expect(css.match(/\.dtbl-row[^{}]*\{[^}]*outline:2px/g)).toHaveLength(1);
  });
});

describe('the columns of a list', () => {
  it('keep no room for a column a list does not have: no empty gutter before the status or the name', async () => {
    // The rules are the list body's: a table in a card or a panel keeps its own edge.
    const css = wide(await sheet('listbody.css'));
    const list = '.lbody:not(.panel *,.card *) > .dtbl-wrap > .dtbl:not(.brief) > * > tr';
    // With both, the status sits right after the checkbox, at one x on every list: 20px, the box in 36px, the icon
    // 44px in, in 30px, the name 10px after it: 76px.
    expect(css).toContain(`${list} > .dtbl-ck{width:36px;min-width:36px;padding-left:20px !important;padding-right:0 !important}`);
    expect(css).toContain(`${list} > .dtbl-ck + .dtbl-ic{width:30px;min-width:30px;padding-left:8px !important;padding-right:6px !important}`);
    expect(css).toContain(`${list} > .dtbl-ic + *{padding-left:10px !important}`);
    // A checkbox and no status: the name follows the box, where it follows a status that stands first.
    expect(css).toContain(`${list} > .dtbl-ck + :not(.dtbl-ic){padding-left:10px !important}`);
    // Nothing keeps the room of a column that is not there: not the name beside a box (it had 40px), not a status
    // that stands first (it was 44px in, a box's width of nothing before it), not a name with neither (76px in).
    expect(css).not.toContain('padding-left:40px');
    expect(css).not.toContain('padding-left:44px !important');
    expect(css).not.toContain('padding-left:76px');
    // A status that stands first keeps the list's edge and nothing after its icon, whatever gutters a screen sets
    // between its columns: its column is 36px, the icon's 16px after the edge's 20px, and the name is 46px in. A
    // screen's own width for that column (it was 66px on one, the room of a box that is not there) loses to it.
    expect(css).toContain(`${list} > .dtbl-ic:first-child{width:36px;min-width:36px;padding-left:20px !important;padding-right:0 !important}`);
    expect(css).toContain('.lbody:not(.panel *,.card *) > .dtbl-wrap > .dtbl:not(.brief,.can-sel) > colgroup > .dtbl-iccol{width:36px !important}');
    expect(css).not.toMatch(/\.dtbl-ic:first-child\{[^}]*padding-left:44px/);
    expect(css).not.toMatch(/:first-child:not\(\.dtbl-ck,\.dtbl-ic\)/);
    // The table's own first cell starts 20px in, whatever it is (datatable.css), and its status column is as
    // narrow as its icon.
    const all = await sheet('datatable.css');
    expect(all).toContain('.dtbl th:first-child,.dtbl td:first-child{padding-left:20px}');
    expect(all).toContain('.dtbl .dtbl-ic{width:1px;padding-right:0}');
    // --row-icon and --row-name say where a row's status and name start, for what stands under a row (a call's
    // attempts): the list's own 20px and 46px for a status with no checkbox, 44px and 76px with a checkbox and a
    // status, the name at 46px with a checkbox alone and at 20px with neither.
    expect(await sheet('listbody.css')).toMatch(/\.lbody\{--row-icon:20px;--row-name:46px;/);
    const page = '.lbody:not(.panel *,.card *) > .dtbl-wrap > .dtbl';
    expect(css).toContain(`${page}.can-sel:not(.brief){--row-icon:44px;--row-name:76px}`);
    expect(css).toContain(`${page}.can-sel:not(.brief):not(:has(> colgroup > .dtbl-iccol)){--row-name:46px}`);
    expect(css).toContain(`${page}:not(.brief,.can-sel):not(:has(> colgroup > .dtbl-iccol)){--row-name:20px}`);
  });

  it('keep 20px between a right-aligned header and the left-aligned one after it, whatever gutters a screen sets', async () => {
    const css = wide(await sheet('datatable.css'));
    expect(css).toContain('.dtbl > * > tr > .r:has(+ :not(.r)){padding-right:10px !important}');
    expect(css).toContain('.dtbl > * > tr > .r + :not(.r){padding-left:10px !important}');
  });

  it('shapes a loading list as its rows will be: the mark where the icon is, the name where the name is', async () => {
    const css = wide(await sheet('listbody.css'));
    expect(css).toContain('.lbody:not(.panel *,.card *) > .lbody-sk > .lbody-skr{padding-left:44px}');
    expect(css).toContain('.lbody:not(.panel *,.card *) > .lbody-sk .lbody-b.dot{margin-right:6px}');
    // That is a list with a checkbox and a status. A list that has only one of them, or neither, starts its
    // skeleton where its own rows start (ListBody reads what leads them): the rows do not shift when they load.
    expect(css).toContain('.lbody:not(.panel *,.card *) > .lbody-sk[data-lead="icon"] > .lbody-skr,.lbody:not(.panel *,.card *) > .lbody-sk[data-lead="none"] > .lbody-skr{padding-left:20px}');
    expect(css).toContain('.lbody:not(.panel *,.card *) > .lbody-sk[data-lead="box"] > .lbody-skr{padding-left:46px}');
  });
});

// phone is the part of a sheet for a phone: its max-width block.
function phone(css: string): string {
  return css.slice(css.indexOf('@media (max-width:767px)'));
}

describe('a row on a phone', () => {
  it('writes each column as a label and its value, both in the row for the sheet to place', () => {
    render(<DataTable label="Operations" columns={COLUMNS} rows={OPS} rowKey={key} />);
    const cell = screen.getByRole('row', { name: /support\.reply/ }).querySelector('td.dtbl-named:last-child')!;
    expect([...cell.children].map((c) => [c.className, c.textContent])).toEqual([['dtbl-lbl', 'Calls'], ['dtbl-v', '120']]);
  });

  it('is two columns: the label at the left in the secondary tone, the value in the rest', async () => {
    const css = phone(await sheet('datatable.css'));
    expect(css).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > .dtbl-named:not(.dtbl-nil){display:grid;grid-template-columns:minmax(0,124px) minmax(0,1fr);column-gap:12px;align-items:baseline;flex:0 0 100%}');
    expect(css).toMatch(/\.dtbl \.dtbl-named > \.dtbl-lbl\{[^}]*color:var\(--muted\)\}/);
    // a cell with nothing to say stays out of the card
    expect(css).toMatch(/\.dtbl-nil\{display:none/);
  });

  it('gives a bar a line of its own, as wide as the card, with its caption under it', async () => {
    const css = phone(await sheet('datatable.css'));
    expect(css).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > td:has([role="meter"]):not(.dtbl-nil){display:grid;grid-template-columns:minmax(0,1fr);row-gap:6px;flex:0 0 100%}');
    expect(css).toContain('.dtbl:is(:not(.brief),.two) .dtbl-row > td:has([role="meter"]) [role="meter"]{width:100%;max-width:none}');
  });

  it('draws no sort buttons over a list whose toolbar offers the sort in its Filters sheet', async () => {
    const css = phone(await sheet('datatable.css'));
    expect(css).toContain('.dtbl[data-sort-in] .dtbl-hd > .can-sort{display:none}');
    expect(css).toContain('.dtbl[data-sort-in]:not(.can-sel) thead{display:none}');
  });
});
