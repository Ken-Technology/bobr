// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import type { CallRow } from '../../api/types';
import { MediaFacts, unitWords } from './MediaFacts';

function row(usage: CallRow['usage']): CallRow {
  return {
    id: 'r1', call_id: 'r1', attempt: 1, project: 'demo', started_at: '2026-11-23T11:58:00Z', operation: 'voice.read',
    group: 'voice', variant: 'default', type: 'speech', model: 'voice-1', model_version: 1, vendor: 'fake-s',
    vendor_model: 's-voice', status: 'ok', tier: 0, usage, cost_usd: 0.0004, latency_ms: 420,
  } as CallRow;
}

describe('MediaFacts', () => {
  it('shows a speech call\'s characters and voice', () => {
    const { container } = render(<MediaFacts a={row({ units: 28, unit_kind: 'character', facts: { voice: 'v-123' } })} />);
    expect(screen.getByRole('heading', { name: 'Units' })).toBeTruthy();
    expect(screen.getByText('28 characters')).toBeTruthy();
    expect(screen.getByText('voice')).toBeTruthy();
    expect(screen.getByText('v-123')).toBeTruthy();
    expect(container.textContent).not.toContain('Counted by bobr');
  });

  it('shows a transcription\'s 12.5 seconds as 12.5', () => {
    render(<MediaFacts a={{ ...row({ units: 12.5, unit_kind: 'second' }), type: 'transcription' }} />);
    expect(screen.getByText('12.5 seconds')).toBeTruthy();
  });

  it('marks counted units as an estimate', () => {
    render(<MediaFacts a={row({ units: 3, unit_kind: 'page', units_counted: true })} />);
    expect(screen.getByText('3 pages')).toBeTruthy();
    expect(screen.getByText(/Counted by bobr: the vendor reported no count, so the cost is an estimate/)).toBeTruthy();
  });

  it('names the unit, singular or plural', () => {
    expect(unitWords(1, 'page')).toBe('1 page');
    expect(unitWords(2, 'image')).toBe('2 images');
    expect(unitWords(600, 'vendor_unit')).toBe('600 vendor units');
    expect(unitWords(3, 'minute')).toBe('3 minute');
    expect(unitWords(5)).toBe('5 units');
    expect(unitWords(2, 'constructor')).toBe('2 constructor');
    expect(unitWords(1200, 'second')).toBe('1,200 seconds');
    // Seconds of audio are fractional: they show as billed, not rounded to a whole number.
    expect(unitWords(0.4, 'second')).toBe('0.4 seconds');
    expect(unitWords(3.52, 'second')).toBe('3.52 seconds');
    expect(unitWords(1.4, 'second')).toBe('1.4 seconds');
    expect(unitWords(1.001, 'second')).toBe('1 second');

    const { container } = render(<MediaFacts a={row({ units: 1, unit_kind: 'image', facts: { size: '1024x1792', quality: 'hd' } })} />);
    expect(screen.getByText('1 image')).toBeTruthy();
    const keys = [...container.querySelectorAll('dt')].map((d) => d.textContent);
    expect(keys).toEqual(['quality', 'size']);
    expect(screen.getByText('1024x1792')).toBeTruthy();
  });

  it('shows facts without units, as text', () => {
    const { container } = render(<MediaFacts a={row({ facts: { voice: '<img src=x onerror=alert(1)>' } })} />);
    expect(screen.getByText('<img src=x onerror=alert(1)>')).toBeTruthy();
    expect(container.querySelector('img')).toBeNull();
    expect(container.textContent).not.toMatch(/\d+ units/);
  });

  it('shows nothing for a token call', () => {
    const { container } = render(<MediaFacts a={row({ input_tokens: 1200, output_tokens: 210, units: 0 })} />);
    expect(container.innerHTML).toBe('');
  });

  it('leaves a rerank call as it was, though it records one unit', () => {
    const { container } = render(<MediaFacts a={{ ...row({ input_tokens: 300, units: 1, unit_kind: 'request' }), type: 'rerank' }} />);
    expect(container.innerHTML).toBe('');
  });
});
