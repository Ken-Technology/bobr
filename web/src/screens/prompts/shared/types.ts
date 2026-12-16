// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Short names for the prompt routes' shapes. schema.ts is generated from api/openapi.yaml; the
// prompt screens, the editor and the playground all read their types from here.
import type { components, paths } from '../../../api/schema';

type S = components['schemas'];
type Json<P extends keyof paths, M extends 'get' | 'put' | 'post' | 'delete'> =
  paths[P][M] extends { responses: { 200: { content: { 'application/json': infer T } } } } ? T : never;

export type PromptSpec = S['PromptSpec'];
export type PromptMessage = S['PromptMessage'];
export type PromptVariable = S['PromptVariable'];
export type PromptExample = S['PromptExample'];
export type ResolvedPrompt = S['ResolvedPrompt'];
export type CheckResult = S['CheckResult'];
export type PromptSummary = S['PromptSummary'];
export type PromptBinding = S['PromptBinding'];
export type PromptVersionEntry = S['PromptVersionEntry'];
export type PromptVersionStats = S['PromptVersionStats'];
export type PromptVariableUse = S['PromptVariableUse']; // a variable with each prompt that uses it
export type PromptVariableIn = S['PromptVariableIn'];

// The answers of the prompt routes.
export type Summaries = Json<'/admin/v1/prompts', 'get'>;
export type PromptVersion = Json<'/admin/v1/prompts/{name}', 'get'>; // one version, with its reason, author and labels
export type PromptVersions = Json<'/admin/v1/prompts/{name}/versions', 'get'>;
export type PromptDiff = Json<'/admin/v1/prompts/{name}/diff', 'get'>;
export type PromptStats = Json<'/admin/v1/prompts/{name}/stats', 'get'>;
export type PromptCheck = Json<'/admin/v1/prompts/{name}/check', 'post'>;
export type PromptVariableList = Json<'/admin/v1/prompt-variables', 'get'>; // every variable across prompts
export type LabelMove = Json<'/admin/v1/prompts/{name}/labels/{label}', 'put'>; // the move, or no_change
export type LabelRemove = Json<'/admin/v1/prompts/{name}/labels/{label}', 'delete'>;
export type ObjectWrite = Json<'/admin/v1/objects/{kind}/{name}', 'put'>; // the write, or no_change

// The bodies the screens send.
export type CheckRequest = S['CheckPromptRequest'];
export type LabelRequest = S['SetPromptLabelRequest'];
