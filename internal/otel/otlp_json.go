// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"errors"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
)

// errJSONNotBuilt is what encodeJSON answers until task 06 lands.
var errJSONNotBuilt = errors.New("the http/json protocol is not built yet: use http/protobuf")

// encodeJSON encodes req as OTLP JSON (hex trace and span ids). Not built yet (task 06).
func encodeJSON(req *coltracepb.ExportTraceServiceRequest) ([]byte, error) {
	return nil, errJSONNotBuilt
}
