// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/adapter/mapped"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxVendorTestBody is the largest body of the vendor test route: the limit the object write route takes for a spec.
const maxVendorTestBody = 1 << 20

// vendorTest is POST /admin/v1/vendors/{name}/test: it runs a mapped vendor's samples through its mappings, the
// stored spec's or the unsaved one in the body, and answers each sample's mapped request, canonical answer and
// result. It calls no vendor and writes nothing. Role admin: it runs expressions from a spec the caller may send.
func (a *API) vendorTest(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var body struct {
		Type core.OperationType `json:"type"`
		Spec json.RawMessage    `json:"spec"`
	}
	// An empty body is {}.
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxVendorTestBody))
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("the body is larger than %d bytes", maxVendorTestBody))
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := readJSON(w, r, maxVendorTestBody, &body); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
	}

	// The spec is decoded strictly but not through core.DecodeSpec, whose check would turn a failing sample into a
	// 400 instead of a result.
	specJSON := body.Spec
	if len(bytes.TrimSpace(specJSON)) == 0 || string(bytes.TrimSpace(specJSON)) == "null" {
		obj, err := a.p.Store.GetObject(r.Context(), principal(r).Project, core.KindVendor, name)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		specJSON = obj.Spec
	}
	var spec core.VendorSpec
	dec := json.NewDecoder(bytes.NewReader(specJSON))
	dec.DisallowUnknownFields()
	err = dec.Decode(&spec)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("data after the JSON object")
	}
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "spec is not a vendor spec: "+err.Error())
		return
	}

	if spec.Adapter != core.AdapterMapped {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("vendor %s uses adapter %s; only a mapped vendor has samples to test", name, spec.Adapter))
		return
	}
	if _, ok := spec.Mapping[body.Type]; body.Type != "" && !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("vendor %s has no mapping for type %s", name, body.Type))
		return
	}
	results, err := mapped.RunSamples(r.Context(), spec, body.Type)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	all := true
	for _, res := range results {
		all = all && res.Passed
	}
	writeJSON(w, http.StatusOK, struct {
		Vendor  string                `json:"vendor"`
		Passed  bool                  `json:"passed"`
		Samples []mapped.SampleResult `json:"samples"`
	}{name, all, results})
}
