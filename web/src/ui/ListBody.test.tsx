// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { type Column, DataTable } from './DataTable';
import { Button } from './kit';
import { ListBody } from './ListBody';

// sheet reads listbody.css without its comments: jsdom applies no stylesheet.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/listbody.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const ROWS = <ul aria-label="Traces"><li>invoke_agent support-bot</li></ul>;

describe('ListBody', () => {
  it('draws the list, and nothing else when it is told nothing', () => {
    const { container } = render(<ListBody>{ROWS}</ListBody>);
    expect(screen.getByRole('list', { name: 'Traces' })).toBeTruthy();
    expect(container.querySelector('.lbody')!.getAttribute('aria-busy')).toBeNull();
    expect(container.querySelector('.lbody-foot')).toBeNull();
  });

  it('draws skeleton rows while the first page loads: eight, or as many as asked', () => {
    const { container, rerender } = render(<ListBody label="Traces" loading count={0}>{ROWS}</ListBody>);
    expect(container.querySelector('.lbody')!.getAttribute('aria-busy')).toBe('true');
    expect(screen.getByRole('status', { name: 'Loading traces' })).toBeTruthy();
    expect(container.querySelectorAll('.lbody-skr')).toHaveLength(8);
    // the list is not drawn, nor an empty state or a footer
    expect(screen.queryByRole('list')).toBeNull();
    expect(container.querySelector('.empty')).toBeNull();
    expect(container.querySelector('.lbody-foot')).toBeNull();
    rerender(<ListBody loading rows={3} density="compact">{ROWS}</ListBody>);
    expect(container.querySelectorAll('.lbody-skr')).toHaveLength(3);
    expect(screen.getByRole('status', { name: 'Loading' })).toBeTruthy();
    expect(container.querySelector('.lbody-sk.compact')).not.toBeNull();
  });

  it('shapes a skeleton row like a table row: a 36px header band, 44px rows, and two lines on a phone', async () => {
    const css = await sheet();
    expect(css).toContain('.lbody-skh{height:36px;');
    expect(css).toContain('.lbody-skr{display:flex;align-items:center;gap:10px;height:44px;');
    expect(css).toContain('.lbody-sk.compact .lbody-skr{height:36px}');
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toContain('.lbody-skr{display:block;position:relative;height:auto;padding:11px 16px 12px 44px}');
    // As tall as a real row there, 79.5px (68.5px compact): 11 + 21 + 12 + 22.5 + 12 and the line under it.
    expect(phone).toContain('.lbody-sk1{display:flex;align-items:center;height:21px}');
    expect(phone).toContain('.lbody-sk2{display:flex;align-items:center;gap:8px;height:22.5px;margin-top:12px}');
    expect(phone).toContain('.lbody-sk.compact .lbody-skr{height:auto;padding-top:8px;padding-bottom:8px}');
    expect(phone).toContain('.lbody-sk.compact .lbody-sk2{margin-top:8px}');
    // It does not pulse for someone who asked for less motion.
    expect(css).toMatch(/@media \(prefers-reduced-motion:reduce\)\{\s*\.lbody-b\{animation:none\}/);
  });

  it('says what went wrong when the first page fails, with a button that tries again', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const { container, rerender } = render(<ListBody label="Traces" error={new ApiError(503, 'unavailable', 'The server answered 503.')} onRetry={onRetry} count={0}>{ROWS}</ListBody>);
    expect(screen.getByText('Traces did not load').className).toBe('empty-t');
    expect(screen.getByText('The server answered 503.')).toBeTruthy();
    expect(container.querySelector('.empty.lbody-err .empty-i')).not.toBeNull();
    expect(screen.queryByRole('list')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    // A message given as text is said as it is; anything else is not shown to a person.
    rerender(<ListBody error="Full-text search is off for this project.">{ROWS}</ListBody>);
    expect(screen.getByText('This did not load')).toBeTruthy();
    expect(screen.getByText('Full-text search is off for this project.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
    // An error with no words of its own is one plain line.
    rerender(<ListBody error={{ code: 7 }}>{ROWS}</ListBody>);
    expect(screen.getByText('Something went wrong.')).toBeTruthy();
    rerender(<ListBody label="Traces" error={new Error('')}>{ROWS}</ListBody>);
    expect(screen.getByText('Something went wrong.')).toBeTruthy();
  });

  it('says a plain error in its own words, after what could not be loaded', () => {
    const { container, rerender } = render(<ListBody label="Traces" error={new Error('socket hang up')}>{ROWS}</ListBody>);
    expect(screen.getByText('Traces did not load')).toBeTruthy();
    expect(screen.getByText('Could not load traces: socket hang up.')).toBeTruthy();
    expect(screen.queryByText('Something went wrong.')).toBeNull();
    // Its own full stop is kept, not doubled; a list with no label is "the list".
    rerender(<ListBody label="API keys" error={new TypeError('Failed to fetch.')}>{ROWS}</ListBody>);
    expect(screen.getByText('Could not load API keys: Failed to fetch.')).toBeTruthy();
    rerender(<ListBody error={new Error('socket hang up')}>{ROWS}</ListBody>);
    expect(screen.getByText('Could not load the list: socket hang up.')).toBeTruthy();
    // The same words in the footer when a later page failed.
    rerender(<ListBody label="Traces" count={30} error={new Error('socket hang up')}>{ROWS}</ListBody>);
    expect(container.querySelector('.lbody-foot [role="alert"]')!.textContent).toBe('Could not load traces: socket hang up.');
  });

  it('draws the empty state when no row is loaded: an icon, a title, one sentence and one action', () => {
    const { container } = render(
      <ListBody label="Traces" count={0} empty={{ icon: 'pulse', title: 'No traces yet', body: 'Send a call through the gateway and its trace shows here.', action: <Button variant="primary">Send a call</Button> }}>
        {ROWS}
      </ListBody>,
    );
    expect(screen.getByText('No traces yet').className).toBe('empty-t');
    expect(screen.getByText('Send a call through the gateway and its trace shows here.')).toBeTruthy();
    expect(container.querySelector('.empty .empty-i svg')).not.toBeNull();
    expect(screen.getAllByRole('button').map((b) => b.textContent)).toEqual(['Send a call']);
    expect(screen.queryByRole('list')).toBeNull();
    expect(container.querySelector('.lbody-foot')).toBeNull();
  });

  it('says nothing matches when the list is filtered to nothing, with a button that clears the filters', async () => {
    const user = userEvent.setup();
    const onClear = vi.fn();
    const { rerender } = render(<ListBody label="Traces" count={0} filtered onClear={onClear} empty={{ title: 'No traces yet' }}>{ROWS}</ListBody>);
    expect(screen.getByText('No traces match').className).toBe('empty-t');
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(screen.queryByText('No traces yet')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(onClear).toHaveBeenCalledTimes(1);
    // A label that does not start with a plain word keeps its capitals; with none the title names nothing.
    rerender(<ListBody label="API keys" count={0} filtered>{ROWS}</ListBody>);
    expect(screen.getByText('No API keys match')).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
    rerender(<ListBody count={0} filtered>{ROWS}</ListBody>);
    expect(screen.getByText('No matches')).toBeTruthy();
  });

  it('leaves an empty list to the list itself when it was given no empty state', () => {
    render(<ListBody count={0}>{ROWS}</ListBody>);
    expect(screen.getByRole('list', { name: 'Traces' })).toBeTruthy();
  });

  it('counts the rows in a footer: "30 loaded" while more can be loaded, or "14 of 32 traces" when the total is known', () => {
    const { container, rerender } = render(<ListBody label="Traces" count={30} onMore={() => undefined}>{ROWS}</ListBody>);
    const said = () => container.querySelector('.lbody-foot [role="status"]')!.textContent;
    expect(said()).toBe('30 loaded');
    expect(screen.getByRole('list')).toBeTruthy();
    rerender(<ListBody label="Traces" count={30}>{ROWS}</ListBody>);
    expect(said()).toBe('30 traces');
    rerender(<ListBody label="Traces" count={14} total={32}>{ROWS}</ListBody>);
    expect(said()).toBe('14 of 32 traces');
    // every row is here: the total alone, one of them in the singular
    rerender(<ListBody label="Traces" count={32} total={32}>{ROWS}</ListBody>);
    expect(said()).toBe('32 traces');
    rerender(<ListBody noun={['trace', 'traces in the last 24 hours']} count={1} total={1}>{ROWS}</ListBody>);
    expect(said()).toBe('1 trace');
    rerender(<ListBody noun={['trace', 'traces in the last 24 hours']} count={1250} total={3200}>{ROWS}</ListBody>);
    expect(said()).toBe('1,250 of 3,200 traces in the last 24 hours');
    // no name for the rows: the numbers alone
    rerender(<ListBody count={14} total={32}>{ROWS}</ListBody>);
    expect(said()).toBe('14 of 32');
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('says one row in the singular from the label alone, and the rows there are when they pass the total', () => {
    const { container, rerender } = render(<ListBody label="Traces" count={1} total={1}>{ROWS}</ListBody>);
    const said = () => container.querySelector('.lbody-foot [role="status"]')!.textContent;
    expect(said()).toBe('1 trace');
    rerender(<ListBody label="Traces" count={1} total={12}>{ROWS}</ListBody>);
    expect(said()).toBe('1 of 12 traces');
    for (const [label, one] of [['API keys', '1 API key'], ['Batches', '1 batch'], ['Queries', '1 query'], ['Aliases', '1 alias'], ['Batch jobs', '1 batch job'], ['Suites', '1 suite']]) {
      rerender(<ListBody label={label} count={1} total={1}>{ROWS}</ListBody>);
      expect(said(), label).toBe(one);
    }
    // A word it cannot tell stays as given; noun says it.
    rerender(<ListBody label="Status" count={1} total={1}>{ROWS}</ListBody>);
    expect(said()).toBe('1 status');
    rerender(<ListBody label="People" noun={['person', 'people']} count={1} total={1}>{ROWS}</ListBody>);
    expect(said()).toBe('1 person');
    // one string for both is the caller's word
    rerender(<ListBody label="Traces" noun="traces" count={1} total={1}>{ROWS}</ListBody>);
    expect(said()).toBe('1 traces');
    // The total was counted before the last rows came: the rows on screen are what there is.
    rerender(<ListBody label="Traces" count={5} total={3}>{ROWS}</ListBody>);
    expect(said()).toBe('5 traces');
    rerender(<ListBody label="Traces" count={1} total={0}>{ROWS}</ListBody>);
    expect(said()).toBe('1 trace');
  });

  it('keeps the count on one line in a narrow footer: the reason beside it is what wraps', async () => {
    const css = await sheet();
    expect(css).toContain('.lbody-foot > [role="status"]{flex:none;white-space:nowrap}');
    expect(css).toContain('.lbody-bad{flex:0 1 auto;min-width:0;overflow-wrap:anywhere;color:var(--text-2)}');
    expect(css).toContain('.lbody-foot > .btn{flex:none;margin-left:auto}');
  });

  it('loads more from the footer, and holds the button without losing the focus while a page is on its way', async () => {
    const user = userEvent.setup();
    const onMore = vi.fn();
    const { rerender } = render(<ListBody count={14} total={32} onMore={onMore} moreLabel="Load 18 more">{ROWS}</ListBody>);
    const more = screen.getByRole('button', { name: 'Load 18 more' });
    more.focus();
    await user.keyboard('{Enter}');
    expect(onMore).toHaveBeenCalledTimes(1);
    rerender(<ListBody count={14} total={32} onMore={onMore} moreLabel="Load 18 more" busy>{ROWS}</ListBody>);
    const held = screen.getByRole('button', { name: 'Loading' });
    expect(held).toBe(more);
    expect(held.getAttribute('aria-disabled')).toBe('true');
    expect(held.hasAttribute('disabled')).toBe(false);
    expect(document.activeElement).toBe(held);
    await user.keyboard('{Enter}');
    await user.click(held);
    expect(onMore).toHaveBeenCalledTimes(1);
    // the rows stay while the next page loads
    expect(screen.getByRole('list')).toBeTruthy();
    rerender(<ListBody count={30} onMore={onMore}>{ROWS}</ListBody>);
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
  });

  it('keeps the rows when a later page fails, and says so in the footer with a way to try again', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const onMore = vi.fn();
    const { container } = render(<ListBody label="Traces" count={30} error={new ApiError(503, 'unavailable', 'The server answered 503.')} onRetry={onRetry} onMore={onMore}>{ROWS}</ListBody>);
    expect(screen.getByRole('list')).toBeTruthy();
    expect(container.querySelector('.lbody-foot [role="alert"]')!.textContent).toBe('The server answered 503.');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(onMore).not.toHaveBeenCalled();
  });

  it('is the box its list scrolls in: the footer stays at its foot on a wide screen and ends the list on a phone', async () => {
    const css = await sheet();
    expect(css).toContain('.lbody{display:flex;flex-direction:column;flex:1 1 auto;min-width:0;min-height:0;overflow:auto}');
    const wide = css.slice(css.indexOf('@media (min-width:768px){'), css.indexOf('@media (max-width:767px)'));
    expect(wide).toContain('.lbody-foot{position:sticky;bottom:0;left:0}');
    // A row brought into view (DataTable's open row) stops above the footer.
    expect(wide).toContain('.lbody:has(> .lbody-foot){scroll-padding-bottom:48px}');
    // The footer's top line is drawn over the last row's own line: one line where they meet.
    expect(css).toMatch(/\.lbody-foot\{[^}]*min-height:48px;[^}]*box-shadow:0 -1px 0 var\(--line\)/);
    expect(wide).toContain('.lbody > .dtbl-wrap > .dtbl > tbody > tr:last-child > *{border-bottom:1px solid var(--line)}');
    expect(css.slice(css.indexOf('@media (max-width:767px)'))).not.toContain('sticky');
  });

  it('without a total says the count with its noun, and "loaded" only while more can be loaded', () => {
    const { container, rerender } = render(<ListBody label="Runs" count={9}>{ROWS}</ListBody>);
    const said = () => container.querySelector('.lbody-foot [role="status"]')!.textContent;
    expect(said()).toBe('9 runs');
    rerender(<ListBody label="Runs" count={1}>{ROWS}</ListBody>);
    expect(said()).toBe('1 run');
    rerender(<ListBody noun={['eval run', 'eval runs']} count={1204}>{ROWS}</ListBody>);
    expect(said()).toBe('1,204 eval runs');
    // more pages to come: the rows here are not all of them
    rerender(<ListBody label="Runs" count={9} onMore={() => undefined}>{ROWS}</ListBody>);
    expect(said()).toBe('9 loaded');
    // a later page failed: more could still be loaded
    rerender(<ListBody label="Runs" count={9} error="The server answered 503." onRetry={() => undefined}>{ROWS}</ListBody>);
    expect(said()).toBe('9 loaded');
    // no name for the rows at all: the number alone would say nothing
    rerender(<ListBody count={9}>{ROWS}</ListBody>);
    expect(said()).toBe('9 loaded');
  });

  it('draws a footer of the page after the count: totals, a count per state', async () => {
    const { container, rerender } = render(<ListBody label="Alerts" count={6} total={6} footer="2 firing, 1 paused">{ROWS}</ListBody>);
    const foot = container.querySelector('.lbody-foot')!;
    expect([...foot.children].map((c) => `${c.className || c.getAttribute('role')}: ${c.textContent}`)).toEqual(['status: 6 alerts', 'lbody-more: 2 firing, 1 paused']);
    // it stays before Load more, and a footer of nothing draws no box
    rerender(<ListBody label="Alerts" count={6} footer={<b>$12.40 in all</b>} onMore={() => undefined}>{ROWS}</ListBody>);
    expect([...foot.children].map((c) => c.textContent)).toEqual(['6 loaded', '$12.40 in all', 'Load more']);
    rerender(<ListBody label="Alerts" count={6} footer={false}>{ROWS}</ListBody>);
    expect(foot.querySelector('.lbody-more')).toBeNull();
    const css = await sheet();
    expect(css).toContain('.lbody-more{flex:0 1 auto;min-width:0;overflow-wrap:anywhere}');
  });

  it('words the no-match state and the error per list, and keeps today\'s words by default', () => {
    const { rerender } = render(<ListBody label="Runs" count={0} filtered filteredTitle="No runs in this suite" filteredHint="Pick another suite, or clear the filters." onClear={() => undefined} />);
    expect(screen.getByText('No runs in this suite')).toBeTruthy();
    expect(screen.getByText('Pick another suite, or clear the filters.')).toBeTruthy();
    expect(screen.queryByText('Nothing matches these filters.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Clear filters' })).toBeTruthy();
    rerender(<ListBody label="Runs" count={0} filtered />);
    expect(screen.getByText('No runs match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    rerender(<ListBody label="Runs" error="The server answered 503." errorTitle="The eval runs are not reachable" />);
    expect(within(screen.getByRole('alert')).getByText('The eval runs are not reachable')).toBeTruthy();
    expect(screen.queryByText('Runs did not load')).toBeNull();
    rerender(<ListBody label="Runs" error="The server answered 503." />);
    expect(screen.getByText('Runs did not load')).toBeTruthy();
  });

  describe('after Load more', () => {
    interface Run { id: string; name: string }
    const RUNS: Run[] = ['a', 'b', 'c', 'd', 'e'].map((x) => ({ id: x, name: `run-${x}` }));
    const COLS: Column<Run>[] = [{ key: 'name', header: 'Run', cell: (r) => r.name }];
    const List = (p: { n: number; more?: boolean; busy?: boolean; open?: boolean; href?: boolean; error?: string }) => (
      <ListBody label="Runs" count={p.n} busy={p.busy} error={p.error} onMore={p.more ? () => undefined : undefined}>
        <DataTable rows={RUNS.slice(0, p.n)} columns={COLS} rowKey={(r) => r.id} label="Runs"
          onRowClick={p.open ? () => undefined : undefined} rowHref={p.href ? (r) => `#/runs/${r.id}` : undefined} />
      </ListBody>
    );
    const rows = () => [...document.querySelectorAll<HTMLElement>('tr.dtbl-row')];

    it('puts the focus on the first new row, also when that was the last page and the button is gone', async () => {
      const user = userEvent.setup();
      const { rerender } = render(<List n={2} more open />);
      screen.getByRole('button', { name: 'Load more' }).focus();
      await user.keyboard('{Enter}');
      rerender(<List n={2} more open busy />);
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Loading' }));
      rerender(<List n={5} open />);
      expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
      expect(document.activeElement).toBe(rows()[2]);
    });

    it('goes to the new row\'s link when the row takes no focus, and to the row itself when it has none', async () => {
      const user = userEvent.setup();
      const { rerender, unmount } = render(<List n={2} more href />);
      await user.click(screen.getByRole('button', { name: 'Load more' }));
      rerender(<List n={4} more href />);
      expect(document.activeElement).toBe(within(rows()[2]).getByRole('link', { name: 'run-c' }));
      unmount();
      const plain = render(<List n={3} more />);
      await user.click(screen.getByRole('button', { name: 'Load more' }));
      plain.rerender(<List n={5} more />);
      expect(document.activeElement).toBe(rows()[3]);
      expect(rows()[3].getAttribute('tabindex')).toBe('-1');
    });

    it('leaves the focus where the person put it meanwhile, and moves nothing when the page failed', async () => {
      const user = userEvent.setup();
      const { rerender } = render(<><input aria-label="Elsewhere" /><List n={2} more open /></>);
      await user.click(screen.getByRole('button', { name: 'Load more' }));
      screen.getByRole('textbox', { name: 'Elsewhere' }).focus();
      rerender(<><input aria-label="Elsewhere" /><List n={4} more open /></>);
      expect(document.activeElement).toBe(screen.getByRole('textbox', { name: 'Elsewhere' }));
      // a press, then a failure, then rows that arrive for another reason: the press is forgotten
      const more = screen.getByRole('button', { name: 'Load more' });
      await user.click(more);
      rerender(<><input aria-label="Elsewhere" /><List n={4} open error="The server answered 503." /></>);
      rerender(<><input aria-label="Elsewhere" /><List n={5} open /></>);
      expect(rows()).toHaveLength(5);
      expect(rows().includes(document.activeElement as HTMLElement)).toBe(false);
    });
  });
});
