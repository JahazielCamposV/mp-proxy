package proxy

import (
	"net/http"
	"net/url"
	"testing"
)

func proxyFor(t *testing.T, p *Proxy, rawURL string) *url.URL {
	t.Helper()
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.transport.Proxy(req)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestNewRoutesThroughUpstreamExceptBypassed(t *testing.T) {
	upstream, _ := url.Parse("http://proxy.corp:8080")
	p := New(Options{Upstream: upstream, Bypass: []string{"intra.example"}})
	for _, direct := range []string{"http://intra.example/x", "http://sub.intra.example/x", "http://10.0.0.1/x", "http://localhost:3000/x"} {
		if got := proxyFor(t, p, direct); got != nil {
			t.Errorf("%s must go direct, got %v", direct, got)
		}
	}
	if got := proxyFor(t, p, "https://www.example.com/x"); got == nil || got.String() != upstream.String() {
		t.Errorf("www.example.com must use the upstream, got %v", got)
	}
}

func TestNewWithoutUpstreamNeverChains(t *testing.T) {
	if p := New(Options{}); p.transport.Proxy != nil {
		t.Error("without an upstream the transport must not use a proxy")
	}
}

func TestNewInsecureControlsCertificateVerification(t *testing.T) {
	if cfg := New(Options{}).transport.TLSClientConfig; cfg != nil && cfg.InsecureSkipVerify {
		t.Error("certificates must be verified by default")
	}
	cfg := New(Options{Insecure: true}).transport.TLSClientConfig
	if cfg == nil || !cfg.InsecureSkipVerify {
		t.Error("Insecure must skip certificate verification")
	}
}
