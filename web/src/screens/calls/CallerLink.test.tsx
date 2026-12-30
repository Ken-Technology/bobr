// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { CallerLink } from './CallerLink';

const link = (name: string) => {
  const a = screen.getByRole('link', { name });
  return [a.getAttribute('href'), a.className, a.getAttribute('title')];
};

describe('CallerLink', () => {
  it("opens an API key's agent, and for a caller with no page the calls it made, in the same look", () => {
    render(<><CallerLink name="ci-bot" /><CallerLink name="ana@example.com" /><CallerLink name="evals" /></>);
    expect(link('ci-bot')).toEqual(['#/agents/ci-bot', 'ent', 'Agent ci-bot']);
    // The calls are listed over all time, as every link into Calls from a record is: a job of last week names a
    // caller whose calls the list's own last 24 hours would not hold.
    expect(link('ana@example.com')[0]).toBe('#/calls?q=caller%3Aana%40example.com&range=all');
    expect(link('ana@example.com').slice(1)).toEqual(['ent', 'Calls by ana@example.com']);
    // bobr's own work is no agent, though its name reads like one.
    expect(link('evals')[0]).toBe('#/calls?q=caller%3Aevals&range=all');
  });

  it('is an outlined tag with an icon in a header', () => {
    render(<><CallerLink name="ci-bot" variant="tag" /><CallerLink name="ana@example.com" variant="tag" /></>);
    for (const name of ['ci-bot', 'ana@example.com']) {
      const a = screen.getByRole('link', { name });
      expect(['chip', 'ol'].every((c) => a.classList.contains(c)), name).toBe(true);
      expect(a.querySelector('svg'), name).toBeTruthy();
    }
  });
});
