package inspector

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
	"github.com/JahazielCamposV/mp-proxy/internal/proxy"
)

// newTestInspector serves the inspector over a real proxy.Proxy whose CA and config live in a temp dir.
func newTestInspector(t *testing.T, cfg config.Config, addr string) (*httptest.Server, *capture.Store) {
	t.Helper()
	dir := t.TempDir()
	authority, err := ca.Open(filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key"), ca.Constraints(cfg.All, cfg.Filter))
	if err != nil {
		t.Fatal(err)
	}
	store := capture.NewStore(1000)
	p := proxy.New(proxy.Options{
		ConfigPath: filepath.Join(dir, "rules.json"), Config: cfg, CA: authority, Store: store,
		BodyLimit: 1 << 20, Addr: addr, Insecure: true,
	})
	ui := httptest.NewServer(New(p, store))
	t.Cleanup(ui.Close)
	return ui, store
}
