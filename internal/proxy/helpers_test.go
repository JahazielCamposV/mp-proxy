package proxy

import (
	"path/filepath"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// newTestProxy builds a Proxy whose CA and config live in a temp dir and whose upstream
// transport accepts the self-signed certificates of httptest TLS servers.
func newTestProxy(t *testing.T, cfg config.Config, mutate ...func(*Options)) *Proxy {
	t.Helper()
	dir := t.TempDir()
	authority, err := ca.Open(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"), ca.Constraints(cfg.All, cfg.Filter))
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{
		ConfigPath: filepath.Join(dir, "rules.json"), Config: cfg, CA: authority, Store: capture.NewStore(1000),
		BodyLimit: 1 << 20, UIURL: "http://127.0.0.1:0/", Insecure: true,
	}
	for _, m := range mutate {
		m(&opts)
	}
	p := New(opts)
	t.Cleanup(p.transport.CloseIdleConnections)
	return p
}
