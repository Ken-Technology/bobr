// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// sampledSlice starts bobr with the slice registered on fake-a and runs op set on support.reply with args.
func sampledSlice(t *testing.T, args ...string) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	srv.MustCLI(t, append([]string{"op", "set", "support.reply"}, args...)...)
	return srv, a
}

// TestSampledAnswers is acceptance step 9: with buckets 3, six identical sampled calls in a row reach the vendor 3
// times, and the last 3 are hits on the answers the first 3 stored.
func TestSampledAnswers(t *testing.T) {
	srv, a := sampledSlice(t, "--temperature", "0.7", "--cache-response", "on", "--cache-ttl", "1h", "--cache-buckets", "3", "--reason", "t")
	a.Script(fakevendor.Reply{Text: "A"}, fakevendor.Reply{Text: "B"}, fakevendor.Reply{Text: "C"}, fakevendor.Reply{Text: "D"})
	prompt := `{"model":"small-1","messages":[{"role":"user","content":"Write a one-line greeting for Ana"}]}`
	for i := range 6 {
		resp, body := chat(t, srv, "t1", prompt)
		text, _ := openAIText(t, body)
		if i < 3 {
			wantCache(t, resp, "miss", "not_found")
			if want := string(rune('A' + i)); text != want {
				t.Errorf("call %d: text %q, want %q", i+1, text, want)
			}
			continue
		}
		wantCache(t, resp, "hit", "")
		if text != "A" && text != "B" && text != "C" {
			t.Errorf("call %d: text %q, want A, B or C", i+1, text)
		}
	}
	if n := sent(a); n != 3 {
		t.Errorf("fake-a received %d requests, want 3", n)
	}
}

// TestSamplingSharesOneAnswer: sampling on without buckets lets identical sampled calls share one answer.
func TestSamplingSharesOneAnswer(t *testing.T) {
	srv, a := sampledSlice(t, "--temperature", "0.7", "--cache-response", "on", "--cache-sampling", "on", "--reason", "t")
	prompt := `{"model":"small-1","messages":[{"role":"user","content":"Write a one-line greeting for Bo"}]}`
	first, body1 := chat(t, srv, "t1", prompt)
	wantCache(t, first, "miss", "not_found")
	second, body2 := chat(t, srv, "t1", prompt)
	wantCache(t, second, "hit", "")
	text1, _ := openAIText(t, body1)
	text2, _ := openAIText(t, body2)
	if text1 == "" || text1 != text2 {
		t.Errorf("answers %q and %q, want the same text", text1, text2)
	}
	if n := sent(a); n != 1 {
		t.Errorf("fake-a received %d requests, want 1", n)
	}
}

// TestSampledWithoutBucketsBypass: a sampled call with neither sampling nor buckets bypasses the cache.
func TestSampledWithoutBucketsBypass(t *testing.T) {
	srv, a := sampledSlice(t, "--temperature", "0.7", "--cache-response", "on", "--reason", "t")
	prompt := `{"model":"small-1","messages":[{"role":"user","content":"Write a one-line greeting for Cy"}]}`
	for range 2 {
		resp, _ := chat(t, srv, "t1", prompt)
		wantCache(t, resp, "bypass", "sampling")
	}
	if n := sent(a); n != 2 {
		t.Errorf("fake-a received %d requests, want 2", n)
	}
}
