// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen, within } from '@testing-library/react';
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
    expect(container.querySelectorAll('.lbody-skr')).toHaveLength(4);
    expect(screen.getByText('No traces yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Send a call' })).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeTruthy();
    expect(screen.getByText('Traces did not load')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });

  it('shows the footer with a known total, with what is loaded, and after a page that failed', () => {
    const { container } = draw('ListBody: the footer');
    expect([...container.querySelectorAll('.lbody-foot [role="status"]')].map((s) => s.textContent)).toEqual(['4 of 12 traces in the last 24 hours', '30 loaded', '30 loaded']);
    expect(screen.getByRole('button', { name: 'Load 4 more' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    expect(container.querySelector('.lbody-foot [role="alert"]')!.textContent).toBe('The server answered 503.');
  });

  it('says how a screen keeps the header in view, on a table that has it on inside a list that scrolls', () => {
    const { container } = draw('DataTable: a header that stays, an open row that stays in view');
    expect(container.querySelector('.peek-list > .dtbl-wrap > table.dtbl.sticky')).not.toBeNull();
    expect(container.querySelector('small')!.textContent).toContain('stickyHeader');
  });
});
