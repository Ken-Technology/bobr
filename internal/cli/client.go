// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// defaultURL is where the CLI looks for bobr when neither BOBR_URL nor the config file names a server. It
// names 127.0.0.1, not localhost, which resolves to ::1 first on many machines (see localhostIPv4).
const defaultURL = "http://127.0.0.1:8080"

// conn is where bobr is and the key the CLI sends.
type conn struct {
	url string
	key string
}

// fileConfig is $HOME/.config/bobr/config.json.
type fileConfig struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// configPath is $HOME/.config/bobr/config.json, or "" when HOME is not set.
func configPath(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "bobr", "config.json")
}

// errKeyControl is connection's error for a key HTTP cannot carry. connection returns the URL it read along
// with it, so init, which sends no key, still reaches the saved server.
var errKeyControl = errors.New("the bobr key (BOBR_KEY or the config file) cannot hold a line break or another control character")

// connection reads BOBR_URL and BOBR_KEY, and fills whatever is unset from the
// config file. The saved key goes only to the saved URL: it is used when the URL
// also comes from the file, or BOBR_URL equals the file's URL. A BOBR_URL to
// another server needs BOBR_KEY, and connection says so.
func connection(getenv func(string) string) (conn, error) {
	c := conn{url: trimURL(getenv("BOBR_URL")), key: strings.TrimSpace(getenv("BOBR_KEY"))}
	if path := configPath(getenv); path != "" && (c.url == "" || c.key == "") {
		raw, err := os.ReadFile(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return conn{}, err
		default:
			var f fileConfig
			if err := json.Unmarshal(raw, &f); err != nil {
				return conn{}, fmt.Errorf("%s: %v", path, err)
			}
			saved := trimURL(f.URL)
			if c.key == "" && f.Key != "" {
				if c.url != "" && c.url != saved {
					return conn{}, fmt.Errorf("BOBR_URL is %s, but the key in %s was saved for %s; "+
						"set BOBR_KEY to a key for %s, so the saved key is not sent to another server", c.url, path, saved, c.url)
				}
				c.key = f.Key
			}
			if c.url == "" {
				c.url = saved
			}
		}
	}
	if c.url == "" {
		c.url = defaultURL
	}
	// The key goes into the Authorization header, which cannot carry a control character.
	if headerProblem(map[string]string{"Authorization": c.key}) != "" {
		return conn{url: c.url}, errKeyControl
	}
	return c, nil
}

// keyProblem says why c cannot send a command's request, or "" when it can: it has no key, and every route a
// command calls needs one. Saying so here beats the server's "unauthorized: missing API key", which does not say
// where the CLI looks for a key.
func keyProblem(c conn) string {
	if c.key == "" {
		return "no API key: set BOBR_KEY, or run bobr init to create a project and save its key"
	}
	return ""
}

// sendProblem is urlProblem, else keyProblem: why c cannot send a command's request, or "" when it can.
func sendProblem(c conn) string { return cmp.Or(urlProblem(c.url), keyProblem(c)) }

// trimURL drops spaces and trailing slashes, so two spellings of one URL compare equal.
func trimURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

var client = &http.Client{Transport: transport, Timeout: 60 * time.Second}

// send makes one API call and returns the status and the body.
func send(ctx context.Context, c conn, req catalog.Request) (int, []byte, error) {
	u := c.url + req.Path
	if len(req.Query) > 0 {
		u += "?" + req.Query.Encode()
	}
	var body io.Reader
	if req.Body != nil {
		b, err := json.Marshal(req.Body)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	}
	hr, err := http.NewRequestWithContext(ctx, req.Method, u, body)
	if err != nil {
		return 0, nil, err
	}
	if req.Body != nil {
		hr.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		hr.Header.Set("Authorization", "Bearer "+c.key)
	}
	for k, v := range req.Header {
		hr.Header.Set(k, v)
	}
	hc := client
	if req.Timeout > 0 {
		hc = &http.Client{Transport: transport, Timeout: req.Timeout}
	}
	resp, err := hc.Do(hr)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, b, nil
}
