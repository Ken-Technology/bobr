// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The evaluation call of R18: the body of POST /v1/evaluations and the reader of its answer.
import { headerResult, isObject, str } from "./openai.js";
import type { CallInfo, EvalAnswer, EvalItem, EvalQuestion, EvalRequest, EvalResult } from "./types.js";

type Json = Record<string, unknown>;

// num is v when it is a finite number, else undefined.
export function num(v: unknown): number | undefined {
  return typeof v === "number" && Number.isFinite(v) ? v : undefined;
}

// callInfo is the call fields of bobr's headers (R2), through the gateway.
export function callInfo(h: Headers): CallInfo {
  const { callId, vendor, model, variant, costUsd, fellBack } = headerResult(h, "gateway");
  return { callId, vendor, model, variant, costUsd, fellBack, via: "gateway" };
}

function itemBody(it: EvalItem): Json {
  const out: Json = { id: it.id };
  if (it.text !== undefined) out.text = it.text;
  if (it.json !== undefined && it.json !== null) out.json = it.json;
  if (it.parts) {
    out.parts = it.parts.map((p) => {
      const part: Json = { type: p.type };
      if (p.text !== undefined) part.text = p.text;
      if (p.imageUrl !== undefined) part.image_url = p.imageUrl;
      return part;
    });
  }
  return out;
}

function questionBody(q: EvalQuestion): Json {
  const out: Json = { id: q.id, kind: q.kind, instructions: q.instructions };
  if (q.options) out.options = q.options;
  if (q.levels) out.levels = q.levels;
  if (q.criteria !== undefined) out.criteria = q.criteria;
  return out;
}

// evalBody is the body of POST /v1/evaluations (R18): snake_case, and only the fields that are set. The model
// is added with the headers.
export function evalBody(req: EvalRequest): Json {
  const body: Json = { items: req.items.map(itemBody), questions: req.questions.map(questionBody) };
  if (req.context) body.context = req.context;
  if (req.allowAbstain) body.allow_abstain = true;
  if (req.extra !== undefined && req.extra !== null) body.extra = req.extra;
  return body;
}

// readAnswer takes each field only when it has the right JSON type; abstained is true only when it is true.
function readAnswer(a: Json): EvalAnswer {
  const out: EvalAnswer = { question: str(a.question), kind: str(a.kind), abstained: a.abstained === true };
  if (typeof a.boolean === "boolean") out.boolean = a.boolean;
  if (num(a.probability) !== undefined) out.probability = num(a.probability);
  if (typeof a.choice === "string") out.choice = a.choice;
  if (isObject(a.probabilities)) {
    const p: Record<string, number> = {};
    for (const [k, v] of Object.entries(a.probabilities)) if (num(v) !== undefined) p[k] = v as number;
    out.probabilities = p;
  }
  if (num(a.confidence) !== undefined) out.confidence = num(a.confidence);
  if (num(a.score) !== undefined) out.score = num(a.score);
  if (typeof a.level === "string") out.level = a.level;
  if (typeof a.reason === "string") out.reason = a.reason;
  return out;
}

function list(v: unknown): Json[] {
  return Array.isArray(v) ? v.filter(isObject) : [];
}

// tokens is a token count bobr sent, as a whole number of 0 or more; 0 when it is missing or not a number.
function tokens(v: unknown): number {
  return Math.max(0, Math.trunc(num(v) ?? 0));
}

// readEvaluation is R18's evaluation result: each field read with its own type, unknown fields ignored. The usage
// is bobr's: the six token counts behind the cost of a judge that runs through a chat model, and the units.
export function readEvaluation(json: Json, h: Headers): EvalResult {
  const usage = isObject(json.usage) ? json.usage : {};
  return {
    ...callInfo(h),
    id: str(json.id),
    verdicts: list(json.verdicts).map((v) => ({ item: str(v.item), answers: list(v.answers).map(readAnswer) })),
    usage: {
      inputTokens: tokens(usage.input_tokens), cacheReadTokens: tokens(usage.cache_read_tokens),
      cacheWriteTokens: tokens(usage.cache_write_tokens), cacheWriteLongTokens: tokens(usage.cache_write_long_tokens),
      reasoningTokens: tokens(usage.reasoning_tokens), outputTokens: tokens(usage.output_tokens),
      units: num(usage.units) ?? 0, unitKind: str(usage.unit_kind), unitsCounted: usage.units_counted === true,
    },
  };
}
