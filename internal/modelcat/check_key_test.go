// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// CheckKey lists a vendor with the new key: taken, refused (401) or not reached, and a vendor bobr cannot
// list is not checked and gets no request.
func TestCheckKey(t *testing.T) {
	s := fetchService(t, config.Config{})
	v := fakevendor.Start(t)
	v.Key = "sk-good-1"
	spec := core.VendorSpec{Adapter: "openai", BaseURL: v.URL + "/v1", KeyRef: "fake-a"}
	ctx := context.Background()

	if checked, err := s.CheckKey(ctx, "demo", "fake-a", spec, "sk-good-1"); err != nil || !checked {
		t.Fatalf("the right key: checked %v, %v", checked, err)
	}
	if reqs := v.Requests(); len(reqs) != 1 || reqs[0].Path != "/v1/models" || reqs[0].Header.Get("Authorization") != "Bearer sk-good-1" {
		t.Fatalf("requests %+v", reqs)
	}

	checked, err := s.CheckKey(ctx, "demo", "fake-a", spec, "sk-bad-2")
	if checked || !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "fake-a refused the key: GET ") ||
		!strings.HasSuffix(err.Error(), "/v1/models: HTTP 401") || strings.Contains(err.Error(), "sk-bad-2") {
		t.Fatalf("a refused key: checked %v, %v", checked, err)
	}

	anth := core.VendorSpec{Adapter: "anthropic", BaseURL: v.URL, KeyRef: "fake-b"}
	_, err = s.CheckKey(ctx, "demo", "fake-b", anth, "sk-bad-2")
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "fake-b refused the key: anthropic list: vendor fake-b: GET ") {
		t.Fatalf("a refused key, anthropic: %v", err)
	}

	down := spec
	down.BaseURL = "http://127.0.0.1:9/v1"
	_, err = s.CheckKey(ctx, "demo", "fake-c", down, "sk-good-1")
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "could not check the key with fake-c: GET http://127.0.0.1:9/v1/models: ") ||
		!strings.HasSuffix(err.Error(), `; send "check": false to store it unchecked`) {
		t.Fatalf("a vendor that does not answer: %v", err)
	}

	for name, spec := range map[string]core.VendorSpec{
		"list off":      {Adapter: "openai", BaseURL: v.URL + "/v1", Catalog: &core.VendorCatalog{List: "off"}},
		"no lister":     {Adapter: "mapped", BaseURL: v.URL},
		"not a header":  {Adapter: "openai", BaseURL: v.URL + "/v1", Auth: core.AuthSigV4},
		"on a platform": {Adapter: "anthropic", BaseURL: v.URL, Platform: "vertex"},
	} {
		before := len(v.Requests())
		checked, err := s.CheckKey(ctx, "demo", "fake-a", spec, "sk-good-1")
		if checked || err != nil || len(v.Requests()) != before {
			t.Errorf("%s: checked %v, %v, %d requests", name, checked, err, len(v.Requests())-before)
		}
	}
}
