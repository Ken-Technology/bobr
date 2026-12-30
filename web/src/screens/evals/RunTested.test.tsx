// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { money, oneCost } from '../../lib/format';
import { renderWithApp } from '../../test/render';
import { fixtures as datasetFixtures } from '../datasets/fixtures';
import { fixtures } from './fixtures';
import { RUN_ORDER, runs } from './fixtures.data';
import { runTested } from './fixtures.tested';
import { TestedCard } from './RunTested';
import { casesWords, NOT_RECORDED, passWords } from './tested';

// cssOf is a stylesheet of this screen, with its comments removed.
async function cssOf(file: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/${file}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

const at = (hash: string, routes: FixtureRoute[] = []) => renderWithApp({ hash, routes: [...routes, ...fixtures] });
const card = () => screen.findByRole('region', { name: 'What was tested' });

describe('a run: what was tested', () => {
  it('names the operation, the data, who started the run and what it cost', async () => {
    at('#/evals/runs/run-q3');
    const c = await card();
    // The title is in the card's own header, where the page's other cards have theirs.
    const head = c.firstElementChild!;
    expect(head.className).toBe('card-h');
    expect(within(c).getByRole('heading', { name: 'What was tested', level: 2 }).parentElement).toBe(head);
    expect(within(c).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(within(c).getByRole('link', { name: 'support-gold' }).getAttribute('href')).toBe('#/datasets/support-gold');
    // The operation and the dataset are their tags, as a list's cell names them: one record, one shape.
    expect(within(c).getByRole('link', { name: 'support-gold' }).className.split(' ')).toEqual(['chip', 'ol', 'sm']);
    expect(within(c).getByRole('link', { name: 'support.reply' }).className.split(' ')).toEqual(['chip', 'ol', 'sm']);
    expect(within(c).getByText(casesWords(runTested['run-q3'], true))).toBeTruthy();
    expect(within(c).getByText(/^by ana@example\.com, /)).toBeTruthy();
    const r = runs['run-q3'];
    expect(within(c).getByText('Cost').nextElementSibling!.textContent).toBe(`${oneCost(r.spent_usd)} of ${money(r.cap_usd)}`);
  });

  it('shows what each side ran, marks the rows that differ and says the level sent', async () => {
    at('#/evals/runs/run-q3');
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    expect([...table.querySelectorAll('thead th')].map((th) => th.textContent)).toEqual(['Baselinevariant:default', 'Candidatevariant:concise']);
    // On a phone a side's name wraps after its colon, never inside a word.
    expect(table.querySelector('thead th b')!.innerHTML).toBe('variant:<wbr>default');
    const rowOf = (label: string) => within(table).getByRole('rowheader', { name: new RegExp(`^${label}`) }).closest('tr') as HTMLElement;
    // Both sides run large-1, as support.reply sets it; concise asks for more thinking on a newer prompt.
    expect(rowOf('Model').className).not.toBe('dif');
    expect(within(rowOf('Model')).getAllByRole('link', { name: 'large-1' }).map((a) => a.getAttribute('href'))).toEqual(['#/models/large-1', '#/models/large-1']);
    expect(rowOf('Thinking').className).toBe('dif');
    expect(within(rowOf('Thinking')).getByText('differs')).toBeTruthy();
    expect(within(rowOf('Thinking')).getByText('sent as High')).toBeTruthy();
    expect(within(rowOf('Prompt')).getByText('the production label')).toBeTruthy();
    expect(within(rowOf('Max output tokens')).queryByText('differs')).toBeNull();
    expect(within(table).queryByRole('rowheader', { name: /^Temperature/ })).toBeNull();
  });

  it('marks a row that differs with a grey pill and no band, and names each side in its cell for a phone', async () => {
    at('#/evals/runs/run-q3');
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    const thinking = within(table).getByRole('rowheader', { name: /^Thinking/ }).closest('tr') as HTMLElement;
    expect(within(thinking).getByText('differs').className).toBe('pill nt rt-dif');
    expect([...thinking.querySelectorAll('td')].map((td) => td.getAttribute('data-side'))).toEqual(['variant:default', 'variant:concise']);
    const css = await cssOf('run-tested.css');
    expect(css).not.toMatch(/tr\.dif > \*\{background/);
    const phone = css.slice(css.indexOf('@media (max-width:767px)'));
    expect(phone).toMatch(/\.rt-cmp thead\{display:none\}/);
    expect(phone).toMatch(/\.rt-cmp tbody td::before\{content:attr\(data-side\)/);
    expect(phone).toMatch(/\.rt-cmp \.rt-val \.mono\{[^}]*text-overflow:ellipsis/);
  });

  it('says a side the run did not record is not recorded', async () => {
    at('#/evals/runs/run-q2');
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    // Neither side was recorded: one cell under both says so, once. A phone labels it with the sides it covers.
    const said = within(table).getAllByText(NOT_RECORDED);
    expect(said).toHaveLength(1);
    const cell = said[0].closest('td')!;
    expect(cell.getAttribute('colspan')).toBe('2');
    expect(cell.getAttribute('data-side')).toBe('Both sides');
    expect(table.querySelectorAll('thead th')).toHaveLength(2);
    expect(within(table).queryByRole('rowheader', { name: /^Model/ })).toBeNull();
  });

  it('says what a side could not resolve, in its own column', async () => {
    const t = runTested['run-q3'];
    const broken = { ...t, sides: [t.sides[0], { ...t.sides[1], ran: { source: 'gateway' as const, error: 'operation support.reply has no variant concise' } }] };
    at('#/evals/runs/run-q3', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q3', reply: () => ({ body: { ...runs['run-q3'], tested: broken } }) }]);
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    const cell = within(table).getByText('Could not be resolved when the run started: operation support.reply has no variant concise').closest('td')!;
    expect(cell.getAttribute('rowspan')).toBe(String(table.querySelectorAll('tbody tr').length));
    expect(within(table).queryByText('differs')).toBeNull();
  });

  it('lists each check in words with its kind and its judge', async () => {
    at('#/evals/runs/run-q3');
    const list = await screen.findByRole('list', { name: 'Checks on every case' });
    const [format, helpful] = [...list.children] as HTMLElement[];
    expect(within(format).getByText('The answer matches "^GOOD"')).toBeTruthy();
    expect(within(format).getByText('Code', { selector: '.pill' })).toBeTruthy();
    expect(within(helpful).getByText('Judge', { selector: '.pill' })).toBeTruthy();
    const line = helpful.querySelector('.rt-judge') as HTMLElement;
    expect(line.textContent).toBe('Judge helpful v2 on small-2');
    expect(within(line).getByRole('link', { name: 'helpful' }).getAttribute('href')).toBe('#/judges/helpful');
  });

  it('says the bar to pass', async () => {
    at('#/evals/runs/run-q3');
    const bar = (await card()).querySelector('.rt-bar') as HTMLElement;
    expect(bar.textContent).toBe(`To pass: ${passWords(runTested['run-q3']).join(' ')}`);
  });

  it('says the bar a calibration run must reach, not a gate', async () => {
    at('#/evals/runs/run-cal-h3');
    const bar = (await card()).querySelector('.rt-bar') as HTMLElement;
    expect(bar.textContent).toBe("To pass: The judge's scores count once every criterion has at least 30 held-out labels "
      + 'and a lowest likely agreement with people of 0.60 or more. Only held-out labels count toward the bar.');
  });

  // The strip is two groups, what was tested and the run's own facts: where both do not fit on a line the second
  // moves down whole, so the dataset's sentence never wraps under its own label.
  it('breaks the facts between their two groups, never inside a fact', async () => {
    at('#/evals/runs/run-q3');
    const groups = [...(await card()).querySelectorAll('.rt-props > dl')].map((g) => [...g.querySelectorAll('dt')].map((d) => d.textContent));
    expect(groups).toEqual([['Operation', 'Dataset'], ['Started', 'Cost']]);
    expect((await card()).querySelector('.rt-props .rt-grow dt')!.textContent).toBe('Dataset');
    const css = await cssOf('run-tested.css');
    const wide = css.slice(css.lastIndexOf('@media (min-width:768px)'));
    expect(css).toMatch(/\.rt-props\{display:flex;flex-wrap:wrap;/);
    expect(wide).toMatch(/\.rt-props > dl\{flex-wrap:nowrap\}/);
    expect(wide).toMatch(/\.rt-props > dl > div\{flex:none\}/);
    expect(wide).toMatch(/\.rt-props > dl > \.rt-grow\{flex:0 1 auto\}/);
  });

  it("shows what the run cost as a measure chip, of its cap, red when the cap is what failed it", async () => {
    const cost = async () => [...(await card()).querySelectorAll('.rt-props dt')].find((d) => d.textContent === 'Cost')!.nextElementSibling as HTMLElement;
    at('#/evals/runs/run-q2');
    expect((await cost()).textContent).toBe(`${oneCost(runs['run-q2'].spent_usd)} of ${money(runs['run-q2'].cap_usd)}`);
    expect((await cost()).querySelector('.chip')!.className).toBe('chip sm');
    cleanup();
    const capped = { ...runs['run-q2'], tested: runTested['run-q2'], status: 'failed', stop_reason: 'budget' };
    at('#/evals/runs/run-q2', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q2', reply: () => ({ body: capped }) }]);
    expect((await cost()).querySelector('.chip')!.className).toBe('chip fail sm');
  });

  // With no fact to compare there is no column of row labels, so no empty cell pushes the sides off the card's edge.
  it('starts the sides at the card\'s left edge when nothing was recorded', async () => {
    at('#/evals/runs/run-q2');
    const t = within(await card()).getByRole('table', { name: 'What each side ran' });
    // No column of row labels: the two side headers, and under them the one cell that covers both.
    expect([...t.querySelectorAll('tr')].map((r) => r.children.length)).toEqual([2, 1]);
    expect(t.querySelector('tbody td')!.getAttribute('colspan')).toBe('2');
    expect(await cssOf('run-tested.css')).toMatch(/\.rt-cmp tr > :first-child\{padding-left:0\}/);
  });

  it('shows what was tested on every demo run, and no facts line', async () => {
    for (const id of RUN_ORDER) {
      at(`#/evals/runs/${id}`);
      expect(await card(), id).toBeTruthy();
      expect(screen.queryByText('split dev'), id).toBeNull();
      cleanup();
    }
  });

  it('keeps the imported-run line and says where its answers came from', async () => {
    at('#/evals/runs/run-imp-1');
    await card();
    expect(screen.getByText(/^Imported from promptfoo \(eval-demo-0001\)/)).toBeTruthy();
    expect(screen.getAllByText('From the answers recorded on each case')).toHaveLength(2);
    // A run with no suite has no check: the card's half says so as the kit's small empty state, as its other
    // half says a run with no candidate, and offers no step.
    const none = [...screen.getByRole('region', { name: 'What was tested' }).querySelectorAll('.empty')].find((e) => e.textContent?.includes('No checks'))!;
    expect(none.classList.contains('sm')).toBe(true);
    expect([...none.children].map((el) => [el.className, el.textContent])).toEqual([
      ['empty-i', ''],
      ['empty-t', 'No checks'],
      ['empty-b', 'This run has no suite, so no check scored its answers.'],
    ]);
    expect(none.querySelector('a, button')).toBeNull();
    // An import records no cost: the runs list shows its dash, and the strip says nothing, never $0.00.
    expect([...document.querySelectorAll('.rt-props dt')].map((d) => d.textContent)).toEqual(['Cases', 'Started']);
  });

  it('links a prompt whose name has a slash to its own page', async () => {
    at('#/evals/runs/run-q3');
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    const row = within(table).getByRole('rowheader', { name: /^Prompt/ }).closest('tr') as HTMLElement;
    const links = within(row).getAllByRole('link', { name: 'support/reply-system' });
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['#/prompts/support%2Freply-system', '#/prompts/support%2Freply-system']);
    expect(within(row).getByText('v1')).toBeTruthy();
  });

  it('links the run a side recorded its answers in, and names the runner of a side', async () => {
    const t = runTested['run-q3'];
    const sides = [
      { ...t.sides[0], kind: 'recorded' as const, ran: { source: 'recorded' as const, recorded_run: 'run-q1' } },
      { ...t.sides[1], kind: 'runner' as const, ran: { source: 'runner' as const, runner: 'local', model: 'small-1' } },
    ];
    at('#/evals/runs/run-q3', [{ method: 'GET', path: '/admin/v1/eval/runs/run-q3', reply: () => ({ body: { ...runs['run-q3'], tested: { ...t, sides } } }) }]);
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    expect(within(table).getByRole('link', { name: 'run-q1' }).getAttribute('href')).toBe('#/evals/runs/run-q1');
    const runner = within(table).getByText('local').closest('td')!;
    expect(runner.textContent).toBe('Runs local with small-1');
    expect(within(runner).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect(within(table).queryByRole('rowheader')).toBeNull();
  });

  it('draws the card alone with no run facts, as the start preview does, and no role over a lone side', () => {
    const t = runTested['run-q3'];
    render(<TestedCard tested={{ ...t, subject: 'trace', sides: [t.sides[0]] }} />);
    const c = screen.getByRole('region', { name: 'What was tested' });
    expect([...c.querySelectorAll('.rt-props dt')].map((d) => d.textContent)).toEqual(['Operation', 'Each case', 'Dataset']);
    // The form that draws the preview titles it: the card alone has no heading of its own.
    expect(within(c).queryByRole('heading', { level: 2 })).toBeNull();
    expect(within(c).getByText('A whole trace')).toBeTruthy();
    expect(c.querySelector('thead th')!.textContent).toBe('variant:default');
    expect(within(c).queryByText('differs')).toBeNull();
  });

  it('says a run with no candidate has nothing to show for a side, and offers no step', () => {
    render(<TestedCard tested={{ ...runTested['run-q3'], sides: [] }} />);
    const empty = screen.getByRole('region', { name: 'What was tested' }).querySelector('.empty')!;
    expect([...empty.children].map((el) => [el.className, el.textContent])).toEqual([
      ['empty-i', ''],
      ['empty-t', 'No candidates'],
      ['empty-b', 'This run names no candidate, so there is no model or setting to show here.'],
    ]);
    // The checks of the run are still listed beside it.
    expect(screen.getByRole('list', { name: 'Checks on every case' })).toBeTruthy();
  });

  it('still says whether a judge counts on the card alone, as the start preview draws it', () => {
    render(<TestedCard tested={runTested['run-q3']} />);
    const list = screen.getByRole('list', { name: 'Checks on every case' });
    expect(list.querySelector('.rt-judge')!.textContent).toBe('Judge helpful v2 on small-2, not trusted yet: its scores do not count');
  });

  it('counts an ended run over every split of its dataset, with no progress and no read of the dataset', async () => {
    const { calls } = at('#/evals/runs/run-q2', datasetFixtures);
    expect((await card()).textContent).toContain('34 of 40 cases, the dev split');
    expect(screen.queryByRole('progressbar')).toBeNull();
    expect(within(screen.getByRole('heading', { level: 1 }).closest('header') as HTMLElement).getByText('Done')).toBeTruthy();
    expect(calls.some((c) => c.path.startsWith('/admin/v1/eval/datasets/'))).toBe(false);
  });

  it('draws only the imported-run line when an answer has no tested', async () => {
    at('#/evals/runs/run-imp-1', [{ method: 'GET', path: '/admin/v1/eval/runs/run-imp-1', reply: () => ({ body: runs['run-imp-1'] }) }]);
    expect(await screen.findByText(/^Imported from promptfoo \(eval-demo-0001\)/)).toBeTruthy();
    expect(screen.queryByText('split dev')).toBeNull();
    expect(screen.queryByRole('region', { name: 'What was tested' })).toBeNull();
    expect(screen.queryByText('From the answers recorded on each case')).toBeNull();
  });

  it('links each vendor a side ran on and each model a judge runs on', async () => {
    at('#/evals/runs/run-q3');
    const table = await screen.findByRole('table', { name: 'What each side ran' });
    const vendors = within(table).getByRole('rowheader', { name: /^Vendors/ }).closest('tr') as HTMLElement;
    const first = vendors.querySelector('td') as HTMLElement;
    expect(first.textContent).toBe('fake-a, then fake-b');
    expect(within(first).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
    const checks = screen.getByRole('list', { name: 'Checks on every case' });
    expect(within(checks).getByRole('link', { name: 'small-2' }).getAttribute('href')).toBe('#/models/small-2');
  });
});
