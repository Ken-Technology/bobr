// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The judges screen: #/judges lists every judge with its status and its distance from the bar,
// #/judges/<name> shows one judge's versions and its newest calibration. It only reads.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { JudgeList, JudgePage } from './Judges';
import './judges.css';

export const nav: NavEntry[] = [{ path: 'judges', label: 'Judges', icon: 'scale', order: 27 }];

export const screens: ScreenDef[] = [{
  path: 'judges',
  // Keyed by name: another judge starts with its own reads.
  render: (rest) => <div className="jg">{rest.length ? <JudgePage key={rest[0]} name={rest[0]} /> : <JudgeList />}</div>,
}];
