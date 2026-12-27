// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Toolbar } from './Toolbar';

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
    expect(within(tb).getByRole('button', { name: 'Scope' }).parentElement).toBe(tb);
    const end = within(tb).getByRole('button', { name: 'Columns' }).parentElement!;
    expect(end.className).toBe('tb-r pk-hide');
    expect(tb.lastElementChild).toBe(end);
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
    render(
      <Toolbar label="Traces" summary="All traces · Last 24 hours" onSummary={onSummary} end={<button type="button">Columns</button>}>
        <button type="button">Scope</button>
      </Toolbar>,
    );
    const tb = screen.getByRole('toolbar', { name: 'Traces' });
    const line = within(tb).getByRole('button', { name: 'All traces · Last 24 hours' });
    expect([line.className, line.title]).toEqual(['tb-sum', 'Close the peek and show the full toolbar']);
    // After the end box: under the search when the row wraps.
    expect(tb.lastElementChild).toBe(line);
    await user.click(line);
    expect(onSummary).toHaveBeenCalledTimes(1);
  });

  it('draws the summary as plain text without a way back, and none for a summary that is nothing', () => {
    const { rerender } = render(<Toolbar label="Calls" summary="All calls · Last hour"><span>x</span></Toolbar>);
    const line = screen.getByText('All calls · Last hour');
    expect([line.tagName, line.className]).toEqual(['DIV', 'tb-sum']);
    for (const summary of ['', false, null, undefined]) {
      rerender(<Toolbar label="Calls" summary={summary} onSummary={() => undefined}><span>x</span></Toolbar>);
      expect(screen.getByRole('toolbar', { name: 'Calls' }).querySelector('.tb-sum'), JSON.stringify(summary)).toBeNull();
    }
  });

  it('shows the summary only under an ancestor marked data-peek, where every part with pk-hide is gone', async () => {
    const sheet = await look();
    // Any ancestor, not only the peek's own layout: a screen draws its toolbar over the list and the peek.
    expect(sheet).toContain('[data-peek] .pk-hide{display:none !important}');
    expect(sheet).toContain('.tb-sum{display:none}');
    expect(sheet).toMatch(/\[data-peek\] \.tb-sum\{display:block;[^}]*color:var\(--muted\)/);
    // The rule that shows it comes after the one that hides it.
    expect(sheet.indexOf('[data-peek] .tb-sum{')).toBeGreaterThan(sheet.indexOf('.tb-sum{display:none}'));
  });
});
