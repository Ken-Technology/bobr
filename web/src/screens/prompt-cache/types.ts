// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Short names for the cache schemas the prompt cache screen reads. schema.ts is generated from
// api/openapi.yaml; never edit it.
import type { components } from '../../api/schema';

type S = components['schemas'];

export type CacheReport = S['CacheReport'];
export type CacheReportRow = S['CacheReportRow'];
export type CacheTier = S['CacheTier'];
export type CachePlan = S['CachePlan'];
export type CacheLeverResult = S['CacheLeverResult'];
export type CachePlanRecord = S['CachePlanRecord'];
export type CacheCalibration = S['CacheCalibration'];
export type CacheAlert = S['CacheAlert'];
export type CacheExplanation = S['CacheExplanation'];
export type CacheMissCause = S['CacheMissCause'];
export type CallRow = S['CallRow'];
export type CallList = S['CallList'];

// The answers of the list routes, which the schema declares inline.
export interface CachePlanList { plans: CachePlanRecord[] }
export interface CacheCalibrationList { calibrations: CacheCalibration[] }
export interface CacheAlertList { alerts: CacheAlert[] }

// PcWindow is the window the page reads: the last 7 or 30 days.
export type PcWindow = '7d' | '30d';
