// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptimport

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// Client reads a Langfuse project through its public API. SecretKey goes only into the Basic auth
// header of requests to BaseURL; no error message holds it.
type Client struct {
	BaseURL, PublicKey, SecretKey string
	HTTP                          *http.Client // nil: a client of its own; either way no redirect is followed
}

// SourceError is a failure to read Langfuse: no answer, or an error answer.
type SourceError struct{ msg string }

func (e *SourceError) Error() string { return e.msg }

// listLimit is the page size of the prompt list, Langfuse's largest.
const listLimit = 100

// ReadAll lists every prompt (pages of 100) and reads every version with resolve=false.
func (c *Client) ReadAll(ctx context.Context) (map[string][]*langfuse.Prompt, error) {
	var metas []langfuse.PromptMeta
	for page := 1; ; page++ {
		var list langfuse.PromptList
		q := url.Values{"page": {strconv.Itoa(page)}, "limit": {strconv.Itoa(listLimit)}}
		if err := c.get(ctx, "/api/public/v2/prompts", q, fmt.Sprintf("the prompt list, page %d", page), &list); err != nil {
			return nil, err
		}
		metas = append(metas, list.Data...)
		if len(list.Data) == 0 || page >= list.Meta.TotalPages {
			break
		}
	}
	out := map[string][]*langfuse.Prompt{}
	for _, m := range metas {
		if _, done := out[m.Name]; done {
			continue // a page that moved under the list
		}
		versions := slices.Sorted(slices.Values(m.Versions))
		out[m.Name] = []*langfuse.Prompt{}
		for _, v := range slices.Compact(versions) {
			p := new(langfuse.Prompt)
			q := url.Values{"version": {strconv.FormatInt(v, 10)}, "resolve": {"false"}}
			if err := c.get(ctx, "/api/public/v2/prompts/"+url.PathEscape(m.Name), q, fmt.Sprintf("prompt %s version %d", m.Name, v), p); err != nil {
				return nil, err
			}
			p.Name, p.Version = m.Name, v
			out[m.Name] = append(out[m.Name], p)
		}
	}
	return out, nil
}

// get reads one answer of Langfuse into v. what names the request in an error.
func (c *Client) get(ctx context.Context, path string, q url.Values, what string, v any) error {
	base := strings.TrimRight(c.BaseURL, "/")
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", base+path+"?"+q.Encode(), nil)
	if err != nil {
		return c.fail("cannot reach Langfuse at %s: %v", base, err)
	}
	req.SetBasicAuth(c.PublicKey, c.SecretKey)
	req.Header.Set("Accept", "application/json")
	// A redirect is not followed: Go would send the Basic auth header on to the same host, even from https
	// to http. A 3xx answer is an error answer like any other.
	var hc http.Client
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := hc.Do(req)
	if err != nil {
		return c.fail("cannot reach Langfuse at %s: %v", base, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return c.fail("cannot read the answer of Langfuse at %s for %s: %v", base, what, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var e langfuse.Error
		msg := strings.TrimSpace(string(body))
		if json.Unmarshal(body, &e) == nil && e.Message != "" {
			msg = e.Message
		} else if len(msg) > 200 {
			msg = strings.ToValidUTF8(msg[:200], "")
		}
		return c.fail("Langfuse at %s answered %d for %s: %s", base, resp.StatusCode, what, msg)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return c.fail("Langfuse at %s answered %s with something that is not its JSON: %v", base, what, err)
	}
	return nil
}

// fail is a SourceError, with the secret key taken out in case an answer echoes it.
func (c *Client) fail(format string, a ...any) error {
	msg := fmt.Sprintf(format, a...)
	if c.SecretKey != "" {
		msg = strings.ReplaceAll(msg, c.SecretKey, "[secret key]")
	}
	return &SourceError{msg: msg}
}
