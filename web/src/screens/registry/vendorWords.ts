// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The vendor form's words: how a vendor signs its calls, where it runs, what each dialect value sends, and the
// levels of a privacy claim. The values are the API's (VendorSpec, Dialect and VendorPrivacy in api/openapi.yaml,
// and docs/adapters/dialects-and-presets.md); the words are what a person reads.
import type { VendorSpec } from '../../api/types';
import { NOT_SET } from '../../ui/form';
import type { VendorPrivacy } from './registry';

type Dialect = NonNullable<VendorSpec['dialect']>;

export const AUTH_WORDS: Record<string, string> = { header: 'Header', aws_sigv4: 'AWS Signature V4', google_service_account: 'Google service account' };
export const PLATFORM_WORDS: Record<string, string> = { ai_studio: 'AI Studio', vertex: 'Vertex AI' };

// PLATFORMS are the platforms of each adapter that runs on more than one; '' is the maker's own API.
export const PLATFORMS: Record<string, [string, string][]> = {
  gemini: [['ai_studio', PLATFORM_WORDS.ai_studio], ['vertex', PLATFORM_WORDS.vertex]],
  anthropic: [['', 'Anthropic API'], ['vertex', PLATFORM_WORDS.vertex]],
};

// DIALECT is each dialect field's values with their words, the default first. An empty value sends nothing.
export const DIALECT: Record<keyof Dialect, [string, string][]> = {
  thinking: [
    ['reasoning_effort', 'Reasoning effort level'], ['reasoning', 'Reasoning object'], ['thinking_type', 'Thinking type, on or off'],
    ['enable_thinking', 'Enable thinking, on or off'], ['chat_template_kwargs', 'Chat template arguments, on or off'],
    ['none', 'None: no thinking field'],
  ],
  stream_usage: [['include_usage', 'Asked for in stream options'], ['always', 'Sent by the host unasked'], ['none', 'None: the host refuses stream options']],
  cost_field: [['', NOT_SET], ['openrouter', 'OpenRouter cost']],
  image_options: [['top_level', "At the body's top level"], ['provider_options', 'Under providerOptions, per model maker']],
  image_api: [['images', 'The images endpoint'], ['chat', 'Chat completions with image output']],
  image_inputs: [['image_url', 'As image URL objects'], ['url', 'As URL objects, with no mask']],
  speed: [['', `${NOT_SET}: the host has no fast mode`], ['provider_options', 'In providerOptions.gateway']],
  upstream: [['as_asked', 'A stream when the caller streams'], ['stream', 'Always a stream, answered whole when not streamed']],
};

export const DIALECT_LABEL: Record<keyof Dialect, string> = {
  thinking: 'Thinking field', stream_usage: 'Stream usage', cost_field: 'Cost field', image_options: 'Image options', image_api: 'Image API',
  image_inputs: 'Image inputs', speed: 'Fast mode', upstream: 'Chat upstream',
};

export type ClaimLevel = NonNullable<VendorPrivacy['zdr']>;

// CLAIM_LEVELS are the levels of a privacy claim, in words.
export const CLAIM_LEVELS: [ClaimLevel, string][] = [
  ['', 'Not declared'],
  ['account', "Account: every call on the operator's account"],
  ['request', 'On request: asked for on each call that needs it'],
];
