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
			u, err := validateFlags(tc.max, tc.mb, tc.upstream, false, "")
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

func TestValidateFlagsAndroidAddr(t *testing.T) {
	cases := []struct {
		addr string
		ok   bool
	}{
		{"127.0.0.1:8888", true},
		{"localhost:8888", true},
		{"0.0.0.0:8888", true},
		{":8888", true},
		{"[::1]:8888", false},
		{"192.168.1.20:8888", false},
		{"127.0.0.2:8888", false},
		{"8888", false},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			_, err := validateFlags(5000, 5, "", true, tc.addr)
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && (err == nil || !strings.Contains(err.Error(), "-android")) {
				t.Fatalf("error = %v, want it to mention -android", err)
			}
			if _, err := validateFlags(5000, 5, "", false, tc.addr); err != nil {
				t.Fatalf("without -android the address is not restricted: %v", err)
			}
		})
	}
}
