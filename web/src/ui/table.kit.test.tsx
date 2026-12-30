// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import { kit } from './table.kit';

const draw = (title: string) => render(<>{kit.find((k) => k.title === title)!.render()}</>);

describe('the kit page\'s table group', () => {
  it('draws every entry', () => {
    for (const entry of kit) {
      const { container, unmount } = render(<>{entry.render()}</>);
      expect(container.querySelector('.kit-it'), entry.title).not.toBeNull();
      unmount();
    }
  });

  it('starts every specimen\'s rows with what the list has: the checkbox, the status right after it, then the name, and no empty cell', () => {
    // A list keeps no room for a column it does not have (listbody.css), so what leads a row is in the cells
    // themselves: a table with a checkbox starts with it, the status column is the next cell in every table that
    // has both, and the name follows whichever is last. No specimen leads with a cell that draws nothing.
    const kinds = new Set<string>();
    for (const entry of kit) {
      const { container, unmount } = render(<>{entry.render()}</>);
      for (const table of container.querySelectorAll<HTMLTableElement>('table.dtbl')) {
        const where = `${entry.title}: ${table.getAttribute('aria-label')}`;
        const boxed = table.classList.contains('can-sel');
        const lines = [...table.querySelectorAll(':scope > thead > tr.dtbl-hd, :scope > tbody > tr.dtbl-row')];
        for (const tr of lines) {
          const lead = [...tr.children].slice(0, 3).map((c) => (c.classList.contains('dtbl-ck') ? 'box' : c.classList.contains('dtbl-ic') ? 'status' : 'cell'));
          const until = lead.indexOf('cell') < 0 ? lead.length : lead.indexOf('cell');
          const has = lead.slice(0, until).join(' ');
          // The box, when the table has one, is first; the status never stands anywhere but first or right after it.
          expect(['', 'box', 'status', 'box status'], where).toContain(has);
          expect(has.startsWith('box'), where).toBe(boxed);
          expect(tr.querySelectorAll(':scope > .dtbl-ic').length, where).toBe(has.endsWith('status') ? 1 : 0);
          kinds.add(has);
          // In a row the cell after them is the name, and a status cell is never empty: no gutter of nothing.
          if (!tr.classList.contains('dtbl-row')) continue;
          expect(tr.children[until].classList.contains('dtbl-title'), where).toBe(true);
          if (has.endsWith('status')) expect(tr.children[until - 1].childElementCount, where).toBeGreaterThan(0);
        }
      }
      unmount();
    }
    // The specimens show all four: neither, a box alone, a status alone, and both.
    expect([...kinds].sort()).toEqual(['', 'box', 'box status', 'status']);
  });

  it('follows the rules the product\'s lists follow: the status leads, one call\'s measures are chips, the model is an outlined tag that links to it', () => {
    draw('DataTable');
    const table = screen.getAllByRole('table', { name: 'Traces' })[0];
    const row = within(table).getAllByRole('row')[1];
    const [status, name, started, took, tokens, cost, steps, model] = [...row.children] as HTMLElement[];
    expect(within(status).getByRole('img').classList.contains('si')).toBe(true);
    expect(name.tagName).toBe('TH');
    expect(started.classList.contains('dtbl-aside')).toBe(true);
    for (const cell of [took, tokens, cost]) expect(cell.querySelector('.dtbl-v > .chip'), cell.textContent ?? '').not.toBeNull();
    // a count is a plain number at the right, not a chip
    expect(steps.classList.contains('r')).toBe(true);
    expect(steps.querySelector('.chip')).toBeNull();
    const tag = within(model).getByRole('link');
    expect(tag.className).toBe('chip dtbl-tag');
    expect(tag.getAttribute('href')).toBe('#/models/large-1');
  });

  it('names a plain number on a phone and leaves a chip to say what it is', () => {
    draw('DataTable');
    const named = (table: HTMLElement) => [...within(table).getAllByRole('row')[1].children].filter((c) => c.classList.contains('dtbl-named')).map((c) => c.querySelector('.dtbl-lbl')!.textContent);
    expect(named(screen.getAllByRole('table', { name: 'Traces' })[0])).toEqual(['Steps']);
    // The model's tag and the median's chip say what they are; spend is the end cell.
    expect(named(screen.getByRole('table', { name: 'Operations' }))).toEqual(['Calls, 24 h', 'Errors']);
  });

  it('keeps every column of the long-value specimen on a phone but the one that says it hides', () => {
    draw('DataTable: group rows, row height, a long value');
    const table = screen.getAllByRole('table', { name: 'Traces' }).find((t) => within(t).queryByRole('columnheader', { name: 'Trace' }))!;
    const heads = [...table.querySelectorAll('thead th')];
    expect(heads).toHaveLength(8);
    expect(heads.filter((h) => h.classList.contains('hide-phone')).map((h) => h.textContent)).toEqual(['Model']);
    const row = within(table).getAllByRole('row')[1];
    expect([...row.children].filter((c) => c.classList.contains('hide-phone'))).toHaveLength(1);
  });

  it('shows a name that is not text held to its column\'s maxWidth with its chip, a row title, and a cell with no value', () => {
    draw('DataTable: group rows, row height, a long value');
    const table = screen.getByRole('table', { name: 'Chunks' });
    const [long, short] = within(table).getAllByRole('row').slice(1);
    const name = within(long).getByRole('rowheader');
    expect(name.style.getPropertyValue('--cut')).toBe('460px');
    expect(within(name).getByRole('link').getAttribute('title')).toMatch(/^invoke_agent support-bot.*\(tr_5e2f7b90\)$/);
    expect(within(name).getByText('Catching up').className).toBe('chip run sm');
    // The short row has no chunk and no model: dashes here, and marked to be left out of a phone row.
    expect([...short.querySelectorAll('td.dtbl-nil')].map((c) => c.querySelector('.dtbl-lbl')!.textContent)).toEqual(['Chunk', 'Model']);
    expect(long.querySelector('td.dtbl-nil')).toBeNull();
    expect(long.querySelector('.dtbl-v.dtbl-held')!.closest('td')!.style.getPropertyValue('--cut')).toBe('120px');
  });

  it('draws a total over a period as a plain number at the right, red only when it is the row\'s problem', () => {
    draw('DataTable');
    const table = screen.getByRole('table', { name: 'Operations' });
    const cells = (name: string) => [...within(table).getByRole('rowheader', { name }).parentElement!.children] as HTMLElement[];
    const [, , , median, calls, errors, spend] = cells('agents.review');
    expect(median.querySelector('.chip')).not.toBeNull();
    for (const cell of [calls, errors, spend]) {
      expect(cell.classList.contains('r')).toBe(true);
      expect(cell.querySelector('.chip')).toBeNull();
    }
    expect(errors.querySelector('.dtbl-bad')!.textContent).toBe('8.3%');
    expect(cells('support.reply')[5].querySelector('.dtbl-bad')).toBeNull();
  });

  it('shows the list body loading, empty, filtered to nothing and failed', () => {
    const { container } = draw('ListBody: loading, empty, filtered to nothing, an error');
    expect(screen.getByRole('status', { name: 'Loading traces' })).toBeTruthy();
    expect(screen.getByRole('status', { name: 'Loading traces' }).querySelectorAll('.lbody-skr')).toHaveLength(4);
    // A skeleton stands where its list's rows will: a status and no checkbox, a checkbox and no status, neither.
    const lead = (name: string) => screen.getByRole('status', { name }).getAttribute('data-lead');
    expect(['Loading traces', 'Loading runs', 'Loading suites', 'Loading variables'].map(lead)).toEqual([null, 'icon', 'box', 'none']);
    expect(container.querySelectorAll('.lbody-b.dot')).toHaveLength(4 + 3);
    expect(screen.getByText('No traces yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Send a call' })).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    // and once more in a list's own words
    expect(screen.getByText('No runs in this suite')).toBeTruthy();
    expect(screen.getByText('Pick another suite, or clear the filters.')).toBeTruthy();
    expect(screen.getAllByRole('button', { name: 'Clear filters' })).toHaveLength(2);
    // Three failures: the server's own sentence, a request that got no answer, the page's own bug. None shows
    // the browser's or the program's words.
    expect(screen.getAllByText('Traces did not load')).toHaveLength(3);
    expect([...container.querySelectorAll('.lbody-err .empty-b')].map((b) => b.textContent)).toEqual([
      'The server answered 503. Nothing was changed.', 'Could not load traces. Check your connection and try again.', 'Could not load traces.',
    ]);
    for (const body of container.querySelectorAll('.lbody')) expect(body.textContent).not.toMatch(/Failed to fetch|Cannot read properties/);
    expect(screen.getAllByRole('button', { name: 'Try again' })).toHaveLength(3);
  });

  it('shows the footer with a known total, with what is loaded, with every row and the page\'s own part, and after a page that failed', () => {
    const { container } = draw('ListBody: the footer');
    expect([...container.querySelectorAll('.lbody-foot [role="status"]')].map((s) => s.textContent)).toEqual([
      '4 of 12 traces in the last 24 hours', '30 loaded', '4 traces',
      // A list in a card, whose toolbar, cells and footer start at one 16px, and a footer with the list's key hint.
      '4 traces', '4 traces', '30 loaded',
    ]);
    expect(container.querySelector('.lbody-more')!.textContent).toBe('1 failed, 1 recovered');
    expect(screen.getByRole('button', { name: 'Load 4 more' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    expect(container.querySelector('.lbody-foot [role="alert"]')!.textContent).toBe('The server answered 503.');
  });

  it('shows a name with a pill after it, a dimmed row, a brief table, a group row with a count and a docked bulk bar', () => {
    const named = draw('DataTable: a name with a pill after it, a dimmed row, highest first on the first press');
    const blocked = within(screen.getByRole('row', { name: /ci-deploy/ })).getByRole('rowheader');
    expect(within(blocked).getByRole('link').textContent).toBe('ci-deploy-for-the-monorepo-of-every-service');
    expect(blocked.querySelector('.dtbl-after')!.textContent).toBe('quota blocked');
    expect(named.container.querySelectorAll('tr.dtbl-dim')).toHaveLength(1);
    // Spend's help is a mark of its own after the sort button.
    const spend = screen.getByRole('columnheader', { name: /Spend/ });
    expect(within(spend).getByRole('button', { name: 'Spend' }).nextElementSibling!.className).toBe('term-w flag flag-c dtbl-help');
    cleanup();
    const brief = draw('DataTable: brief, a short table in a card');
    expect(brief.container.querySelector('.card table.dtbl.brief')).not.toBeNull();
    // Under it, the brief table that keeps a phone row's second line.
    expect([...brief.container.querySelectorAll('.card table.dtbl')].map((t) => t.className)).toEqual(['dtbl brief click has-sort', 'dtbl brief two has-sort', 'dtbl brief nohd']);
    // Each card has a row of the page to itself: two side by side were 482px each at 1280, narrower than the
    // table's five columns, and the table ran out of its card.
    expect([...brief.container.querySelectorAll('.kit-row')].map((r) => r.querySelectorAll('.card').length)).toEqual([1, 1, 1]);
    expect(screen.getByRole('table', { name: 'Agents, two lines on a phone' }).querySelectorAll('tbody tr')).toHaveLength(4);
    cleanup();
    const grouped = draw('DataTable: group rows with a count and an action');
    expect([...grouped.container.querySelectorAll('.dtbl-band-in')].map((b) => b.textContent)).toEqual(['large-12 operations', 'small-11 operation']);
    expect(screen.getByRole('button', { name: 'Actions for large-1' })).toBeTruthy();
    cleanup();
    draw('BulkBar with a delete: last, past a divider, and drawn as the actions beside it');
    const plain = screen.getByRole('group', { name: 'Selected budgets' });
    expect([...plain.querySelectorAll('button')].slice(0, -1).map((b) => [b.textContent, b.className])).toEqual([
      ['Change limit', 'btn out sm'], ['Turn off', 'btn out sm'], ['Delete', 'btn out sm'],
    ]);
    cleanup();
    const docked = draw('BulkBar docked at the foot of its list');
    const bar = screen.getByRole('group', { name: 'Selected traces' });
    expect(bar.className).toBe('bulk-bar foot');
    // the bar comes after the list, not inside it
    expect(bar.previousElementSibling!.className).toBe('lbody');
    // an action that is off says why in the bar, in words
    expect(bar.querySelector('.bulk-why')!.textContent).toBe('Pick only traces older than a day to delete them.');
    void docked;
  });

  it('says how a screen keeps the header in view, on a table that has it on inside a list that scrolls', () => {
    const { container } = draw('DataTable: a header that stays, an open row that stays in view');
    expect(container.querySelector('.peek-list > .dtbl-wrap > table.dtbl.sticky')).not.toBeNull();
    expect(container.querySelector('small')!.textContent).toContain('stickyHeader');
  });
});
