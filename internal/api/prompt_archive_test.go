// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// promptArchiveSample is three archived versions: two of support/reply-system with no tenant (the first with a
// template no renderer would accept, and a null config), one of tenant acme's.
const promptArchiveSample = `{"name":"support/reply-system","spec":{"type":"text","text":"ARCHIVED one {{name","config":null},"source":"git","origin_at":"2024-01-01T00:00:00Z","origin_by":"ana","external_id":"g-1"}
{"name":"support/reply-system","spec":{"type":"chat","messages":[{"role":"system","content":"ARCHIVED two"}]},"source":"git","origin_at":"2024-02-01T00:00:00Z","external_id":"g-2"}
{"tenant":"acme","name":"support/reply-system","spec":{"type":"text","text":"ARCHIVED acme"},"source":"tool-export","origin_at":"2024-03-01T00:00:00Z","meta":{"id":7},"external_id":"a-1"}
`

// promptArchivePost posts a prompt archive import body and returns the status and decoded answer.
func promptArchivePost(t *testing.T, srv *servertest.Server, query, body string, header ...string) (int, map[string]any) {
	t.Helper()
	resp, raw := srv.Do(t, "POST", "/admin/v1/prompts/archive/import"+query, body,
		append([]string{"Content-Type", "application/x-ndjson"}, header...)...)
	return resp.StatusCode, decode(t, raw)
}

func TestPromptArchiveImportRoute(t *testing.T) {
	srv := servertest.Start(t)
	tail := `,"origin_at":"2024-01-01T00:00:00Z","external_id":"e"}`
	for _, c := range []struct{ body, prefix string }{
		{`{"name":"a","spec":{"type":"html","text":"x"}` + tail, `line 1: spec: type must be "text" or "chat", not "html"`},
		{`{"name":"a","spec":{"type":"chat","messages":[{"role":"tool","content":"x"}]}` + tail, "line 1: spec: messages[0]: role must be"},
		{"\n" + `{"name":"a","spec":{"type":"text","text":"x"},"external_id":"e"}`, "line 2: origin_at is required"},
		{`{"name":"a","version":3,"spec":{"type":"text","text":"x"}` + tail, `line 1: json: unknown field "version"`},
		{`{"name":"Support/A","spec":{"type":"text","text":"x"}` + tail, `line 1: name "Support/A" must be`},
		{`{"name":"a","spec":{"type":"text","text":"x"},"meta":[1]` + tail, "line 1: meta must be a JSON object"},
		{`{"name":"a","spec":{"type":"text","text":"x","config":{"a":1}}` + tail, "line 1: spec: config is not kept in the archive"},
		{`{"name":"a","spec":{"type":"text","text":"x","tags":["t"]}` + tail, "line 1: spec: tags are not kept in the archive"},
		// Two external_ids that differ only in an invalid byte (a Latin-1 export): decoded, both would read as "id-" and U+FFFD.
		{`{"name":"a","spec":{"type":"text","text":"x"},"origin_at":"2024-01-01T00:00:00Z","external_id":"id-` + "\xff\"}\n" +
			`{"name":"a","spec":{"type":"text","text":"x"},"origin_at":"2024-01-01T00:00:00Z","external_id":"id-` + "\xfe\"}",
			"line 1: not valid UTF-8"},
	} {
		status, v := promptArchivePost(t, srv, "", c.body)
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", c.prefix)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	status, v := promptArchivePost(t, srv, "", promptArchiveSample, "Authorization", "Bearer "+reader)
	wantPrefix(t, status, v, http.StatusForbidden, "forbidden", "")

	for _, c := range []struct {
		query             string
		inserted, skipped float64
	}{{"?dry_run=true", 3, 0}, {"", 3, 0}, {"", 0, 3}} {
		status, v := promptArchivePost(t, srv, c.query, promptArchiveSample)
		if status != http.StatusOK || at(v, "inserted") != c.inserted || at(v, "skipped") != c.skipped ||
			at(v, "out_of_order") != 0.0 || at(v, "dry_run") != (c.query != "") {
			t.Fatalf("import %q: %d %v", c.query, status, v)
		}
	}
	var stored string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT string_agg(tenant || ':' || version || ':' || external_id, ' '
		ORDER BY tenant, version) FROM prompt_archive`).Scan(&stored); err != nil || stored != ":1:g-1 :2:g-2 acme:1:a-1" {
		t.Fatalf("stored %q (%v)", stored, err)
	}
	var spec string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT spec::text FROM prompt_archive WHERE external_id = 'g-1'`).
		Scan(&spec); err != nil || spec != `{"text": "ARCHIVED one {{name", "type": "text"}` {
		t.Fatalf("g-1 spec %s (%v), want no config", spec, err)
	}
}

// A meta jsonb would refuse is refused by the line check, before any chunk is written: with it on line 1,001 nothing
// is stored, where the first 1,000 lines would commit and the import answer 500. A number keeps its digits.
func TestPromptArchiveImportMeta(t *testing.T) {
	srv := servertest.Start(t)
	line := func(id, meta string) string {
		return `{"name":"bulk/a","spec":{"type":"text","text":"x"},"origin_at":"2024-01-01T00:00:00Z","meta":` + meta +
			`,"external_id":"` + id + `"}` + "\n"
	}
	var b strings.Builder
	for i := range 1000 {
		b.WriteString(line(fmt.Sprintf("m-%d", i), `{"n":1}`))
	}
	for _, c := range []struct{ meta, prefix string }{
		{`{"a":1e1000000}`, "line 1001: a number cannot be stored"},
		{`{"a":[1e-99999]}`, "line 1001: a number cannot be stored"},
		{`{"a":{"b":0.` + strings.Repeat("1", 70) + `}}`, "line 1001: a number cannot be stored"},
		{`{"a":"x\ud800y"}`, "line 1001: a lone UTF-16 surrogate cannot be stored"},
		{`{"nested":[{"b":"\udfff"}]}`, "line 1001: a lone UTF-16 surrogate cannot be stored"},
	} {
		status, v := promptArchivePost(t, srv, "", b.String()+line("m-bad", c.meta))
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", c.prefix)
	}
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM prompt_archive`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows stored (%v), want 0", n, err)
	}

	meta := `{"a":"x\ud83d\ude00y","id":123456789012345678901234567890,"tiny":1e-300}`
	if status, v := promptArchivePost(t, srv, "", line("s-1", meta)); status != http.StatusOK || at(v, "inserted") != 1.0 {
		t.Fatalf("import of a surrogate pair and a long id: %d %v", status, v)
	}
	var a, id string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT meta->>'a', meta->>'id'
		FROM prompt_archive WHERE external_id = 's-1'`).Scan(&a, &id); err != nil || a != "x\U0001F600y" ||
		id != "123456789012345678901234567890" {
		t.Fatalf("stored meta a %q, id %q (%v)", a, id, err)
	}
}

// Two external_ids that differ only in a lone surrogate would both decode to U+FFFD and read as one id, so the second
// version would be skipped: the prompt archive refuses a lone surrogate anywhere in a line, as the A/B archive does.
func TestPromptArchiveLoneSurrogateIDs(t *testing.T) {
	srv := servertest.Start(t)
	version := func(id string) string {
		return `{"name":"a","spec":{"type":"text","text":"x"},"origin_at":"2024-01-01T00:00:00Z","external_id":"` + id + `"}` + "\n"
	}
	status, v := promptArchivePost(t, srv, "", version(`x\ud800`)+version(`x\udbff`))
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "line 1: a lone UTF-16 surrogate cannot be stored")
	status, v = abArchivePost(t, srv, "", `{"type":"experiment","name":"a","arms":[{"name":"control"}],`+
		`"origin_at":"2024-01-01T00:00:00Z","external_id":"x\ud800"}`)
	wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "line 1: a lone UTF-16 surrogate cannot be stored")
	if n := archiveCount(t, srv, "prompt_archive"); n != 0 {
		t.Fatalf("the prompt archive holds %d versions after the refusal", n)
	}
	// A pair is text like any other: two ids that differ only in theirs are two versions.
	status, v = promptArchivePost(t, srv, "", version(`x\ud83d\ude00`)+version(`x\ud83d\ude01`))
	if status != http.StatusOK || at(v, "inserted") != 2.0 {
		t.Fatalf("two ids with surrogate pairs: %d %v", status, v)
	}
}

// origin_at is kept to the microsecond, as Postgres keeps it, so out_of_order does not depend on where the batches
// split: a version a few nanoseconds older than the one before it, in the same microsecond, is in order whether the
// two are sent in one call or in two.
func TestPromptArchiveImportOriginAtPrecision(t *testing.T) {
	srv := servertest.Start(t)
	line := func(name, id, originAt string) string {
		return `{"name":"` + name + `","spec":{"type":"text","text":"x"},"origin_at":"` + originAt + `","external_id":"` + id + `"}` + "\n"
	}
	first, second := "2024-01-01T00:00:00.0000009Z", "2024-01-01T00:00:00.0000001Z"
	for _, calls := range [][]string{
		{line("one/call", "o-1", first) + line("one/call", "o-2", second)},
		{line("two/calls", "t-1", first), line("two/calls", "t-2", second)},
	} {
		for _, body := range calls {
			if status, v := promptArchivePost(t, srv, "", body); status != http.StatusOK || at(v, "out_of_order") != 0.0 {
				t.Fatalf("import of %d call(s): %d %v", len(calls), status, v)
			}
		}
	}
}

// promptArchiveCLIResult is what bobr prompt archive import --json prints.
type promptArchiveCLIResult struct {
	core.PromptArchiveResult
	Lines int64 `json:"lines"`
}

func TestPromptArchiveImportCLI(t *testing.T) {
	srv := servertest.Start(t)
	dir := t.TempDir()
	var b strings.Builder
	for i := range 7000 { // two batches: 5,000 and 2,000
		fmt.Fprintf(&b, `{"name":"bulk/a","spec":{"type":"text","text":"v%d"},"origin_at":"2024-01-01T00:00:00Z","external_id":"b-%d"}`+"\n", i, i)
	}
	file := filepath.Join(dir, "bulk.ndjson")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args              []string
		inserted, skipped int64
	}{{[]string{"--dry-run"}, 7000, 0}, {nil, 7000, 0}, {nil, 0, 7000}} {
		var r promptArchiveCLIResult
		out := srv.MustCLI(t, append([]string{"prompt", "archive", "import", file, "--json"}, c.args...)...)
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Lines != 7000 || r.Inserted != c.inserted || r.Skipped != c.skipped ||
			r.DryRun != (c.args != nil) {
			t.Fatalf("import %v: %v %s", c.args, err, out)
		}
	}
	var newest int64
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT max(version) FROM prompt_archive WHERE name = 'bulk/a'`).
		Scan(&newest); err != nil || newest != 7000 {
		t.Fatalf("newest version %d (%v), want 7000", newest, err)
	}
	bad := filepath.Join(dir, "bad.ndjson")
	if err := os.WriteFile(bad, []byte(strings.SplitN(promptArchiveSample, "\n", 2)[0]+"\n\n"+`{"name":"a"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := srv.CLI(t, "prompt", "archive", "import", bad); code == 0 || !strings.Contains(stderr, "line 3: ") {
		t.Fatalf("a bad third line: exit %d, stderr %s", code, stderr)
	}
}

// Archived versions of a live prompt's name, and of a name only the archive has, change nothing a caller sees: the
// snapshot, prompt fetch, the registry's version history and the registry's prompt list stay as they were.
func TestPromptArchiveNeverDrivesTraffic(t *testing.T) {
	srv, key := fetchSlice(t)
	const live = "/v1/prompts/support%2Freply-system"
	resp, body := fetchAs(t, srv, key, live, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetch before: %d %s", resp.StatusCode, body)
	}
	before := fetched(t, body)
	history := func() int {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/admin/v1/prompts/support%2Freply-system/versions", "")
		var h struct {
			Versions []json.RawMessage `json:"versions"`
		}
		if err := json.Unmarshal(body, &h); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("versions: %d %s", resp.StatusCode, body)
		}
		return len(h.Versions)
	}
	versions := history()

	only := `{"name":"archived/only","spec":{"type":"text","text":"ARCHIVED only"},"origin_at":"2024-04-01T00:00:00Z","external_id":"o-1"}`
	if status, v := promptArchivePost(t, srv, "", promptArchiveSample+only); status != http.StatusOK || at(v, "inserted") != 4.0 {
		t.Fatalf("import: %d %v", status, v)
	}

	snap, err := srv.Parts.Store.LoadSnapshot(context.Background(), srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	if snap.PromptLatest["support/reply-system"] != before.Version {
		t.Fatalf("snapshot newest support/reply-system %d, want %d", snap.PromptLatest["support/reply-system"], before.Version)
	}
	if _, ok := snap.PromptLatest["archived/only"]; ok {
		t.Fatal("the snapshot holds archived/only")
	}
	for k, p := range snap.Prompts {
		if strings.HasPrefix(k, "archived/only@") || strings.Contains(p.Text, "ARCHIVED") {
			t.Fatalf("snapshot prompt %s holds archived text: %+v", k, p)
		}
	}
	resp, body = fetchAs(t, srv, key, live, "")
	if after := fetched(t, body); resp.StatusCode != http.StatusOK || after.Version != before.Version || after.Hash != before.Hash {
		t.Fatalf("fetch after: %d %+v, want %+v", resp.StatusCode, after, before)
	}
	if resp, body = fetchAs(t, srv, key, "/v1/prompts/archived%2Fonly", ""); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("fetch archived/only: %d %s, want 404", resp.StatusCode, body)
	}
	if n := history(); n != versions {
		t.Fatalf("the registry's history has %d versions, had %d", n, versions)
	}
	if resp, body = srv.Do(t, "GET", "/admin/v1/prompts", ""); resp.StatusCode != http.StatusOK || strings.Contains(string(body), "archived/only") {
		t.Fatalf("prompt list: %d %s", resp.StatusCode, body)
	}
}
