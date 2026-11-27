// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
)

// importVendorPrice runs bobr price import on a file that sets route vendor fake-a's price of img-x, with args.
func importVendorPrice(t *testing.T, s *priceSetServer, price string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "prices.json")
	body := `{"prices": [{"model": "img-x", "vendor": "fake-a", "price": ` + price + `}]}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"BOBR_URL": s.url, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	return run(env, "", append([]string{"price", "import", file}, args...)...)
}

// importedPrice is the number of PUTs and fake-a's price in the last one, nil when there is none.
func importedPrice(t *testing.T, s *priceSetServer) (int, *core.Price) {
	t.Helper()
	n, p := s.put(t)
	if len(p.Spec.Route) == 0 || len(p.Spec.Route[0].Vendors) == 0 {
		return n, nil
	}
	return n, p.Spec.Route[0].Vendors[0].Price
}

// price import checks a price as price set does: a vendor price made only of unit rules has a rate, and a
// modality rate is refused below 0, and above 1000 without --force.
func TestPriceImportPriceChecks(t *testing.T) {
	s := priceSetStart(t, priceSetModel)
	out, errOut, code := importVendorPrice(t, s, `{"unit_rules": [{"when": {"size": "1024x1024"}, "per_unit": 0.05}]}`)
	if code != cli.ExitOK || !strings.Contains(out, "model img-x is now version 4 (change 9)") {
		t.Fatalf("a vendor price of unit rules only: exit %d\n%s%s", code, out, errOut)
	}
	want := []core.UnitRule{{When: map[string]string{"size": "1024x1024"}, PerUnit: 0.05}}
	if n, price := importedPrice(t, s); n != 1 || price == nil || !reflect.DeepEqual(price.UnitRules, want) {
		t.Fatalf("%d PUTs, fake-a price %+v, want unit_rules %+v", n, price, want)
	}

	for _, c := range []struct{ price, want string }{
		{`{"input": 1, "audio_input": 2500}`, "entry 1: audio_input 2500 is above 1000 USD per million tokens; pass --force"},
		{`{"input": 1, "image_output": -1}`, "entry 1: prices must be >= 0"},
	} {
		s := priceSetStart(t, priceSetModel)
		out, errOut, code := importVendorPrice(t, s, c.price)
		if n, _ := s.put(t); code != cli.ExitError || !strings.Contains(errOut, c.want) || n != 0 {
			t.Errorf("%s: exit %d, %d PUTs, want exit %d and %q\n%s%s", c.price, code, n, cli.ExitError, c.want, out, errOut)
		}
	}

	s = priceSetStart(t, priceSetModel)
	if out, errOut, code := importVendorPrice(t, s, `{"input": 1, "audio_input": 2500}`, "--force"); code != cli.ExitOK {
		t.Fatalf("audio_input 2500 with --force: exit %d\n%s%s", code, out, errOut)
	}
	if n, price := importedPrice(t, s); n != 1 || price == nil || price.AudioInput != 2500 {
		t.Fatalf("audio_input 2500 with --force: %d PUTs, fake-a price %+v", n, price)
	}
}
