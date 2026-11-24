// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package web serves bobr's web app, built into the binary. `make web` builds the app into
// static/app; without it, the binary serves static/index.html, a page that says how to build it.
package web

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:static
var static embed.FS

// csp lets the app load only its own files: no inline script or style, nothing from another origin.
const csp = "default-src 'self'; img-src 'self' data:; font-src 'self'; style-src 'self'; script-src 'self'; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Handler serves the web app built into the binary: static/app when make web built it,
// else static/index.html, a page that says how to build it.
func Handler() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // static is embedded, so this cannot happen
	}
	return newHandler(sub)
}

// newHandler is Handler over any file system laid out like static/, for tests.
//
// / answers index.html. A file under /assets/ (Vite names them by content hash) may be cached for
// a year; anything else is checked again on every load. A directory other than /, and a missing
// file, answer 404.
func newHandler(fsys fs.FS) http.Handler {
	root := fsys
	if _, err := fs.Stat(fsys, "app/index.html"); err == nil {
		if sub, err := fs.Sub(fsys, "app"); err == nil {
			root = sub
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := "index.html"
		if r.URL.Path != "/" {
			name = strings.TrimPrefix(r.URL.Path, "/")
			if name == "" || strings.HasSuffix(name, "/") || !fs.ValidPath(name) {
				http.NotFound(w, r)
				return
			}
		}
		f, err := root.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		rs, seekable := f.(io.ReadSeeker)
		if err != nil || info.IsDir() || !seekable {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		http.ServeContent(w, r, name, info.ModTime(), rs)
	})
}
