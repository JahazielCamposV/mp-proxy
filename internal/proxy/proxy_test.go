package proxy

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// cutUpstream answers 200, sends a first chunk and then drops the connection mid-body.
func cutUpstream(tlsServer bool) *httptest.Server {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "0123456789")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	if tlsServer {
		return httptest.NewTLSServer(h)
	}
	return httptest.NewServer(h)
}

func waitForEntry(t *testing.T, p *Proxy, pred func(capture.Entry) bool) capture.Entry {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range p.store.All(nil) {
			if pred(e) {
				return e
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("entry did not reach the expected state")
	return capture.Entry{}
}

func TestConnectCutResponseIsNotPresentedAsComplete(t *testing.T) {
	up := cutUpstream(true)
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	px := httptest.NewServer(p)
	defer px.Close()

	conn, err := net.Dial("tcp", px.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	target := strings.TrimPrefix(up.URL, "https://")
	io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	if resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "CONNECT"}); err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT failed: %v %v", resp, err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(p.ca.Cert())
	tc := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"})
	req, _ := http.NewRequest("GET", "https://"+target+"/cut", nil)
	if err := req.Write(tc); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(tc), req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err == nil {
		t.Fatalf("client got a clean end of body (%q): the cut response was presented as complete", body)
	}

	e := waitForEntry(t, p, func(e capture.Entry) bool { return e.Done && e.Path == "/cut" })
	if e.Error == "" {
		t.Errorf("entry should record the cut: %+v", e)
	}
}

func TestPlainHTTPCutResponseIsNotPresentedAsComplete(t *testing.T) {
	up := cutUpstream(false)
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	px := httptest.NewServer(p)
	defer px.Close()
	pu, _ := url.Parse(px.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 5 * time.Second}
	resp, err := client.Get(up.URL + "/cut")
	if err != nil {
		t.Fatal(err)
	}
	if body, err := io.ReadAll(resp.Body); err == nil {
		t.Fatalf("client got a clean end of body (%q)", body)
	}
}

func TestConnectKeepsConnectionAfterCompleteResponse(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok "+r.URL.Path)
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	px := httptest.NewServer(p)
	defer px.Close()
	conn, err := net.Dial("tcp", px.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	target := strings.TrimPrefix(up.URL, "https://")
	io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "CONNECT"})
	pool := x509.NewCertPool()
	pool.AddCert(p.ca.Cert())
	tc := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"})
	br := bufio.NewReader(tc)
	for _, path := range []string{"/one", "/two"} {
		req, _ := http.NewRequest("GET", "https://"+target+path, nil)
		req.Write(tc)
		resp, err := http.ReadResponse(br, req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil || string(body) != "ok "+path {
			t.Fatalf("%s: body=%q err=%v", path, body, err)
		}
	}
}

// The upstream answers without reading the upload: the rest of the body must not be parsed as the next request.
func TestConnectUnreadRequestBodyDoesNotDesyncConnection(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/early" {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge) // does not read the body
			return
		}
		io.WriteString(w, "ok "+r.URL.Path)
	}))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true})
	p.bodyLimit = 1024
	px := httptest.NewServer(p)
	defer px.Close()
	conn, err := net.Dial("tcp", px.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	target := strings.TrimPrefix(up.URL, "https://")
	io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "CONNECT"})
	pool := x509.NewCertPool()
	pool.AddCert(p.ca.Cert())
	tc := tls.Client(conn, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"})
	br := bufio.NewReader(tc)

	big, _ := http.NewRequest("POST", "https://"+target+"/early", strings.NewReader(strings.Repeat("GET /fake HTTP/1.1\r\nHost: x\r\n\r\n", 60000))) // ~2 MB: above the 256 KB net/http drains by itself
	uploaded := make(chan struct{})
	go func() { big.Write(tc); close(uploaded) }() // the client keeps uploading while the proxy answers
	if resp, err := http.ReadResponse(br, big); err != nil {
		t.Fatal(err)
	} else {
		io.Copy(io.Discard, resp.Body)
	}

	req, _ := http.NewRequest("GET", "https://"+target+"/two", nil)
	<-uploaded
	req.Write(tc)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatalf("second request on the same connection failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "ok /two" {
		t.Fatalf("second response = %d %q", resp.StatusCode, body)
	}
}
