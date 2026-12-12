package main

import (
	"strings"
	"testing"
)

func TestValidateFlags(t *testing.T) {
	cases := []struct {
		name     string
		max, mb  int
		upstream string
		wantErr  string
	}{
		{"defaults", 5000, 5, "", ""},
		{"zero body keeps no bodies", 5000, 0, "", ""},
		{"max zero", 0, 5, "", "-max"},
		{"max negative", -3, 5, "", "-max"},
		{"body negative", 5000, -1, "", "-body-mb"},
		{"http upstream", 5000, 5, "http://proxy.corp:8080", ""},
		{"http upstream with credentials", 5000, 5, "http://u:p@proxy.corp:8080", ""},
		{"https upstream", 5000, 5, "https://proxy.corp:8080", "-upstream-proxy"},
		{"socks upstream", 5000, 5, "socks5://proxy.corp:1080", "-upstream-proxy"},
		{"no scheme", 5000, 5, "proxy.corp:8080", "-upstream-proxy"},
		{"no host", 5000, 5, "http://", "-upstream-proxy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := validateFlags(tc.max, tc.mb, tc.upstream)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if (tc.upstream == "") != (u == nil) {
					t.Fatalf("upstream url = %v for %q", u, tc.upstream)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.wantErr)
			}
		})
	}
}
