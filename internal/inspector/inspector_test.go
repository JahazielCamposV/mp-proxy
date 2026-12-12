package inspector

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

func TestGuardLocal(t *testing.T) {
	h := guardLocal(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	do := func(method, host, origin string) int {
		r := httptest.NewRequest(method, "http://"+host+"/api/x", nil)
		r.Host = host
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	cases := []struct {
		name                 string
		method, host, origin string
		want                 int
	}{
		{"loopback GET", "GET", "127.0.0.1:8889", "", 204},
		{"localhost GET", "GET", "localhost:8889", "", 204},
		{"ipv6 GET", "GET", "[::1]:8889", "", 204},
		{"foreign host (DNS rebinding)", "GET", "evil.com:8889", "", 403},
		{"same-origin POST", "POST", "127.0.0.1:8889", "http://127.0.0.1:8889", 204},
		{"POST without Origin (curl)", "POST", "127.0.0.1:8889", "", 204},
		{"cross-origin POST", "POST", "127.0.0.1:8889", "http://evil.com", 403},
		{"cross-origin PUT", "PUT", "localhost:8889", "http://localhost:9999", 403},
		{"cross-origin GET is allowed (no side effects)", "GET", "127.0.0.1:8889", "http://evil.com", 204},
	}
	for _, tc := range cases {
		if got := do(tc.method, tc.host, tc.origin); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestWebAssets(t *testing.T) {
	ui, _ := newTestInspector(t, config.Config{All: true}, "")
	cases := []struct {
		path, wantType string
		want           int
	}{
		{"/", "text/html; charset=utf-8", 200},
		{"/app.js", "text/javascript; charset=utf-8", 200},
		{"/style.css", "text/css; charset=utf-8", 200},
		{"/nope", "", 404},
		{"/web/app.js", "", 404},
		{"/index.html", "", 404},
	}
	for _, tc := range cases {
		resp, err := http.Get(ui.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Errorf("%s: status %d, want %d", tc.path, resp.StatusCode, tc.want)
			continue
		}
		if tc.want == 200 {
			if got := resp.Header.Get("Content-Type"); got != tc.wantType {
				t.Errorf("%s: Content-Type %q, want %q", tc.path, got, tc.wantType)
			}
			if got := resp.Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s: Cache-Control %q, want no-store", tc.path, got)
			}
			if len(body) == 0 {
				t.Errorf("%s: empty body", tc.path)
			}
		}
	}
}

func TestWebAssetsStayBehindGuardLocal(t *testing.T) {
	ui, _ := newTestInspector(t, config.Config{All: true}, "")
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		req, _ := http.NewRequest("GET", ui.URL+path, nil)
		req.Host = "evil.com"
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s with a foreign Host: status %d, want 403", path, resp.StatusCode)
		}
	}
}

func TestIndexReferencesItsAssets(t *testing.T) {
	ui, _ := newTestInspector(t, config.Config{All: true}, "")
	resp, err := http.Get(ui.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	for _, ref := range []string{`href="./style.css"`, `src="./app.js"`} {
		if !strings.Contains(string(b), ref) {
			t.Errorf("index.html does not reference %s", ref)
		}
	}
}
