// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { STATUS_TONES, statusOf } from './status';

const read = (value: string | undefined, ended?: boolean) => {
  const s = statusOf(value, ended === undefined ? undefined : { ended });
  return `${s.tone}: ${s.word}`;
};

describe('statusOf', () => {
  it('reads a call, an attempt, a trace and a span one way', () => {
    expect(read('ok')).toBe('ok: Success');
    expect(read('error')).toBe('fail: Error');
    expect(read('refused')).toBe('warn: Refused');
  });

  it('reads a step that set no status from whether it ended: passed, still running, or not known', () => {
    // The failed trace's root step read "No status" with a hollow ring beside a red cross in the list.
    for (const unset of ['unset', '', undefined]) {
      expect(read(unset, true)).toBe('ok: Success');
      expect(read(unset, false)).toBe('run: Running');
      expect(read(unset)).toBe('none: No status');
    }
  });

  it('lets a status that was set win over ended', () => {
    expect(read('error', true)).toBe('fail: Error');
    expect(read('ok', false)).toBe('ok: Success');
  });

  it('reads a run, a batch job and an upstream check', () => {
    expect(['running', 'paused', 'done', 'stopped', 'failed'].map((s) => read(s)))
      .toEqual(['run: Running', 'off: Paused', 'ok: Done', 'warn: Stopped', 'fail: Failed']);
    expect(['validating', 'in_progress', 'finalizing', 'completed', 'expired', 'cancelling', 'cancelled'].map((s) => read(s)))
      .toEqual(['run: Validating', 'run: In progress', 'run: Finalizing', 'ok: Completed', 'warn: Expired', 'run: Cancelling', 'off: Cancelled']);
    expect(['guarded', 'not_modified'].map((s) => read(s))).toEqual(['warn: Guarded', 'ok: Not modified']);
  });

  it('reads an alert and what is switched off', () => {
    expect(['firing', 'pending', 'resolved', 'sent'].map((s) => read(s))).toEqual(['fail: Firing', 'warn: Pending', 'ok: Resolved', 'ok: Sent']);
    expect(['off', 'disabled', 'muted', 'revoked'].map((s) => read(s))).toEqual(['off: Off', 'off: Off', 'off: Muted', 'off: Revoked']);
  });

  it('reads any case, and keeps the text of a word it does not know', () => {
    expect(read(' ERROR ')).toBe('fail: Error');
    expect(read('Ok')).toBe('ok: Success');
    expect(read('dry_run')).toBe('none: Dry run');
    expect(read('dry_run', true)).toBe('none: Dry run');
  });

  it('lists every tone once with its word, for the kit', () => {
    expect(STATUS_TONES.map((s) => `${s.tone}: ${s.word}`))
      .toEqual(['ok: Success', 'fail: Error', 'warn: Warning', 'run: Running', 'off: Off', 'none: No status']);
  });
});
