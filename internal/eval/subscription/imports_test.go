// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package subscription_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const subscriptionPkg = "github.com/Ken-Technology/bobr/internal/eval/subscription"

// The server never starts a runner: neither the server, the API nor anything they import imports this
// package, and of the rest only the CLI and the eval client do.
func TestServerNeverImportsRunners(t *testing.T) {
	isRunners := func(p string) bool { return p == subscriptionPkg || strings.HasPrefix(p, subscriptionPkg+"/") }

	// The roots are the server's and the API's packages, less servertest: it boots the server for tests and
	// drives it through the CLI, so it imports the CLI, as any client may.
	const servertest = "github.com/Ken-Technology/bobr/internal/server/servertest"
	var roots []string
	for _, p := range strings.Fields(goList(t, "list", "./internal/server/...", "./internal/api/...")) {
		if p != servertest {
			roots = append(roots, p)
		}
	}
	if !slices.Contains(roots, "github.com/Ken-Technology/bobr/internal/server") || !slices.Contains(roots, "github.com/Ken-Technology/bobr/internal/api") {
		t.Fatalf("go list found no server or API package: %v", roots)
	}
	out := goList(t, append([]string{"list", "-deps"}, roots...)...)
	for _, p := range strings.Fields(out) {
		if isRunners(p) {
			t.Errorf("the server or the API depends on %s", p)
		}
	}

	allowed := map[string]bool{
		"github.com/Ken-Technology/bobr/internal/cli":         true,
		"github.com/Ken-Technology/bobr/internal/eval/client": true,
	}
	out = goList(t, "list", "-f", `{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}`, "./...")
	seen := 0
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		seen++
		pkg := fields[0]
		if allowed[pkg] || isRunners(pkg) || strings.HasSuffix(pkg, "_test") {
			continue
		}
		for _, imp := range fields[1:] {
			if isRunners(imp) {
				t.Errorf("%s imports %s; only internal/cli and internal/eval/client may", pkg, imp)
			}
		}
	}
	if seen < 10 {
		t.Fatalf("go list ./... listed %d packages", seen)
	}
}

// goList runs the go command from the module root and answers its output.
func goList(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(goBin(), args...)
	cmd.Dir = "../../.."
	out, err := cmd.Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, stderr)
	}
	return string(out)
}
