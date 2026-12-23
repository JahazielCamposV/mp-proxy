package config

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestParseConfigAllDefaults(t *testing.T) {
	cases := []struct {
		name    string
		json    string
		wantAll bool
	}{
		{"filter without all intercepts only the filter", `{"filter":["example.com","*.example.com"],"rules":[]}`, false},
		{"empty filter without all intercepts everything", `{"filter":[],"rules":[]}`, true},
		{"missing filter without all intercepts everything", `{"rules":[]}`, true},
		{"star entry forces all", `{"filter":["*","example.com"]}`, true},
		{"only star entry leaves an empty filter and all", `{"filter":["*"]}`, true},
		{"explicit all true wins", `{"all":true,"filter":["example.com"]}`, true},
		{"explicit all false wins over empty filter", `{"all":false,"filter":[]}`, false},
		{"explicit all false with star entry still intercepts all", `{"all":false,"filter":["*"]}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(tc.json))
			if err != nil {
				t.Fatal(err)
			}
			if c.All != tc.wantAll {
				t.Fatalf("All = %v, want %v", c.All, tc.wantAll)
			}
		})
	}
}

func TestParseConfigFilterOnlyDoesNotInterceptOthers(t *testing.T) {
	c, err := Parse([]byte(`{"filter":["example.com","*.example.com"],"rules":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Intercepts("www.example.com") {
		t.Error("www.example.com should be intercepted")
	}
	if c.Intercepts("example.org") {
		t.Error("example.org must pass as a tunnel")
	}
}

func TestParseConfigStripsStarAndKeepsRest(t *testing.T) {
	c, err := Parse([]byte(`{"filter":["*","a.com"],"exclude":["b.com"],"rules":[{"from":"x","to":"y"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Filter) != 1 || c.Filter[0] != "a.com" || len(c.Exclude) != 1 || len(c.Rules) != 1 {
		t.Fatalf("unexpected config %+v", c)
	}
}

func TestParseConfigInvalidJSON(t *testing.T) {
	if _, err := Parse([]byte(`{nope`)); err == nil {
		t.Fatal("expected an error")
	}
}

func TestLoadConfigCreatesDefaultFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rules.json")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.All {
		t.Error("a new config intercepts all sites")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(b)
	if err != nil || !again.All {
		t.Fatalf("saved file must round-trip: %v %+v", err, again)
	}
}

func TestHostMatches(t *testing.T) {
	cases := []struct {
		pattern, host string
		want          bool
	}{
		{"example.com", "example.com", true},
		{"example.com", "EXAMPLE.com:443", true},
		{"example.com", "www.example.com", false},
		{"*.example.com", "www.example.com", true},
		{"*.example.com", "example.com", true},
		{"*.example.com", "a.b.example.com", true},
		{"*.example.com", "evilexample.com", false},
		{"*.example.com", "example.com.evil.com", false},
	}
	for _, tc := range cases {
		if got := hostMatches(tc.pattern, tc.host); got != tc.want {
			t.Errorf("hostMatches(%q,%q)=%v want %v", tc.pattern, tc.host, got, tc.want)
		}
	}
}

func TestConfigInterceptsExcludeWins(t *testing.T) {
	c := Config{All: true, Exclude: []string{"*.bank.com"}}
	if c.Intercepts("login.bank.com") {
		t.Error("excluded host must not be intercepted even with All")
	}
	if !c.Intercepts("other.com") {
		t.Error("All intercepts the rest")
	}
	c = Config{Filter: []string{"a.com"}, Exclude: []string{"a.com"}}
	if c.Intercepts("a.com") {
		t.Error("exclude wins over filter")
	}
	c = Config{Filter: []string{"a.com"}}
	if !c.Intercepts("a.com") || c.Intercepts("b.com") {
		t.Error("filter mode intercepts only the filter")
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestMatchRules(t *testing.T) {
	rules := []Rule{
		{From: "https://a.com/off", To: "http://x/off", Disabled: true},
		{From: "https://a.com/exact", To: "http://localhost/exact"},
		{From: "https://a.com/q?x=1", To: "http://localhost/q1"},
		{From: "https://a.com/api/*", To: "http://localhost:8080/v1/*"},
		{From: "https://a.com/*", To: "http://localhost:9/*"},
	}
	cases := []struct {
		in      string
		want    string
		wantIdx int
	}{
		{"https://a.com/exact", "http://localhost/exact", 1},
		{"https://a.com/exact?k=v", "http://localhost/exact?k=v", 1},
		{"https://a.com/q?x=1", "http://localhost/q1?x=1", 2},
		{"https://a.com/api/users?id=3", "http://localhost:8080/v1/users?id=3", 3},
		{"https://a.com/off", "http://localhost:9/off", 4},
		{"https://b.com/none", "https://b.com/none", -1},
	}
	for _, tc := range cases {
		got, idx := MatchRules(rules, mustURL(t, tc.in), nil)
		if idx != tc.wantIdx || got.String() != tc.want {
			t.Errorf("%s -> %s [%d], want %s [%d]", tc.in, got, idx, tc.want, tc.wantIdx)
		}
	}
}

func TestMatchRulesFirstMatchWins(t *testing.T) {
	rules := []Rule{
		{From: "https://a.com/*", To: "http://first/*"},
		{From: "https://a.com/*", To: "http://second/*"},
	}
	got, idx := MatchRules(rules, mustURL(t, "https://a.com/z"), nil)
	if idx != 0 || got.String() != "http://first/z" {
		t.Fatalf("got %s [%d]", got, idx)
	}
}

func TestMatchRulesOperation(t *testing.T) {
	rules := []Rule{
		{From: "https://a.com/graphql", To: "http://one/", Operation: "GetUser"},
		{From: "https://a.com/graphql", To: "http://two/", Operation: "GetUser"},
		{From: "https://a.com/graphql", To: "http://cart/", Operation: "GetCart"},
		{From: "https://a.com/graphql", To: "http://any/"},
	}
	cases := []struct {
		name string
		ops  []string
		idx  int
	}{
		{"first rule wins", []string{"GetUser"}, 0},
		{"other operation", []string{"GetCart"}, 2},
		{"batch of the same operation", []string{"GetUser", "GetUser"}, 0},
		{"mixed batch", []string{"GetUser", "GetCart"}, 3},
		{"exact name", []string{"getuser"}, 3},
		{"not graphql", nil, 3},
	}
	for _, tc := range cases {
		if _, idx := MatchRules(rules, mustURL(t, "https://a.com/graphql"), tc.ops); idx != tc.idx {
			t.Errorf("%s: rule %d, want %d", tc.name, idx, tc.idx)
		}
	}
}

func TestMatchRulesFile(t *testing.T) {
	rules := []Rule{
		{From: "https://a.com/one/*", To: "file:///mocks/one.json"},
		{From: "https://a.com/dir/*", To: "file:///mocks/dir/*"},
		{From: "https://a.com/rel/*", To: "file://*"},
	}
	cases := map[string]string{
		"https://a.com/one/x/y?q=1":                  "/mocks/one.json",
		"https://a.com/dir/u/a%20b.json?q=1":         "/mocks/dir/u/a b.json",
		"https://a.com/dir/../../etc/passwd":         "/mocks/dir/etc/passwd",
		"https://a.com/dir/%2e%2e/%2E%2E/etc/passwd": "/mocks/dir/etc/passwd",
		"https://a.com/dir/..%2f..%2fetc%2fpasswd":   "/mocks/dir/etc/passwd",
		"https://a.com/dir/x/..":                     "/mocks/dir/",
	}
	for in, want := range cases {
		got, idx := MatchRules(rules, mustURL(t, in), nil)
		if idx < 0 || got.Scheme != "file" || got.Path != want {
			t.Errorf("%s -> %s [%d], want file %s", in, got.Path, idx, want)
		}
	}
	if _, idx := MatchRules(rules, mustURL(t, "https://a.com/rel/etc/passwd"), nil); idx != -1 {
		t.Error("a relative file:// target must be ignored")
	}
}
