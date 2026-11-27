// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The OCR call of R18: the body of POST /v1/ocr, in Mistral's shape, and the reader of its answer.
import { BobrError } from "./errors.js";
import { callInfo, num } from "./evaluate.js";
import { isObject, str } from "./openai.js";
import type { OcrRequest, OcrResult } from "./types.js";

// ocrBody is the body of POST /v1/ocr (R18): snake_case, and only the fields that are set. The model is added
// with the headers.
export function ocrBody(req: OcrRequest): Record<string, unknown> {
  const d = req.document;
  const document: Record<string, unknown> = { type: d.type };
  if (d.documentUrl) document.document_url = d.documentUrl;
  if (d.imageUrl) document.image_url = d.imageUrl;
  if (d.documentName) document.document_name = d.documentName;
  const body: Record<string, unknown> = { document };
  if (req.pages && req.pages.length > 0) body.pages = req.pages;
  if (req.includeImageBase64) body.include_image_base64 = true;
  return body;
}

// readOcr is R18's OCR result: each page's index, markdown and images (as bobr sent them), and pages_processed
// from usage_info (0 when absent). Each field is read with its own type; unknown fields are ignored. An answer
// without a pages array is not an OCR answer: bad_response, as in the C# and Python SDKs.
export function readOcr(json: Record<string, unknown>, h: Headers): OcrResult {
  if (!Array.isArray(json.pages)) throw new BobrError("bad_response", "bobr's OCR answer has no pages array", 200, { callId: h.get("x-bobr-call-id") ?? "" });
  const pages = json.pages.filter(isObject);
  const info = isObject(json.usage_info) ? json.usage_info : {};
  return {
    ...callInfo(h),
    pages: pages.map((p) => ({ index: num(p.index) ?? 0, markdown: str(p.markdown), images: Array.isArray(p.images) ? p.images.filter(isObject) : [] })),
    pagesProcessed: num(info.pages_processed) ?? 0,
  };
}
