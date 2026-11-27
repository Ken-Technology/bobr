// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"cache", "explain"},
		Summary: "Explain one call's cache outcome: the response cache's status and nearest entry, " +
			"and why the vendor's prompt cache read what it did. For what lost cache hits across calls, see bobr explain cache",
		Args: []Arg{{Name: "call-id", Kind: ArgString, Positional: true, Required: true,
			Help: "the call id, from X-Bobr-Call-Id"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("call-id")) + "/cache"}, nil
		},
		Print: printCacheExplain,
	})
}

// printCacheExplain prints a core.CacheExplanation: the call, the response cache's status and reason and its nearest
// entry on a miss, then the prompt cache's vendor, read and modeled tokens, cause and previous call. Positions,
// counts, ids and reasons only: the answer holds no text.
func printCacheExplain(w io.Writer, body []byte) error {
	var ans core.CacheExplanation
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "call %s\n", ans.CallID)
	rc := ans.ResponseCache
	fmt.Fprintf(&b, "response cache: %s", rc.Status)
	if rc.Reason != "" {
		fmt.Fprintf(&b, " (%s)", rc.Reason)
	}
	b.WriteString("\n")
	if n := rc.Nearest; n != nil {
		differs := "nothing"
		if len(n.Differs) > 0 {
			differs = strings.Join(n.Differs, ", ")
		}
		fmt.Fprintf(&b, "  nearest entry: %s, stored %s, differs: %s\n", n.SourceCallID, n.StoredAt.UTC().Format(time.RFC3339), differs)
	}
	pc := ans.PromptCache
	if pc == nil {
		b.WriteString("prompt cache: no fingerprint for this call\n")
	} else {
		fmt.Fprintf(&b, "prompt cache: %s, read %d of %d modeled tokens\n", pc.Vendor, pc.ReadTokens, pc.ModeledTokens)
		fmt.Fprintf(&b, "  cause: %s\n", pc.Cause)
		if pc.PreviousCallID != "" {
			where := fmt.Sprintf("first difference at byte %d", pc.FirstDifference)
			if pc.FirstDifference < 0 {
				where = "the whole prompt is shared"
			}
			fmt.Fprintf(&b, "  previous call: %s, shared %d tokens, %s\n", pc.PreviousCallID, pc.SharedTokens, where)
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
