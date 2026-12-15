// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "strings"

// Reference is one field of a live object that names another object: where that object is used.
type Reference struct {
	ID      string   `json:"id"`                // "<kind>/<name>#<json pointer>", like "operation/support.reply#/settings/model"
	Kind    Kind     `json:"kind"`              // the object that holds the reference
	Name    string   `json:"name"`              // its name
	Path    string   `json:"path"`              // an RFC 6901 pointer into its spec
	Field   string   `json:"field"`             // the field in words: "model", "variant b model", "match models"
	Role    string   `json:"role"`              // what the field is, as a stable code: "model", "budget_match", "route", ...
	Follows []string `json:"follows,omitempty"` // a project or group default model: "operation/<name>" of each operation that takes it
}

// ReferenceID is a reference's id: "operation/support.reply#/settings/model".
func ReferenceID(kind Kind, name, path string) string { return string(kind) + "/" + name + "#" + path }

// ParseReferenceID splits a reference id. A kind holds no "/", and no name holds "#".
func ParseReferenceID(id string) (kind Kind, name, path string, ok bool) {
	head, path, found := strings.Cut(id, "#")
	k, n, slash := strings.Cut(head, "/")
	if !found || !slash || k == "" || n == "" || !strings.HasPrefix(path, "/") {
		return "", "", "", false
	}
	return Kind(k), n, path, true
}
