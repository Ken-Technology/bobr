// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { BlockHead } from './BlockHead';

// jsdom lays nothing out, so the look is read from the sheet as text, without its comments.
async function sheet(name: string): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  const dir = (import.meta as ImportMeta & { dirname: string }).dirname;
  return fs.readFileSync(`${dir}/../styles/${name}`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('BlockHead', () => {
  it('is a block\'s title with its icon, its count and its link to the whole list', () => {
    const { container } = render(<BlockHead id="agents-h" icon="bot" title="Agents" count={1204} all={{ href: '#/agents' }} />);
    const head = container.querySelector('.blk-h')!;
    // The heading's name is the title alone: the icon is decoration and the count sits beside it.
    const h = screen.getByRole('heading', { level: 2, name: 'Agents' });
    expect(h.id).toBe('agents-h');
    expect(head.firstElementChild!.tagName.toLowerCase()).toBe('svg');
    expect(head.querySelector('.blk-n')!.textContent).toBe('1,204');
    // One wording for every block: "See all", never with a count of its own.
    const all = screen.getByRole('link', { name: 'See all Agents' });
    expect([all.getAttribute('href'), all.className, all.textContent]).toEqual(['#/agents', 'qlink', 'See all']);
    expect(head.lastElementChild).toBe(all);
  });

  it('draws the title alone when that is all it has', () => {
    const { container } = render(<BlockHead title="Recent traces" />);
    expect([...container.querySelector('.blk-h')!.children].map((c) => c.tagName.toLowerCase())).toEqual(['h2']);
    expect(screen.queryByRole('link')).toBeNull();
  });

  it('shows a count of zero, a muted line beside the title, and what its caller puts before the link', () => {
    const { container } = render(
      <BlockHead title="Budgets" count={0} sub="This month" all={{ label: 'Open Spend', href: '#/spend' }}><button type="button">Add</button></BlockHead>,
    );
    const head = container.querySelector('.blk-h')!;
    expect(head.querySelector('.blk-n')!.textContent).toBe('0');
    expect(head.querySelector('.blk-sub')!.textContent).toBe('This month');
    expect([...head.children].map((c) => c.className || c.tagName.toLowerCase())).toEqual(['h2', 'blk-n', 'blk-sub', 'blk-end', 'qlink']);
    expect(head.querySelector('.blk-end')!.textContent).toBe('Add');
    // A link with words of its own is named by them.
    expect(screen.getByRole('link', { name: 'Open Spend' }).getAttribute('href')).toBe('#/spend');
  });

  it('is a card\'s heading at level 3 when asked, and one look in the sheet', async () => {
    render(<BlockHead title="Calls by operation" level={3} />);
    expect(screen.getByRole('heading', { level: 3, name: 'Calls by operation' })).toBeTruthy();
    const css = await sheet('parts.css');
    expect(css).toContain('.blk-h{display:flex;align-items:center;gap:8px;min-height:28px;min-width:0}');
    expect(css).toContain('.blk-h > :is(h2,h3){margin:0;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:14px;font-weight:600}');
    // The link is pushed to the right by itself, also with nothing before it.
    expect(css).toContain('.blk-h > .qlink{flex:none;margin-left:auto}');
  });
});
