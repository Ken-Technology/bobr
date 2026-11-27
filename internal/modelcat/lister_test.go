// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func TestOpenAILister(t *testing.T) {
	s := fetchService(t, config.Config{})
	v := fakevendor.Start(t)
	v.Key = "sk-test-key"
	v.SetModels(fakevendor.Model{ID: "swift-1"}, fakevendor.Model{ID: "swift-2"})
	lister := listers["openai"](s)

	tg := core.Target{Vendor: "fake-a", Adapter: "openai", BaseURL: v.URL + "/v1/", APIKey: "sk-test-key", Headers: map[string]string{"X-Team": "a"}}
	got, err := lister.List(context.Background(), tg)
	if err != nil {
		t.Fatal(err)
	}
	if want := []core.ListedModel{{ID: "swift-1"}, {ID: "swift-2"}}; !slices.Equal(got, want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	reqs := v.Requests()
	if len(reqs) != 1 || reqs[0].Header.Get("Authorization") != "Bearer sk-test-key" || reqs[0].Header.Get("X-Team") != "a" ||
		reqs[0].Path != "/v1/models" {
		t.Fatalf("requests %+v", reqs)
	}

	tg.KeyHeader = "api-key"
	if _, err := lister.List(context.Background(), tg); err != nil {
		t.Fatalf("the key in key_header: %v", err)
	}
	if h := v.Requests()[1].Header; h.Get("api-key") != "sk-test-key" || h.Get("Authorization") != "" {
		t.Errorf("with key_header: %v", h)
	}

	tg.KeyHeader, tg.APIKey = "", "sk-wrong-key"
	_, err = lister.List(context.Background(), tg)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error(), "sk-wrong-key") {
		t.Fatalf("a wrong key: %v, want HTTP 401 with no key in the text", err)
	}
}

func TestOpenAIListerSkipsBadIDs(t *testing.T) {
	s := fetchService(t, config.Config{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"object":"list","data":[{"id":""},{"id":"a\u0001b"},{"id":"` + strings.Repeat("x", 257) + `"},{"id":"ok-1","owned_by":"x"},` +
			`{"id":"swift 2"},{"id":"swift\u00a02"},{"id":"a\u202eb"},{"id":"a\u200bb"},{"id":"a\ufeffb"}]}`))
	}))
	t.Cleanup(srv.Close)
	got, err := listers["openai"](s).List(context.Background(), core.Target{Vendor: "v", Adapter: "openai", BaseURL: srv.URL})
	if err != nil || !slices.Equal(got, []core.ListedModel{{ID: "ok-1"}}) {
		t.Fatalf("listed %+v %v, want only ok-1", got, err)
	}
}
