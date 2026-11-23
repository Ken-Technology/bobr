// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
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

const defaultURL = "http://localhost:8080"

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

// connection reads BOBR_URL and BOBR_KEY, and fills whatever is unset from the config file.
func connection(getenv func(string) string) (conn, error) {
	c := conn{url: strings.TrimSpace(getenv("BOBR_URL")), key: strings.TrimSpace(getenv("BOBR_KEY"))}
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
			if c.url == "" {
				c.url = f.URL
			}
			if c.key == "" {
				c.key = f.Key
			}
		}
	}
	if c.url == "" {
		c.url = defaultURL
	}
	c.url = strings.TrimRight(c.url, "/")
	return c, nil
}

var client = &http.Client{Timeout: 60 * time.Second}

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
	resp, err := client.Do(hr)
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
