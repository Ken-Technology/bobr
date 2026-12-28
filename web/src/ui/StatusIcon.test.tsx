// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { statusOf } from './status';
import { StatusIcon, StatusMark } from './StatusIcon';

describe('StatusIcon', () => {
  it('is an image named by its word, with the word as its tooltip', () => {
    render(<StatusIcon tone="fail" label="Error" />);
    const icon = screen.getByRole('img', { name: 'Error' });
    expect([icon.tagName, icon.className, icon.getAttribute('data-tone'), icon.title]).toEqual(['SPAN', 'si', 'fail', 'Error']);
    expect(icon.textContent).toBe('');
  });

  it('always has a name: with no label and no word, its tone in a word', () => {
    const named = (tone: 'ok' | 'fail' | 'warn' | 'off' | 'run' | 'running' | 'none') => {
      const { container, unmount } = render(<StatusIcon tone={tone} />);
      const icon = container.querySelector('[role="img"]')!;
      const out = [icon.getAttribute('aria-label'), icon.getAttribute('title')];
      unmount();
      return out;
    };
    expect((['ok', 'fail', 'warn', 'off', 'run', 'running', 'none'] as const).map(named)).toEqual([
      ['Success', 'Success'], ['Error', 'Error'], ['Warning', 'Warning'], ['Off', 'Off'], ['Running', 'Running'], ['Running', 'Running'], ['No status', 'No status'],
    ]);
    // An empty label or word is no name either.
    render(<StatusIcon tone="fail" label="" word="" />);
    expect(screen.getByRole('img', { name: 'Error' })).toBeTruthy();
  });

  it('reads an alert\'s or a budget\'s status in that screen\'s words', () => {
    render(<><StatusMark value="ok" of="alert" /><StatusMark value="ok" of="budget" word data-testid="b" /><StatusMark value="ok" data-testid="call" /></>);
    expect(screen.getAllByRole('img').map((i) => i.getAttribute('aria-label'))).toEqual(['OK', 'Success']);
    expect(screen.getByTestId('b').textContent).toBe('OK');
  });

  it('draws a tone and a word a screen worked out, and does not read the status then', () => {
    // An agent is stale by its last call, not by a status string: the page has the tone and the sentence already.
    render(<StatusMark tone="warn" word="Stale: no calls in 7 days" data-testid="key" />);
    const mark = screen.getByTestId('key');
    expect([mark.className, mark.getAttribute('data-tone'), mark.textContent]).toEqual(['si-w', 'warn', 'Stale: no calls in 7 days']);
    // The word is on the page, so the icon is decoration: a screen reader says the status once.
    const icon = mark.querySelector('.si')!;
    expect([icon.getAttribute('data-tone'), icon.getAttribute('aria-hidden'), icon.getAttribute('role')]).toEqual(['warn', 'true', null]);
    expect(icon.querySelector('path')).not.toBeNull();
    // The tone and the word win over a status given with them: "error" would read as a red cross and "Error".
    render(<StatusMark value="error" tone="ok" word="Active: called 2 min ago" data-testid="won" />);
    const won = screen.getByTestId('won');
    expect([won.getAttribute('data-tone'), won.textContent]).toEqual(['ok', 'Active: called 2 min ago']);
    expect(screen.queryByText('Error')).toBeNull();
  });

  it('keeps a status string as it was: the word beside it only when asked, a tone alone as the icon', () => {
    render(<><StatusMark value="error" data-testid="icon" /><StatusMark value="error" word data-testid="word" /><StatusMark tone="off" label="Revoked Dec 9" data-testid="tone" /></>);
    expect([screen.getByTestId('icon').className, screen.getByTestId('icon').getAttribute('aria-label')]).toEqual(['si', 'Error']);
    expect(screen.getByTestId('word').textContent).toBe('Error');
    const tone = screen.getByTestId('tone');
    expect([tone.className, tone.getAttribute('data-tone'), tone.getAttribute('aria-label'), tone.textContent]).toEqual(['si', 'off', 'Revoked Dec 9', '']);
  });

  it('draws a glyph for ok, fail, warn, off and none, each its own, and none for running', () => {
    const glyph = (tone: 'ok' | 'fail' | 'warn' | 'off' | 'run' | 'running' | 'none') => {
      const { container, unmount } = render(<StatusIcon tone={tone} label={tone} />);
      const d = container.querySelector('svg[aria-hidden="true"] path')?.getAttribute('d') ?? null;
      unmount();
      return d;
    };
    const drawn = [glyph('ok'), glyph('fail'), glyph('warn'), glyph('off'), glyph('none')];
    expect(drawn.every((d) => typeof d === 'string' && d.length > 0)).toBe(true);
    expect(new Set(drawn).size).toBe(5);
    expect([glyph('run'), glyph('running')]).toEqual([null, null]);
    // The neutral mark (undecided, a draft, no status) is a ring of dashes with nothing in it, as large as the
    // other marks' discs: a whole ring beside a row's checkbox read as a radio button, and a ring with a dash in
    // it as the warning's mark without its fill.
    expect(glyph('none')).toBe('M8 .75a7.25 7.25 0 1 1 0 14.5a7.25 7.25 0 1 1 0-14.5');
  });

  it('is 16px by default and 14px when asked, and keeps the caller\'s class and attributes', () => {
    const { rerender } = render(<StatusIcon tone="ok" label="Success" />);
    expect(screen.getByRole('img').className).toBe('si');
    rerender(<StatusIcon tone="ok" label="Success" size={14} className="mine" data-row="3" />);
    const icon = screen.getByRole('img', { name: 'Success' });
    expect([icon.className, icon.getAttribute('data-row')]).toEqual(['si s14 mine', '3']);
  });

  it('is 20px in a header', () => {
    render(<StatusIcon tone="off" label="Revoked" size={20} />);
    const icon = screen.getByRole('img', { name: 'Revoked' });
    expect([icon.className, icon.getAttribute('data-tone')]).toEqual(['si s20', 'off']);
  });

  it("takes statusOf's answer as it is: the tone, and the word as its name", () => {
    // One failed trace read three ways: a red cross in the list, a hollow ring and "No status" on its step.
    const { rerender } = render(<StatusIcon {...statusOf('unset', { ended: true })} />);
    expect(screen.getByRole('img', { name: 'Success' }).getAttribute('data-tone')).toBe('ok');
    rerender(<StatusIcon {...statusOf('unset', { ended: false })} />);
    expect(screen.getByRole('img', { name: 'Running' }).getAttribute('data-tone')).toBe('run');
    rerender(<StatusIcon {...statusOf('paused')} />);
    expect(screen.getByRole('img', { name: 'Paused' }).getAttribute('data-tone')).toBe('off');
  });

  it('draws every tone from the stylesheet: a solid circle for ok, fail, warn and off, a ring for run, a ring of dashes for none', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/chip.css`, 'utf8');
    for (const [tone, color] of [['ok', '--green'], ['fail', '--red'], ['warn', '--amber-dot'], ['off', '--faint']]) {
      expect(css).toContain(`.si[data-tone="${tone}"]{background:var(${color})}`);
    }
    // The running ring is green all round, as strong as the discs of the other states, with one quarter of it
    // light: that quarter is what turns. On the track's grey the ring was three quarters of nothing.
    expect(css).toContain('.si[data-tone="run"],.si[data-tone="running"]{background:transparent;border:2px solid var(--green);border-right-color:color-mix(in srgb,var(--green) 28%,transparent);animation:si-spin 900ms linear infinite}');
    // The neutral mark has no fill and no whole ring: its dashes are grey, since the colors say failing, warning
    // and passing, and this says none of them.
    expect(css).toContain('.si[data-tone="none"]{background:transparent}');
    expect(css).toContain('.si[data-tone="none"] svg{stroke:var(--muted);stroke-dasharray:2.2 3.494}');
    expect(css).not.toMatch(/\.si\[data-tone="none"\]\{[^}]*box-shadow/);
  });
});

describe('StatusMark', () => {
  it('is the icon of a status string, named by its word', () => {
    render(<StatusMark value="error" />);
    const icon = screen.getByRole('img', { name: 'Error' });
    expect([icon.className, icon.getAttribute('data-tone')]).toEqual(['si', 'fail']);
  });

  it('reads an ended step with no status as Success, and one still going as Running', () => {
    const { rerender } = render(<StatusMark value="unset" ended />);
    expect(screen.getByRole('img', { name: 'Success' })).toBeTruthy();
    rerender(<StatusMark value={undefined} ended={false} />);
    expect(screen.getByRole('img', { name: 'Running' })).toBeTruthy();
    rerender(<StatusMark value="unset" />);
    expect(screen.getByRole('img', { name: 'No status' }).getAttribute('data-tone')).toBe('none');
  });

  it('writes the word beside the icon when asked, and says the status once', () => {
    const { container } = render(<StatusMark value="ok" word />);
    const mark = container.querySelector('.si-w')!;
    expect([mark.textContent, mark.getAttribute('data-tone')]).toEqual(['Success', 'ok']);
    expect(screen.queryByRole('img')).toBeNull();
    expect(mark.querySelector('.si')!.getAttribute('aria-hidden')).toBe('true');
  });

  it("keeps the status's tone under a label that says more", () => {
    render(<StatusMark value="recovered" label="Recovered: 1 step failed" size={20} />);
    const icon = screen.getByRole('img', { name: 'Recovered: 1 step failed' });
    expect([icon.className, icon.getAttribute('data-tone')]).toEqual(['si s20', 'warn']);
  });

  it('draws muted as a mark of its own: a grey circle with a crossed bell, named Muted or by the screen\'s words', async () => {
    const { container } = render(<><StatusIcon tone="muted" /><StatusMark tone="muted" word="Firing, muted" /></>);
    const icon = screen.getByRole('img', { name: 'Muted' });
    expect([icon.getAttribute('data-tone'), icon.title]).toEqual(['muted', 'Muted']);
    // Its glyph is none of the other tones'.
    const glyph = (el: Element) => el.querySelector('path')!.getAttribute('d');
    const others = (['ok', 'fail', 'warn', 'off'] as const).map((tone) => {
      const r = render(<StatusIcon tone={tone} />);
      const d = glyph(r.container);
      r.unmount();
      return d;
    });
    expect(others).not.toContain(glyph(icon));
    const said = container.querySelector('.si-w')!;
    expect([said.textContent, said.getAttribute('data-tone'), glyph(said)]).toEqual(['Firing, muted', 'muted', glyph(icon)]);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/chip.css`, 'utf8');
    // Grey, as what is off: red, amber and green say failing, warning and passing.
    expect(css).toContain('.si[data-tone="muted"]{background:var(--faint)}');
  });
});
