// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Short names for the API's schemas. schema.ts is generated from api/openapi.yaml; never edit it.
import type { components } from './schema';

type S = components['schemas'];

export type Principal = S['Principal'];
export type Health = S['Health'];
export type Status = S['Status'];
export type Role4Key = S['Role4Key'];
export type APIKey = S['APIKey'];
export type KeyBatchResult = S['KeyBatchResult'];
export type Quota = S['Quota'];
export type QuotaRequest = S['QuotaRequest'];
export type QuotaList = S['QuotaList'];
export type QuotaSetResult = S['QuotaSetResult'];
export type ApiObject = S['Object'];
export type Change = S['Change'];
export type ChangeList = S['ChangeList'];
export type WriteResult = S['WriteResult'];
export type NoChange = S['NoChange'];
export type ChangeSet = S['ChangeSet'];
export type ChangeSetWrite = S['ChangeSetWrite'];
export type ChangeSetWriteItem = S['ChangeSetWriteItem'];
export type ChangeSetResult = S['ChangeSetResult'];
export type ChangeSetDetail = S['ChangeSetDetail'];
export type ChangeSetList = S['ChangeSetList'];
export type CallRow = S['CallRow'];
export type CallList = S['CallList'];
export type CallDetail = S['CallDetail'];
export type CaptureText = S['CaptureText'];
export type SpendRow = S['SpendRow'];
export type SpendReport = S['SpendReport'];
export type Usage = S['Usage'];
export type OperationSpec = S['OperationSpec'];
export type ModelSpec = S['ModelSpec'];
export type VendorSpec = S['VendorSpec'];
export type GroupSpec = S['GroupSpec'];
export type OverrideSpec = S['OverrideSpec'];
export type SettingsSpec = S['SettingsSpec'];
export type Settings = S['Settings'];
export type Variant = S['Variant'];
export type Tier = S['Tier'];
export type RouteVendor = S['RouteVendor'];
export type ThinkingLevel = S['ThinkingLevel'];
export type ThinkingLevels = S['ThinkingLevels'];
export type ModelThinking = S['ModelThinking'];
export type Kind = S['Kind'];
export type ObjectKind = S['ObjectKind'];
export type Reference = S['Reference'];
export type ReferenceList = S['ReferenceList'];
export type ExportDocument = S['ExportDocument'];
