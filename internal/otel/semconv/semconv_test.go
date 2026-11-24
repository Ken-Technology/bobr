// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package semconv_test

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

// semconv.go is what the generator writes from the vendored YAML: run go generate in this folder after a change.
// go test puts the go command of its own Go first on PATH, so this runs the generator with that Go.
func TestSemconvFresh(t *testing.T) {
	want, err := exec.Command("go", "run", "./gen", "-out", "-").Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Fatalf("go run ./gen: %v: %s", err, ee.Stderr)
		}
		t.Fatalf("go run ./gen: %v", err)
	}
	got, err := os.ReadFile("semconv.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("semconv.go is not what internal/otel/semconv/gen writes from third_party/semantic-conventions-genai: run go generate ./internal/otel/semconv")
	}
}
