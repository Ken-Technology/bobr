// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Profiler, useState } from 'react';
import { LayoutMenu } from './ColumnsMenu';
import { type Column, DataTable, type Sort } from './DataTable';
import { FilterBuilder, type FilterField } from './FilterBuilder';
import { Button, Segmented } from './kit';
import { MenuChip } from './MenuChip';
import { Popover } from './Popover';
import { RangeChip } from './RangeChip';
import { SearchField } from './SearchField';
import { Toolbar } from './Toolbar';
import { ViewPicker } from './ViewPicker';

// FOLD is the selector that hides a marked part beside an open peek, and LINE the one that shows the summary
// line there: under an ancestor marked data-peek, and never inside a panel: the peek's own, a peek that floats
// over the list, a sheet or a drawer.
// A scope drawn as a select and a toolbar's own filter and chips are marked too, and stay.
const KEPT = '.seg-sel,.tb > .tb-p > .fbld-wrap,.tb > .tb-p > .tb-chips';
const FOLD = `[data-peek] .pk-hide:not(.panel *,${KEPT})`;
const LINE = '[data-peek] .tb-sum:not(.panel *)';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function look(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/toolbar.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('Toolbar', () => {
  it('is a named toolbar with its controls, the end ones in a box a peek hides', () => {
    render(
      <Toolbar label="Traces" id="t1" end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>,
    );
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    expect(tb.className).toBe('tb');
    expect(tb.id).toBe('t1');
    // Each part is in a box of its own, which takes no room and which the toolbar moves into the one order.
    const part = within(tb).getByRole('button', { name: 'Scope' }).parentElement!;
    expect([part.className, part.parentElement]).toEqual(['tb-p', tb]);
    const end = within(tb).getByRole('button', { name: 'Columns' }).parentElement!;
    expect(end.className).toBe('tb-r pk-hide');
    expect(tb.lastElementChild).toBe(end);
  });

  it('gives every control of the row one height: a small button, a field and a picker are as high as the buttons', async () => {
    const css = await look();
    const wide = css.slice(0, css.indexOf('@media (max-width:767px)'));
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    // A button is 30px, the search 30px, the switch 26px in its 2px rim. A field is 32px in a form and a small
    // button 28px: beside the others in a toolbar each is 30px. The element name outweighs kit.css's .btn.sm and
    // a form's field, whichever sheet loads last. A part's own box is between the row and the control.
    const ONE = 'div.tb > .tb-p > :is(.btn,.input,.numf),div.tb > .tb-p > .combo > .combo-box,div.tb .tb-p > :is(.pop-wrap,.fbld-wrap) > .btn';
    expect(wide).toContain(`${ONE}{height:30px}`);
    expect(wide).toMatch(/\.srch\{[^}]*height:30px/);
    expect(wide).toContain('.tb .seg button{height:26px}');
    expect(wide).toContain('.tb-p{display:contents}');
    // On a phone each is 36px, as the search is there: the wide rule would hold a button at 30px under a thumb.
    expect(phone).toContain(`${ONE}{height:36px}`);
    expect(phone).toContain('.tb > .tb-p > .srch{flex:1 1 0;min-width:0;max-width:none;height:36px}');
    expect(phone).toContain('.tb .seg button{height:32px}');
    // Not the chips' line (Clear all is small on purpose) and nothing inside a panel the row opens.
    expect(ONE).not.toMatch(/tb-chips|\.pop |\.tb \.input/);
    // The chips' line stays under every control, and a search error under the search.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    expect(fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/filterbuilder.css`, 'utf8')).toContain('.tb > .tb-p > .tb-chips{flex:1 1 100%;order:9;margin-top:2px}');
    expect(wide).toContain('.tb > .tb-p > .srch-err{flex:1 1 100%;order:8}');
    // No control is moved by the sheet, on a phone or a wide screen: the order is the order of the page (below).
    expect(css).not.toMatch(/\.(seg|srch|fbld-wrap|tb-r|tb-p)\{[^}]*order:/);
  });

  describe('the order of its parts', () => {
    const FIELDS: FilterField[] = [{ key: 'status', label: 'Status', values: ['ok', 'failed'] }];
    const RANGES = [{ value: '24h', label: 'Last 24 hours' }, { value: '7d', label: 'Last 7 days' }];
    const nothing = () => undefined;
    // The parts as the kit draws them, each under the name of what it is.
    const PARTS = {
      scope: <Segmented label="Scope" value="all" options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Errors' }]} onChange={nothing} />,
      view: <ViewPicker views={[]} me="ana" canChange defaultLabel="All traces" onPick={nothing} />,
      range: <RangeChip value="24h" options={RANGES} onChange={nothing} />,
      quick: <Popover label="Retires" button={(b) => <Button className="pick" {...b}>Within 90 days</Button>}>{() => null}</Popover>,
      act: <Button size="sm">Compare</Button>,
      search: <SearchField value="" onChange={nothing} placeholder="Search traces" />,
      filter: <FilterBuilder fields={FIELDS} value="status:failed" onChange={nothing} />,
      group: <Popover label="Groups" button={(b) => <Button className="pick" {...b}>Group by: Prefix</Button>}>{() => null}</Popover>,
    };
    const drawn = (tb: HTMLElement) => [...tb.querySelectorAll<HTMLElement>('.tb-p')].map((p) => p.dataset.slot);

    it('is one on every list, whatever order the page wrote: view, range, scope, quick filters, search, Add filter, a button of the page, then the group menu at the right', () => {
      const { rerender } = render(
        <Toolbar label="Traces" end={<button type="button">Columns</button>}>
          {PARTS.group}{PARTS.act}{PARTS.filter}{PARTS.search}{PARTS.quick}{PARTS.range}{PARTS.view}{PARTS.scope}
        </Toolbar>,
      );
      const tb = screen.getByRole('toolbar', { name: 'Traces' });
      expect(drawn(tb)).toEqual(['view', 'range', 'scope', 'quick', 'search', 'filter', 'act', 'group']);
      // The order seen is the order of the page: Tab and a screen reader go the same way.
      expect(within(tb).getAllByRole('button').map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual([
        'View: All traces', 'Time range: Last 24 hours', 'All', 'Errors', 'Within 90 days', 'Add filter', 'Remove filter: Status is failed', 'Compare', 'Group by: Prefix', 'Columns',
      ]);
      // The group menu is in the end box, before the columns and the row height.
      const end = tb.querySelector('.tb-r')!;
      expect([...end.children].map((c) => c.className || c.textContent)).toEqual(['tb-p', 'Columns']);
      expect(end.firstElementChild!.getAttribute('data-slot')).toBe('group');
      // A page that wrote them in the kit's order gets the same row.
      rerender(
        <Toolbar label="Traces" end={<button type="button">Columns</button>}>
          {PARTS.view}{PARTS.range}{PARTS.scope}{PARTS.quick}{PARTS.search}{PARTS.filter}{PARTS.act}{PARTS.group}
        </Toolbar>,
      );
      expect(drawn(tb)).toEqual(['view', 'range', 'scope', 'quick', 'search', 'filter', 'act', 'group']);
    });

    it('keeps the page\'s order among parts of one kind, takes a fragment as its parts, and draws a group menu with no end', () => {
      render(
        <Toolbar label="Runs">
          <Button size="sm">Compare</Button>
          {PARTS.search}
          <>{PARTS.group}<Button size="sm">Start a run</Button></>
          {false}
          {PARTS.scope}
        </Toolbar>,
      );
      const tb = screen.getByRole('toolbar', { name: 'Runs' });
      // a button of the page's is no filter: it stays after the search, in the order written
      expect(drawn(tb)).toEqual(['scope', 'search', 'act', 'act', 'group']);
      expect(within(tb).getAllByRole('button').map((b) => b.textContent)).toEqual(['All', 'Errors', 'Compare', 'Start a run', 'Group by: Prefix']);
      expect(tb.querySelector('.tb-r > .tb-p[data-slot="group"]')).not.toBeNull();
    });

    it('draws once for a page that wrote its parts in this order, and a second time only to move one', () => {
      // A second draw straight after the first makes React run the page's first effects early: a page in the
      // toolbar's order, which is nearly every page, keeps the timing it had.
      let draws = 0;
      const said = () => {
        draws += 1;
      };
      const first = render(
        <Profiler id="toolbar" onRender={said}>
          <Toolbar label="Traces" end={<button type="button">Columns</button>}>{PARTS.view}{PARTS.range}{PARTS.scope}{PARTS.search}{PARTS.filter}</Toolbar>
        </Profiler>,
      );
      expect(draws).toBe(1);
      // Each box still says what it holds.
      expect(drawn(screen.getByRole('toolbar', { name: 'Traces' }))).toEqual(['view', 'range', 'scope', 'search', 'filter']);
      first.unmount();
      draws = 0;
      render(
        <Profiler id="toolbar" onRender={said}>
          <Toolbar label="Traces">{PARTS.search}{PARTS.scope}</Toolbar>
        </Profiler>,
      );
      expect(draws).toBe(2);
      expect(drawn(screen.getByRole('toolbar', { name: 'Traces' }))).toEqual(['scope', 'search']);
    });

    it('does not draw a part again when the page draws: a field keeps the focus and what was typed', async () => {
      const user = userEvent.setup();
      function Page() {
        const [q, setQ] = useState('');
        return (
          <Toolbar label="Traces">
            <SearchField value={q} onChange={setQ} placeholder="Search traces" />
            {q !== '' && PARTS.quick}
            {PARTS.scope}
          </Toolbar>
        );
      }
      render(<Page />);
      const field = screen.getByPlaceholderText('Search traces');
      await user.type(field, 'reply');
      expect(document.activeElement).toBe(field);
      expect((field as HTMLInputElement).value).toBe('reply');
      expect(drawn(screen.getByRole('toolbar', { name: 'Traces' }))).toEqual(['scope', 'quick', 'search']);
    });
  });

  describe('on a phone', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
    });
    const onPhone = () => vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(max-width: 767px)', media: q, addEventListener() {}, removeEventListener() {} }));
    const FIELDS: FilterField[] = [{ key: 'status', label: 'Status', values: ['ok', 'failed'] }, { key: 'model', label: 'Model' }];
    const RANGES = [{ value: '24h', label: 'Last 24 hours' }, { value: '7d', label: 'Last 7 days' }];
    interface Op { name: string; calls: number }
    const OPS: Op[] = [{ name: 'support.reply', calls: 120 }, { name: 'docs.summarize', calls: 40 }, { name: 'search.rerank', calls: 900 }];
    const COLUMNS: Column<Op>[] = [
      { key: 'name', header: 'Name', cell: (r) => r.name, sort: (a, b) => a.name.localeCompare(b.name) },
      { key: 'calls', header: 'Calls', cell: (r) => r.calls, sort: (a, b) => a.calls - b.calls, sortFirst: 'desc', align: 'right' },
      { key: 'note', header: 'Note', cell: () => 'x' },
    ];
    // List is a list page as a screen builds it: the toolbar, then its table, both named Operations.
    function List({ start = '', onClear, filters, canClear }: { start?: string; onClear?(): void; filters?: number; canClear?: boolean }) {
      const [scope, setScope] = useState('all');
      const [range, setRange] = useState('24h');
      const [q, setQ] = useState('');
      const [filter, setFilter] = useState(start);
      const [density, setDensity] = useState<'comfortable' | 'compact'>('comfortable');
      return (
        <div className="view">
          <Toolbar label="Operations" onClear={onClear} filters={filters} canClear={canClear} end={<LayoutMenu density={density} onDensity={setDensity} />}>
            <RangeChip value={range} options={RANGES} onChange={setRange} />
            <Segmented label="Scope" value={scope} options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Errors' }]} onChange={setScope} />
            <SearchField value={q} onChange={setQ} placeholder="Search operations" />
            <FilterBuilder fields={FIELDS} value={filter} onChange={setFilter} />
          </Toolbar>
          <DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={(r) => r.name} density={density} />
        </div>
      );
    }
    const names = () => screen.getAllByRole('rowheader').map((c) => c.textContent);

    it('is one row: the search and a Filters button with the count of what is set', async () => {
      onPhone();
      render(<List start="status:failed model:large-1" />);
      const tb = screen.getByRole('toolbar', { name: 'Operations' });
      expect(tb.className).toBe('tb fold');
      // The search, then Filters; the other parts follow in the page, drawn by nothing until the sheet opens.
      expect([...tb.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['search', 'btn out tb-f', 'range', 'scope', 'filter']);
      const button = within(tb).getByRole('button', { name: 'Filters, 2 set' });
      expect(button.textContent).toBe('Filters2');
      expect([button.getAttribute('aria-haspopup'), button.getAttribute('aria-expanded')]).toEqual(['dialog', 'false']);
      // The rules of the fold: every part but the search is drawn by nothing, and the button is drawn. A row that
      // does not fold has no button.
      const wide = (await look()).split('@media (max-width:767px)')[0];
      expect(wide).toContain('.tb.fold > .tb-p:not([data-slot="search"]){display:none}');
      expect(wide).toContain('.tb.fold > .tb-f{display:inline-flex;flex:none}');
      expect(wide).toContain('.tb-f{display:none}');
    });

    it('counts what a page says it counts itself, and nothing when nothing is set', () => {
      onPhone();
      const { rerender } = render(<List />);
      expect(screen.getByRole('button', { name: 'Filters' }).textContent).toBe('Filters');
      rerender(<List filters={1} />);
      expect(screen.getByRole('button', { name: 'Filters, 1 set' }).textContent).toBe('Filters1');
    });

    // Bar is a bar with no search, as a dashboard's: one range, one Group by and one filter for what is under it.
    function Bar({ start = '', phoneFold = true, onClear, filter = true }: { start?: string; phoneFold?: boolean; onClear?(): void; filter?: boolean }) {
      const [range, setRange] = useState('24h');
      const [by, setBy] = useState('model');
      const [where, setWhere] = useState(start);
      return (
        <div className="view">
          <Toolbar label="Dashboard" phoneFold={phoneFold} onClear={onClear}>
            <RangeChip value={range} options={RANGES} onChange={setRange} />
            <MenuChip label="Group by" value={by} options={[{ value: 'model', label: 'Model' }, { value: 'vendor', label: 'Vendor' }]} onChange={setBy} />
            {filter && <FilterBuilder fields={FIELDS} value={where} onChange={setWhere} />}
          </Toolbar>
          <DataTable label="Top operations" rows={OPS} columns={COLUMNS} rowKey={(r) => r.name} />
        </div>
      );
    }

    it('folds a row with no search around its first part when asked (phoneFold): the range and Filters, the rest in the sheet', async () => {
      onPhone();
      const user = userEvent.setup();
      render(<Bar start="status:failed model:large-1" />);
      const tb = screen.getByRole('toolbar', { name: 'Dashboard' });
      expect(tb.className).toBe('tb fold');
      // The range, then Filters with the count of the filter's chips; the other parts follow, drawn by nothing.
      const row = () => [...tb.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className);
      expect(row()).toEqual(['range', 'btn out tb-f', 'filter', 'group']);
      expect([...tb.querySelectorAll<HTMLElement>(':scope > .tb-k')].map((k) => k.dataset.slot)).toEqual(['range']);
      // The part the row keeps is drawn: the rule stands after the one that hides every part but a search, and
      // weighs the same.
      const css = await look();
      const hide = css.indexOf('.tb.fold > .tb-p:not([data-slot="search"]){display:none}');
      const show = css.indexOf('.tb.fold > .tb-p.tb-k{display:contents}');
      expect(hide).toBeGreaterThan(-1);
      expect(show).toBeGreaterThan(hide);
      await user.click(within(tb).getByRole('button', { name: 'Filters, 2 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      // The sheet holds the others, each applied as it changes; the range stays in the row, alone with the button.
      expect(row()).toEqual(['range', 'btn out tb-f']);
      expect(within(sheet).queryByRole('button', { name: /^Time range/ })).toBeNull();
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent)).toEqual(['Filters']);
      await user.click(within(sheet).getByRole('button', { name: 'Group by: Model' }));
      await user.click(screen.getByRole('menuitemradio', { name: 'Vendor' }));
      expect(within(sheet).getByRole('button', { name: 'Group by: Vendor' })).not.toBeNull();
      // Clear filters presses the filter's own Clear all, as in a list's sheet.
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      expect(sheet.querySelectorAll('.fchip')).toHaveLength(0);
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      expect(within(tb).getByRole('button', { name: 'Filters' }).textContent).toBe('Filters');
      // The one table beside a bar is a chart's, not the bar's list: the sheet sorts a table only by its name.
      expect(screen.getByRole('table', { name: 'Top operations' }).getAttribute('data-sort-in')).toBeNull();
    });

    it('folds only a phone\'s row, and only one that has more than the part it keeps', () => {
      // A wide screen has the room: the row is whole, with or without the peek's mark beside it.
      const wide = render(<div data-peek=""><Bar /></div>);
      expect(screen.getByRole('toolbar', { name: 'Dashboard' }).className).toBe('tb');
      expect(screen.queryByRole('button', { name: 'Filters' })).toBeNull();
      wide.unmount();
      onPhone();
      // Not asked, a phone's row with no search wraps.
      const plain = render(<Bar phoneFold={false} />);
      expect(screen.getByRole('toolbar', { name: 'Dashboard' }).className).toBe('tb');
      plain.unmount();
      // One part beside the one the row keeps is no sheet's worth: the two wrap.
      const two = render(<Bar filter={false} />);
      expect(screen.getByRole('toolbar', { name: 'Dashboard' }).className).toBe('tb');
      expect(screen.queryByRole('button', { name: 'Filters' })).toBeNull();
      two.unmount();
      // A row with a search folds around the search, asked or not.
      render(
        <Toolbar label="Operations" phoneFold>
          <RangeChip value="24h" options={RANGES} onChange={() => undefined} />
          <SearchField value="" onChange={() => undefined} placeholder="Search operations" />
          <FilterBuilder fields={FIELDS} value="" onChange={() => undefined} />
        </Toolbar>,
      );
      const tb = screen.getByRole('toolbar', { name: 'Operations' });
      expect([...tb.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['search', 'btn out tb-f', 'range', 'filter']);
    });

    it('folds a row with no search whole when asked (phoneFold "all"): Filters alone, and every part in the sheet, in the toolbar\'s order', async () => {
      // An inbox's row: a switch of six groups, wider than a phone, and Add filter. Kept in the row, the switch
      // would scroll sideways; in the sheet it wraps, each group's name whole.
      function Box({ onClear }: { onClear?(): void }) {
        const [group, setGroup] = useState('all');
        const [where, setWhere] = useState('');
        return (
          <Toolbar label="Inbox" phoneFold="all" filters={group === 'all' ? 0 : 1} onClear={onClear}>
            <FilterBuilder fields={FIELDS} value={where} onChange={setWhere} />
            <Segmented label="Show" value={group} onChange={setGroup}
              options={[{ value: 'all', label: 'All' }, { value: 'models', label: 'Models' }, { value: 'spend', label: 'Spend' }]} />
          </Toolbar>
        );
      }
      // A wide screen has the room: the row is whole.
      const wide = render(<Box />);
      expect(screen.getByRole('toolbar', { name: 'Inbox' }).className).toBe('tb');
      expect(screen.queryByRole('button', { name: 'Filters' })).toBeNull();
      wide.unmount();
      onPhone();
      const user = userEvent.setup();
      const onClear = vi.fn();
      render(<Box onClear={onClear} />);
      const tb = screen.getByRole('toolbar', { name: 'Inbox' });
      expect(tb.className).toBe('tb fold');
      // Filters is first and alone: no part is kept (none is marked tb-k), and the two wait, drawn by nothing.
      const row = () => [...tb.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className);
      expect(row()).toEqual(['btn out tb-f', 'scope', 'filter']);
      expect(tb.querySelector('.tb-k')).toBeNull();
      await user.click(within(tb).getByRole('button', { name: 'Filters' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      expect(row()).toEqual(['btn out tb-f']);
      // The sheet names each part, the scope first, whatever order the page wrote them in.
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent)).toEqual(['Show', 'Filters']);
      expect(within(sheet).getByRole('button', { name: 'Add filter' })).not.toBeNull();
      // Each part is applied as it changes, and the button counts what the page says is set.
      await user.click(within(within(sheet).getByRole('group', { name: 'Show' })).getByRole('button', { name: 'Models' }));
      expect(tb.querySelector('.tb-f')!.getAttribute('aria-label')).toBe('Filters, 1 set');
      await user.click(within(sheet).getByRole('button', { name: 'Clear filters' }));
      expect(onClear).toHaveBeenCalledTimes(1);
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      expect(screen.queryByRole('dialog')).toBeNull();
    });

    it('folds a whole row of one part too, and still folds around a search when it has one', () => {
      onPhone();
      const one = render(
        <Toolbar label="Inbox" phoneFold="all">
          <Segmented label="Show" value="all" onChange={() => undefined} options={[{ value: 'all', label: 'All' }, { value: 'models', label: 'Models' }]} />
        </Toolbar>,
      );
      const slots = (name: string) => [...screen.getByRole('toolbar', { name }).children].map((c) => (c as HTMLElement).dataset.slot ?? c.className);
      expect(slots('Inbox')).toEqual(['btn out tb-f', 'scope']);
      one.unmount();
      render(
        <Toolbar label="Operations" phoneFold="all">
          <RangeChip value="24h" options={RANGES} onChange={() => undefined} />
          <SearchField value="" onChange={() => undefined} placeholder="Search operations" />
        </Toolbar>,
      );
      expect(slots('Operations')).toEqual(['search', 'btn out tb-f', 'range']);
    });

    it('has no switch between pages of its own: a switch is a scope, in the Filters sheet on a phone', async () => {
      onPhone();
      render(<List start="status:failed" />);
      const tb = screen.getByRole('toolbar', { name: 'Operations' });
      expect(tb.querySelector('[data-slot="pages"]')).toBeNull();
      expect(await look()).not.toContain('data-slot="pages"');
    });

    it('opens a sheet with every other part under its name, each applied as it changes, with Clear filters and Done', async () => {
      onPhone();
      const user = userEvent.setup();
      render(<List start="status:failed model:large-1" />);
      await user.click(screen.getByRole('button', { name: 'Filters, 2 set' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      // The parts in the toolbar's order, then the table's sort and the row height.
      expect([...sheet.querySelectorAll('.tbs-l')].map((l) => l.textContent)).toEqual(['Time range', 'Show', 'Filters', 'Sort', 'Row height']);
      expect(within(sheet).getByRole('group', { name: 'Scope' })).not.toBeNull();
      expect(within(sheet).getByRole('button', { name: 'Time range: Last 24 hours' })).not.toBeNull();
      expect(within(sheet).getByRole('button', { name: 'Add filter' })).not.toBeNull();
      // The search stays in the row, and is not in the sheet.
      expect(within(sheet).queryByPlaceholderText('Search operations')).toBeNull();
      expect(screen.getByRole('toolbar', { name: 'Operations', hidden: true }).querySelectorAll('.tb-p')).toHaveLength(1);
      // A change is applied at once: the chip goes, and the count with it.
      await user.click(within(sheet).getByRole('button', { name: 'Remove filter: Model is large-1' }));
      expect(within(sheet).queryByRole('button', { name: 'Remove filter: Model is large-1' })).toBeNull();
      // Clear filters takes the rest, and is off with nothing to clear.
      const clear = within(sheet).getByRole('button', { name: 'Clear filters' });
      await user.click(clear);
      expect(sheet.querySelectorAll('.fchip')).toHaveLength(0);
      expect((clear as HTMLButtonElement).disabled).toBe(true);
      // Done closes the sheet; the row says nothing is set, and the focus is back on Filters.
      await user.click(within(sheet).getByRole('button', { name: 'Done' }));
      expect(screen.queryByRole('dialog', { name: 'Filters' })).toBeNull();
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Filters' }));
    });

    it('clears with the page\'s own clear when it gives one, and with the filter\'s Clear all when it does not', async () => {
      onPhone();
      const user = userEvent.setup();
      const onClear = vi.fn();
      const { unmount } = render(<List start="status:failed model:large-1" onClear={onClear} />);
      await user.click(screen.getByRole('button', { name: 'Filters, 2 set' }));
      await user.click(screen.getByRole('button', { name: 'Clear filters' }));
      expect(onClear).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('dialog', { name: 'Filters' }).querySelectorAll('.fchip')).toHaveLength(2);
      unmount();
      render(<List start="status:failed model:large-1" />);
      await user.click(screen.getByRole('button', { name: 'Filters, 2 set' }));
      await user.click(screen.getByRole('button', { name: 'Clear filters' }));
      expect(screen.getByRole('dialog', { name: 'Filters' }).querySelectorAll('.fchip')).toHaveLength(0);
    });

    it('leaves Clear filters to the page that says whether it has something to take away', async () => {
      onPhone();
      const user = userEvent.setup();
      // A scope the page counts and its Clear filters does not take away: counted on the button, nothing to clear.
      const { rerender } = render(<List filters={1} onClear={() => {}} canClear={false} />);
      await user.click(screen.getByRole('button', { name: 'Filters, 1 set' }));
      expect(screen.getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', true);
      // A search the page clears and the kit does not count.
      rerender(<List onClear={() => {}} canClear />);
      expect(screen.getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', false);
      // Without a word of the page, the count decides, as before.
      rerender(<List filters={1} onClear={() => {}} />);
      expect(screen.getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', false);
      rerender(<List onClear={() => {}} />);
      expect(screen.getByRole('button', { name: 'Clear filters' })).toHaveProperty('disabled', true);
    });

    it('sorts the list from the sheet, and the table draws no sort buttons of its own', async () => {
      onPhone();
      const user = userEvent.setup();
      render(<List />);
      const table = screen.getByRole('table', { name: 'Operations' });
      expect(table.getAttribute('data-sort-in')).toBe('filters');
      await user.click(screen.getByRole('button', { name: 'Filters' }));
      const sort = within(screen.getByRole('dialog', { name: 'Filters' })).getByRole('group', { name: 'Sort' });
      // The columns that sort, as the table's bar had them; none is on yet.
      expect(within(sort).getAllByRole('button').map((b) => [b.textContent, b.getAttribute('aria-pressed')])).toEqual([['Name', 'false'], ['Calls', 'false']]);
      await user.click(within(sort).getByRole('button', { name: 'Calls' }));
      expect(names()).toEqual(['search.rerank', 'support.reply', 'docs.summarize']);
      expect(within(sort).getByRole('button', { name: 'Calls' }).getAttribute('aria-pressed')).toBe('true');
      // A second press turns the order, as a press on the header does.
      await user.click(within(sort).getByRole('button', { name: 'Calls' }));
      expect(names()).toEqual(['docs.summarize', 'support.reply', 'search.rerank']);
      // The row height is there too, as a switch.
      await user.click(within(screen.getByRole('group', { name: 'Row height' })).getByRole('button', { name: 'Compact' }));
      expect(table.className).toContain('compact');
      const css = (await import(/* @vite-ignore */ 'node:fs' as string) as { readFileSync(path: string, encoding: 'utf8'): string })
        .readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/datatable.css`, 'utf8');
      const phone = css.slice(css.indexOf('@media (max-width:767px)'));
      expect(phone).toContain('.dtbl[data-sort-in] .dtbl-hd > .can-sort{display:none}');
      expect(phone).toContain('.dtbl.has-sort[data-sort-in] .dtbl-hd::before{content:none}');
      expect(phone).toContain('.dtbl[data-sort-in]:not(.can-sel) thead{display:none}');
    });

    it('sorts with what the page holds now: a scope switched in the sheet stays when Sort is pressed after it', async () => {
      onPhone();
      const user = userEvent.setup();
      const sorted = vi.fn();
      // A page that keeps its scope and its sort in one place, as a list keeps them in its address: a sort is
      // written beside the scope the page has when the table asks for it.
      function Page() {
        const [at, setAt] = useState<{ scope: string; sort?: Sort }>({ scope: 'all' });
        return (
          <div className="view">
            <Toolbar label="Operations">
              <Segmented label="Scope" value={at.scope} options={[{ value: 'all', label: 'All' }, { value: 'failed', label: 'Errors' }]} onChange={(scope) => setAt({ ...at, scope })} />
              <SearchField value="" onChange={() => undefined} placeholder="Search operations" />
            </Toolbar>
            <DataTable label="Operations" rows={OPS} columns={COLUMNS} rowKey={(r) => r.name} sort={at.sort}
              onSort={(sort) => {
                sorted(at.scope);
                setAt({ ...at, sort });
              }} />
          </div>
        );
      }
      render(<Page />);
      await user.click(screen.getByRole('button', { name: 'Filters' }));
      const sheet = screen.getByRole('dialog', { name: 'Filters' });
      await user.click(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'Errors' }));
      await user.click(within(within(sheet).getByRole('group', { name: 'Sort' })).getByRole('button', { name: 'Calls' }));
      // The table's onSort of this draw ran, not the one of the draw before the scope changed.
      expect(sorted).toHaveBeenLastCalledWith('failed');
      expect(within(within(sheet).getByRole('group', { name: 'Scope' })).getByRole('button', { name: 'Errors' }).getAttribute('aria-pressed')).toBe('true');
      expect(names()).toEqual(['search.rerank', 'support.reply', 'docs.summarize']);
    });

    it('leaves a table that is not its list\'s alone: two tables beside it, neither with its label', () => {
      onPhone();
      render(
        <div className="view">
          <Toolbar label="Runs"><SearchField value="" onChange={() => undefined} placeholder="Search runs" /></Toolbar>
          <DataTable label="Passed" rows={OPS} columns={COLUMNS} rowKey={(r) => r.name} />
          <DataTable label="Failed" rows={OPS} columns={COLUMNS} rowKey={(r) => r.name} />
        </div>,
      );
      expect(screen.getAllByRole('table').map((t) => t.getAttribute('data-sort-in'))).toEqual([null, null]);
    });

    it('wraps as a wide toolbar does when it has no search to fold around', () => {
      onPhone();
      render(
        <Toolbar label="Spend" end={<button type="button">Export</button>}>
          <RangeChip value="24h" options={RANGES} onChange={() => undefined} />
        </Toolbar>,
      );
      const tb = screen.getByRole('toolbar', { name: 'Spend' });
      expect(tb.className).toBe('tb');
      expect(within(tb).queryByRole('button', { name: 'Filters' })).toBeNull();
      expect(within(tb).getByRole('button', { name: 'Export' }).parentElement!.className).toBe('tb-r pk-hide');
    });

    it('beside an open peek on a wide screen keeps its row and the same controls: the scope as a select, the search, Add filter and its chips', async () => {
      const user = userEvent.setup();
      const { rerender } = render(<div data-peek=""><List start="status:failed" /></div>);
      const tb = screen.getByRole('toolbar', { name: 'Operations' });
      // The row does not fold: no Filters button and no sheet, which are a phone's.
      expect(tb.className).toBe('tb');
      expect(within(tb).queryByRole('button', { name: /^Filters/ })).toBeNull();
      expect([...tb.children].map((c) => (c as HTMLElement).dataset.slot ?? c.className)).toEqual(['range', 'scope', 'search', 'filter', 'tb-r pk-hide']);
      // The scope switch is a select with the switch's name and every option: it does not go away.
      expect(within(tb).queryByRole('group', { name: 'Scope' })).toBeNull();
      const scope = within(tb).getByRole('combobox', { name: 'Scope' }) as HTMLSelectElement;
      expect([scope.value, [...scope.options].map((o) => o.textContent)]).toEqual(['all', ['All', 'Errors']]);
      expect(scope.parentElement!.className).toBe('seg-sel');
      expect(scope.parentElement!.querySelector('.seg-sel-v')!.textContent).toBe('All');
      await user.selectOptions(scope, 'failed');
      expect((within(tb).getByRole('combobox', { name: 'Scope' }) as HTMLSelectElement).value).toBe('failed');
      expect(tb.querySelector('.seg-sel-v')!.textContent).toBe('Errors');
      // The filter button is the one the full list has, and it opens the same panel; the chips keep their line.
      const add = within(tb).getByRole('button', { name: 'Add filter' });
      expect(add.className).toBe('btn gh');
      await user.click(add);
      expect(screen.getByRole('dialog', { name: 'Add filter' })).not.toBeNull();
      await user.keyboard('{Escape}');
      await user.click(within(tb).getByRole('button', { name: 'Remove filter: Status is failed' }));
      expect(within(tb).queryByRole('group', { name: 'Filters' })).toBeNull();
      // The stylesheet keeps those two beside a peek, though each is marked to go with the parts that fold: the
      // rule that hides a marked part leaves out the select and a toolbar's own filter and chips.
      const wide = (await look()).split('@media (max-width:767px)')[0];
      expect(wide).toContain('[data-peek] .pk-hide:not(.panel *,.seg-sel,.tb > .tb-p > .fbld-wrap,.tb > .tb-p > .tb-chips){display:none !important}');
      // One row: the search gives its room to the select and Add filter before anything wraps, and in a list
      // 304px wide (beside a wide peek) Add filter is its icon alone, still named by its words.
      expect(wide).toContain('[data-peek] .tb > .tb-p > .srch:not(.panel *){flex:1 1 0;min-width:112px}');
      expect(wide).toContain('.peek-layout[data-peek]:has(> .panel.peek.wide) .peek-side .tb > .tb-p > .fbld-wrap > .btn{width:30px;padding:0;justify-content:center}');
      expect(wide).toContain('.peek-layout[data-peek]:has(> .panel.peek.wide) .peek-side .tb > .tb-p > .fbld-wrap > .btn > .fbld-l{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%);white-space:nowrap}');
      expect(add.title).toBe('Add filter');
      // The peek closes: the switch is a switch again.
      rerender(<div><List /></div>);
      expect(within(screen.getByRole('toolbar', { name: 'Operations' })).getByRole('group', { name: 'Scope' })).not.toBeNull();
      expect(screen.queryByRole('combobox', { name: 'Scope' })).toBeNull();
      // The fold's rules are a phone's: the Filters button is drawn where the row folds, and nowhere else.
      expect(wide).toContain('.tb-f{display:none}');
      expect(wide).toContain('.tb.fold > .tb-f{display:inline-flex;flex:none}');
      expect(wide.indexOf('.tb.fold > .tb-f{')).toBeGreaterThan(wide.indexOf('.tb-f{display:none}'));
    });

    it('draws a switch whose options count rows as a select that says the count, and one inside the peek\'s own panel as the switch', () => {
      const options = [{ value: 'all', label: 'All', count: 5 }, { value: 'firing', label: 'Firing', title: 'Over its line now', count: 2 }];
      const { unmount } = render(
        <div data-peek="">
          <Toolbar label="Alerts"><Segmented className="al-status pk-hide" label="Filter by status" value="firing" options={options} onChange={() => undefined} /><SearchField value="" onChange={() => undefined} placeholder="Search alerts" /></Toolbar>
        </div>,
      );
      const select = screen.getByRole('combobox', { name: 'Filter by status' }) as HTMLSelectElement;
      expect([...select.options].map((o) => o.textContent)).toEqual(['All (5)', 'Firing (2)']);
      // What shows is the option that is on and its count, with the option's tooltip; the caller's class stays.
      const box = select.parentElement!;
      expect([box.className, box.title, box.querySelector('.seg-sel-v')!.textContent]).toEqual(['seg-sel al-status pk-hide', 'Over its line now', 'Firing 2']);
      expect(box.closest('.tb-p')!.getAttribute('data-slot')).toBe('scope');
      unmount();
      render(<div data-peek=""><aside className="panel peek"><Toolbar label="Steps"><Segmented label="Scope" value="all" options={options} onChange={() => undefined} /><SearchField value="" onChange={() => undefined} placeholder="Search steps" /></Toolbar></aside></div>);
      expect(screen.getByRole('group', { name: 'Scope' })).not.toBeNull();
      expect(screen.queryByRole('combobox')).toBeNull();
    });

    it('does not fold on a wide screen: not inside the peek\'s own panel, and not beside a peek', () => {
      const { unmount } = render(<div data-peek=""><aside className="panel peek"><List /></aside></div>);
      expect(screen.getByRole('toolbar', { name: 'Operations' }).className).toBe('tb');
      expect(screen.queryByRole('button', { name: /^Filters/ })).toBeNull();
      unmount();
      render(<div data-peek=""><Toolbar label="Calls" summary="All calls · Last hour"><Segmented label="Scope" value="all" options={[{ value: 'all', label: 'All' }]} onChange={() => undefined} /></Toolbar></div>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).className).toBe('tb');
      expect(screen.queryByRole('button', { name: /^Filters/ })).toBeNull();
    });

    it('is a wide toolbar on a wide screen: no Filters button, every part in the row', () => {
      render(<List start="status:failed" />);
      const tb = screen.getByRole('toolbar', { name: 'Operations' });
      expect(tb.className).toBe('tb');
      expect(within(tb).queryByRole('button', { name: /^Filters/ })).toBeNull();
      expect(screen.getByRole('table', { name: 'Operations' }).hasAttribute('data-sort-in')).toBe(false);
    });
  });

  it('draws no end box on a phone once the columns menu and the row height are not drawn there', async () => {
    const css = await look();
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).toContain('.tb-r:empty{display:none}');
  });

  it('draws no end box without end controls, and keeps a class of its own', () => {
    render(<Toolbar label="Calls" className="wide"><span>x</span></Toolbar>);
    const tb = screen.getByRole('toolbar', { name: 'Calls' });
    expect(tb.className).toBe('tb wide');
    expect(tb.querySelector('.tb-r')).toBeNull();
  });

  it('draws no end box for an end that holds nothing', () => {
    // What a screen passes when its end controls are off: `show && <Menu />`, `count && <Menu />`, an empty list.
    for (const end of ['', 0, false, null, <></>, [], <>{false}{null}</>, [<></>, '']]) {
      const { unmount } = render(<Toolbar label="Calls" end={end}><span>x</span></Toolbar>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-r'), JSON.stringify(end)).toBeNull();
      unmount();
    }
    render(<Toolbar label="Calls" end={<><button type="button">Columns</button></>}><span>x</span></Toolbar>);
    expect(screen.getByRole('button', { name: 'Columns' }).parentElement?.className).toBe('tb-r pk-hide');
  });

  it('folds into one line beside an open peek: what the list holds, as a button that brings the toolbar back', async () => {
    const user = userEvent.setup();
    const onSummary = vi.fn();
    const bar = (
      <Toolbar label="Traces" summary="All traces · Last 24 hours" onSummary={onSummary} end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>
    );
    // With no peek open the line is not in the page: it would be a second button for a reader to pass.
    const { unmount } = render(bar);
    expect(screen.getByRole('toolbar', { name: 'Traces' }).querySelector('.tb-sum')).toBeNull();
    unmount();
    render(<div data-peek="">{bar}</div>);
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    const line = within(tb).getByRole('button', { name: 'All traces · Last 24 hours' });
    expect([line.className, line.title]).toEqual(['tb-sum', 'Close the peek and show the full toolbar']);
    // After the end box: under the search when the row wraps.
    expect(tb.lastElementChild).toBe(line);
    await user.click(line);
    expect(onSummary).toHaveBeenCalledTimes(1);
  });

  it('draws the summary as plain text without a way back, and none for a summary that is nothing', () => {
    const { rerender } = render(<div data-peek=""><Toolbar label="Calls" summary="All calls · Last hour"><span>x</span></Toolbar></div>);
    const line = screen.getByText('All calls · Last hour');
    expect([line.tagName, line.className]).toEqual(['DIV', 'tb-sum']);
    for (const summary of ['', false, null, undefined]) {
      rerender(<div data-peek=""><Toolbar label="Calls" summary={summary} onSummary={() => undefined}><span>x</span></Toolbar></div>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-sum'), JSON.stringify(summary)).toBeNull();
    }
  });

  it('shows the summary only under an ancestor marked data-peek, where every part with pk-hide is gone', async () => {
    const sheet = await look();
    // Any ancestor, not only the peek's own layout: a screen draws its toolbar over the list and the peek.
    expect(sheet).toContain(`${FOLD}{display:none !important}`);
    expect(sheet).toContain('.tb-sum{display:none}');
    expect(sheet).toContain(`${LINE}{display:block;`);
    expect(sheet.slice(sheet.indexOf(`${LINE}{`)).split('}')[0]).toContain('color:var(--muted)');
    // The rule that shows it comes after the one that hides it.
    expect(sheet.indexOf(`${LINE}{`)).toBeGreaterThan(sheet.indexOf('.tb-sum{display:none}'));
  });

  it('folds the list side only: a range chip or a filter inside the peek\'s own panel stays', async () => {
    const sheet = await look();
    // No rule hides a marked part under any ancestor at all.
    expect(sheet).not.toContain('[data-peek] .pk-hide{');
    expect(sheet).not.toContain('[data-peek] .tb-sum{');
    // The sheet's own selectors, run against a layout as drawn: a toolbar in the layout's slot, one over the
    // layout in a screen that marks itself, and the same parts inside the open peek.
    const { container } = render(
      <div data-peek="">
        <div className="tb" id="over"><span className="pk-hide" /><div className="tb-sum" /></div>
        <div className="peek-layout" data-peek="">
          <div className="peek-side">
            <div className="tb" id="slot"><span className="pk-hide" /><div className="tb-sum" /></div>
            <div className="peek-list"><span className="pk-hide" id="in-list" /></div>
          </div>
          <aside className="panel peek">
            <div className="tb" id="in-peek"><span className="pk-hide" /><div className="tb-sum" /></div>
          </aside>
        </div>
      </div>,
    );
    const folded = (sel: string) => [...container.querySelectorAll(sel)].map((el) => el.id || el.parentElement!.id);
    expect(folded(FOLD)).toEqual(['over', 'slot', 'in-list']);
    expect(folded(LINE)).toEqual(['over', 'slot']);
    // Without the mark nothing folds.
    container.querySelectorAll('[data-peek]').forEach((el) => el.removeAttribute('data-peek'));
    expect(folded(FOLD)).toEqual([]);
    expect(folded(LINE)).toEqual([]);
  });

  it('does not reach into a sheet, a drawer or a floating peek drawn inside the marked layout', async () => {
    const sheet = await look();
    // The peek's own panel was the only one left alone: a form opened from a row while its peek was open lost
    // its range chip and showed the list's summary line.
    expect(sheet).not.toContain('.panel.peek *');
    const { container } = render(
      <div className="peek-layout" data-peek="">
        <div className="peek-side">
          <div className="tb" id="slot"><span className="pk-hide" /><div className="tb-sum" /></div>
          <div className="peek-list">
            <div className="panel-modal"><div className="panel modal sht" role="dialog"><div className="tb" id="in-sheet"><span className="pk-hide" /><div className="tb-sum" /></div></div></div>
            <aside className="panel peek"><div className="tb" id="in-floating"><span className="pk-hide" /><div className="tb-sum" /></div></aside>
            <aside className="panel"><div className="tb" id="in-side"><span className="pk-hide" /><div className="tb-sum" /></div></aside>
          </div>
        </div>
        <aside className="panel peek">
          <div className="panel-modal"><div className="panel modal" role="dialog"><div className="tb" id="in-drawer"><span className="pk-hide" /><div className="tb-sum" /></div></div></div>
        </aside>
      </div>,
    );
    const folded = (sel: string) => [...container.querySelectorAll(sel)].map((el) => el.id || el.parentElement!.id);
    expect(folded(FOLD)).toEqual(['slot']);
    expect(folded(LINE)).toEqual(['slot']);
    // The peek's own sheet holds the same fold, written for its layout.
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const peek = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/peek.css`, 'utf8');
    expect(peek).toContain(`.peek-layout[data-peek] .pk-hide:not(.panel *,${KEPT}){display:none !important}`);
    expect(folded(`.peek-layout[data-peek] .pk-hide:not(.panel *,${KEPT})`)).toEqual(['slot']);
  });

  it('gives the focus to the row that was open when the summary line closes the peek, not to the page', async () => {
    const user = userEvent.setup();
    // Beside is a list beside its peek: the line closes the peek, and hides itself with it.
    function Beside({ row }: { row: 'opens' | 'links' | 'none' }) {
      const [open, setOpen] = useState(true);
      return (
        <div data-peek={open ? '' : undefined}>
          <Toolbar label="Traces" summary="All traces · Last 24 hours" onSummary={() => setOpen(false)}>
            <div className="srch"><input aria-label="Search traces" /></div>
          </Toolbar>
          <table>
            <tbody>
              <tr><th>support.reply</th></tr>
              {row === 'opens' && <tr tabIndex={0} aria-current={open ? 'true' : undefined} aria-label="open row"><th>docs.answer</th></tr>}
              {row === 'links' && <tr aria-current={open ? 'true' : undefined}><th><a href="#/traces/t1">docs.answer</a></th></tr>}
            </tbody>
          </table>
          {open && <aside className="panel peek"><ul><li aria-current="true" tabIndex={0}>a picked step</li></ul></aside>}
        </div>
      );
    }
    const { unmount } = render(<Beside row="opens" />);
    screen.getByRole('button', { name: 'All traces · Last 24 hours' }).focus();
    await user.keyboard('{Enter}');
    expect(screen.queryByText('a picked step')).toBeNull();
    // The row of the list, not the step the peek itself marked.
    expect(document.activeElement).toBe(screen.getByRole('row', { name: 'open row' }));
    unmount();
    // A row that takes no focus itself gives it to its link.
    const b = render(<Beside row="links" />);
    await user.click(screen.getByRole('button', { name: 'All traces · Last 24 hours' }));
    expect(document.activeElement).toBe(screen.getByRole('link', { name: 'docs.answer' }));
    b.unmount();
    // With no open row in sight, the search is what stays of the toolbar.
    render(<Beside row="none" />);
    await user.click(screen.getByRole('button', { name: 'All traces · Last 24 hours' }));
    expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Search traces' }));
  });
});
