// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { StrictMode, useState } from 'react';
import { fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { CommandPalette, type PaletteGroup, type PaletteItem, paletteMatches } from './CommandPalette';
import { Panel } from './kit';

const GROUPS: PaletteGroup[] = [
  { key: 'recent', label: 'Recently viewed', items: [{ key: 'r1', label: 'support.reply', href: '#/operations/support.reply', hint: 'Operation', icon: 'ops', mono: true }] },
  { key: 'pages', label: 'Pages', items: [
    { key: 'models', label: 'Models', href: '#/models', icon: 'model' },
    { key: 'vendors', label: 'Vendors', href: '#/vendors', icon: 'vendor' },
  ] },
  { key: 'operations', label: 'Operations', items: [
    { key: 'o1', label: 'support.classify', href: '#/operations/support.classify', hint: 'small-1', mono: true },
    { key: 'o2', label: 'support.draft', href: '#/operations/support.draft', hint: 'small-1', mono: true },
  ] },
];

function Harness({ groups = GROUPS, onPick = () => undefined, start = false, empty }: {
  groups?: PaletteGroup[];
  onPick?(item: PaletteItem): void;
  start?: boolean;
  empty?: string;
}) {
  const [open, setOpen] = useState(start);
  return (
    <>
      <button type="button" onClick={() => setOpen(true)}>Open search</button>
      <CommandPalette open={open} onClose={() => setOpen(false)} groups={groups} onPick={onPick} placeholder="Search pages" empty={empty} />
    </>
  );
}
const palette = () => screen.getByRole('dialog', { name: 'Search' });
const field = () => within(palette()).getByPlaceholderText('Search pages');
const rows = () => within(palette()).queryAllByRole('option');
const lit = () => rows().filter((r) => r.getAttribute('aria-selected') === 'true').map((r) => r.getAttribute('href'));
const groupLabels = () => [...palette().querySelectorAll('.cmdk-g')].map((g) => g.textContent);

describe('CommandPalette', () => {
  it('is not in the page while closed; open, it is a modal dialog with the focus in its field and the first row lit', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByPlaceholderText('Search pages')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Open search' }));
    expect(palette().getAttribute('aria-modal')).toBe('true');
    expect(document.activeElement).toBe(field());
    expect(groupLabels()).toEqual(['Recently viewed', 'Pages', 'Operations']);
    expect(rows().map((r) => r.getAttribute('href'))).toEqual([
      '#/operations/support.reply', '#/models', '#/vendors', '#/operations/support.classify', '#/operations/support.draft',
    ]);
    expect(lit()).toEqual(['#/operations/support.reply']);
    expect(field().getAttribute('aria-activedescendant')).toBe(rows()[0].id);
    // A row: its name, in the code font when asked, and its hint.
    expect(within(rows()[0]).getByText('support.reply').className).toBe('mono');
    expect(within(rows()[0]).getByText('Operation')).toBeTruthy();
    expect(within(rows()[1]).getByText('Models').className).toBe('');
    expect(rows()[0].className).toBe('cmdk-row on');
  });

  it('narrows to the rows whose name or group holds every word typed, and says when none does', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    await user.type(field(), 'SUPP cl');
    expect(rows().map((r) => r.getAttribute('href'))).toEqual(['#/operations/support.classify']);
    expect(groupLabels()).toEqual(['Operations']);
    await user.clear(field());
    await user.type(field(), 'pages');
    expect(rows().map((r) => r.getAttribute('href'))).toEqual(['#/models', '#/vendors']);
    expect(lit()).toEqual(['#/models']);
    await user.clear(field());
    await user.type(field(), 'zzz');
    expect(rows()).toEqual([]);
    expect(within(palette()).getByText('Nothing matches. Try a page, an operation or a model name.')).toBeTruthy();
    expect(field().getAttribute('aria-activedescendant')).toBeNull();
  });

  it('moves the lit row with the arrow keys, around the ends, and Enter picks it and leaves the rest to its caller', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<Harness start onPick={onPick} />);
    await user.keyboard('{ArrowDown}{ArrowDown}');
    expect(lit()).toEqual(['#/vendors']);
    await user.keyboard('{ArrowUp}{ArrowUp}{ArrowUp}');
    expect(lit()).toEqual(['#/operations/support.draft']);
    await user.keyboard('{ArrowDown}');
    expect(lit()).toEqual(['#/operations/support.reply']);
    await user.type(field(), 'vend');
    await user.keyboard('{Enter}');
    expect(onPick).toHaveBeenCalledTimes(1);
    expect(onPick).toHaveBeenCalledWith(GROUPS[1].items[1]);
    // The palette neither closes nor goes anywhere by itself.
    expect(palette()).toBeTruthy();
  });

  it('does nothing on Enter when nothing matches', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<Harness start onPick={onPick} />);
    await user.type(field(), 'zzz{Enter}{ArrowDown}{Enter}');
    expect(onPick).not.toHaveBeenCalled();
  });

  it('picks the row that is clicked, lights the row under the pointer, and leaves a click with Ctrl to the browser', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<Harness start onPick={onPick} />);
    await user.hover(rows()[3]);
    expect(lit()).toEqual(['#/operations/support.classify']);
    await user.click(rows()[2]);
    expect(onPick).toHaveBeenLastCalledWith(GROUPS[1].items[1]);
    const before = location.hash;
    const plain = fireEvent.click(rows()[1]);
    expect(plain).toBe(false); // the palette took the click: the address is its caller's to change
    expect(location.hash).toBe(before);
    expect(onPick).toHaveBeenCalledTimes(2);
    fireEvent.click(rows()[1], { ctrlKey: true });
    expect(onPick).toHaveBeenCalledTimes(2);
  });

  it('closes on Escape, puts the focus back, and leaves a panel under it open', async () => {
    const onPanelClose = vi.fn();
    const user = userEvent.setup();
    render(
      <>
        <Panel title="Edit budget" onClose={onPanelClose}>The panel</Panel>
        <Harness />
      </>,
    );
    const opener = screen.getByRole('button', { name: 'Open search' });
    await user.click(opener);
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { name: 'Search' })).toBeNull();
    expect(onPanelClose).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(opener);
  });

  it('closes on a press on the scrim, not on one inside it, and Tab and a press inside keep the focus in the field', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    await user.tab();
    expect(document.activeElement).toBe(field());
    await user.click(within(palette()).getByText('Pages'));
    expect(document.activeElement).toBe(field());
    await user.click(palette().parentElement!);
    expect(screen.queryByRole('dialog', { name: 'Search' })).toBeNull();
  });

  it('gives the focus back to what opened it after a press on the scrim, as after Escape', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    const opener = screen.getByRole('button', { name: 'Open search' });
    await user.click(opener);
    expect(document.activeElement).toBe(field());
    await user.click(palette().parentElement!);
    expect(screen.queryByRole('dialog', { name: 'Search' })).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it('says a group is still loading, and not that nothing matches while one is', () => {
    render(<Harness start groups={[GROUPS[1], { key: 'operations', label: 'Operations', loading: true, items: [] }]} />);
    expect(groupLabels()).toEqual(['Pages', 'Operations']);
    expect(within(palette()).getByRole('status').textContent).toBe('Loading operations');
    fireEvent.change(field(), { target: { value: 'zzz' } });
    expect(groupLabels()).toEqual(['Operations']);
    expect(within(palette()).queryByText(/^Nothing matches/)).toBeNull();
  });

  it('keeps the lit row by its key, so a group that loads above it does not change what Enter picks', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    const catalog: PaletteItem = { key: 'catalog', label: 'Model catalog', href: '#/catalog' };
    const pages: PaletteGroup = { key: 'pages', label: 'Pages', items: [GROUPS[1].items[0], catalog] };
    const loaded: PaletteGroup = { key: 'operations', label: 'Operations', items: [{ key: 'm1', label: 'moderate.reply', href: '#/operations/moderate.reply', mono: true }] };
    const { rerender } = render(<Harness start onPick={onPick} groups={[{ ...loaded, loading: true, items: [] }, pages]} />);
    await user.type(field(), 'mod');
    await user.keyboard('{ArrowDown}');
    expect(lit()).toEqual(['#/catalog']);
    rerender(<Harness start onPick={onPick} groups={[loaded, pages]} />);
    expect(rows().map((r) => r.getAttribute('href'))).toEqual(['#/operations/moderate.reply', '#/models', '#/catalog']);
    expect(lit()).toEqual(['#/catalog']);
    expect(field().getAttribute('aria-activedescendant')).toBe(rows()[2].id);
    await user.keyboard('{Enter}');
    expect(onPick).toHaveBeenCalledTimes(1);
    expect(onPick).toHaveBeenCalledWith(catalog);
    // The keys go on from the lit row, wherever it is now.
    await user.keyboard('{ArrowUp}');
    expect(lit()).toEqual(['#/models']);
  });

  it('lights the first row while the person has moved to none, also when a group loads above it', () => {
    const { rerender } = render(<Harness start groups={[{ key: 'operations', label: 'Operations', loading: true, items: [] }, GROUPS[1]]} />);
    expect(lit()).toEqual(['#/models']);
    rerender(<Harness start groups={[GROUPS[2], GROUPS[1]]} />);
    expect(lit()).toEqual(['#/operations/support.classify']);
  });

  it('lights one row when two groups hold a row with the same key', async () => {
    const user = userEvent.setup();
    const reply: PaletteItem = { key: 'support.reply', label: 'support.reply', href: '#/operations/support.reply' };
    render(<Harness start groups={[
      { key: 'recent', label: 'Recently viewed', items: [{ ...reply, href: '#/recent' }] },
      { key: 'operations', label: 'Operations', items: [reply] },
    ]} />);
    await user.keyboard('{ArrowDown}');
    expect(lit()).toEqual(['#/operations/support.reply']);
    expect(new Set(rows().map((r) => r.id)).size).toBe(2);
  });

  it('says that nothing matches in a status outside the list, so a screen reader hears it', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    const status = within(palette()).getByRole('status');
    const listbox = within(palette()).getByRole('listbox', { name: 'Results' });
    expect(listbox.contains(status)).toBe(false);
    expect(status.textContent).toBe('');
    await user.type(field(), 'zzz');
    // The same node, there before its words: a live region is read when it changes.
    expect(within(palette()).getByRole('status')).toBe(status);
    expect(status.textContent).toBe('Nothing matches. Try a page, an operation or a model name.');
    expect(status.className).toBe('cmdk-none');
    expect(listbox.children).toHaveLength(0);
    expect(field().getAttribute('aria-expanded')).toBe('false');
    await user.clear(field());
    expect(status.textContent).toBe('');
    expect(field().getAttribute('aria-expanded')).toBe('true');
  });

  it("says its caller's sentence when nothing matches", async () => {
    const user = userEvent.setup();
    render(<Harness start empty="No operation has that name." />);
    await user.type(field(), 'zzz');
    expect(within(palette()).getByRole('status').textContent).toBe('No operation has that name.');
    expect(within(palette()).queryByText(/^Nothing matches/)).toBeNull();
  });

  it('says nothing about matches while nothing is typed, with no groups or with empty ones', async () => {
    const user = userEvent.setup();
    const { rerender } = render(<Harness start groups={[]} />);
    expect(within(palette()).queryByText(/^Nothing matches/)).toBeNull();
    expect(within(palette()).getByRole('status').textContent).toBe('');
    rerender(<Harness start groups={[{ key: 'recent', label: 'Recently viewed', items: [] }]} />);
    expect(within(palette()).queryByText(/^Nothing matches/)).toBeNull();
    await user.type(field(), ' ');
    expect(within(palette()).queryByText(/^Nothing matches/)).toBeNull();
    await user.type(field(), 'a');
    expect(within(palette()).getByText(/^Nothing matches/)).toBeTruthy();
  });

  it("keeps the loading line out of the listbox's groups: the eye has the line, a screen reader the status", () => {
    render(<Harness start groups={[
      { key: 'pages', label: 'Pages', loading: true, items: GROUPS[1].items },
      { key: 'operations', label: 'Operations', loading: true, items: [] },
    ]} />);
    const listbox = within(palette()).getByRole('listbox', { name: 'Results' });
    const lines = [...palette().querySelectorAll('.cmdk-wait')];
    expect(lines.map((l) => l.textContent)).toEqual(['Loading pages', 'Loading operations']);
    for (const line of lines) {
      expect(line.closest('[role="group"]')).toBeNull();
      expect(line.getAttribute('aria-hidden')).toBe('true');
      expect(line.getAttribute('role')).toBeNull();
    }
    // Under its group's rows, as before.
    expect(lines[0].previousElementSibling).toBe(within(listbox).getByRole('group', { name: 'Pages' }));
    // A group is its rows: one with none yet is a label for the eye, not an empty group.
    expect(within(listbox).getAllByRole('group')).toHaveLength(1);
    expect(groupLabels()).toEqual(['Pages', 'Operations']);
    const status = within(palette()).getByRole('status');
    expect(listbox.contains(status)).toBe(false);
    expect(status.textContent).toBe('Loading pages, operations');
    expect(status.className).toBe('cmdk-say');
  });

  it('starts over each time it opens', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    await user.type(field(), 'vend');
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Open search' }));
    expect((field() as HTMLInputElement).value).toBe('');
    expect(rows()).toHaveLength(5);
  });

  it('keeps the focus in its field where React runs each effect twice (StrictMode, as the app does in development)', async () => {
    const user = userEvent.setup();
    render(<StrictMode><Harness /></StrictMode>);
    await user.click(screen.getByRole('button', { name: 'Open search' }));
    expect(document.activeElement).toBe(field());
  });

  it('brings the lit row into sight after a move and after a change of the text', async () => {
    const seen: (string | null)[] = [];
    const proto = Element.prototype as { scrollIntoView?: () => void };
    proto.scrollIntoView = function (this: Element) {
      seen.push(this.getAttribute('href'));
    };
    try {
      const user = userEvent.setup();
      render(<Harness start />);
      await user.keyboard('{ArrowDown}');
      expect(seen.at(-1)).toBe('#/models');
      seen.length = 0;
      // The first row stays the lit one from "s" to "su": the list is still brought to it.
      await user.type(field(), 'su');
      expect(seen).toEqual(['#/operations/support.reply', '#/operations/support.reply']);
    } finally {
      delete proto.scrollIntoView;
    }
  });

  it('keeps the rows that load while it is open under the lit one, and says the keys', () => {
    const { rerender } = render(<Harness start groups={[GROUPS[1], { key: 'operations', label: 'Operations', loading: true, items: [] }]} />);
    fireEvent.keyDown(field(), { key: 'ArrowDown' });
    expect(lit()).toEqual(['#/vendors']);
    rerender(<Harness start groups={[GROUPS[1], GROUPS[2]]} />);
    expect(lit()).toEqual(['#/vendors']);
    expect(rows()).toHaveLength(4);
    expect(palette().querySelector('.cmdk-f')!.textContent).toBe('↑↓ to move↵ to openEsc to close');
  });
});

describe('CommandPalette: the typed text in a row', () => {
  const marks = () => rows().map((r) => [...r.querySelectorAll('mark')].map((m) => m.textContent));

  it('marks each word typed where a row has it, whatever the case, and leaves the row its whole name', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    expect(palette().querySelector('mark')).toBeNull();
    await user.type(field(), 'SUPP');
    expect(marks()).toEqual([['supp'], ['supp'], ['supp']]);
    expect(rows().map((r) => r.querySelector('span')!.textContent)).toEqual(['support.reply', 'support.classify', 'support.draft']);
    // The name keeps its font, and a screen reader hears the row as before.
    expect(rows()[0].querySelector('span')!.className).toBe('mono');
    expect(rows()[0].textContent).toBe('support.replyOperation');
    await user.type(field(), ' cl');
    expect(marks()).toEqual([['supp', 'cl']]);
  });

  it('marks nothing in a row found by its group, and two words that touch are one mark', async () => {
    const user = userEvent.setup();
    render(<Harness start />);
    await user.type(field(), 'pages');
    expect(rows()).toHaveLength(2);
    expect(marks()).toEqual([[], []]);
    await user.clear(field());
    await user.type(field(), 'ort supp');
    expect(marks()[0]).toEqual(['support']);
  });
});

describe('CommandPalette on a phone', () => {
  it("shows the short placeholder, since its caller's sentence is cut at a phone's width", () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(max-width: 767px)', addEventListener: () => undefined, removeEventListener: () => undefined })));
    try {
      render(<Harness start />);
      const input = within(palette()).getByRole('combobox', { name: 'Search' });
      expect(input.getAttribute('placeholder')).toBe('Search');
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("shows its caller's placeholder on a wider window", () => {
    vi.stubGlobal('matchMedia', vi.fn(() => ({ matches: false, addEventListener: () => undefined, removeEventListener: () => undefined })));
    try {
      render(<Harness start />);
      expect(within(palette()).getByRole('combobox', { name: 'Search' }).getAttribute('placeholder')).toBe('Search pages');
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('CommandPalette: where the focus goes when it closes', () => {
  it("goes to the caller's element when what opened it has left the page", async () => {
    const user = userEvent.setup();
    function Gone() {
      const [open, setOpen] = useState(false);
      const [opener, setOpener] = useState(true);
      return (
        <>
          {opener && <button type="button" onClick={() => { setOpen(true); setOpener(false); }}>Open and leave</button>}
          <button type="button" id="stays">Stays</button>
          <CommandPalette open={open} onClose={() => setOpen(false)} groups={GROUPS} onPick={() => undefined} returnTo={() => document.getElementById('stays')} />
        </>
      );
    }
    render(<Gone />);
    await user.click(screen.getByRole('button', { name: 'Open and leave' }));
    expect(document.activeElement).toBe(within(palette()).getByRole('combobox'));
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Stays' }));
  });
});

// A project whose pages hold the letters an operation's name starts with: "de" is in Models, "ac" in Traces.
const NAMED: PaletteGroup[] = [
  { key: 'pages', label: 'Pages', items: [
    { key: 'models', label: 'Models', href: '#/models', icon: 'model' },
    { key: 'traces', label: 'Traces', href: '#/traces', icon: 'trace' },
    { key: 'access', label: 'Access', href: '#/access' },
  ] },
  { key: 'operations', label: 'Operations', items: [
    { key: 'o1', label: 'support.reply', href: '#/operations/support.reply', mono: true },
    { key: 'o2', label: 'demo.hello', href: '#/operations/demo.hello', mono: true },
    { key: 'o3', label: 'account.close', href: '#/operations/account.close', mono: true },
  ] },
];
const keysOf = (groups: PaletteGroup[]) => groups.map((g) => [g.key, g.items.map((i) => i.key)]);

describe('CommandPalette: a name that starts with the typed text', () => {
  it('is lit before a page that only holds the text, so Enter opens it', async () => {
    const onPick = vi.fn();
    const user = userEvent.setup();
    render(<Harness start groups={NAMED} onPick={onPick} />);
    // Nothing typed: the pages come first, as the caller ordered them.
    expect(groupLabels()).toEqual(['Pages', 'Operations']);
    expect(lit()).toEqual(['#/models']);
    await user.type(field(), 'de');
    expect(groupLabels()).toEqual(['Operations', 'Pages']);
    expect(rows().map((r) => r.getAttribute('href'))).toEqual(['#/operations/demo.hello', '#/models']);
    expect(lit()).toEqual(['#/operations/demo.hello']);
    await user.keyboard('{Enter}');
    expect(onPick).toHaveBeenCalledWith(NAMED[1].items[1]);
    // The text gone, the pages are first again.
    await user.clear(field());
    expect(groupLabels()).toEqual(['Pages', 'Operations']);
    expect(lit()).toEqual(['#/models']);
  });
});

describe('paletteMatches', () => {
  it('keeps every group for no text, and drops a group with no row left unless it is loading', () => {
    expect(paletteMatches(GROUPS, '  ')).toEqual(GROUPS);
    expect(paletteMatches(GROUPS, 'draft').map((g) => [g.key, g.items.map((i) => i.key)])).toEqual([['operations', ['o2']]]);
    expect(paletteMatches([{ key: 'models', label: 'Models', loading: true, items: [] }], 'draft').map((g) => g.key)).toEqual(['models']);
  });

  it('puts a row whose name starts with a typed word before one that only holds it, in its group and among the groups', () => {
    expect(keysOf(paletteMatches(NAMED, 'de'))).toEqual([['operations', ['o2']], ['pages', ['models']]]);
    // Both groups have a name that starts with it: they keep their order, and each puts that name first.
    expect(keysOf(paletteMatches(NAMED, 'AC'))).toEqual([['pages', ['access', 'traces']], ['operations', ['o3']]]);
    // A page that starts with the text stays before an operation that holds it.
    expect(keysOf(paletteMatches(NAMED, 'mo'))).toEqual([['pages', ['models']], ['operations', ['o2']]]);
    // Any of the words typed may be the one a name starts with.
    expect(keysOf(paletteMatches(NAMED, 'el demo'))).toEqual([['operations', ['o2']]]);
  });

  it('leaves the order alone when no name starts with the text, and keeps a loading group where it was', () => {
    // Found by the group's name: no row starts with "pages".
    expect(keysOf(paletteMatches(GROUPS, 'pages'))).toEqual([['pages', ['models', 'vendors']]]);
    const loading: PaletteGroup = { key: 'vendor', label: 'Vendors', loading: true, items: [] };
    expect(keysOf(paletteMatches([NAMED[0], loading, NAMED[1]], 'e'))).toEqual([['pages', ['models', 'traces', 'access']], ['vendor', []], ['operations', ['o1', 'o2', 'o3']]]);
    expect(keysOf(paletteMatches([NAMED[0], loading, NAMED[1]], 'de'))).toEqual([['operations', ['o2']], ['pages', ['models']], ['vendor', []]]);
  });
});
