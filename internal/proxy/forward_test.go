package proxy

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

func TestForwardTruncatedUTF8RequestAndResponse(t *testing.T) {
	var got []byte
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, strings.Repeat("ñ", 10))
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	p.bodyLimit = 5 // splits the third 'ñ'

	req := httptest.NewRequest("POST", up.URL+"/x", strings.NewReader(strings.Repeat("ñ", 10)))
	req.Header.Set("Content-Type", "text/plain")
	res := p.forward(httptest.NewRecorder(), req, true, true)

	if len(got) != 20 {
		t.Fatalf("upstream got %d bytes, want the full 20", len(got))
	}
	e, _ := p.store.Get(res.ID)
	if e.ReqBinary || e.ReqBody != "ññ" || !e.ReqTrunc {
		t.Errorf("request: body=%q binary=%v trunc=%v", e.ReqBody, e.ReqBinary, e.ReqTrunc)
	}
	if e.RespBinary || e.RespBody != "ññ" || !e.RespTrunc || e.RespSize != 20 {
		t.Errorf("response: body=%q binary=%v trunc=%v size=%d", e.RespBody, e.RespBinary, e.RespTrunc, e.RespSize)
	}
}

func TestForwardStreamsLargeRequestBody(t *testing.T) {
	const limit = 1024
	var once sync.Once
	prefixSeen := make(chan struct{})
	var total int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Body.Read(buf)
			total += int64(n)
			if total > 2*limit {
				once.Do(func() { close(prefixSeen) })
			}
			if err != nil {
				break
			}
		}
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	p.bodyLimit = limit

	// The client sends the first part, then waits until the upstream has seen it before sending the
	// rest: if forward buffered the whole body first, this would never happen.
	pr, pw := io.Pipe()
	var gaveUp atomic.Bool
	const first, rest = 64 << 10, 64 << 10
	go func() {
		pw.Write(bytes.Repeat([]byte("a"), first))
		select {
		case <-prefixSeen:
		case <-time.After(3 * time.Second):
			gaveUp.Store(true)
		}
		pw.Write(bytes.Repeat([]byte("b"), rest))
		pw.Close()
	}()
	req := httptest.NewRequest("POST", up.URL+"/up", pr)
	req.ContentLength = -1
	req.Header.Set("Content-Type", "application/octet-stream")

	done := make(chan forwardResult, 1)
	go func() { done <- p.forward(httptest.NewRecorder(), req, true, true) }()
	var res forwardResult
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("forward did not stream the request body")
	}
	if gaveUp.Load() {
		t.Fatal("upstream saw no data while the client was still sending: the body was buffered")
	}
	if total != first+rest {
		t.Fatalf("upstream received %d bytes, want %d", total, first+rest)
	}
	e, _ := p.store.Get(res.ID)
	if !e.ReqTrunc || e.ReqSize != first+rest || len(e.ReqBody) > limit {
		t.Errorf("entry: trunc=%v size=%d bodyLen=%d", e.ReqTrunc, e.ReqSize, len(e.ReqBody))
	}
}

func TestForwardLargeRequestKnownLength(t *testing.T) {
	var gotLen int64
	var gotCL int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCL = r.ContentLength
		gotLen, _ = io.Copy(io.Discard, r.Body)
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	p.bodyLimit = 10
	req := httptest.NewRequest("POST", up.URL+"/up", strings.NewReader(strings.Repeat("x", 100)))
	res := p.forward(httptest.NewRecorder(), req, true, true)
	e, _ := p.store.Get(res.ID)
	if gotLen != 100 || gotCL != 100 {
		t.Errorf("upstream len=%d contentLength=%d, want 100", gotLen, gotCL)
	}
	if e.ReqSize != 100 || !e.ReqTrunc || e.ReqBody != strings.Repeat("x", 10) {
		t.Errorf("entry size=%d trunc=%v body=%q", e.ReqSize, e.ReqTrunc, e.ReqBody)
	}
}

func TestForwardSmallRequestUnchanged(t *testing.T) {
	var gotCL int64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCL = r.ContentLength
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	req := httptest.NewRequest("POST", up.URL+"/up", strings.NewReader(`{"a":1}`))
	req.ContentLength = -1
	res := p.forward(httptest.NewRecorder(), req, true, true)
	e, _ := p.store.Get(res.ID)
	if gotCL != 7 || e.ReqSize != 7 || e.ReqTrunc || e.ReqBody != `{"a":1}` {
		t.Errorf("contentLength=%d size=%d trunc=%v body=%q", gotCL, e.ReqSize, e.ReqTrunc, e.ReqBody)
	}
}

func TestForwardEndToEnd(t *testing.T) {
	var gotPath, gotAE string
	mapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAE = r.URL.RequestURI(), r.Header.Get("Accept-Encoding")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		zw.Write([]byte(`{"data":{"hello":"world"}}`))
		zw.Close()
	}))
	defer mapped.Close()
	p := newTestProxy(t, config.Config{All: true, Rules: []config.Rule{{From: "http://original.test/api/*", To: mapped.URL + "/v2/*"}}})

	req := httptest.NewRequest("GET", "http://original.test/api/users?id=3", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	res := p.forward(rec, req, true, true)

	if gotPath != "/v2/users?id=3" {
		t.Errorf("mapped upstream path = %q", gotPath)
	}
	if gotAE != "" && gotAE != "gzip" {
		t.Errorf("unexpected Accept-Encoding %q", gotAE)
	}
	if rec.Code != 200 || res.Status != 200 || res.BodyErr != nil {
		t.Errorf("code=%d res=%+v", rec.Code, res)
	}
	e, ok := p.store.Get(res.ID)
	if !ok {
		t.Fatal("entry not stored")
	}
	if !e.Done || e.Status != 200 || e.URL != "http://original.test/api/users?id=3" || e.MappedURL != mapped.URL+"/v2/users?id=3" {
		t.Errorf("entry %+v", e)
	}
	if e.RespBinary || e.RespBody != `{"data":{"hello":"world"}}` {
		t.Errorf("gzip body not readable: %q binary=%v", e.RespBody, e.RespBinary)
	}
	if rec.Body.String() != `{"data":{"hello":"world"}}` {
		t.Errorf("client body %q", rec.Body.String())
	}
}

func TestForwardUpstreamErrorRecorded(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	url := up.URL
	up.Close()
	p := newTestProxy(t, config.Config{All: true})
	rec := httptest.NewRecorder()
	res := p.forward(rec, httptest.NewRequest("GET", url+"/x", nil), true, true)
	e, _ := p.store.Get(res.ID)
	if rec.Code != http.StatusBadGateway || res.Status != http.StatusBadGateway || e.Error == "" || !e.Done {
		t.Errorf("code=%d res=%+v entry=%+v", rec.Code, res, e)
	}
}

func TestForwardMapLocalByOperation(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		io.WriteString(w, "original")
	}))
	defer up.Close()
	dir := filepath.ToSlash(t.TempDir())
	for name, body := range map[string]string{"user.json": `{"data":"user"}`, "cart.json": `{"data":"cart"}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	from, file := up.URL+"/graphql", "file:///"+strings.TrimPrefix(dir, "/")
	p := newTestProxy(t, config.Config{All: true, Rules: []config.Rule{
		{From: from, To: file + "/user.json", Operation: "GetUser"},
		{From: from, To: file + "/cart.json", Operation: "GetCart"},
	}})

	for op, want := range map[string]string{"GetUser": `{"data":"user"}`, "GetCart": `{"data":"cart"}`, "Other": "original"} {
		got = ""
		body := `{"query":"query ` + op + ` { a }"}`
		req := httptest.NewRequest("POST", from, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		res := p.forward(rec, req, true, true)
		if rec.Code != 200 || rec.Body.String() != want {
			t.Errorf("%s: %d %q", op, rec.Code, rec.Body.String())
		}
		e, _ := p.store.Get(res.ID)
		if op == "Other" {
			if got != body || e.MappedURL != "" {
				t.Errorf("unmatched operation: upstream got %q, mapped %q", got, e.MappedURL)
			}
			continue
		}
		if got != "" || !strings.HasPrefix(e.MappedURL, "file:///") || e.RespBody != want || e.ReqBody != body {
			t.Errorf("%s: upstream %q entry %+v", op, got, e)
		}
		h := rec.Header()
		if h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "no-store" || h.Get("Content-Length") == "" {
			t.Errorf("%s: headers %v", op, h)
		}
	}
}

func TestForwardMapLocalFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<p>hi</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "noext"), []byte("<html></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	to := "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/") + "/*"
	p := newTestProxy(t, config.Config{All: true, Rules: []config.Rule{{From: "http://a.test/*", To: to}}})

	for path, want := range map[string]int{"/index.html": 200, "/noext": 200, "/missing.json": 404, "/index.html/x": 404, "/": 404} {
		rec := httptest.NewRecorder()
		p.forward(rec, httptest.NewRequest("DELETE", "http://a.test"+path, nil), true, true)
		if rec.Code != want {
			t.Errorf("%s: %d, want %d (%q)", path, rec.Code, want, rec.Body.String())
		}
		if want == 200 && !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
			t.Errorf("%s: content type %q", path, rec.Header().Get("Content-Type"))
		}
		if path == "/missing.json" && !strings.Contains(rec.Body.String(), "missing.json") {
			t.Errorf("404 must name the file: %q", rec.Body.String())
		}
		if path == "/" && strings.Contains(rec.Body.String(), "noext") {
			t.Error("a folder must not be listed")
		}
	}
}
