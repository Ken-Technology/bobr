// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"testing"
)

// Each include becomes a Langfuse dependency tag: no label is production, a label stays, a pinned version is
// |version=N. Variables and plain text, an unclosed "{{" included, stay as written.
func TestAsDependencyTags(t *testing.T) {
	for in, want := range map[string]string{
		"{{> a/b}}":         "@@@langfusePrompt:name=a/b|label=production@@@",
		"{{>a/b}}":          "@@@langfusePrompt:name=a/b|label=production@@@",
		"{{> a/b@staging}}": "@@@langfusePrompt:name=a/b|label=staging@@@",
		"{{> a/b@v3}}":      "@@@langfusePrompt:name=a/b|version=3@@@",
		"{{> a/b@latest}}":  "@@@langfusePrompt:name=a/b|label=latest@@@",
		"Hi {{ name }}, {{> a/b@v12 }} and {{> c}}.": "Hi {{ name }}, @@@langfusePrompt:name=a/b|version=12@@@ and " +
			"@@@langfusePrompt:name=c|label=production@@@.",
		"Hello {{name}}.":     "Hello {{name}}.",
		"Unclosed {{ and {{>": "Unclosed {{ and {{>",
		"{{> a/b@v0}}":        "{{> a/b@v0}}",
		"{{> A/B}}":           "{{> A/B}}",
		"":                    "",
	} {
		if got := asDependencyTags(in); got != want {
			t.Errorf("asDependencyTags(%q) = %q, want %q", in, got, want)
		}
	}
}

// Each status has Langfuse's error name.
func TestLangfuseErrorName(t *testing.T) {
	for status, want := range map[int]string{
		http.StatusBadRequest:            "InvalidRequestError",
		http.StatusUnauthorized:          "UnauthorizedError",
		http.StatusForbidden:             "ForbiddenError",
		http.StatusNotFound:              "LangfuseNotFoundError",
		http.StatusMethodNotAllowed:      "MethodNotAllowedError",
		http.StatusConflict:              "LangfuseConflictError",
		http.StatusServiceUnavailable:    "ServiceUnavailableError",
		http.StatusInternalServerError:   "InternalServerError",
		http.StatusBadGateway:            "InternalServerError",
		http.StatusTooManyRequests:       "InvalidRequestError",
		http.StatusRequestEntityTooLarge: "InvalidRequestError",
	} {
		if got := langfuseErrorName(status); got != want {
			t.Errorf("langfuseErrorName(%d) = %q, want %q", status, got, want)
		}
	}
}
