// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/respcache"
)

var (
	testKey = []byte("a test key for prompt fingerprints")
	fpT0    = time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	stubSet = core.ComponentHashes{System: 1, Messages: 2, Parameters: 3, Extra: 4, Model: 5}
)

type fpFixedClock struct{ t time.Time }

func (c fpFixedClock) Now() time.Time { return c.t }

// fpKeyed is a fingerprinter keyed with key, with stub component hashes and a clock fixed at at.
func fpKeyed(key []byte, at time.Time) *KeyedFingerprinter {
	return NewFingerprinter(func() hash.Hash { return hmac.New(sha256.New, key) },
		func(*core.Resolved, *core.Request) core.ComponentHashes { return stubSet }, fpFixedClock{at})
}

// fpInput is one call of support.reply on small-1.
func fpInput() core.PlanInput {
	return core.PlanInput{CallID: "0193a000-0000-7000-8000-000000000001", Project: "demo", Tenant: "t1",
		Resolved: &core.Resolved{Operation: "support.reply", Variant: "default", ModelName: "small-1"}}
}

// prose is n bytes of invented words, different for each seed.
func prose(seed string, n int) string {
	words := []string{"zebracorn", "lantern", "meadow", "quartz", "pillow", "orbit", "saffron", "tundra", "ember", "willow"}
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "%s %s-%d ", seed, words[i%len(words)], i)
	}
	return b.String()[:n]
}

func textPart(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

// chatRequest is one system text and one user text.
func chatRequest(system, user string) *core.Request {
	return &core.Request{System: []core.ContentPart{textPart(system)},
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{textPart(user)}}}}
}

// joined is a copy of the serialization's bytes.
func joined(in core.PlanInput, req *core.Request) []byte {
	s := serialize(in.Resolved, req)
	defer s.release()
	return bytes.Clone(s.data)
}

// partEnds are the serialization's part-end offsets, and the indexes of its hinted parts.
func partEnds(in core.PlanInput, req *core.Request) (ends, hinted []int) {
	s := serialize(in.Resolved, req)
	defer s.release()
	return s.ends, s.hinted
}

// markAt is the index of the mark at offset, or -1.
func markAt(fp *core.Fingerprint, offset int) int {
	for i, m := range fp.Marks {
		if m.Offset == offset {
			return i
		}
	}
	return -1
}

func TestFingerprintSharedPrefix(t *testing.T) {
	f, in := fpKeyed(testKey, fpT0), fpInput()
	system := prose("sys", 3000)
	reqA, reqB := chatRequest(system, "A: "+prose("one", 1500)), chatRequest(system, "B: "+prose("two", 1500))
	a, b := f.Fingerprint(context.Background(), in, reqA), f.Fingerprint(context.Background(), in, reqB)

	// The first byte the two serializations differ at: every mark up to it is shared, every one past it is not.
	ja, jb := joined(in, reqA), joined(in, reqB)
	diff := 0
	for diff < len(ja) && diff < len(jb) && ja[diff] == jb[diff] {
		diff++
	}
	ends, _ := partEnds(in, reqA)
	sysEnd := ends[1]
	if diff <= sysEnd {
		t.Fatalf("the serializations differ at %d, inside the system part (ends at %d)", diff, sysEnd)
	}
	sig := markAt(a, sysEnd)
	if sig < 0 || !a.Marks[sig].PartEnd || a.Signature != a.Marks[sig].Hash {
		t.Fatalf("no part-end mark at the system end %d, or the signature is not its hash", sysEnd)
	}
	if a.Signature != b.Signature {
		t.Error("the same system text gives two signatures")
	}
	shared, apart := 0, 0
	for i := range min(len(a.Marks), len(b.Marks)) {
		ma, mb := a.Marks[i], b.Marks[i]
		if ma.Offset != mb.Offset {
			break
		}
		switch {
		case ma.Offset <= diff:
			shared++
			if ma.Hash != mb.Hash {
				t.Errorf("mark %d at %d, before the first different byte %d: hashes differ", i, ma.Offset, diff)
			}
		default:
			apart++
			if ma.Hash == mb.Hash {
				t.Errorf("mark %d at %d, past the first different byte %d: hashes equal", i, ma.Offset, diff)
			}
		}
	}
	if shared <= sig || apart == 0 {
		t.Errorf("%d shared marks (the signature is mark %d) and %d apart: want both sides covered", shared, sig, apart)
	}
	if a.Marks[len(a.Marks)-1].Hash == b.Marks[len(b.Marks)-1].Hash {
		t.Error("the last marks are equal")
	}

	c := f.Fingerprint(context.Background(), in, chatRequest(prose("other", 3000), "A: "+prose("one", 1500)))
	if c.Signature == a.Signature {
		t.Error("a different system text gives the same signature")
	}
}

func TestFingerprintSeedBreaksPrefix(t *testing.T) {
	f := fpKeyed(testKey, fpT0)
	base := func() (core.PlanInput, *core.Request) {
		req := chatRequest(prose("sys", 2000), "hello")
		req.Thinking = core.ThinkingLow
		req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
		return fpInput(), req
	}
	in, req := base()
	want := f.Fingerprint(context.Background(), in, req)
	for name, change := range map[string]func(*core.PlanInput, *core.Request){
		"model":           func(in *core.PlanInput, _ *core.Request) { in.Resolved.ModelName = "small-2" },
		"thinking":        func(_ *core.PlanInput, r *core.Request) { r.Thinking = core.ThinkingHigh },
		"response format": func(_ *core.PlanInput, r *core.Request) { r.ResponseFormat = &core.ResponseFormat{Type: "text"} },
		"registry thinking": func(in *core.PlanInput, _ *core.Request) {
			in.Resolved.Settings.Thinking = core.ThinkingHigh // the registry wins over the request, as sent
		},
	} {
		in, req := base()
		change(&in, req)
		got := f.Fingerprint(context.Background(), in, req)
		if got.Marks[0].Hash == want.Marks[0].Hash || got.Signature == want.Signature {
			t.Errorf("%s: the first mark or the signature did not change", name)
		}
	}
	in, req = base()
	if got := f.Fingerprint(context.Background(), in, req); !reflect.DeepEqual(got, want) {
		t.Error("the same request gives two fingerprints")
	}
}

func TestFingerprintHints(t *testing.T) {
	f, in := fpKeyed(testKey, fpT0), fpInput()
	build := func(hinted bool) *core.Request {
		req := &core.Request{
			System: []core.ContentPart{textPart(prose("rules", 900)), textPart(prose("facts", 900))},
			Messages: []core.Message{
				{Role: core.RoleUser, Content: []core.ContentPart{textPart(prose("ask", 400))}},
				{Role: core.RoleAssistant, Content: []core.ContentPart{textPart(prose("answer", 400))}},
				{Role: core.RoleUser, Content: []core.ContentPart{textPart("and then?")}},
			},
		}
		if hinted {
			req.System[1].Cache = &core.CacheHint{TTLSeconds: 3600}
			req.Messages[1].Content[0].Cache = &core.CacheHint{TTLSeconds: 300}
		}
		return req
	}
	plain, hinted := f.Fingerprint(context.Background(), in, build(false)), f.Fingerprint(context.Background(), in, build(true))
	if !reflect.DeepEqual(plain.Marks, hinted.Marks) || plain.Signature != hinted.Signature {
		t.Error("a hint changed the marks")
	}
	if len(plain.Breakpoints) != 0 {
		t.Errorf("breakpoints with no hint: %+v", plain.Breakpoints)
	}
	ends, _ := partEnds(in, build(true)) // seed, system 1, system 2, three messages
	want := []struct {
		end int
		ttl string
	}{{ends[2], core.CacheTTLLong}, {ends[4], core.CacheTTLShort}}
	if len(hinted.Breakpoints) != len(want) {
		t.Fatalf("breakpoints %+v, want %d", hinted.Breakpoints, len(want))
	}
	for i, w := range want {
		bp := hinted.Breakpoints[i]
		if m := hinted.Marks[bp.Mark]; m.Offset != w.end || !m.PartEnd || bp.TTL != w.ttl {
			t.Errorf("breakpoint %d: mark %+v ttl %s, want the part end %d with %s", i, m, bp.TTL, w.end, w.ttl)
		}
	}
}

// checkMarks checks that the marks are sorted, distinct, within the prompt, and end at its end.
func checkMarks(t *testing.T, fp *core.Fingerprint) {
	t.Helper()
	for i, m := range fp.Marks {
		if m.Offset <= 0 || m.Offset > fp.PromptBytes || (i > 0 && m.Offset <= fp.Marks[i-1].Offset) {
			t.Fatalf("mark %d at %d: not sorted, or outside (0, %d]", i, m.Offset, fp.PromptBytes)
		}
	}
	if last := fp.Marks[len(fp.Marks)-1]; last.Offset != fp.PromptBytes || !last.PartEnd {
		t.Fatalf("the last mark %+v is not the prompt's end %d", last, fp.PromptBytes)
	}
}

func TestFingerprintMarkCounts(t *testing.T) {
	f, in := fpKeyed(testKey, fpT0), fpInput()

	small := f.Fingerprint(context.Background(), in, chatRequest(prose("sys", 7800), "hi"))
	checkMarks(t, small)
	if small.PromptBytes < 7900 || small.PromptBytes > 8100 || len(small.Marks) < 30 || len(small.Marks) > 50 {
		t.Errorf("an 8 KB prompt (%d bytes) has %d marks, want 30 to 50", small.PromptBytes, len(small.Marks))
	}

	big := f.Fingerprint(context.Background(), in, chatRequest(prose("sys", 2_000_000), "hi"))
	checkMarks(t, big)
	if big.PromptBytes < 2_000_000 || len(big.Marks) > MaxMarks {
		t.Errorf("a %d-byte prompt has %d marks, want at most %d", big.PromptBytes, len(big.Marks), MaxMarks)
	}

	req := &core.Request{System: []core.ContentPart{textPart(prose("sys", 500))}}
	for i := range 1000 {
		m := core.Message{Role: core.RoleUser, Content: []core.ContentPart{textPart(fmt.Sprintf("message %d", i))}}
		if i%50 == 49 {
			m.Content[0].Cache = &core.CacheHint{}
		}
		req.Messages = append(req.Messages, m)
	}
	many := f.Fingerprint(context.Background(), in, req)
	checkMarks(t, many)
	if len(many.Marks) > MaxMarks {
		t.Errorf("1000 messages give %d marks, want at most %d", len(many.Marks), MaxMarks)
	}
	ends, hinted := partEnds(in, req)
	if i := markAt(many, ends[1]); i < 0 || many.Marks[i].Hash != many.Signature {
		t.Error("the signature mark is gone")
	}
	if len(many.Breakpoints) != maxHinted {
		t.Errorf("%d breakpoints, want the first %d hinted parts", len(many.Breakpoints), maxHinted)
	}
	for i, bp := range many.Breakpoints {
		end := ends[hinted[i]]
		if bp.Mark < 0 || bp.Mark >= len(many.Marks) || many.Marks[bp.Mark].Offset != end || !many.Marks[bp.Mark].PartEnd {
			t.Errorf("breakpoint %d does not sit on its part's end %d", i, end)
		}
	}
	// The other part ends are thinned to every k-th, not dropped: the seed, the system part, the last part and
	// the first 16 hinted parts are required; k is the others over the room the required leave.
	required := 3 + len(many.Breakpoints)
	others := len(ends) - required
	k := (others + maxPartEnds - required - 1) / (maxPartEnds - required)
	partEndMarks := 0
	for _, m := range many.Marks {
		if m.PartEnd {
			partEndMarks++
		}
	}
	if want := required + others/k; partEndMarks != want {
		t.Errorf("%d part-end marks, want %d: the %d required and one in %d of the %d others", partEndMarks, want, required, k, others)
	}
}

func TestFingerprintNoText(t *testing.T) {
	f, in := fpKeyed(testKey, fpT0), fpInput()
	req := chatRequest("You are zebracorn support. "+prose("sys", 3000), "zebracorn zebracorn, where is my order?")
	req.Tools = []core.Tool{{Name: "zebracorn_lookup", Description: "finds a zebracorn", Schema: json.RawMessage(`{"type":"object"}`)}}
	req.PromptCacheKey = "zebracorn-session"
	fp := f.Fingerprint(context.Background(), in, req)
	out, err := json.Marshal(fp)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("zebracorn")) || bytes.Contains(core.MarksBytes(fp.Marks), []byte("zebracorn")) ||
		bytes.Contains(fp.Parts.Bytes(), []byte("zebracorn")) {
		t.Error("the fingerprint holds the prompt's text")
	}
}

func TestFingerprintKeyed(t *testing.T) {
	in, req := fpInput(), chatRequest(prose("sys", 3000), "hello")
	a := fpKeyed(testKey, fpT0).Fingerprint(context.Background(), in, req)
	b := fpKeyed([]byte("another key"), fpT0).Fingerprint(context.Background(), in, req)
	if a.Signature == b.Signature {
		t.Error("two keys give one signature")
	}
	for i := range a.Marks {
		if a.Marks[i].Hash == b.Marks[i].Hash {
			t.Errorf("mark %d: two keys give one hash", i)
		}
	}
}

func TestFingerprintAffinityAndFields(t *testing.T) {
	f, in := fpKeyed(testKey, fpT0), fpInput()
	withKey := func(key string) *core.Fingerprint {
		req := chatRequest("rules", "hello")
		req.PromptCacheKey = key
		return f.Fingerprint(context.Background(), in, req)
	}
	one, again, other, none := withKey("session-1"), withKey("session-1"), withKey("session-2"), withKey("")
	if one.Affinity == 0 || one.Affinity != again.Affinity || one.Affinity == other.Affinity || none.Affinity != 0 {
		t.Errorf("affinity: %x, again %x, another key %x, none %x", one.Affinity, again.Affinity, other.Affinity, none.Affinity)
	}
	if one.CallID != in.CallID || one.Project != "demo" || one.Operation != "support.reply" || one.Variant != "default" ||
		!one.StartedAt.Equal(fpT0) || one.Parts != stubSet {
		t.Errorf("fields: %+v", one)
	}
	if f.Fingerprint(context.Background(), in, nil) != nil {
		t.Error("a nil request has a fingerprint")
	}
	if f.Fingerprint(context.Background(), core.PlanInput{CallID: in.CallID, Project: "demo"}, chatRequest("a", "b")) != nil {
		t.Error("a call with no resolved config has a fingerprint")
	}
	empty := f.Fingerprint(context.Background(), in, &core.Request{})
	if empty == nil || len(empty.Marks) != 1 || !empty.Marks[0].PartEnd || empty.Signature != empty.Marks[0].Hash {
		t.Errorf("a request with no part: %+v, want the seed's mark alone", empty)
	}
}

// fpRealKeyed is the fingerprint step as wire.go builds it: the response cache's keyer, so the real component hashes.
func fpRealKeyed(t testing.TB) *KeyedFingerprinter {
	t.Helper()
	k, err := respcache.NewKeyer(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return NewFingerprinter(k.NewMAC, k.ComponentHashes, fpFixedClock{fpT0})
}

// fpImage is a data: URI of n base64 bytes, its last one last.
func fpImage(n int, last byte) string {
	b := bytes.Repeat([]byte("QUJD"), n/4+1)[:n]
	b[n-1] = last
	return "data:image/png;base64," + string(b)
}

func TestFingerprintLargeMedia(t *testing.T) {
	f, in := fpRealKeyed(t), fpInput()
	withImage := func(uri string) *core.Request {
		req := chatRequest(prose("sys", 3000), "what is in this picture?")
		req.Messages[0].Content = append(req.Messages[0].Content, core.ContentPart{Type: core.PartImage, ImageURL: uri})
		return req
	}
	reqA, reqB := withImage(fpImage(30<<20, 'A')), withImage(fpImage(30<<20, 'B'))

	// The step stays far inside the planner's 100 ms with a 30 MiB image: the CPU time of the step's thread, so
	// a busy machine that runs something else meanwhile does not fail it, and the best of three runs.
	var a *core.Fingerprint
	took := time.Hour
	for range 3 {
		took = min(took, cpuTime(t, func() { a = f.Fingerprint(context.Background(), in, reqA) }))
	}
	t.Logf("a 30 MiB image: %v of CPU, the best of three", took)
	if took > 50*time.Millisecond {
		t.Errorf("a 30 MiB image fingerprints in %v of CPU, want under 50 ms", took)
	}
	b := f.Fingerprint(context.Background(), in, reqB)
	if a.Marks[len(a.Marks)-1].Hash == b.Marks[len(b.Marks)-1].Hash {
		t.Error("two different images give the same last mark")
	}
	if a.Signature != b.Signature {
		t.Error("two images after the same system text give two signatures")
	}
	if again := f.Fingerprint(context.Background(), in, withImage(fpImage(30<<20, 'A'))); !reflect.DeepEqual(again, a) {
		t.Error("the same image gives two fingerprints")
	}
	if a.PromptBytes > 10_000 {
		t.Errorf("the prompt is %d bytes: the image is in the bytes, not its digest", a.PromptBytes)
	}
	if a.Parts != (core.ComponentHashes{}) {
		t.Errorf("parts %+v over 1 MiB of inline data, want none computed", a.Parts)
	}
	if small := f.Fingerprint(context.Background(), in, withImage(fpImage(1000, 'A'))); small.Parts == (core.ComponentHashes{}) {
		t.Error("a small inline image skips the component hashes")
	}
	if j := joined(in, withImage(fpImage(1000, 'A'))); bytes.Contains(j, []byte("base64")) || !bytes.Contains(j, []byte(`"image_url":"data:crc,1022,`)) {
		t.Errorf("an inline image is not written as its digest: %.200s", j[len(j)-200:])
	}
	if j := joined(in, withImage("https://example.com/a.png")); !bytes.Contains(j, []byte(`"image_url":"https://example.com/a.png"`)) {
		t.Error("an image URL is not written as it is")
	}
}

// BenchmarkFingerprint100KB is the step as wire.go builds it, the real component hashes included.
func BenchmarkFingerprint100KB(b *testing.B) {
	f, in := fpRealKeyed(b), fpInput()
	req := &core.Request{System: []core.ContentPart{textPart(prose("sys", 60_000))}}
	for i := range 20 {
		role := core.RoleUser
		if i%2 == 1 {
			role = core.RoleAssistant
		}
		req.Messages = append(req.Messages, core.Message{Role: role, Content: []core.ContentPart{textPart(prose(fmt.Sprint(i), 2000))}})
	}
	if n := f.Fingerprint(context.Background(), in, req).PromptBytes; n < 100_000 {
		b.Fatalf("the prompt is %d bytes", n)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f.Fingerprint(context.Background(), in, req)
	}
}
