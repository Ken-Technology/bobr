// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen: #/judges lists every judge with its status and its distance from the bar,
// #/judges/<name> shows one judge: whether its scores count, what it judges and its numbers. The list edits,
// renames and deletes judges in bulk (JudgesBulk.tsx); a judge's page calibrates it (Calibrate.tsx).
import type { ScreenDef } from '../../shell/screens';
import { JudgeList, JudgePage } from './Judges';
import './judges.css';

export const screens: ScreenDef[] = [{
  path: 'judges',
  // Keyed by name: another judge starts with its own reads.
  render: (rest) => <div className="jg">{rest.length ? <JudgePage key={rest[0]} name={rest[0]} /> : <JudgeList />}</div>,
}];
