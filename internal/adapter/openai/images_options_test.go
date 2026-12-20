// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// imageAnswerSeq is one answer of an imageScriptServer: a status and a body.
type imageAnswerSeq struct {
	status int
	body   string
}

// imageScriptServer answers its nth request with answers[n], and every request past the last with the last answer.
// It records every body it gets; bodies returns them.
func imageScriptServer(t *testing.T, answers ...imageAnswerSeq) (srv *httptest.Server, bodies func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		a := answers[min(len(got), len(answers)-1)]
		got = append(got, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// imageRefusal is a 400 answer with the given error param, code and message.
func imageRefusal(param, code, msg string) imageAnswerSeq {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error", "param": param, "code": code}})
	return imageAnswerSeq{http.StatusBadRequest, string(b)}
}

// imageAllOptions sets every OpenAI image option, the optional ones included.
var imageAllOptions = core.ImageRequest{Prompt: "p", N: 2, Size: "1024x1024", Quality: "high", Background: "opaque",
	OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "end-user-7"}

// output_compression, moderation, style and user go at the body's top level under their own names; 0 is a
// compression, sent as 0. An edit sends them but style, which OpenAI's edits endpoint does not take.
func TestImageOptionalFieldsSent(t *testing.T) {
	edit := imageAllOptions
	edit.OutputCompression = new(0)
	edit.Images = []core.MediaInput{{URL: "data:image/png;base64,aGk="}}
	for _, c := range []struct {
		name, path, want string
		req              core.ImageRequest
	}{
		{"generation", "/v1/images/generations",
			`{"background":"opaque","model":"m","moderation":"low","n":2,"output_compression":90,"output_format":"jpeg",` +
				`"prompt":"p","quality":"high","size":"1024x1024","style":"vivid","user":"end-user-7"}`, imageAllOptions},
		{"edit", "/v1/images/edits",
			`{"background":"opaque","images":[{"image_url":"data:image/png;base64,aGk="}],"model":"m","moderation":"low","n":2,` +
				`"output_compression":0,"output_format":"jpeg","prompt":"p","quality":"high","size":"1024x1024","user":"end-user-7"}`, edit},
		{"none set", "/v1/images/generations", `{"model":"m","prompt":"p"}`, core.ImageRequest{Prompt: "p"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, got := imageServer(t, 200, nil, imageOK)
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &c.req)
			if err != nil {
				t.Fatal(err)
			}
			r := <-got
			if r.Path != c.path || !imageJSONEqual(t, r.Body, []byte(c.want)) {
				t.Errorf("%s body\n got %s\nwant %s", r.Path, r.Body, c.want)
			}
			// The price facts are the size and quality alone: the options change the bytes, never the price.
			if f := out.Usage.Facts; len(f) > 2 || f[core.FactSize] != c.req.Size || f[core.FactQuality] != c.req.Quality {
				t.Errorf("facts %v", f)
			}
		})
	}
}

// A host that answers 400 or 422 naming an optional field the body holds, anywhere in its body as a whole word in
// any case, gets the call once more without every optional field the body holds: the body bobr sent before it
// passed them on, so a host or a model that refuses one, in whatever error format, serves the call as it did then.
// The second answer is the call's answer, whatever it is. An answer that names none of them, or only one the body
// does not hold, or with another status, ends the call as before.
func TestImageOptionalFieldRefused(t *testing.T) {
	ok := imageAnswerSeq{200, string(imageOK)}
	all := `{"background":"opaque","model":"m","moderation":"low","n":2,"output_compression":90,"output_format":"jpeg",` +
		`"prompt":"p","quality":"high","size":"1024x1024","style":"vivid","user":"end-user-7"}`
	none := `{"background":"opaque","model":"m","n":2,"output_format":"jpeg","prompt":"p","quality":"high","size":"1024x1024"}`
	noStyle := imageAllOptions
	noStyle.Style = ""
	noStyleBody := `{"background":"opaque","model":"m","moderation":"low","n":2,"output_compression":90,"output_format":"jpeg",` +
		`"prompt":"p","quality":"high","size":"1024x1024","user":"end-user-7"}`
	for _, c := range []struct {
		name    string
		req     *core.ImageRequest // nil for imageAllOptions
		answers []imageAnswerSeq
		bodies  []string
		kind    core.ErrorKind // "" for a served call
	}{
		{"OpenAI's form, by param", nil, []imageAnswerSeq{imageRefusal("style", "invalid_value", "no"), ok}, []string{all, none}, ""},
		{"OpenAI's form, by message under any code", nil,
			[]imageAnswerSeq{imageRefusal("", "invalid_request", "user must be at most 64 characters."), ok}, []string{all, none}, ""},
		{"a 422 in OpenAI's form", nil, []imageAnswerSeq{{422, imageRefusal("style", "invalid_value", "no").body}, ok},
			[]string{all, none}, ""},
		{"a string error", nil, []imageAnswerSeq{{400, `{"code":"Client specified an invalid argument","error":"Argument not supported: style"}`}, ok},
			[]string{all, none}, ""},
		{"a 422 detail loc", nil, []imageAnswerSeq{{422, `{"detail":[{"type":"extra_forbidden","loc":["body","moderation"],` +
			`"msg":"Extra inputs are not permitted"}]}`}, ok}, []string{all, none}, ""},
		{"a top-level message in another case", nil, []imageAnswerSeq{{400, `{"message":"Output_Compression is not supported."}`}, ok},
			[]string{all, none}, ""},
		{"a text body", nil, []imageAnswerSeq{{400, `unknown field "user"`}, ok}, []string{all, none}, ""},
		{"a second refusal is the answer", nil, []imageAnswerSeq{imageRefusal("style", "invalid_value", "no"),
			imageRefusal("user", "invalid_value", "no")}, []string{all, none}, core.ErrBadRequest},
		{"another field", nil, []imageAnswerSeq{imageRefusal("quality", "invalid_value", "Invalid value: 'high'.")}, []string{all}, core.ErrBadRequest},
		{"a longer name", nil, []imageAnswerSeq{{400, `{"error":"Unknown parameter: 'end_user', 'output_compression_level', 'stylesheet'."}`}},
			[]string{all}, core.ErrBadRequest},
		{"a field the body does not hold", &noStyle, []imageAnswerSeq{imageRefusal("style", "invalid_value", "no")},
			[]string{noStyleBody}, core.ErrBadRequest},
		{"a moderation block", nil, []imageAnswerSeq{imageRefusal("", "moderation_blocked", "Your request was rejected by the safety system.")},
			[]string{all}, core.ErrRefused},
		{"another status", nil, []imageAnswerSeq{{500, imageRefusal("style", "invalid_value", "no").body}}, []string{all}, core.ErrServer},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, bodies := imageScriptServer(t, c.answers...)
			req := imageAllOptions
			if c.req != nil {
				req = *c.req
			}
			out, err := New(srv.Client()).Image(context.Background(), imageTarget(srv, "m"), &req)
			if c.kind == "" && (err != nil || out == nil || len(out.Images) != 1) {
				t.Fatalf("got %+v, %v; want the image", out, err)
			}
			if ve, isVE := errors.AsType[*core.VendorError](err); c.kind != "" && (!isVE || ve.Kind != c.kind || ve.NotSent) {
				t.Fatalf("got %v, want kind %s", err, c.kind)
			}
			got := bodies()
			if len(got) != len(c.bodies) {
				t.Fatalf("%d requests %q, want %d", len(got), got, len(c.bodies))
			}
			for i := range got {
				if !imageJSONEqual(t, []byte(got[i]), []byte(c.bodies[i])) {
					t.Errorf("request %d\n got %s\nwant %s", i+1, got[i], c.bodies[i])
				}
			}
			if req.User != "end-user-7" || *req.OutputCompression != 90 {
				t.Errorf("the caller's request changed: %+v", req)
			}
		})
	}
}

// A request privacy claim that sets an optional field is sent with its own value, and the caller's is left out:
// the call is neither refused nor sent the caller's value. A claim's other fields still conflict as before.
func TestImageOptionalFieldClaimed(t *testing.T) {
	t.Run("top level", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		tg := imageTarget(srv, "m")
		tg.ExtraBody = map[string]json.RawMessage{"user": json.RawMessage(`"tenant-a"`), "moderation": json.RawMessage(`"auto"`)}
		req := core.ImageRequest{Prompt: "p", OutputCompression: new(90), Moderation: "low", User: "end-user-7"}
		if _, err := New(srv.Client()).Image(context.Background(), tg, &req); err != nil {
			t.Fatal(err)
		}
		want := `{"model":"m","moderation":"auto","output_compression":90,"prompt":"p","user":"tenant-a"}`
		if r := <-got; !imageJSONEqual(t, r.Body, []byte(want)) {
			t.Errorf("body\n got %s\nwant %s", r.Body, want)
		}
	})

	t.Run("under providerOptions", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		tg := providerOptionsTarget(srv, "openai/gpt-image-x")
		tg.ExtraBody = map[string]json.RawMessage{"providerOptions": json.RawMessage(`{"openai": {"outputCompression": 50, "moderation": "auto"}}`)}
		req := core.ImageRequest{Prompt: "p", OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid"}
		if _, err := New(srv.Client()).Image(context.Background(), tg, &req); err != nil {
			t.Fatal(err)
		}
		want := `{"model":"openai/gpt-image-x","prompt":"p","providerOptions":{"openai":{"moderation":"auto","outputCompression":50,` +
			`"outputFormat":"jpeg","style":"vivid"}}}`
		if r := <-got; !imageJSONEqual(t, r.Body, []byte(want)) {
			t.Errorf("body\n got %s\nwant %s", r.Body, want)
		}
	})

	// A refusal never strips the claim's value: a host that names the claimed field alone gets no second request, and
	// one that names a field the caller set gets it again with the claim's value still in.
	t.Run("a refusal keeps the claim's field", func(t *testing.T) {
		claimed := map[string]json.RawMessage{"user": json.RawMessage(`"tenant-a"`)}
		req := core.ImageRequest{Prompt: "p", Style: "vivid", User: "end-user-7"}
		srv, bodies := imageScriptServer(t, imageRefusal("user", "invalid_value", "no"))
		tg := imageTarget(srv, "m")
		tg.ExtraBody = claimed
		_, err := New(srv.Client()).Image(context.Background(), tg, &req)
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrBadRequest {
			t.Fatalf("got %v, want bad_request", err)
		}
		if got, want := bodies(), `{"model":"m","prompt":"p","style":"vivid","user":"tenant-a"}`; len(got) != 1 || !imageJSONEqual(t, []byte(got[0]), []byte(want)) {
			t.Errorf("requests %q, want one\n%s", got, want)
		}

		srv, bodies = imageScriptServer(t, imageRefusal("style", "invalid_value", "no"), imageAnswerSeq{200, string(imageOK)})
		tg = imageTarget(srv, "m")
		tg.ExtraBody = claimed
		if _, err := New(srv.Client()).Image(context.Background(), tg, &req); err != nil {
			t.Fatal(err)
		}
		if got, want := bodies(), `{"model":"m","prompt":"p","user":"tenant-a"}`; len(got) != 2 || !imageJSONEqual(t, []byte(got[1]), []byte(want)) {
			t.Errorf("requests %q, want the second\n%s", got, want)
		}
	})

	t.Run("another field still conflicts", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		tg := imageTarget(srv, "m")
		tg.ExtraBody = map[string]json.RawMessage{"quality": json.RawMessage(`"low"`), "user": json.RawMessage(`"tenant-a"`)}
		_, err := New(srv.Client()).Image(context.Background(), tg, &core.ImageRequest{Prompt: "p", Quality: "high", User: "end-user-7"})
		if !privacyRefused(err) {
			t.Fatalf("got %v, want a privacy refusal", err)
		}
		imageNothingSent(t, got)
	})
}

// With image_options provider_options, output_compression goes as outputCompression under providerOptions.<maker>,
// and moderation and style under their own names, beside outputFormat, while user stays at the top level. A host's
// 400 naming one there, by its name in the body, gets the call again without them. On a model that names no maker
// they are left out, as before, rather than refusing a call that sets no other maker option, and a 400 naming one
// then gets no second request: the body does not hold it.
func TestImageOptionalFieldProviderOptions(t *testing.T) {
	req := core.ImageRequest{Prompt: "p", OutputFormat: "jpeg", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "u"}

	t.Run("sent under the maker", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "openai/gpt-image-x"), &req); err != nil {
			t.Fatal(err)
		}
		want := `{"model":"openai/gpt-image-x","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true},` +
			`"openai":{"moderation":"low","outputCompression":90,"outputFormat":"jpeg","style":"vivid"}},"user":"u"}`
		if r := <-got; string(r.Body) != want {
			t.Errorf("body\n got %s\nwant %s", r.Body, want)
		}
	})

	for name, refusal := range map[string]imageAnswerSeq{
		"refused by its path":    imageRefusal("providerOptions.openai.outputCompression", "invalid_value", "no"),
		"refused by a bare name": {400, `{"error":"Invalid providerOptions: unrecognized key 'style'"}`},
	} {
		t.Run(name, func(t *testing.T) {
			srv, bodies := imageScriptServer(t, refusal, imageAnswerSeq{200, string(imageOK)})
			if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "openai/gpt-image-x"), &req); err != nil {
				t.Fatal(err)
			}
			got := bodies()
			want := `{"model":"openai/gpt-image-x","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true},` +
				`"openai":{"outputFormat":"jpeg"}}}`
			if len(got) != 2 || got[1] != want {
				t.Errorf("requests %q, want the second\n%s", got, want)
			}
		})
	}

	t.Run("a model that names no maker", func(t *testing.T) {
		srv, got := imageServer(t, 200, nil, imageOK)
		alone := core.ImageRequest{Prompt: "p", OutputCompression: new(90), Moderation: "low", Style: "vivid"}
		if _, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "gpt-image-x"), &alone); err != nil {
			t.Fatal(err)
		}
		want := `{"model":"gpt-image-x","prompt":"p","providerOptions":{"gateway":{"disallowPromptTraining":true}}}`
		if r := <-got; string(r.Body) != want {
			t.Errorf("body\n got %s\nwant %s", r.Body, want)
		}
		// With output_format too, the call is refused as before.
		_, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "gpt-image-x"), &req)
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrUnavailable || !ve.NotSent {
			t.Fatalf("got %v, want unavailable, not sent", err)
		}
		imageNothingSent(t, got)
	})

	t.Run("a model that names no maker, refused", func(t *testing.T) {
		srv, bodies := imageScriptServer(t, imageRefusal("output_compression", "invalid_value", "no"), imageAnswerSeq{200, string(imageOK)})
		alone := core.ImageRequest{Prompt: "p", OutputCompression: new(90)}
		_, err := New(srv.Client()).Image(context.Background(), providerOptionsTarget(srv, "gpt-image-x"), &alone)
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrBadRequest {
			t.Fatalf("got %v, want bad_request", err)
		}
		if got := bodies(); len(got) != 1 {
			t.Errorf("requests %q, want one", got)
		}
	})
}

// Through chat, user goes as chat's user field, left out where a host refuses it or a claim sets it, while
// output_compression, moderation and style, which chat has no field for, are left out as before, never refused.
func TestImageChatOptionalFields(t *testing.T) {
	req := core.ImageRequest{Prompt: "p", OutputCompression: new(90), Moderation: "low", Style: "vivid", User: "end-user-7"}
	base := `{"messages":[{"content":[{"text":"p","type":"text"}],"role":"user"}],"modalities":["image","text"],"model":"google/gemini-image-x"`

	t.Run("sent", func(t *testing.T) {
		srv, bodies := imageScriptServer(t, imageAnswerSeq{200, string(chatImageOK)})
		if _, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "google/gemini-image-x", core.Dialect{}), &req); err != nil {
			t.Fatal(err)
		}
		if got, want := bodies(), base+`,"user":"end-user-7"}`; len(got) != 1 || got[0] != want {
			t.Errorf("requests %q, want\n%s", got, want)
		}
	})

	t.Run("refused", func(t *testing.T) {
		srv, bodies := imageScriptServer(t, imageRefusal("user", "invalid_value", "no"), imageAnswerSeq{200, string(chatImageOK)})
		if _, err := New(srv.Client()).Image(context.Background(), chatImageTarget(srv, "google/gemini-image-x", core.Dialect{}), &req); err != nil {
			t.Fatal(err)
		}
		if got := bodies(); len(got) != 2 || got[1] != base+`}` {
			t.Errorf("requests %q, want the second without user", got)
		}
	})

	t.Run("claimed", func(t *testing.T) {
		srv, bodies := imageScriptServer(t, imageAnswerSeq{200, string(chatImageOK)})
		tg := chatImageTarget(srv, "google/gemini-image-x", core.Dialect{})
		tg.ExtraBody = map[string]json.RawMessage{"user": json.RawMessage(`"tenant-a"`)}
		if _, err := New(srv.Client()).Image(context.Background(), tg, &req); err != nil {
			t.Fatal(err)
		}
		if got, want := bodies(), base+`,"user":"tenant-a"}`; len(got) != 1 || got[0] != want {
			t.Errorf("requests %q, want\n%s", got, want)
		}
	})
}

func TestClaimSets(t *testing.T) {
	extra := map[string]json.RawMessage{"user": json.RawMessage(`"u"`), "providerOptions": json.RawMessage(`{"openai":{"outputCompression":5}}`),
		"flag": json.RawMessage(`true`)}
	for _, c := range []struct {
		path []string
		want bool
	}{
		{[]string{"user"}, true}, {[]string{"style"}, false},
		{[]string{"providerOptions", "openai", "outputCompression"}, true},
		{[]string{"providerOptions", "openai", "outputFormat"}, false},
		{[]string{"providerOptions", "google", "outputCompression"}, false},
		{[]string{"flag", "x"}, false},
	} {
		if got := claimSets(extra, c.path); got != c.want {
			t.Errorf("claimSets(%v) = %v, want %v", c.path, got, c.want)
		}
	}
	if claimSets(nil, []string{"user"}) {
		t.Error("claimSets(nil) = true")
	}
}
