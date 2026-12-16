// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The short names the families screens read, from the generated schema.
import type { components } from '../../api/schema';

type S = components['schemas'];

export type { ApiObject, NoChange, WriteResult } from '../../api/types';
export type FamilySpec = S['FamilySpec'];
export type FamilyStatus = S['FamilyStatus'];
export type Estimate = S['Estimate'];
export type Notice = S['Notice'];
export type NoticeList = S['NoticeList'];
export type FamilyMoveResult = S['FamilyMoveResult'];
export type CheckResult = S['CheckResult'];

// Follow is the switch's two values: "" and "off" both read as off.
export type Follow = 'latest' | 'off';

// Measured is the 7-day measure the schema leaves untyped. This screen reads only the change.
export interface Measured { delta_monthly_usd?: number | null }

// Move is the schema's move, with measured as this screen reads it, and evals as the server
// may send them: null when the move started none.
export type Move = Omit<S['Move'], 'measured' | 'evals'> & { measured: Measured | null; evals: S['CompareResult'][] | null };

export interface MoveList { moves: Move[] }
