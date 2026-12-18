// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// Dialect is how an OpenAI-compatible host differs from OpenAI. "" in a field means the default.
//
// The openai adapter serves every host that speaks Chat Completions. A vendor declares its host's dialect, and a
// route vendor may override it field by field; MergeDialect puts the two together into Target.Dialect.
type Dialect struct {
	// Thinking is the request field that carries the thinking level: reasoning_effort (OpenAI, Azure, xAI, Groq,
	// Fireworks), reasoning (OpenRouter), thinking_type (Zhipu GLM), enable_thinking (Qwen on DashScope),
	// chat_template_kwargs (vLLM, SGLang), or none. The three toggle forms send off for level none and on for
	// any other level.
	Thinking string `json:"thinking,omitempty"` // "" means reasoning_effort
	// StreamUsage is how a stream gets its usage: include_usage (stream_options.include_usage), always (the host
	// sends it unasked), or none (the host refuses stream_options).
	StreamUsage string `json:"stream_usage,omitempty"` // "" means include_usage
	// CostField names a cost the host reports in its usage: openrouter.
	CostField string `json:"cost_field,omitempty"` // "" means none
	// ImageOptions is where an image call's output options go: top_level (the default) or provider_options,
	// providerOptions.<maker> in camelCase as an AI-SDK gateway reads them, the maker being the vendor model
	// before its first "/".
	ImageOptions string `json:"image_options,omitempty"` // "" means top_level
	// ImageAPI is how an image call reaches the host: images (the default, its images endpoint) or chat (Chat
	// Completions with image output, for an image model the host serves only through chat). A host serves most
	// image models on its images endpoint, so this is usually set on a route vendor.
	ImageAPI string `json:"image_api,omitempty"` // "" means images
	// ImageInputs is how an image edit's reference images and mask go in its JSON body: image_url (the default),
	// each as {"image_url": ...}, the references in images, as OpenAI's JSON edit body takes them; or url, each
	// reference as {"url": ...}, one as image and several as images, as xAI takes them, and no mask, which xAI
	// documents none of: an edit with one is refused before it is sent.
	ImageInputs string `json:"image_inputs,omitempty"` // "" means image_url
	// Speed is how a route entry's fast mode (RouteVendor.Speed) reaches the host: provider_options sends
	// providerOptions.gateway.speed, as an AI-SDK gateway reads it, with allowFallbackFromFast false so the host
	// never answers at its standard speed what bobr bills at the fast rate. "" means the host has no fast mode, and
	// the store refuses a fast entry on it.
	Speed string `json:"speed,omitempty"` // "" means none
	// Upstream is how a chat goes to the host: as_asked (a stream when the caller streams, else one request and one
	// answer) or stream (always a stream: a call the caller did not stream is read from the stream to its end and
	// answered whole), for a host that wants every chat streamed.
	Upstream string `json:"upstream,omitempty"` // "" means as_asked
}

const (
	DialectReasoningEffort    = "reasoning_effort"
	DialectReasoning          = "reasoning"
	DialectThinkingType       = "thinking_type"
	DialectEnableThinking     = "enable_thinking"
	DialectChatTemplateKwargs = "chat_template_kwargs"
	DialectNone               = "none" // thinking: send no thinking field; stream_usage: the host refuses stream_options
	DialectIncludeUsage       = "include_usage"
	DialectAlways             = "always"
	DialectOpenRouter         = "openrouter"
	DialectTopLevel           = "top_level"
	DialectProviderOptions    = "provider_options"
	DialectImages             = "images"
	DialectChat               = "chat"
	DialectImageURL           = "image_url"
	DialectURL                = "url"
	DialectAsAsked            = "as_asked"
	DialectStream             = "stream"
)

// MergeDialect merges field by field: the route vendor's field when it is not "", else the vendor's. Either may be nil.
func MergeDialect(vendor, route *Dialect) Dialect {
	var d Dialect
	if vendor != nil {
		d = *vendor
	}
	if route != nil {
		if route.Thinking != "" {
			d.Thinking = route.Thinking
		}
		if route.StreamUsage != "" {
			d.StreamUsage = route.StreamUsage
		}
		if route.CostField != "" {
			d.CostField = route.CostField
		}
		if route.ImageOptions != "" {
			d.ImageOptions = route.ImageOptions
		}
		if route.ImageAPI != "" {
			d.ImageAPI = route.ImageAPI
		}
		if route.ImageInputs != "" {
			d.ImageInputs = route.ImageInputs
		}
		if route.Speed != "" {
			d.Speed = route.Speed
		}
		if route.Upstream != "" {
			d.Upstream = route.Upstream
		}
	}
	return d
}

// ThinkingToggle reports whether Thinking is one of the three on/off forms.
func (d Dialect) ThinkingToggle() bool {
	switch d.Thinking {
	case DialectThinkingType, DialectEnableThinking, DialectChatTemplateKwargs:
		return true
	}
	return false
}

func (d *Dialect) validate(p *problems, field string) {
	switch d.Thinking {
	case "", DialectReasoningEffort, DialectReasoning, DialectThinkingType, DialectEnableThinking, DialectChatTemplateKwargs, DialectNone:
	default:
		p.add(field+".thinking", "must be reasoning_effort, reasoning, thinking_type, enable_thinking, chat_template_kwargs or none, got %q", d.Thinking)
	}
	switch d.StreamUsage {
	case "", DialectIncludeUsage, DialectAlways, DialectNone:
	default:
		p.add(field+".stream_usage", "must be include_usage, always or none, got %q", d.StreamUsage)
	}
	switch d.CostField {
	case "", DialectOpenRouter:
	default:
		p.add(field+".cost_field", "must be openrouter, got %q", d.CostField)
	}
	switch d.ImageOptions {
	case "", DialectTopLevel, DialectProviderOptions:
	default:
		p.add(field+".image_options", "must be top_level or provider_options, got %q", d.ImageOptions)
	}
	switch d.ImageAPI {
	case "", DialectImages, DialectChat:
	default:
		p.add(field+".image_api", "must be images or chat, got %q", d.ImageAPI)
	}
	switch d.ImageInputs {
	case "", DialectImageURL, DialectURL:
	default:
		p.add(field+".image_inputs", "must be image_url or url, got %q", d.ImageInputs)
	}
	switch d.Speed {
	case "", DialectProviderOptions:
	default:
		p.add(field+".speed", "must be provider_options, got %q", d.Speed)
	}
	switch d.Upstream {
	case "", DialectAsAsked, DialectStream:
	default:
		p.add(field+".upstream", "must be as_asked or stream, got %q", d.Upstream)
	}
}
