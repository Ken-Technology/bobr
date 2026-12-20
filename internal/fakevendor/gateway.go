// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import "strings"

// GatewayChat is an AI-SDK gateway's answer to a chat call on model small-1, in the shape the gateway sends it on its
// Chat Completions API: an event-stream body for StreamReply.Raw when stream is set, else a JSON body for Reply.Body.
// It reports 12 prompt and 5 completion tokens, and the gateway's provider_metadata sits inside the choice: in
// choices[0].message of an answer, and in choices[0].delta of a stream's last chunk, which also carries the finish
// reason and the usage. Its routing speed, and the model maker's own usage.speed, are speed. "" leaves
// provider_metadata out. The costs in it, the usage's cost and market_cost and the metadata's own, are those of the
// usage at 8 and 40 per million, whatever speed says.
func GatewayChat(stream bool, speed string) string {
	md := ""
	if speed != "" {
		md = `"provider_metadata":{"maker":{"usage":{"input_tokens":12,"output_tokens":5,"service_tier":"standard","speed":"` + speed + `"}},` +
			`"gateway":{"routing":{"originalModelId":"maker/small-1-fast","resolvedProvider":"maker","fallbacksAvailable":[],` +
			`"canonicalSlug":"maker/small-1","finalProvider":"maker","speed":"` + speed + `","modelAttemptCount":1},` +
			`"cost":"0.000296","marketCost":"0.000296","surchargeCost":"0","gatewayCost":"0.000296","generationId":"gen-fake-1",` +
			`"appliedProviderModelVariantSlugs":["fast-mode"]}}`
	}
	const usage = `"usage":{"prompt_tokens":12,"completion_tokens":5,"total_tokens":17,"cost":0.000296,"is_byok":false,` +
		`"prompt_tokens_details":{"cached_tokens":0},"cost_details":{"upstream_inference_cost":0.000296},` +
		`"completion_tokens_details":{"reasoning_tokens":0},"market_cost":0.000296}`
	if !stream {
		message := `{"role":"assistant","content":"Hello from the gateway."`
		if md != "" {
			message += "," + md
		}
		return `{"id":"gen-fake-1","object":"chat.completion","created":1797000000,"model":"small-1","choices":[{"index":0,` +
			`"message":` + message + `},"logprobs":null,"finish_reason":"stop"}],` + usage + `,"system_fingerprint":"fp_fake","generationId":"gen-fake-1"}`
	}
	chunk := func(delta, finish, tail string) string {
		return `data: {"id":"gen-fake-1","object":"chat.completion.chunk","created":1797000000,"model":"small-1",` +
			`"choices":[{"index":0,"delta":{` + delta + `},"logprobs":null,"finish_reason":` + finish + `}]` + tail +
			`,"system_fingerprint":"fp_fake"}` + "\n\n"
	}
	var b strings.Builder
	b.WriteString(chunk(`"role":"assistant"`, "null", ""))
	b.WriteString(chunk(`"content":"Hello from"`, "null", ""))
	b.WriteString(chunk(`"content":" the gateway."`, "null", ""))
	b.WriteString(chunk(md, `"stop"`, ","+usage))
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}
