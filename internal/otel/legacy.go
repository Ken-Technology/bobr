// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"

// applyLegacy adds gen_ai.system and the older usage names beside the current ones.
// Not built yet (task 06): it adds nothing.
func applyLegacy(spans []*tracepb.Span) {}
