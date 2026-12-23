package config

import (
	"strings"
	"testing"
)

func TestNormalizeSite(t *testing.T) {
	ok := map[string]string{
		"qa.sitio.com":                "qa.sitio.com",
		"  QA.Sitio.com ":             "qa.sitio.com",
		"*.sitio.com":                 "*.sitio.com",
		"https://qa.sitio.com/ruta?x": "qa.sitio.com",
		"qa.sitio.com:8443":           "qa.sitio.com",
		"sitio.com.":                  "sitio.com",
		"localhost":                   "localhost",
	}
	for in, want := range ok {
		got, err := normalizeSite(in)
		if err != nil || got != want {
			t.Errorf("normalizeSite(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "10.0.0.1", "[::1]", "a b.com", "-bad.com", "https://", "sitio_com", "*sitio.com"} {
		if got, err := normalizeSite(in); err == nil {
			t.Errorf("normalizeSite(%q) = %q, want an error", in, got)
		}
	}
}

func TestValidateRule(t *testing.T) {
	cfg := Config{All: true, Exclude: []string{"excluded.com"}}
	cases := []struct {
		name string
		rule Rule
		bad  string
	}{
		{"exact", Rule{From: "https://sitio.com/api", To: "http://localhost:8080/api"}, ""},
		{"wildcard with path", Rule{From: "https://sitio.com/api/*", To: "http://localhost:8080/api/*"}, ""},
		{"wildcard on the whole site", Rule{From: "https://sitio.com/*", To: "http://localhost:8080/*"}, ""},
		{"wildcard to fixed target", Rule{From: "https://sitio.com/api/*", To: "http://localhost:8080/x"}, ""},
		{"wildcard without a path boundary", Rule{From: "https://sitio.com*", To: "http://localhost:8080*"}, "después del host"},
		{"wildcard without boundary after a port", Rule{From: "https://sitio.com:8443*", To: "http://localhost/*"}, "después del host"},
		{"wildcard in a query without path", Rule{From: "https://sitio.com?x=*", To: "http://localhost/*"}, "después del host"},
		{"missing from", Rule{From: " ", To: "http://x/"}, "Falta"},
		{"missing to", Rule{From: "https://sitio.com/a", To: ""}, "Falta"},
		{"star in the middle of from", Rule{From: "https://si*tio.com/a*", To: "http://x/*"}, "origen"},
		{"star in the middle of to", Rule{From: "https://sitio.com/a*", To: "http://x/*/b*"}, "destino"},
		{"to wildcard without from wildcard", Rule{From: "https://sitio.com/a", To: "http://x/*"}, "destino termina"},
		{"from is not a URL", Rule{From: "sitio.com/a", To: "http://x/"}, "URL completa"},
		{"to is not a URL", Rule{From: "https://sitio.com/a", To: "localhost:8080"}, "URL completa"},
		{"file", Rule{From: "https://sitio.com/a", To: "file:///mocks/a.json"}, ""},
		{"file folder", Rule{From: "https://sitio.com/a/*", To: "file:///mocks/*"}, ""},
		{"file relative", Rule{From: "https://sitio.com/a", To: "file://mocks/a.json"}, "destino"},
		{"file wildcard without slash", Rule{From: "https://sitio.com/a/*", To: "file:///mocks*"}, "destino"},
		{"host not intercepted", Rule{From: "https://excluded.com/a", To: "http://x/"}, "no se está interceptando"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := ValidateRule(tc.rule, cfg.Intercepts)
			if tc.bad == "" && msg != "" {
				t.Fatalf("unexpected error %q", msg)
			}
			if tc.bad != "" && !strings.Contains(msg, tc.bad) {
				t.Fatalf("message = %q, want it to contain %q", msg, tc.bad)
			}
		})
	}
}

func TestCleanFilterAndExclude(t *testing.T) {
	got, err := CleanFilter([]string{"QA.Sitio.com", "qa.sitio.com", "https://x.com/a"})
	if err != nil || strings.Join(got, ",") != "qa.sitio.com,x.com" {
		t.Fatalf("CleanFilter = %v, %v", got, err)
	}
	if _, err := CleanFilter([]string{"127.0.0.1"}); err == nil {
		t.Error("an IP must be rejected in the filter")
	}
	got, err = CleanExclude([]string{"127.0.0.1:18080", "::1", "[::1]:80", "bank.com"})
	if err != nil || strings.Join(got, ",") != "127.0.0.1,::1,bank.com" {
		t.Fatalf("CleanExclude = %v, %v", got, err)
	}
}
