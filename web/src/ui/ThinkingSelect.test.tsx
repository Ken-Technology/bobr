// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { useState } from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Field } from './kit';
import { LEVEL_WORDS, ThinkingSelect } from './ThinkingSelect';

const optionsOf = (select: HTMLElement) => [...select.querySelectorAll('option')].map((o) => [o.value, o.textContent]);

describe('ThinkingSelect', () => {
  it('offers Not set, then the six levels lowest first, in words', () => {
    render(<Field label="Thinking"><ThinkingSelect value={undefined} onChange={() => undefined} /></Field>);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    expect(select.tagName).toBe('SELECT');
    expect(optionsOf(select)).toEqual([
      ['', 'Not set'], ['none', 'None'], ['minimal', 'Minimal'], ['low', 'Low'], ['medium', 'Medium'], ['high', 'High'], ['max', 'Max'],
    ]);
    expect(select.value).toBe('');
  });

  it('reports a pick, and Not set as undefined', async () => {
    const user = userEvent.setup();
    const onPick = vi.fn();
    function Harness() {
      const [v, setV] = useState<string | undefined>('low');
      return <Field label="Thinking"><ThinkingSelect value={v} onChange={(x) => { onPick(x); setV(x); }} /></Field>;
    }
    render(<Harness />);
    const select = screen.getByLabelText('Thinking') as HTMLSelectElement;
    expect(select.value).toBe('low');
    await user.selectOptions(select, 'High');
    expect(onPick).toHaveBeenLastCalledWith('high');
    expect(select.value).toBe('high');
    await user.selectOptions(select, 'Not set');
    expect(onPick).toHaveBeenLastCalledWith(undefined);
    expect(select.value).toBe('');
  });

  it('shows a stored level it does not list as itself', () => {
    render(<ThinkingSelect value="xhigh" onChange={() => undefined} id="th" />);
    const select = document.getElementById('th') as HTMLSelectElement;
    expect(select.value).toBe('xhigh');
    expect(select.options[select.selectedIndex].textContent).toBe('xhigh (not in this list)');
  });

  it('offers the same levels whatever the model, and is drawn disabled', () => {
    const { container } = render(<>
      <ThinkingSelect model="small-1" value="medium" onChange={() => undefined} id="a" />
      <ThinkingSelect model="large-1" value="medium" onChange={() => undefined} id="b" disabled />
    </>);
    const [a, b] = [...container.querySelectorAll('select')];
    expect(optionsOf(a)).toEqual(optionsOf(b));
    expect(b.disabled).toBe(true);
  });

  it('names the six levels in LEVEL_WORDS', () => {
    expect(LEVEL_WORDS).toEqual({ none: 'None', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' });
  });
});
