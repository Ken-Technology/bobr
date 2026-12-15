// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';
import { type Problem, ProblemScope, useFormProblem } from './formContext';

function Part({ problem }: { problem?: Problem }) {
  useFormProblem(problem);
  return null;
}

describe('useFormProblem', () => {
  it('does nothing outside a scope', () => {
    expect(() => render(<Part problem="Add the number you typed, or clear it." />)).not.toThrow();
  });

  it('holds its scope with the problem, and lets go when the problem clears or the part goes', () => {
    const hold = vi.fn();
    const { rerender, unmount } = render(<ProblemScope hold={hold}><Part problem={{ field: 'limit', message: 'More than 0.' }} /></ProblemScope>);
    expect(hold).toHaveBeenCalledTimes(1);
    const [id, first] = hold.mock.calls[0] as [string, Problem];
    expect(first).toEqual({ field: 'limit', message: 'More than 0.' });
    // The same problem drawn again holds nothing new.
    rerender(<ProblemScope hold={hold}><Part problem={{ field: 'limit', message: 'More than 0.' }} /></ProblemScope>);
    expect(hold).toHaveBeenCalledTimes(1);
    rerender(<ProblemScope hold={hold}><Part /></ProblemScope>);
    expect(hold).toHaveBeenLastCalledWith(id, undefined);
    rerender(<ProblemScope hold={hold}><Part problem="Add it or clear it." /></ProblemScope>);
    expect(hold).toHaveBeenLastCalledWith(id, 'Add it or clear it.');
    unmount();
    expect(hold).toHaveBeenLastCalledWith(id, undefined);
  });

  it('gives each part its own id', () => {
    const hold = vi.fn();
    render(<ProblemScope hold={hold}><Part problem="One." /><Part problem="Two." /></ProblemScope>);
    const ids = hold.mock.calls.map((c) => c[0] as string);
    expect(ids).toHaveLength(2);
    expect(ids[0]).not.toBe(ids[1]);
  });
});
