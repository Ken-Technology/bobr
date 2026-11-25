// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package core is a fixture of the registry page's tests: two registry kinds and two change-only kinds.
package core

import "encoding/json"

// Kind is the kind of a registry object.
type Kind string

const (
	KindA      Kind = "a" // the first kind
	KindB      Kind = "b"
	KindKey    Kind = "key"
	KindSecret Kind = "secret"
)

// AllKinds lists the registry kinds.
var AllKinds = []Kind{
	KindA,
	KindB,
}

// DecodeSpec unmarshals a spec into the struct of its kind.
func DecodeSpec(kind Kind, spec json.RawMessage) (any, error) {
	var v any
	switch kind {
	case KindA:
		v = new(ASpec)
	case KindB:
		v = &BSpec{}
	default:
		return nil, nil
	}
	return v, json.Unmarshal(spec, v)
}
