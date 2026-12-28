// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { type ApiRequest, setTransport } from '../../api/client';
import { fixtureTransport } from '../../fixtures/transport';
import { analyticsFixtures } from '../analytics/fixtures';
import { AddChart } from './AddChart';
import type { DashboardChart } from './presets';

const COST: DashboardChart = { title: 'Cost by operation', type: 'line', span: 1, query: { measures: ['cost_usd'], by: ['operation'] } };
// open draws the sheet over the demo's own answers, and records what it asks.
function open(p: Partial<Parameters<typeof AddChart>[0]> = {}) {
  const sent: ApiRequest[] = [];
  const answer = fixtureTransport(analyticsFixtures());
  setTransport((req) => {
    sent.push(req);
    return answer(req);
  });
  render(<AddChart address={{ name: 'support-costs', range: '7d', where: '' }} views={[]} onSave={() => Promise.resolve()} onClose={() => undefined} {...p} />);
  return { sent, user: userEvent.setup() };
}
const preview = () => screen.getByRole('complementary', { name: 'Preview' });

describe('the sheet that adds a chart', () => {
  it('names the dashboard the chart is added to, when it is told', () => {
    open({ dashboard: 'Support costs' });
    const sheet = screen.getByRole('dialog', { name: 'Add a chart to Support costs' });
    // The button keeps its short name.
    expect(within(sheet).getByRole('button', { name: 'Add chart' })).toBeTruthy();
  });

  it('keeps its short title without one, and its own for a chart being changed', () => {
    open();
    expect(screen.getByRole('dialog', { name: 'Add chart' })).toBeTruthy();
    open({ dashboard: 'Support costs', editing: COST });
    expect(screen.getByRole('dialog', { name: 'Edit chart' })).toBeTruthy();
  });

  it("says who gets the chart over the project's dashboard, in one quiet line, and nothing over the person's own", () => {
    const WHO = 'Everyone in the project sees this chart.';
    open({ dashboard: 'Team', shared: true });
    const line = within(screen.getByRole('dialog', { name: 'Add a chart to Team' })).getByText(WHO);
    expect(line.classList.contains('muted')).toBe(true);
    expect(line.getAttribute('role')).toBeNull();     // a note, not an alert
    cleanup();
    // The same is true of a chart changed there.
    open({ dashboard: 'Team', shared: true, editing: COST });
    expect(within(screen.getByRole('dialog', { name: 'Edit chart' })).getByText(WHO)).toBeTruthy();
    cleanup();
    open({ dashboard: 'Support costs' });
    expect(screen.queryByText(WHO)).toBeNull();
  });

  it("keeps a refused save's message in view, in place of the line", async () => {
    const { user } = open({ dashboard: 'Team', shared: true, editing: COST, onSave: () => Promise.reject(new Error('The dashboard changed.')) });
    await user.type(screen.getByRole('textbox', { name: 'Title' }), ' today');
    await user.click(screen.getByRole('button', { name: 'Save chart' }));
    expect((await screen.findByRole('alert')).textContent).toBe('The dashboard changed.');
    expect(screen.queryByText('Everyone in the project sees this chart.')).toBeNull();
  });

  it('shows the card with the kit\'s empty state in it until a metric is picked, and asks nothing', async () => {
    const { sent, user } = open();
    const card = within(preview()).getByRole('heading', { level: 3, name: 'New chart' }).closest('section.cc')!;
    const empty = card.querySelector('.cc-state > .empty')!;
    expect(empty.querySelector('.empty-t')!.textContent).toBe('No metric yet');
    expect(empty.querySelector('.empty-b')!.textContent).toBe('The chart shows here once it has one.');
    expect(empty.querySelector('.empty-i svg')).toBeTruthy();
    // It is said once.
    expect(within(preview()).getAllByText(/metric/i)).toHaveLength(2);
    expect(sent).toEqual([]);
    // Its button goes to the field that is missing.
    await user.click(within(preview()).getByRole('button', { name: 'Pick a metric' }));
    expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'Metric' }));
    await user.click(screen.getByRole('combobox', { name: 'Metric' }));
    await user.click(await screen.findByRole('option', { name: 'Cost' }));
    expect(await within(preview()).findByRole('heading', { level: 3, name: 'Cost' })).toBeTruthy();
    expect(preview().querySelector('.empty')).toBeNull();
  });

  it('draws the chart as its card will be: the top 4 and the count of the rest, with no link', async () => {
    open({ editing: COST });
    const legend = () => within(within(preview()).getByRole('list', { name: 'Legend' })).getAllByRole('listitem').map((li) => li.textContent);
    // After the names and the count, the key of the dashed step: the day that still runs.
    await waitFor(() => expect(legend()).toHaveLength(6));
    expect(legend()[4]).toMatch(/^\d+ others$/);
    expect(legend()[5]).toBe('Today so far');
    expect(within(preview()).queryAllByRole('link')).toEqual([]);
  });
});
