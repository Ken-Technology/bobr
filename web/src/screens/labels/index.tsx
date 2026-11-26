// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The labels screen: #/labels lists the label queues, #/labels/<rubric> marks one rubric's outputs.
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { LabelQueues, LabelSession } from './Labels';
import './labels.css';

export const nav: NavEntry[] = [{ path: 'labels', label: 'Labels', icon: 'label', order: 28 }];

export const screens: ScreenDef[] = [{
  path: 'labels',
  render: (rest) => (rest[0] ? <LabelSession key={rest[0]} rubric={rest[0]} /> : <LabelQueues />),
}];
