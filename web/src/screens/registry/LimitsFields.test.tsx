// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { useState } from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { LimitsFields } from './LimitsFields';
import type { LimitsEdit } from './routeBulk';

// Harness holds the edit as a drawer does, and records each one LimitsFields reports.
function Harness({ start, seen }: { start: LimitsEdit; seen: LimitsEdit[] }) {
  const [v, setV] = useState<LimitsEdit>(start);
  return <LimitsFields value={v} onChange={(n) => { seen.push(n); setV(n); }} />;
}
const mode = (name: string) => (screen.getByRole('combobox', { name }) as HTMLSelectElement).value;

describe('LimitsFields', () => {
  it('leaves each limit as is until told, clears one to no limit, and sets one to a whole number', async () => {
    const user = userEvent.setup();
    const seen: LimitsEdit[] = [];
    render(<Harness start={{}} seen={seen} />);
    expect(['Calls at once', 'Requests a minute', 'Tokens a minute'].map(mode)).toEqual(['leave', 'leave', 'leave']);
    expect(screen.queryByRole('spinbutton')).toBeNull();
    await user.selectOptions(screen.getByRole('combobox', { name: 'Calls at once' }), 'Set to');
    expect(Number.isNaN(seen.at(-1)!.concurrency)).toBe(true);
    await user.type(screen.getByRole('spinbutton', { name: 'Calls at once, the limit' }), '20');
    expect(seen.at(-1)).toEqual({ concurrency: 20 });
    await user.selectOptions(screen.getByRole('combobox', { name: 'Requests a minute' }), 'No limit');
    expect(seen.at(-1)).toEqual({ concurrency: 20, rpm: null });
    expect(screen.queryByRole('spinbutton', { name: 'Requests a minute, the limit' })).toBeNull();
    await user.selectOptions(screen.getByRole('combobox', { name: 'Calls at once' }), 'Leave as is');
    expect(seen.at(-1)).toEqual({ rpm: null });
    expect(screen.queryByRole('spinbutton')).toBeNull();
  });

  it('shows a limit it is given', () => {
    render(<Harness start={{ tpm: 90000 }} seen={[]} />);
    expect(mode('Tokens a minute')).toBe('set');
    expect((screen.getByRole('spinbutton', { name: 'Tokens a minute, the limit' }) as HTMLInputElement).value).toBe('90000');
  });
});
