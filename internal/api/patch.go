// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// patchObject changes part of an object: PATCH /admin/v1/objects/{kind}/{name}
// with {"patch": <JSON merge patch>, "expected_version": <optional>}. Without
// expected_version the write expects the version it read, so a write that lands
// in between answers conflict.
func (a *API) patchObject(w http.ResponseWriter, r *http.Request) {
	in, ok := a.objectWrite(w, r)
	if !ok {
		return
	}
	var body struct {
		Patch           json.RawMessage `json:"patch"`
		ExpectedVersion *int64          `json:"expected_version"`
	}
	if err := readJSON(w, r, 1<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if p := bytes.TrimSpace(body.Patch); len(p) == 0 || p[0] != '{' {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "patch must be a JSON object")
		return
	}
	live, err := a.p.Store.GetObject(r.Context(), in.Project, in.Kind, in.Name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	merged, err := mergePatch(live.Spec, body.Patch)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if core.NeedsAdmin(in.Kind, live.Spec, merged) && principal(r).Role != core.RoleAdmin {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden",
			fmt.Sprintf("this change to %s %s needs the admin role", in.Kind, in.Name))
		return
	}
	in.Spec, in.ExpectedVersion = merged, body.ExpectedVersion
	if in.ExpectedVersion == nil {
		in.ExpectedVersion = &live.Version
	}
	a.writeObject(w, r, in)
}

// mergePatch applies patch to target as a JSON merge patch (RFC 7396): a member
// set to null is removed, an object merges into an object, and anything else
// replaces the target. Numbers keep their text.
func mergePatch(target, patch json.RawMessage) (json.RawMessage, error) {
	decode := func(raw json.RawMessage) (any, error) {
		if isJSONNull(raw) {
			return nil, nil
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		err := dec.Decode(&v)
		return v, err
	}
	t, err := decode(target)
	if err != nil {
		return nil, fmt.Errorf("the stored spec is not JSON: %v", err)
	}
	p, err := decode(patch)
	if err != nil {
		return nil, fmt.Errorf("patch is not JSON: %v", err)
	}
	var merge func(t, p any) any
	merge = func(t, p any) any {
		pm, ok := p.(map[string]any)
		if !ok {
			return p
		}
		tm, ok := t.(map[string]any)
		if !ok {
			tm = map[string]any{}
		}
		for k, v := range pm {
			if v == nil {
				delete(tm, k)
			} else {
				tm[k] = merge(tm[k], v)
			}
		}
		return tm
	}
	return json.Marshal(merge(t, p))
}

// isJSONNull reports whether raw is empty or the JSON null.
func isJSONNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || string(t) == "null"
}
