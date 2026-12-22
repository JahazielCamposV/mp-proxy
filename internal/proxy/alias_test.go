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
	"testing"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// An address no test server listens on by itself: it only answers when the proxy treats it as this machine.
const testAlias = "10.0.2.2"

func withAlias(o *Options) { o.LoopbackAlias = testAlias }

// aliasHost is the address of a loopback server as the emulator would write it.
func aliasHost(t *testing.T, s *httptest.Server) string {
	t.Helper()
	_, port, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return net.JoinHostPort(testAlias, port)
}

func echoPath(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "local "+r.URL.Path) }

func getThroughProxy(t *testing.T, p *Proxy, rawURL string) string {
	t.Helper()
	px := httptest.NewServer(p)
	t.Cleanup(px.Close)
	pu, _ := url.Parse(px.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 3 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %q, err = %v", resp.StatusCode, body, err)
	}
	return string(body)
}

func TestLoopbackAliasPlainHTTP(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(echoPath))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true}, withAlias)
	asked := "http://" + aliasHost(t, up) + "/x"
	if got := getThroughProxy(t, p, asked); got != "local /x" {
		t.Fatalf("body = %q", got)
	}
	e := waitForEntry(t, p, func(e capture.Entry) bool { return e.Done })
	if e.URL != asked || e.MappedURL != "" {
		t.Errorf("entry URL = %q, mapped = %q, want the URL the app asked for", e.URL, e.MappedURL)
	}
}

func TestLoopbackAliasAsMappingDestination(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(echoPath))
	defer up.Close()
	rule := config.Rule{From: "http://api.example.test/*", To: "http://" + aliasHost(t, up) + "/*"}
	p := newTestProxy(t, config.Config{All: true, Rules: []config.Rule{rule}}, withAlias)
	if got := getThroughProxy(t, p, "http://api.example.test/mapped"); got != "local /mapped" {
		t.Fatalf("body = %q", got)
	}
}

// connectGet opens a CONNECT to target through the proxy and sends one TLS request inside it.
func connectGet(t *testing.T, p *Proxy, target string, tlsCfg *tls.Config) string {
	t.Helper()
	px := httptest.NewServer(p)
	t.Cleanup(px.Close)
	conn, err := net.Dial("tcp", px.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	if resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: "CONNECT"}); err != nil || resp.StatusCode != 200 {
		t.Fatalf("CONNECT failed: %v %v", resp, err)
	}
	tc := tls.Client(conn, tlsCfg)
	req, _ := http.NewRequest("GET", "https://"+target+"/x", nil)
	if err := req.Write(tc); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(tc), req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestLoopbackAliasInterceptedConnect(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(echoPath))
	defer up.Close()
	p := newTestProxy(t, config.Config{All: true}, withAlias)
	target := aliasHost(t, up)
	pool := x509.NewCertPool()
	pool.AddCert(p.ca.Cert())
	if got := connectGet(t, p, target, &tls.Config{RootCAs: pool, ServerName: testAlias}); got != "local /x" {
		t.Fatalf("body = %q", got)
	}
	e := waitForEntry(t, p, func(e capture.Entry) bool { return e.Done })
	if want := "https://" + target + "/x"; e.URL != want {
		t.Errorf("entry URL = %q, want %q", e.URL, want)
	}
}

func TestLoopbackAliasTunnel(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(echoPath))
	defer up.Close()
	p := newTestProxy(t, config.Config{}, withAlias) // nothing intercepted
	target := aliasHost(t, up)
	if got := connectGet(t, p, target, &tls.Config{InsecureSkipVerify: true}); got != "local /x" {
		t.Fatalf("body = %q", got)
	}
	e := waitForEntry(t, p, func(e capture.Entry) bool { return e.Tunnel })
	if want := "https://" + target; e.URL != want {
		t.Errorf("entry URL = %q, want %q", e.URL, want)
	}
}

func TestLoopbackAliasSkipsUpstreamProxy(t *testing.T) {
	upstream, _ := url.Parse("http://proxy.corp:8080")
	p := New(Options{Upstream: upstream, LoopbackAlias: testAlias})
	if got := proxyFor(t, p, "http://"+testAlias+":3000/x"); got != nil {
		t.Errorf("the alias must go direct, got %v", got)
	}
}

func TestDialAddr(t *testing.T) {
	cases := []struct{ alias, in, want string }{
		{testAlias, "10.0.2.2:3000", "127.0.0.1:3000"},
		{testAlias, "10.0.2.3:3000", "10.0.2.3:3000"},
		{testAlias, "example.com:443", "example.com:443"},
		{"", "10.0.2.2:3000", "10.0.2.2:3000"},
		{"", ":80", ":80"},
	}
	for _, tc := range cases {
		p := New(Options{LoopbackAlias: tc.alias})
		if got := p.dialAddr(tc.in); got != tc.want {
			t.Errorf("alias %q: dialAddr(%q) = %q, want %q", tc.alias, tc.in, got, tc.want)
		}
	}
}
