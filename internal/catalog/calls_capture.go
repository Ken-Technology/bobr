// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
)

func init() {
	register(Command{
		Path:    []string{"calls", "capture"},
		Summary: "Show the request and response text bobr kept for a call",
		Args: []Arg{
			{Name: "call-id", Kind: ArgString, Positional: true, Required: true, Help: "the call id, from X-Bobr-Call-Id"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/calls/" + url.PathEscape(v.String("call-id")) + "/capture"}, nil
		},
		Print: printCapture,
	})
}

// printCapture prints the request, a blank line and the response, each as indented JSON when
// it is JSON, then a note when the texts were cut.
func printCapture(w io.Writer, body []byte) error {
	var ans struct {
		Request   string `json:"request"`
		Response  string `json:"response"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "request:\n%s\n\nresponse:\n%s\n", captureText(ans.Request), captureText(ans.Response)); err != nil {
		return err
	}
	if ans.Truncated {
		_, err := fmt.Fprintln(w, "truncated: the texts were cut to the capture size limit")
		return err
	}
	return nil
}

// captureText is s as indented JSON when it is JSON, else s as it is.
func captureText(s string) string {
	var out bytes.Buffer
	if json.Valid([]byte(s)) && json.Indent(&out, []byte(strings.TrimSpace(s)), "", "  ") == nil {
		return out.String()
	}
	return s
}
