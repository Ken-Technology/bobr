// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// testCheckCalls counts the calls of the testcheck adapter's Check.
var testCheckCalls atomic.Int64

// The test adapters and auth modes register once, from init, as an adapter package does.
func init() {
	// A type and an auth mode added before the adapter registers are kept and applied when it does.
	AddAdapterType("testpending", TypeOCR)
	AddAdapterType("testpending", TypeOCR)
	AddAdapterAuth("testpending", "testplain")
	RegisterAdapter(AdapterInfo{Name: "testpending", Types: []OperationType{TypeChat}})

	RegisterAdapter(AdapterInfo{Name: "testrepeat", Types: []OperationType{TypeChat, TypeOCR, TypeChat},
		Auth: []string{"testplain", AuthHeader, "testplain"}})
	RegisterAdapter(AdapterInfo{Name: "testeval", Types: []OperationType{TypeEvaluation}})
	RegisterAdapter(AdapterInfo{Name: "testxi", Types: []OperationType{TypeSpeech}, KeyHeader: "xi-api-key"})
	RegisterAdapter(AdapterInfo{Name: "testserved", Types: []OperationType{TypeChat},
		Served: func(VendorSpec) []OperationType { return []OperationType{TypeOCR, TypeImage} }})
	RegisterAdapter(AdapterInfo{Name: "testcloud", Types: []OperationType{TypeChat},
		Auth: []string{AuthSigV4, AuthGoogleServiceAccount}})
	RegisterAdapter(AdapterInfo{Name: "testgoogle", Types: []OperationType{TypeChat}, KeyHeader: "x-goog-api-key",
		Auth: []string{AuthGoogleServiceAccount}})
	RegisterAdapter(AdapterInfo{Name: "testcheck", Types: []OperationType{TypeChat},
		Check: func(spec VendorSpec) error {
			testCheckCalls.Add(1)
			if strings.HasSuffix(spec.BaseURL, "/v2") {
				return nil
			}
			return errors.New("base_url: the testcheck host serves /v2 only; query.v: must be 2")
		}})

	// Tasks 17 and 18 register these two from their own packages; core's tests need them known.
	if !KnownAuth(AuthSigV4) {
		RegisterAuth(AuthSigV4, nil)
	}
	if !KnownAuth(AuthGoogleServiceAccount) {
		RegisterAuth(AuthGoogleServiceAccount, nil)
	}
	RegisterAuth("testplain", nil)
	RegisterAuth("testjson", func(_ VendorSpec, value []byte) ([]byte, error) {
		var out bytes.Buffer
		if err := json.Compact(&out, value); err != nil {
			return nil, errors.New("the secret must be JSON")
		}
		return out.Bytes(), nil
	})
}

func TestAdaptersRegistry(t *testing.T) {
	openai, ok := LookupAdapter("openai")
	if !ok || !slices.Equal(openai.Types, []OperationType{TypeChat, TypeEmbedding, TypeRerank}) || !openai.Dialects ||
		openai.KeyHeader != "" || !slices.Equal(openai.Auth, []string{AuthHeader}) || openai.Check == nil {
		t.Errorf("openai = %+v, %v", openai, ok)
	}
	anthropic, ok := LookupAdapter("anthropic")
	if !ok || !slices.Equal(anthropic.Types, []OperationType{TypeChat}) || anthropic.Dialects ||
		anthropic.KeyHeader != "x-api-key" || !slices.Equal(anthropic.Auth, []string{AuthHeader}) || anthropic.Check == nil {
		t.Errorf("anthropic = %+v, %v", anthropic, ok)
	}
	if !KnownAdapter("openai") || !KnownAdapter("anthropic") || KnownAdapter("nope") || KnownAdapter("") {
		t.Error("KnownAdapter knows only registered names")
	}
	if _, ok := LookupAdapter("nope"); ok {
		t.Error("LookupAdapter found an adapter that is not registered")
	}

	// AddAdapterType before RegisterAdapter (in init) and after it both land, each once.
	AddAdapterType("testpending", TypeImage)
	AddAdapterType("testpending", TypeImage)
	AddAdapterType("testpending", TypeChat)
	AddAdapterAuth("testpending", AuthSigV4)
	AddAdapterAuth("testpending", AuthSigV4)
	pending, _ := LookupAdapter("testpending")
	if !slices.Equal(pending.Types, []OperationType{TypeChat, TypeOCR, TypeImage}) {
		t.Errorf("testpending types = %v, want chat, ocr, image", pending.Types)
	}
	if !slices.Equal(pending.Auth, []string{AuthHeader, "testplain", AuthSigV4}) {
		t.Errorf("testpending auth = %v, want header, testplain, aws_sigv4", pending.Auth)
	}
	// RegisterAdapter keeps each type and auth mode once, in the order first given.
	repeat, _ := LookupAdapter("testrepeat")
	if !slices.Equal(repeat.Types, []OperationType{TypeChat, TypeOCR}) || !slices.Equal(repeat.Auth, []string{"testplain", AuthHeader}) {
		t.Errorf("testrepeat = types %v, auth %v; want chat, ocr and testplain, header", repeat.Types, repeat.Auth)
	}

	// ListAdapters is sorted by name and holds every registered adapter.
	var names []string
	for _, info := range ListAdapters() {
		names = append(names, info.Name)
	}
	if !slices.IsSorted(names) || !slices.Contains(names, "openai") || !slices.Contains(names, "anthropic") || !slices.Contains(names, "testeval") {
		t.Errorf("ListAdapters names = %v", names)
	}

	// A caller cannot change the registry through a returned copy.
	got, _ := LookupAdapter("openai")
	got.Types[0] = TypeVideo
	got.Types = append(got.Types, TypeSpeech)
	got.Auth[0] = "changed"
	listed := ListAdapters()
	for i := range listed {
		if len(listed[i].Types) > 0 {
			listed[i].Types[0] = TypeVideo
		}
	}
	again, _ := LookupAdapter("openai")
	if !slices.Equal(again.Types, []OperationType{TypeChat, TypeEmbedding, TypeRerank}) || !slices.Equal(again.Auth, []string{AuthHeader}) {
		t.Errorf("openai after changing copies = %+v", again)
	}

	// RegisterAdapter panics on a repeated name, a bad name and an unknown type; AddAdapterType on an unknown type;
	// AddAdapterAuth on an empty mode.
	for name, f := range map[string]func(){
		"repeated name":  func() { RegisterAdapter(AdapterInfo{Name: "openai"}) },
		"bad name":       func() { RegisterAdapter(AdapterInfo{Name: "Not Valid"}) },
		"empty name":     func() { RegisterAdapter(AdapterInfo{}) },
		"unknown type":   func() { RegisterAdapter(AdapterInfo{Name: "testbadtype", Types: []OperationType{"telepathy"}}) },
		"add unknown":    func() { AddAdapterType("openai", "telepathy") },
		"add empty auth": func() { AddAdapterAuth("openai", "") },
	} {
		if !panics(f) {
			t.Errorf("%s: no panic", name)
		}
	}
	if KnownAdapter("testbadtype") {
		t.Error("an adapter whose registration panicked is registered")
	}

	// ServedTypes uses Served when it is set, else Types, and is nil for an unknown adapter.
	if got := ServedTypes(VendorSpec{Adapter: "testserved"}); !slices.Equal(got, []OperationType{TypeOCR, TypeImage}) {
		t.Errorf("ServedTypes(testserved) = %v, want Served's ocr, image", got)
	}
	if got := ServedTypes(VendorSpec{Adapter: "anthropic"}); !slices.Equal(got, []OperationType{TypeChat}) {
		t.Errorf("ServedTypes(anthropic) = %v", got)
	}
	if got := ServedTypes(VendorSpec{Adapter: "nope"}); got != nil {
		t.Errorf("ServedTypes(nope) = %v, want nil", got)
	}
}

// adaptersTranscriber is a test optional interface.
type adaptersTranscriber interface{ Transcribe() string }

// adaptersBase is an adapter that serves nothing.
type adaptersBase struct{}

func (adaptersBase) Name() string { return "base" }
func (adaptersBase) Chat(context.Context, Target, *Request) (*Response, error) {
	return nil, ErrUnsupported
}
func (adaptersBase) ChatStream(context.Context, Target, *Request) (Stream, error) {
	return nil, ErrUnsupported
}
func (adaptersBase) Embed(context.Context, Target, *EmbedRequest) (*EmbedResponse, error) {
	return nil, ErrUnsupported
}
func (adaptersBase) Rerank(context.Context, Target, *RerankRequest) (*RerankResponse, error) {
	return nil, ErrUnsupported
}

// adaptersWithT implements the optional interface.
type adaptersWithT struct {
	adaptersBase
	tag string
}

func (a adaptersWithT) Transcribe() string { return a.tag }

// adaptersWrapper hides its inner adapter's optional interfaces, as sessionpin.CacheKeys does.
type adaptersWrapper struct {
	adaptersBase
	inner Adapter
}

func (w adaptersWrapper) Unwrap() Adapter { return w.inner }

// adaptersWrapperWithT is a wrapper that implements the optional interface itself.
type adaptersWrapperWithT struct {
	adaptersWrapper
	tag string
}

func (w adaptersWrapperWithT) Transcribe() string { return w.tag }

func TestAdaptersAdapterAs(t *testing.T) {
	inner := adaptersWithT{tag: "inner"}
	wrap := func(ad Adapter, levels int) Adapter {
		for range levels {
			ad = adaptersWrapper{inner: ad}
		}
		return ad
	}
	for _, c := range []struct {
		name string
		ad   Adapter
		want string // "" means not found
	}{
		{"direct", inner, "inner"},
		{"one wrapper", wrap(inner, 1), "inner"},
		{"three wrappers", wrap(inner, 3), "inner"},
		{"eight wrappers", wrap(inner, 8), "inner"},
		{"nine wrappers", wrap(inner, 9), ""},
		{"the wrapper's own wins", adaptersWrapperWithT{adaptersWrapper: adaptersWrapper{inner: inner}, tag: "outer"}, "outer"},
		{"the outermost match wins", wrap(adaptersWrapperWithT{adaptersWrapper: adaptersWrapper{inner: inner}, tag: "middle"}, 2), "middle"},
		{"no implementation", adaptersBase{}, ""},
		{"no implementation behind a wrapper", wrap(adaptersBase{}, 2), ""},
		{"a wrapper around nil", adaptersWrapper{}, ""},
		{"nil", nil, ""},
	} {
		got, ok := AdapterAs[adaptersTranscriber](c.ad)
		if ok != (c.want != "") || (ok && got.Transcribe() != c.want) {
			t.Errorf("%s: AdapterAs = %v, %v, want %q", c.name, got, ok, c.want)
		}
	}
	// A concrete type is found the same way.
	if got, ok := AdapterAs[adaptersWithT](wrap(inner, 2)); !ok || got.tag != "inner" {
		t.Errorf("AdapterAs[adaptersWithT] = %v, %v", got, ok)
	}
}

func TestAdaptersAuthModes(t *testing.T) {
	for _, mode := range []string{"", AuthHeader, "testjson", "testplain", AuthSigV4, AuthGoogleServiceAccount} {
		if !KnownAuth(mode) {
			t.Errorf("KnownAuth(%q) = false", mode)
		}
	}
	if KnownAuth("x") || KnownAuth("Header") {
		t.Error("KnownAuth knows a mode that is not registered")
	}

	value := []byte(` { "a" : 1 } `)
	for _, mode := range []string{"", AuthHeader, "testplain"} {
		got, err := CheckSecret(VendorSpec{Auth: mode}, value)
		if err != nil || !bytes.Equal(got, value) {
			t.Errorf("CheckSecret(%q) = %q, %v, want the value unchanged", mode, got, err)
		}
	}
	if got, err := CheckSecret(VendorSpec{Auth: "testjson"}, value); err != nil || string(got) != `{"a":1}` {
		t.Errorf("CheckSecret(testjson) = %q, %v, want the compact JSON", got, err)
	}
	if _, err := CheckSecret(VendorSpec{Auth: "testjson"}, []byte("not json")); err == nil || err.Error() != "the secret must be JSON" {
		t.Errorf("CheckSecret(testjson, bad) = %v, want the check's error", err)
	}
	_, err := CheckSecret(VendorSpec{Auth: "x"}, value)
	if err == nil || err.Error() != "auth mode x is not built" || !errors.Is(err, ErrInvalid) {
		t.Errorf("CheckSecret(x) = %v, want %q wrapping ErrInvalid", err, "auth mode x is not built")
	}

	for name, f := range map[string]func(){
		"empty":    func() { RegisterAuth("", nil) },
		"header":   func() { RegisterAuth(AuthHeader, nil) },
		"repeated": func() { RegisterAuth("testjson", nil) },
	} {
		if !panics(f) {
			t.Errorf("RegisterAuth %s: no panic", name)
		}
	}
}

// panics reports whether f panics.
func panics(f func()) (did bool) {
	defer func() { did = recover() != nil }()
	f()
	return false
}
