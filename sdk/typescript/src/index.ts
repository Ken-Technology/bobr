// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// @bobr-ai/sdk: a thin client for one bobr gateway. See README.md.
export { Bobr } from "./client.js";
export { Batch, BatchJobHandle } from "./batch.js";
export type { BatchAdded, BatchJob, BatchOpen, BatchRow, BatchRowResult, BatchSpec, BatchSubmit } from "./batch.js";
export { BobrError } from "./errors.js";
export { Prompt, Prompts } from "./prompts.js";
export { otlpConfig, retrieval, span, tool, trace } from "./tracing.js";
export type { SpanOptions, SpanType, TraceHandle, TraceOptions } from "./tracing.js";
export type { AuditOptions, Picks, PickList, StoredPick, TenantKey, TenantKeyList, TenantKeyMode, TenantKeys, TenantKeyWrite } from "./tenancy.js";
export type {
  BobrOptions,
  BudgetCheck,
  BudgetCheckBucket,
  BudgetCheckQuery,
  BudgetMark,
  CacheOptions,
  CacheResult,
  CallInfo,
  CallRequest,
  CallResult,
  CallScope,
  EvalAnswer,
  EvalItem,
  EvalPart,
  EvalQuestion,
  EvalRequest,
  EvalResult,
  EvalVerdict,
  LedgerRow,
  Message,
  OcrDocument,
  OcrPage,
  OcrRequest,
  OcrResult,
  OutcomeInput,
  OutcomeResult,
  Price,
  PrivacyNeed,
  ReportResult,
  ResolveQuery,
  Resolved,
  Score,
  ScoreInput,
  ScoreResult,
  DeleteScoreResult,
  ScoreTarget,
  StreamEvent,
  Thinking,
  EvalUsage,
  UnitUsage,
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
