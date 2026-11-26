// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// @bobr-ai/sdk: a thin client for one bobr gateway. See README.md.
export { Bobr } from "./client.js";
export { BobrError } from "./errors.js";
export { Prompt, Prompts } from "./prompts.js";
export type { AuditOptions, Picks, PickList, StoredPick, TenantKey, TenantKeyList, TenantKeyMode, TenantKeys, TenantKeyWrite } from "./tenancy.js";
export type {
  BobrOptions,
  BudgetCheck,
  BudgetCheckBucket,
  BudgetCheckQuery,
  BudgetMark,
  CacheOptions,
  CacheResult,
  CallRequest,
  CallResult,
  LedgerRow,
  Message,
  OutcomeInput,
  OutcomeResult,
  Price,
  PrivacyNeed,
  ReportResult,
  ResolveQuery,
  Resolved,
  StreamEvent,
  Thinking,
  Usage,
  VendorEndpoint,
  Variables,
  VariableValue,
  ResolvedPrompt,
  PromptMessage,
  PromptVariable,
  GetPromptOptions,
  PreloadOptions,
} from "./types.js";
