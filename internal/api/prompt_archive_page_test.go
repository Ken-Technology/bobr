// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// promptArchiveBigLines is n archived versions of name, each an import line just under 1 MiB: a 256 KiB spec and
// about 750 KiB of meta, all '<', as prompts with XML tags hold. writeJSON escapes each '<' to six bytes, so
// one such version answers about 6 MB and three answer more than 16 MiB.
func promptArchiveBigLines(name string, n int) string {
	text, pad := strings.Repeat("<", core.MaxPromptTemplateBytes), strings.Repeat("<", 770_000)
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, `{"name":%q,"spec":{"type":"text","text":%q},"origin_at":"2024-01-%02dT00:00:00Z","meta":{"pad":%q},`+
			`"external_id":"big-%d"}`+"\n", name, text, i, pad, i)
	}
	return b.String()
}

// promptArchiveVersionsOf is the versions of a page, in order.
func promptArchiveVersionsOf(p promptArchiveVersionPage) string {
	var out []string
	for _, v := range p.Versions {
		out = append(out, fmt.Sprint(v.Version))
	}
	return strings.Join(out, " ")
}

// A page of archived versions holds at most 16 MiB of JSON, whatever its limit: three versions of about 6 MB answer
// the first two, with next_after at the second, over HTTP and through the MCP tool alike.
func TestPromptArchiveVersionPageBytes(t *testing.T) {
	srv := servertest.Start(t)
	if status, v := promptArchivePost(t, srv, "", promptArchiveBigLines("big/a", 3)); status != http.StatusOK || at(v, "inserted") != 3.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	const path = "/admin/v1/prompts/archive/big%2Fa/versions"
	resp, body := srv.Do(t, "GET", path+"?limit=100", "")
	var first promptArchiveVersionPage
	if err := json.Unmarshal(body, &first); err != nil || resp.StatusCode != http.StatusOK || len(body) > 16<<20 ||
		promptArchiveVersionsOf(first) != "1 2" || first.NextAfter != 2 {
		t.Fatalf("GET %s?limit=100: %d, %d bytes, versions %q, next_after %d (%v)", path, resp.StatusCode, len(body),
			promptArchiveVersionsOf(first), first.NextAfter, err)
	}
	resp, body = srv.Do(t, "GET", path+"?after=2", "")
	var last promptArchiveVersionPage
	if err := json.Unmarshal(body, &last); err != nil || resp.StatusCode != http.StatusOK || promptArchiveVersionsOf(last) != "3" ||
		last.NextAfter != 0 {
		t.Fatalf("GET %s?after=2: %d, versions %q, next_after %d (%v)", path, resp.StatusCode, promptArchiveVersionsOf(last),
			last.NextAfter, err)
	}

	text := mcpText(mcpTool(t, srv, "prompt_history", map[string]any{"name": "big/a", "archived": true}))
	var viaMCP promptArchiveVersionPage
	if err := json.Unmarshal([]byte(text), &viaMCP); err != nil || promptArchiveVersionsOf(viaMCP) != "1 2" || viaMCP.NextAfter != 2 {
		t.Fatalf("prompt_history archived: versions %q, next_after %d (%v)", promptArchiveVersionsOf(viaMCP), viaMCP.NextAfter, err)
	}
}

// bobr prompt history --archived pages through versions too big for one answer of the CLI, which reads at most 64 MiB:
// eleven versions of about 6 MB come in pages, each but the last printing "more: --after <v>".
func TestPromptArchiveHistoryCLIBigVersions(t *testing.T) {
	srv := servertest.Start(t)
	if status, v := promptArchivePost(t, srv, "", promptArchiveBigLines("big/a", 11)); status != http.StatusOK || at(v, "inserted") != 11.0 {
		t.Fatalf("import: %d %v", status, v)
	}
	more, row := regexp.MustCompile(`(?m)^more: --after (\d+)$`), regexp.MustCompile(`(?m)^v(\d+) `)
	var seen []string
	pages := 0
	for after := ""; ; {
		if pages++; pages > 11 {
			t.Fatalf("still paging after 11 pages: %v", seen)
		}
		args := []string{"prompt", "history", "big/a", "--archived"}
		if after != "" {
			args = append(args, "--after", after)
		}
		out := srv.MustCLI(t, args...)
		for _, m := range row.FindAllStringSubmatch(out, -1) {
			seen = append(seen, m[1])
		}
		m := more.FindStringSubmatch(out)
		if m == nil {
			break
		}
		after = m[1]
	}
	if got := strings.Join(seen, " "); got != "1 2 3 4 5 6 7 8 9 10 11" || pages < 2 {
		t.Fatalf("versions %q in %d pages, want 1 to 11 in more than one", got, pages)
	}
}
