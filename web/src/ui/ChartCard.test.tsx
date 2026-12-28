// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client';
import { money } from '../lib/format';
import { ChartCard } from './ChartCard';
import { BarList } from './charts/BarList';
import { LineChart } from './charts/LineChart';

describe('ChartCard', () => {
  it('is a region named by its title, with its subtitle, its plot and the legend under the plot', () => {
    render(
      <ChartCard title="Cost" subtitle="By operation, last 7 days" legend={<span>support.reply</span>}>
        <svg aria-label="plot" />
      </ChartCard>,
    );
    const card = screen.getByRole('region', { name: 'Cost' });
    expect(within(card).getByRole('heading', { name: 'Cost' })).toBeTruthy();
    expect(within(card).getByText('By operation, last 7 days')).toBeTruthy();
    const plot = within(card).getByLabelText('plot');
    const legend = within(card).getByText('support.reply');
    expect(plot.compareDocumentPosition(legend) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(card.classList.contains('span2')).toBe(false);
  });

  it('expands with a button, or with a link when it has an address', async () => {
    const onExpand = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(<ChartCard title="Cost" onExpand={onExpand}>plot</ChartCard>);
    await user.click(screen.getByRole('button', { name: 'Expand Cost' }));
    expect(onExpand).toHaveBeenCalledTimes(1);
    rerender(<ChartCard title="Cost" onExpand={onExpand} expandHref="#/dashboards/cost?chart=cost">plot</ChartCard>);
    expect(screen.queryByRole('button', { name: 'Expand Cost' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Expand Cost' }).getAttribute('href')).toBe('#/dashboards/cost?chart=cost');
    rerender(<ChartCard title="Cost">plot</ChartCard>);
    expect(screen.queryByRole('link', { name: 'Expand Cost' })).toBeNull();
  });

  it('draws its caller\'s actions before the expand control', () => {
    render(<ChartCard title="Cost" onExpand={() => undefined} actions={<button type="button">Remove</button>}>plot</ChartCard>);
    const remove = screen.getByRole('button', { name: 'Remove' });
    const expand = screen.getByRole('button', { name: 'Expand Cost' });
    expect(remove.compareDocumentPosition(expand) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('holds its caller\'s actions in a box of their own, which the sheet centers on the expand control', () => {
    const { rerender } = render(<ChartCard title="Cost" onExpand={() => undefined} actions={<button type="button">Remove</button>}>plot</ChartCard>);
    const box = screen.getByRole('button', { name: 'Remove' }).parentElement!;
    expect(box.className).toBe('cc-a');
    expect(box.nextElementSibling).toBe(screen.getByRole('button', { name: 'Expand Cost' }));
    // No actions, no box.
    rerender(<ChartCard title="Cost" onExpand={() => undefined}>plot</ChartCard>);
    expect(document.querySelector('.cc-a')).toBeNull();
    rerender(<ChartCard title="Cost" onExpand={() => undefined} actions={false}>plot</ChartCard>);
    expect(document.querySelector('.cc-a')).toBeNull();
  });

  it('says it is loading, in place of the plot and the legend', () => {
    render(<ChartCard title="Cost" loading legend={<span>support.reply</span>}><span>the plot</span></ChartCard>);
    expect(screen.getByRole('status', { name: 'Loading Cost' })).toBeTruthy();
    expect(screen.queryByText('the plot')).toBeNull();
    expect(screen.queryByText('support.reply')).toBeNull();
  });

  it('keeps the last plot, dimmed, while the next one loads, and its total with it', () => {
    const { rerender } = render(<ChartCard title="Cost" total={money(3480.12)} totalHref="#/calls?range=7d"><span>the plot of 7 days</span></ChartCard>);
    // The range changed: the request is out and the caller has no plot to pass.
    rerender(<ChartCard title="Cost" loading>{null}</ChartCard>);
    const stale = screen.getByText('the plot of 7 days').closest('.cc-b')!;
    expect(stale.classList.contains('cc-stale')).toBe(true);
    expect(stale.getAttribute('aria-busy')).toBe('true');
    // No jump to the skeleton, and a screen reader still hears that it loads.
    expect(document.querySelector('.cc-load')).toBeNull();
    expect(screen.getByRole('status', { name: 'Loading Cost' })).toBeTruthy();
    expect(screen.getByRole('link', { name: '$3,480.12' }).classList.contains('cc-stale')).toBe(true);
    // The next plot takes its place, at full strength.
    rerender(<ChartCard title="Cost" total={money(512.4)}><span>the plot of 24 hours</span></ChartCard>);
    expect(screen.queryByText('the plot of 7 days')).toBeNull();
    expect(screen.getByText('the plot of 24 hours').closest('.cc-b')!.className).toBe('cc-b');
    expect(screen.getByText('$512.40').className).toBe('cc-v');
    expect(screen.queryByRole('status')).toBeNull();
  });

  it('shows the skeleton when there is no plot to keep: the first load, after a failure or an empty range, and for another chart', () => {
    const { rerender } = render(<ChartCard title="Cost" loading><span>the plot</span></ChartCard>);
    expect(document.querySelector('.cc-load')).toBeTruthy();
    rerender(<ChartCard title="Cost"><span>the plot</span></ChartCard>);
    rerender(<ChartCard title="Cost" error={new Error('boom')}><span>the plot</span></ChartCard>);
    rerender(<ChartCard title="Cost" loading><span>the plot</span></ChartCard>);
    expect(document.querySelector('.cc-load')).toBeTruthy();
    expect(screen.queryByText('the plot')).toBeNull();
    rerender(<ChartCard title="Cost"><span>the plot</span></ChartCard>);
    rerender(<ChartCard title="Cost" empty="No calls in this range."><span>the plot</span></ChartCard>);
    rerender(<ChartCard title="Cost" loading><span>the plot</span></ChartCard>);
    expect(document.querySelector('.cc-load')).toBeTruthy();
    // The same card drawn for another chart does not show the first one's plot under the new title.
    rerender(<ChartCard title="Cost"><span>the plot</span></ChartCard>);
    rerender(<ChartCard title="Latency" loading><span>the plot</span></ChartCard>);
    expect(document.querySelector('.cc-load')).toBeTruthy();
    expect(screen.queryByText('the plot')).toBeNull();
  });

  it('dims the kept plot and takes no pointer on it, by its stylesheet', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/cards.css`, 'utf8');
    expect(css).toContain('.cc-stale{opacity:.45;pointer-events:none;transition:opacity 150ms var(--ease)}');
  });

  it('says what went wrong with the request and offers to try again', async () => {
    const onRetry = vi.fn();
    const user = userEvent.setup();
    const { rerender } = render(
      <ChartCard title="Cost" error={new ApiError(429, 'too_many', 'Too many queries at once. Try again in a second.')} onRetry={onRetry}>
        <span>the plot</span>
      </ChartCard>,
    );
    // The kit's error state, in its small form for a card.
    expect(screen.getByText('Too many queries at once. Try again in a second.').closest('.empty')!.className).toBe('empty cc-state sm');
    expect(screen.queryByText('the plot')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    rerender(<ChartCard title="Cost" error={new Error('boom')}><span>the plot</span></ChartCard>);
    expect(screen.getByText('Something went wrong.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });

  it('shows its empty state in place of the plot, and the plot when there is none', () => {
    const { rerender } = render(<ChartCard title="Cost" empty={<p>No calls in this range.</p>} legend={<span>support.reply</span>}><span>the plot</span></ChartCard>);
    expect(screen.getByText('No calls in this range.')).toBeTruthy();
    expect(screen.queryByText('the plot')).toBeNull();
    expect(screen.queryByText('support.reply')).toBeNull();
    rerender(<ChartCard title="Cost" empty={undefined} legend={<span>support.reply</span>}><span>the plot</span></ChartCard>);
    expect(screen.getByText('the plot')).toBeTruthy();
    expect(screen.getByText('support.reply')).toBeTruthy();
  });

  it('draws an action under its empty state, a button or a link, and none with the plot, a failed request or while loading', async () => {
    const user = userEvent.setup();
    const onClick = vi.fn();
    const action = <button type="button" onClick={onClick}>Send a call</button>;
    const { rerender } = render(<ChartCard title="Cost" empty="No calls in this range" emptyAction={action}>plot</ChartCard>);
    const state = document.querySelector('.cc-state')!;
    // The sentence, then the action in the row an empty state's button has everywhere.
    expect(state.firstChild!.textContent).toBe('No calls in this range');
    expect(state.lastElementChild!.className).toBe('empty-a');
    await user.click(within(state as HTMLElement).getByRole('button', { name: 'Send a call' }));
    expect(onClick).toHaveBeenCalledOnce();
    rerender(<ChartCard title="Cost" empty="No calls in this range" emptyAction={<a href="#/calls">View all calls</a>}>plot</ChartCard>);
    expect(screen.getByRole('link', { name: 'View all calls' }).getAttribute('href')).toBe('#/calls');
    // An action that draws nothing leaves no row.
    rerender(<ChartCard title="Cost" empty="No calls in this range" emptyAction={false}>plot</ChartCard>);
    expect(document.querySelector('.cc-state .empty-a')).toBeNull();
    for (const state of [{ empty: undefined }, { empty: 'No calls in this range', loading: true }, { empty: 'No calls in this range', error: new ApiError(500, 'internal', 'The server failed.') }]) {
      rerender(<ChartCard title="Cost" {...state} emptyAction={action}>plot</ChartCard>);
      expect(screen.queryByRole('button', { name: 'Send a call' }), JSON.stringify(Object.keys(state))).toBeNull();
    }
  });

  it('draws the plot and its legend when empty holds nothing to draw: an empty text, 0, false or null', () => {
    for (const empty of ['', 0, false, null]) {
      const { unmount } = render(<ChartCard title="Cost" empty={empty} legend={<span>support.reply</span>}><span>the plot</span></ChartCard>);
      expect(screen.getByText('the plot'), String(empty)).toBeTruthy();
      expect(screen.getByText('support.reply'), String(empty)).toBeTruthy();
      expect(document.querySelector('.cc-state'), String(empty)).toBeNull();
      unmount();
    }
  });

  it('puts loading before a failed request, and a failed request before empty', () => {
    const error = new ApiError(500, 'internal', 'The server failed.');
    const { rerender } = render(<ChartCard title="Cost" loading error={error} empty="No calls in this range.">plot</ChartCard>);
    expect(screen.getByRole('status', { name: 'Loading Cost' })).toBeTruthy();
    expect(screen.queryByText('The server failed.')).toBeNull();
    rerender(<ChartCard title="Cost" error={error} empty="No calls in this range.">plot</ChartCard>);
    expect(screen.getByText('The server failed.')).toBeTruthy();
    expect(screen.queryByText('No calls in this range.')).toBeNull();
  });

  it('shows its total before the expand control, as a link to what is behind the number when it has an address', () => {
    const { rerender } = render(<ChartCard title="Cost" total={money(3480.12)} totalHref="#/calls?range=7d" onExpand={() => undefined}>plot</ChartCard>);
    const total = screen.getByRole('link', { name: '$3,480.12' });
    expect(total.className).toBe('cc-v');
    expect(total.getAttribute('href')).toBe('#/calls?range=7d');
    expect(total.nextElementSibling).toBe(screen.getByRole('button', { name: 'Expand Cost' }));
    rerender(<ChartCard title="Cost" total={money(3480.12)}>plot</ChartCard>);
    expect(screen.queryByRole('link')).toBeNull();
    expect(screen.getByText('$3,480.12').className).toBe('cc-v');
    // No total while there is no plot to total: an empty range, and the load after it.
    rerender(<ChartCard title="Cost" total={money(3480.12)} empty="No calls in this range.">plot</ChartCard>);
    expect(screen.queryByText('$3,480.12')).toBeNull();
    rerender(<ChartCard title="Cost" total={money(3480.12)} loading>plot</ChartCard>);
    expect(screen.queryByText('$3,480.12')).toBeNull();
  });

  it('draws one legend: the chart\'s own, and nothing from its legend slot beside it', () => {
    const series = [{ key: 'a', label: 'support.reply', points: [1, 2] }, { key: 'b', label: 'agents.plan', points: [2, 1] }];
    const chart = (legend?: boolean) => <LineChart series={series} buckets={['Dec 26', 'Dec 27']} format={money} label="Cost by operation" legend={legend} />;
    const { rerender } = render(<ChartCard title="Cost" legend={<span>from the slot</span>}>{chart()}</ChartCard>);
    expect(screen.getAllByRole('list', { name: 'Legend' })).toHaveLength(1);
    expect(screen.queryByText('from the slot')).toBeNull();
    expect(document.querySelector('.cc-legend')).toBeNull();
    // The legend is the chart's, inside the card's body.
    expect(screen.getByRole('list', { name: 'Legend' }).closest('.cc-b')).toBeTruthy();
    // A plot with no legend of its own (a bar list, a chart told to leave it out) keeps the slot's.
    rerender(<ChartCard title="Cost" legend={<span>from the slot</span>}>{chart(false)}</ChartCard>);
    expect(screen.getByText('from the slot').parentElement!.className).toBe('cc-legend');
    rerender(<ChartCard title="Cost" legend={<span>from the slot</span>}><BarList label="Cost" format={money} rows={[{ key: 'a', label: 'fake-a', value: 2 }]} /></ChartCard>);
    expect(screen.getByText('from the slot')).toBeTruthy();
    // And back: a chart that draws its legend again takes the slot's place.
    rerender(<ChartCard title="Cost" legend={<span>from the slot</span>}>{chart()}</ChartCard>);
    expect(screen.queryByText('from the slot')).toBeNull();
  });

  it('draws a caption under the chart, beside a legend the chart draws itself, and only with a plot', () => {
    const series = [{ key: 'a', label: 'support.reply', points: [1, 2] }, { key: 'b', label: 'support.search', points: [2, 1] }];
    const chart = <LineChart series={series} buckets={['Dec 26', 'Dec 27']} format={money} label="Cost by operation" />;
    const card = (more: { loading?: boolean; empty?: string; error?: unknown; caption?: React.ReactNode } = { caption: <span>Over 5.0% failed</span> }) => (
      <ChartCard title="Cost" caption={<span>Over 5.0% failed</span>} {...more}>{chart}</ChartCard>
    );
    const { rerender } = render(card());
    const region = screen.getByRole('region', { name: 'Cost' });
    // The chart's legend is in the body; the caption is the card's last part, after it.
    const cap = screen.getByText('Over 5.0% failed').parentElement!;
    expect(cap.className).toBe('cc-cap');
    expect(region.lastElementChild).toBe(cap);
    expect(region.querySelector('.cc-b .ch-legend')).toBeTruthy();
    expect(region.querySelector('.cc-legend')).toBeNull();
    // While the next plot loads the caption stays with the plot the card keeps, dimmed as it is.
    rerender(card({ loading: true }));
    expect(screen.getByText('Over 5.0% failed').parentElement!.className).toBe('cc-cap cc-stale');
    // With no plot there is nothing it is a caption of.
    rerender(card({ empty: 'No calls in this range.' }));
    expect(screen.queryByText('Over 5.0% failed')).toBeNull();
    rerender(card({ error: new Error('down') }));
    expect(screen.queryByText('Over 5.0% failed')).toBeNull();
    // A caption that is nothing to draw (false, as a condition leaves it) draws no part, and neither does none.
    rerender(card({ caption: false }));
    expect(region.querySelector('.cc-cap')).toBeNull();
    rerender(<ChartCard title="Cost">{chart}</ChartCard>);
    expect(region.querySelector('.cc-cap')).toBeNull();
  });

  it('gives the chart in it the table of its values', () => {
    render(
      <ChartCard title="Cost">
        <LineChart series={[{ key: 'a', label: 'support.reply', points: [1, 2] }]} buckets={['Dec 26', 'Dec 27']} format={money} label="Cost by operation" />
      </ChartCard>,
    );
    expect(within(screen.getByRole('table', { name: 'Cost by operation' })).getAllByRole('row')).toHaveLength(3);
  });

  it('spans both columns when asked, and passes its own props to the card', () => {
    render(<ChartCard title="Cost" span={2} className="first" data-testid="c">plot</ChartCard>);
    expect(screen.getByTestId('c').className).toBe('cc span2 first');
  });
});
