// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The grant prompts:<entry> against requests that try to write past it: the edge of an exact name and of a prefix,
// names that try to leave the prefix, the kinds and routes it does not open, origins and force, writes outside it,
// and a change key's locked writes on the routes the grant does not open. Each answers 403, or 400 for a name that
// is not a prompt name, and none writes anything.

const (
	grantNeedsChange = "needs the change role; the caller has call"
	grantOutside     = "is outside this key's prompts grants; writing it needs the change role"
	grantLocked      = "prompt support/reply-system is locked; only an admin may change it or its labels"
)

// grantAttempt is one request a key sends and the answer it must get: status, error code, and a part of the error
// message ("" checks no message).
type grantAttempt struct {
	what, key, method, path, body string
	header                        []string
	status                        int
	code, message                 string
}

// grantTry sends each attempt with its key, a reason and an on-behalf-of, and reports every answer that differs.
func grantTry(t *testing.T, srv *servertest.Server, attempts []grantAttempt) {
	t.Helper()
	for _, a := range attempts {
		header := append([]string{"Authorization", "Bearer " + a.key, core.HeaderReason, "x", core.HeaderOnBehalf, "OPS-1"}, a.header...)
		resp, body := srv.Do(t, a.method, a.path, a.body, header...)
		var got struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(body, &got)
		if resp.StatusCode != a.status || got.Error.Code != a.code || !strings.Contains(got.Error.Message, a.message) {
			t.Errorf("%s: %s %s answered %d %s, want %d %s %q", a.what, a.method, a.path, resp.StatusCode, body, a.status, a.code, a.message)
		}
	}
}

// grantPush is a push body with one text prompt per name, and extra fields on each prompt when extra is not "".
func grantPush(extra string, names ...string) string {
	prompts := make([]string, len(names))
	for i, n := range names {
		name, _ := json.Marshal(n)
		prompts[i] = `{"name":` + string(name) + `,"spec":{"type":"text","text":"Hi"}` + extra + `}`
	}
	return `{"prompts":[` + strings.Join(prompts, ",") + `]}`
}

// grantObject is the object route of kind and an escaped name.
func grantObject(kind, escaped string) string {
	return "/admin/v1/objects/" + kind + "/" + escaped
}

// grantLabel is the label route of an escaped name and a label.
func grantLabel(escaped, label string) string {
	return "/admin/v1/prompts/" + escaped + "/labels/" + label
}

const (
	grantPushPath = "/admin/v1/prompts/push"
	grantSpec     = `{"spec":{"type":"text","text":"Hi"}}`
)

func TestPromptsGrantBypasses(t *testing.T) {
	srv, sync, agent, _ := grantStart(t)
	exact := tbNewKey(t, srv, `{"name":"greeting-sync","role":"call","grants":["prompts:greeting"]}`)

	// The exact grant writes its own prompt, through the object route and the push, so the refusals below are the
	// grant's edge and not a key that writes nothing.
	tbStatus(t, srv, http.StatusOK, "PUT", grantObject("prompt", "greeting"), grantSpec,
		"Authorization", "Bearer "+exact, core.HeaderReason, "x")
	tbStatus(t, srv, http.StatusOK, "POST", grantPushPath, `{"prompts":[{"name":"greeting","spec":{"type":"text","text":"Hello"}}]}`,
		"Authorization", "Bearer "+exact, core.HeaderReason, "x")
	before := promoChanges(t, srv)

	put, post, patch, del := "PUT", "POST", "PATCH", "DELETE"
	attempts := []grantAttempt{
		// An exact grant covers that name only.
		{"exact grant, a longer name", exact, put, grantObject("prompt", "greeting-x"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"exact grant, a name under it", exact, put, grantObject("prompt", "greeting%2Fa"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"exact grant, push a longer name", exact, post, grantPushPath, grantPush("", "greeting-x"), nil, 403, "forbidden", "prompt greeting-x " + grantOutside},
		{"exact grant, push a name under it", exact, post, grantPushPath, grantPush("", "greeting/a"), nil, 403, "forbidden", "prompt greeting/a " + grantOutside},
		{"exact grant, label a longer name", exact, put, grantLabel("greeting-x", "staging"), `{"version":1}`, nil, 403, "forbidden", grantNeedsChange},

		// A prefix covers the names under it, not a name that only starts the same, nor the prefix's own name.
		{"prefix, a sibling folder", sync, put, grantObject("prompt", "support-x%2Fa"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"prefix, its bare name", sync, put, grantObject("prompt", "support"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"prefix, push a sibling folder", sync, post, grantPushPath, grantPush("", "support-x/a"), nil, 403, "forbidden", "prompt support-x/a " + grantOutside},
		{"prefix, push its bare name", sync, post, grantPushPath, grantPush("", "support"), nil, 403, "forbidden", "prompt support " + grantOutside},
		{"prefix, label a sibling folder", sync, put, grantLabel("support-x%2Fa", "staging"), `{"version":1}`, nil, 403, "forbidden", grantNeedsChange},

		// Names that try to leave the prefix: the ones that still start with support/ pass the grant and fail as
		// names; the others never pass the grant.
		{"dot-dot in the path", sync, put, grantObject("prompt", "support%2F..%2Fbilling%2Fx"), grantSpec, nil, 400, "invalid", ""},
		{"dot-dot in a push", sync, post, grantPushPath, grantPush("", "support/../billing/x"), nil, 400, "invalid", ""},
		{"dot-dot in a label move", sync, put, grantLabel("support%2F..%2Fbilling%2Fx", "staging"), `{"version":1}`, nil, 400, "invalid", ""},
		{"a trailing space", sync, put, grantObject("prompt", "support%2Ftone%20"), grantSpec, nil, 400, "invalid", ""},
		{"upper case under the prefix", sync, put, grantObject("prompt", "support%2FTone"), grantSpec, nil, 400, "invalid", ""},
		{"an upper-case prefix", sync, put, grantObject("prompt", "SUPPORT%2Ftone"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"a non-ASCII letter", sync, put, grantObject("prompt", "support%2Ft%C3%A9"), grantSpec, nil, 400, "invalid", ""},
		{"a fullwidth slash", sync, put, grantObject("prompt", "support%EF%BC%8Ftone"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"a double-encoded slash", sync, put, grantObject("prompt", "support%252Ftone"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"push upper case", sync, post, grantPushPath, grantPush("", "support/Tone"), nil, 400, "invalid", ""},
		{"push a fullwidth slash", sync, post, grantPushPath, grantPush("", "support／tone"), nil, 400, "invalid", ""},

		// Other kinds and routes stay at their role.
		{"the labels object", sync, put, grantObject("prompt_labels", "support%2Freply-system"), `{"spec":{"labels":{"production":3}}}`, nil, 403, "forbidden", grantNeedsChange},
		{"the kind in upper case", sync, put, grantObject("Prompt", "support%2Ftone"), grantSpec, nil, 403, "forbidden", grantNeedsChange},
		{"a settings write", sync, put, grantObject("settings", "project"), `{"spec":{"prompts":{"locked":[]}}}`, nil, 403, "forbidden", grantNeedsChange},
		{"a settings patch", sync, patch, grantObject("settings", "project"), `{"patch":{"prompts":{"locked":[]}}}`, nil, 403, "forbidden", grantNeedsChange},
		{"a prompt patch", sync, patch, grantObject("prompt", "support%2Freply-system"), `{"patch":{"text":"Hi"}}`, nil, 403, "forbidden", grantNeedsChange},
		{"a prompt delete", sync, del, grantObject("prompt", "support%2Freply-system"), "", nil, 403, "forbidden", grantNeedsChange},
		{"an object revert", sync, post, grantObject("prompt", "support%2Freply-system") + "/revert", "", nil, 403, "forbidden", grantNeedsChange},
		{"a change revert", sync, post, "/admin/v1/changes/1/revert", "", nil, 403, "forbidden", grantNeedsChange},
		{"an apply", sync, post, "/admin/v1/apply", `{}`, nil, 403, "forbidden", grantNeedsChange},
		{"a prompt binding", sync, put, "/admin/v1/operations/support.reply/prompt", `{"prompt":{"name":"support/reply-system"}}`, nil, 403, "forbidden", grantNeedsChange},
		{"a key create", sync, post, "/admin/v1/keys", `{"name":"wider","role":"change","grants":["prompts:legal/"]}`, nil, 403, "forbidden", "needs the admin role; the caller has call"},

		// Origins and force need admin.
		{"origin-at on a write", sync, put, grantObject("prompt", "support%2Ftone"), grantSpec, []string{core.HeaderOriginAt, "2026-01-01T00:00:00Z"}, 403, "forbidden", core.HeaderOriginAt + " needs an admin key"},
		{"origin-by on a write", sync, put, grantObject("prompt", "support%2Ftone"), grantSpec, []string{core.HeaderOriginBy, "someone"}, 403, "forbidden", core.HeaderOriginAt + " needs an admin key"},
		{"origin_at in a push", sync, post, grantPushPath, grantPush(`,"origin_at":"2026-01-01T00:00:00Z"`, "support/tone"), nil, 403, "forbidden", core.HeaderOriginAt + " needs an admin key"},
		{"a forced push", sync, post, grantPushPath, `{"force":true,` + strings.TrimPrefix(grantPush("", "support/tone"), "{"), nil, 403, "forbidden", "force needs an admin key"},
		{"a forced label move", sync, put, grantLabel("support%2Freply-system", "production"), `{"version":3,"force":true}`, nil, 403, "forbidden", "force needs the admin role"},

		// Outside the grant nothing opens, dry run included.
		{"a dry run outside", sync, post, grantPushPath + "?dry_run=true", grantPush("", "support/tone", "billing/a"), nil, 403, "forbidden", "prompt billing/a " + grantOutside},
		{"a prune", sync, post, grantPushPath, `{"prune_prefix":"support/",` + strings.TrimPrefix(grantPush("", "support/tone"), "{"), nil, 403, "forbidden", "a prompts grant does not cover a prune"},
		{"a label move outside", sync, put, grantLabel("legal%2Fterms", "staging"), `{"version":1}`, nil, 403, "forbidden", grantNeedsChange},
		{"a label delete", sync, del, grantLabel("support%2Freply-system", "production"), "", nil, 403, "forbidden", grantNeedsChange},

		// A change key holding the grant: the grant reaches the store's lock rule only on the three routes it opens.
		{"change key, the labels object", agent, put, grantObject("prompt_labels", "support%2Freply-system"), `{"spec":{"labels":{"staging":3}}}`, nil, 403, "forbidden", grantLocked},
		{"change key, a labels patch", agent, patch, grantObject("prompt_labels", "support%2Freply-system"), `{"patch":{"labels":{"staging":2}}}`, nil, 403, "forbidden", grantLocked},
		{"change key, a prompt patch", agent, patch, grantObject("prompt", "support%2Freply-system"), `{"patch":{"text":"Hi"}}`, nil, 403, "forbidden", grantLocked},
		{"change key, a locked prompt outside", agent, put, grantObject("prompt", "legal%2Fterms"), grantSpec, nil, 403, "forbidden",
			"prompt legal/terms is locked; only an admin may change it or its labels"},
	}
	grantTry(t, srv, attempts)

	if after := promoChanges(t, srv); after != before {
		t.Errorf("the refused requests wrote %d change rows", after-before)
	}
	for _, name := range []string{"greeting-x", "greeting/a", "support-x/a", "support", "support/tone", "billing/a", "billing/x", "legal/terms"} {
		if v := grantVersion(t, srv, name); v != 0 {
			t.Errorf("prompt %s exists at v%v after the refusals", name, v)
		}
	}
	if v := grantVersion(t, srv, "support/reply-system"); v != 3 {
		t.Errorf("support/reply-system at v%v, want v3", v)
	}
	if got := promoLabels(t, srv, "support/reply-system"); len(got) != 1 || got["production"] != 1 {
		t.Errorf("labels of support/reply-system: %v, want production on v1 only", got)
	}
}

// A grant key moving the protected label production still runs the checks, through the label route and through a
// push, and the label stays. A move of an unprotected label in the same push shape goes through.
func TestPromptsGrantProtectedLabel(t *testing.T) {
	srv, sync, _, _ := grantStart(t)

	out, errOut, code := cliAs(t, srv, sync, "prompt", "label", "set", "support/reply-system", "production", "--version", "3", "--reason", "ship")
	promoWant(t, "grant key moves production to v3", out, errOut, code, cli.ExitAPI, "check_failed", promoStep9Message)

	var v3 struct {
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal([]byte(promoVersions[2]), &v3); err != nil {
		t.Fatal(err)
	}
	push := func(label string) string {
		return `{"prompts":[{"name":"support/reply-system","spec":` + string(v3.Spec) + `,"labels":["` + label + `"]}]}`
	}
	resp, body := srv.Do(t, "POST", grantPushPath, push("production"), "Authorization", "Bearer "+sync, core.HeaderReason, "ship")
	v := decode(t, body)
	if resp.StatusCode != http.StatusConflict || at(v, "error", "code") != "check_failed" || !sameJSON(t, at(v, "error", "checks"), promoStep9Checks) {
		t.Fatalf("push moving production to v3: %d %s", resp.StatusCode, body)
	}
	if got := promoLabels(t, srv, "support/reply-system"); len(got) != 1 || got["production"] != 1 {
		t.Fatalf("labels after the refused moves: %v, want production on v1 only", got)
	}

	tbStatus(t, srv, http.StatusOK, "POST", grantPushPath, push("staging"), "Authorization", "Bearer "+sync, core.HeaderReason, "stage")
	if got := promoLabels(t, srv, "support/reply-system"); got["staging"] != 3 || got["production"] != 1 {
		t.Fatalf("labels after the staging push: %v", got)
	}
}
