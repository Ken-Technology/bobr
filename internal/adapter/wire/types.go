// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import "github.com/Ken-Technology/bobr/internal/core"

// Version is the wire protocol version every request carries in VersionHeader.
const Version = "1"

// VersionHeader carries Version on every request bobr sends a wire server.
const VersionHeader = "X-Bobr-Wire"

// Paths is each type's path under a wire vendor's base URL.
var Paths = map[core.OperationType]string{
	core.TypeChat: "/chat", core.TypeEmbedding: "/embed", core.TypeRerank: "/rerank",
	core.TypeTranscription: "/transcribe", core.TypeSpeech: "/speak", core.TypeOCR: "/ocr",
	core.TypeImage: "/image", core.TypeEvaluation: "/evaluate",
}

// StreamPath is the streamed chat path; TypesPath lists what a server serves.
const StreamPath, TypesPath = "/chat/stream", "/types"

// TypeList is the answer to GET /types.
type TypeList struct {
	Types []core.OperationType `json:"types"`
}

// UsageHeader carries a speech answer's usage, compact JSON.
const UsageHeader = "X-Bobr-Wire-Usage"

// TestHeader asks a conforming server for a test answer: "rate_limit" or "slow". bobr never sends it on a call.
const TestHeader = "X-Bobr-Wire-Test"
