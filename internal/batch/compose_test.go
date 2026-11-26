// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// composeService is what TestComposeTwoProfile reads of a compose service.
type composeService struct {
	Profiles    []string          `yaml:"profiles"`
	Image       string            `yaml:"image"`
	Build       any               `yaml:"build"`
	Hostname    string            `yaml:"hostname"`
	DependsOn   any               `yaml:"depends_on"`
	Ports       []string          `yaml:"ports"`
	Environment map[string]string `yaml:"environment"`
}

// hostPort is the default host port of a "127.0.0.1:${VAR:-8080}:8080" mapping: "8080".
func hostPort(t *testing.T, mapping string) string {
	t.Helper()
	_, rest, ok := strings.Cut(mapping, ":-")
	port, _, ok2 := strings.Cut(rest, "}")
	if !ok || !ok2 || port == "" {
		t.Fatalf("port mapping %q has no default host port", mapping)
	}
	return port
}

// The demo's compose file runs a second bobr process under the profile two: the same image, database, master key
// and tick as bobr, with its own host name and host port. bobr itself runs with no profile.
func TestComposeTwoProfile(t *testing.T) {
	raw, err := os.ReadFile("../../examples/batch/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]composeService `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	one, ok := file.Services["bobr"]
	two, ok2 := file.Services["bobr-2"]
	if !ok || !ok2 {
		t.Fatalf("services bobr %v, bobr-2 %v; want both", ok, ok2)
	}
	if len(one.Profiles) != 0 {
		t.Errorf("bobr has profiles %v, want none", one.Profiles)
	}
	if !slices.Equal(two.Profiles, []string{"two"}) {
		t.Errorf("bobr-2 has profiles %v, want [two]", two.Profiles)
	}
	if two.Image != one.Image || !reflect.DeepEqual(two.Build, one.Build) || (one.Image == "" && one.Build == nil) {
		t.Errorf("bobr-2 runs image %q build %v, bobr image %q build %v; want the same", two.Image, two.Build, one.Image, one.Build)
	}
	if !reflect.DeepEqual(two.DependsOn, one.DependsOn) {
		t.Errorf("bobr-2 depends on %v, bobr on %v", two.DependsOn, one.DependsOn)
	}
	for _, name := range []string{"BOBR_DATABASE_URL", "BOBR_MASTER_KEY", "BOBR_BATCH_TICK"} {
		if one.Environment[name] == "" || two.Environment[name] != one.Environment[name] {
			t.Errorf("%s: bobr-2 %q, bobr %q; want the same", name, two.Environment[name], one.Environment[name])
		}
	}
	if one.Hostname == "" || two.Hostname == "" || two.Hostname == one.Hostname {
		t.Errorf("host names bobr %q, bobr-2 %q; want two different ones", one.Hostname, two.Hostname)
	}
	if len(one.Ports) != 1 || len(two.Ports) != 1 {
		t.Fatalf("ports bobr %v, bobr-2 %v; want one each", one.Ports, two.Ports)
	}
	if p1, p2 := hostPort(t, one.Ports[0]), hostPort(t, two.Ports[0]); p1 == p2 || one.Ports[0] == two.Ports[0] {
		t.Errorf("host ports bobr %s, bobr-2 %s; want two different ones", one.Ports[0], two.Ports[0])
	}
}
