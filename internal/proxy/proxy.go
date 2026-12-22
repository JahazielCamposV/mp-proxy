package proxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// Proxy is the intercepting HTTP/HTTPS proxy; it owns the live config and the CA.
type Proxy struct {
	cfgMu     sync.Mutex   // single writer of the config (SetSites/SetRules): CA, memory and file
	mu        sync.RWMutex // protects cfg (edited live from the inspector)
	cfgPath   string
	proxyAddr string
	cfg       config.Config
	ca        *ca.CA
	transport *http.Transport
	store     *capture.Store
	bodyLimit int
	uiURL     string
	upstream  *url.URL
	bypass    []string // domains that go direct even with a corporate proxy
	insecure  bool

	loopbackAlias string // see Options.LoopbackAlias
}

// Options are what New needs to build a Proxy.
type Options struct {
	ConfigPath string
	Config     config.Config
	CA         *ca.CA
	Store      *capture.Store
	BodyLimit  int    // bytes kept per body
	UIURL      string // shown to someone who opens the proxy address in a browser
	Addr       string // listen address, shown by the inspector
	Upstream   *url.URL
	Bypass     []string
	Insecure   bool // accept invalid certificates from the servers
	// LoopbackAlias is a destination host that means this machine (the Android emulator's 10.0.2.2):
	// the proxy connects to 127.0.0.1, same port, and the inspector keeps the URL the app asked for.
	LoopbackAlias string
}

// New builds a Proxy; its transport goes through Upstream when set.
func New(o Options) *Proxy {
	p := &Proxy{
		cfgPath: o.ConfigPath, proxyAddr: o.Addr, cfg: o.Config, ca: o.CA, store: o.Store,
		bodyLimit: o.BodyLimit, uiURL: o.UIURL, upstream: o.Upstream, bypass: o.Bypass, insecure: o.Insecure,
		loopbackAlias: o.LoopbackAlias,
		transport: &http.Transport{
			Proxy:               nil, // do not chain to another proxy
			ForceAttemptHTTP2:   true,
			MaxIdleConnsPerHost: 20,
			TLSHandshakeTimeout: 10 * time.Second,
		},
	}
	dialer := &net.Dialer{}
	p.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, p.dialAddr(addr))
	}
	if o.Upstream != nil {
		p.transport.Proxy = p.upstreamFor
	}
	if o.Insecure {
		p.transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return p
}

// Addr is the listen address of the proxy.
func (p *Proxy) Addr() string { return p.proxyAddr }

// ConfigPath is the config file the live changes are saved to.
func (p *Proxy) ConfigPath() string { return p.cfgPath }

// BodyLimit is the number of bytes kept per body.
func (p *Proxy) BodyLimit() int { return p.bodyLimit }

var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	if r.URL.Host == "" {
		http.Error(w, "mapproxy: esto es el proxy. El inspector está en "+p.uiURL, http.StatusBadRequest)
		return
	}
	if res := p.forward(w, r, p.Intercepts(r.URL.Host), true); res.BodyErr != nil {
		panic(http.ErrAbortHandler) // cut the connection: the client must not take a cut body for a complete one
	}
}

func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack no soportado", 500)
		return
	}
	client, _, err := hj.Hijack()
	if err != nil {
		return
	}
	client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	host := r.Host
	if !p.Intercepts(host) {
		p.tunnel(client, host)
		return
	}

	hostname := config.StripPort(host)
	tlsConn := tls.Server(client, &tls.Config{
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return p.ca.CertFor(hostname) },
		NextProtos:     []string{"http/1.1"},
	})
	if err := tlsConn.Handshake(); err != nil {
		log.Printf("TLS %s: %v (¿confías en la CA?)", hostname, err)
		tlsConn.Close()
		return
	}
	defer tlsConn.Close()

	br := bufio.NewReader(tlsConn)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		req.URL.Scheme = "https"
		req.URL.Host = strings.TrimSuffix(host, ":443")
		if isWebSocket(req) {
			p.websocket(tlsConn, br, req)
			return
		}
		rw := newConnResponseWriter(tlsConn)
		rw.noBody = req.Method == http.MethodHead
		if res := p.forward(rw, req, true, true); res.BodyErr != nil {
			return // no terminating chunk: closing the connection tells the client the body is incomplete
		}
		rw.finish()
		// The upstream may have answered without reading the whole upload: the rest must be consumed,
		// or it would be parsed as the next request on this connection.
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			return
		}
		req.Body.Close()
		if req.Close {
			return
		}
	}
}

// tunnel passes the connection through without decrypting it, but records it in the inspector
// (host, bytes and duration) so everything that goes out is visible.
func (p *Proxy) tunnel(client net.Conn, host string) {
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	start := time.Now()
	shown := strings.TrimSuffix(host, ":443")
	e := &capture.Entry{
		Start: start, Method: "CONNECT", URL: "https://" + shown, Host: shown, Path: "",
		Tunnel: true, ContentType: "tunnel",
	}
	p.store.Add(e)
	upstream, err := p.dialTunnel(host)
	if err != nil {
		log.Printf("túnel %s: %v", host, err)
		p.store.Update(e, func() { e.Error, e.Done, e.DurationMs = err.Error(), true, time.Since(start).Milliseconds() })
		client.Close()
		return
	}
	p.store.Update(e, func() { e.Status = 200 })
	sent := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(upstream, client)
		upstream.Close()
		sent <- n
	}()
	recv, _ := io.Copy(client, upstream)
	client.Close()
	up := <-sent
	p.store.Update(e, func() {
		e.Done, e.DurationMs, e.ReqSize, e.RespSize = true, time.Since(start).Milliseconds(), up, recv
	})
}

type connResponseWriter struct {
	conn    net.Conn
	header  http.Header
	status  int
	wrote   bool
	noBody  bool
	chunked *bufio.Writer
}

func newConnResponseWriter(c net.Conn) *connResponseWriter {
	return &connResponseWriter{conn: c, header: http.Header{}}
}
func (w *connResponseWriter) Header() http.Header { return w.header }
func (w *connResponseWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote, w.status = true, code
	if code == 204 || code == 304 || (code >= 100 && code < 200) {
		w.noBody = true
	}
	if w.noBody {
		w.header.Del("Transfer-Encoding")
	} else {
		w.header.Del("Content-Length")
		w.header.Set("Transfer-Encoding", "chunked")
	}
	bw := bufio.NewWriter(w.conn)
	bw.WriteString("HTTP/1.1 " + itoa(code) + " " + http.StatusText(code) + "\r\n")
	w.header.Write(bw)
	bw.WriteString("\r\n")
	bw.Flush()
	w.chunked = bufio.NewWriter(w.conn)
}
func (w *connResponseWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(200)
	}
	if len(b) == 0 || w.noBody {
		return len(b), nil
	}
	w.chunked.WriteString(strconv.FormatInt(int64(len(b)), 16) + "\r\n")
	w.chunked.Write(b)
	w.chunked.WriteString("\r\n")
	return len(b), w.chunked.Flush()
}
func (w *connResponseWriter) finish() {
	if !w.wrote {
		w.WriteHeader(200)
	}
	if w.noBody {
		return
	}
	w.chunked.WriteString("0\r\n\r\n")
	w.chunked.Flush()
}

func itoa(n int) string { return strconv.Itoa(n) }

func (p *Proxy) dialTunnel(host string) (net.Conn, error) {
	if p.upstream == nil || p.direct(host) {
		return net.DialTimeout("tcp", p.dialAddr(host), 10*time.Second)
	}
	addr := p.upstream.Host
	if !strings.Contains(addr, ":") {
		addr += ":80"
	}
	c, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, err
	}
	req := "CONNECT " + host + " HTTP/1.1\r\nHost: " + host + "\r\n"
	if u := p.upstream.User; u != nil {
		pass, _ := u.Password()
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+pass)) + "\r\n"
	}
	c.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := c.Write([]byte(req + "\r\n")); err != nil {
		c.Close()
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		c.Close()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		c.Close()
		return nil, fmt.Errorf("el proxy corporativo respondió %s", resp.Status)
	}
	c.SetDeadline(time.Time{})
	if br.Buffered() > 0 { // bytes the proxy already sent from the destination
		return &bufferedConn{Conn: c, r: br}, nil
	}
	return c, nil
}

// dialAddr is where to connect for a destination "host:port": the loopback alias is this machine.
func (p *Proxy) dialAddr(addr string) string {
	if host, port, err := net.SplitHostPort(addr); err == nil && p.loopbackAlias != "" && host == p.loopbackAlias {
		return net.JoinHostPort("127.0.0.1", port)
	}
	return addr
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// direct says whether a host must go out without the corporate proxy: localhost, private IPs
// and the -upstream-bypass domains (e.g. internal environments the proxy does not route).
func (p *Proxy) direct(host string) bool {
	h := strings.ToLower(config.StripPort(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	for _, b := range p.bypass {
		b = strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(b)), "*"), ".")
		if b != "" && (h == b || strings.HasSuffix(h, "."+b)) {
			return true
		}
	}
	return false
}

func (p *Proxy) upstreamFor(r *http.Request) (*url.URL, error) {
	if p.direct(r.URL.Host) {
		return nil, nil
	}
	return p.upstream, nil
}

func isWebSocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func (p *Proxy) websocket(client net.Conn, clientBr *bufio.Reader, req *http.Request) {
	start := time.Now()
	target, mapped := p.MapURL(req.URL)
	e := &capture.Entry{
		Start: start, Method: req.Method, URL: req.URL.String(), Host: req.URL.Host, Path: req.URL.RequestURI(),
		ReqHeaders: req.Header.Clone(), ContentType: "websocket",
	}
	if mapped {
		e.MappedURL = target.String()
	}
	p.store.Add(e)
	fail := func(err error) {
		p.store.Update(e, func() { e.Error, e.Done, e.DurationMs = err.Error(), true, time.Since(start).Milliseconds() })
		client.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		log.Printf("✗ WS %s -> %v", req.URL, err)
	}

	addr := target.Host
	if target.Port() == "" {
		if target.Scheme == "https" || target.Scheme == "wss" {
			addr += ":443"
		} else {
			addr += ":80"
		}
	}
	raw, err := p.dialTunnel(addr)
	if err != nil {
		fail(err)
		return
	}
	var up net.Conn = raw
	if target.Scheme == "https" || target.Scheme == "wss" {
		tc := tls.Client(raw, &tls.Config{ServerName: target.Hostname(), InsecureSkipVerify: p.insecure, NextProtos: []string{"http/1.1"}})
		if err := tc.Handshake(); err != nil {
			raw.Close()
			fail(err)
			return
		}
		up = tc
	}
	defer up.Close()

	out := req.Clone(req.Context())
	out.URL = &url.URL{Scheme: "http", Host: target.Host, Path: target.Path, RawPath: target.RawPath, RawQuery: target.RawQuery}
	out.Host = target.Host
	out.RequestURI = ""
	out.Header.Del("Proxy-Connection")
	if err := out.Write(up); err != nil {
		fail(err)
		return
	}
	upBr := bufio.NewReader(up)
	resp, err := http.ReadResponse(upBr, out)
	if err != nil {
		fail(err)
		return
	}
	var head strings.Builder
	head.WriteString("HTTP/1.1 " + resp.Status + "\r\n")
	resp.Header.Write(&head)
	head.WriteString("\r\n")
	client.Write([]byte(head.String()))
	p.store.Update(e, func() {
		e.Status, e.StatusText, e.RespHeaders = resp.StatusCode, http.StatusText(resp.StatusCode), resp.Header.Clone()
		e.DurationMs = time.Since(start).Milliseconds()
	})
	if resp.StatusCode != http.StatusSwitchingProtocols {
		n, _ := io.Copy(client, resp.Body)
		p.store.Update(e, func() { e.Done, e.RespSize, e.DurationMs = true, n, time.Since(start).Milliseconds() })
		return
	}
	log.Printf("⇄ WS %s [101]", req.URL)
	sent := make(chan int64, 1)
	go func() {
		n, _ := io.Copy(up, clientBr)
		up.Close()
		sent <- n
	}()
	recv, _ := io.Copy(client, upBr)
	client.Close()
	n := <-sent
	p.store.Update(e, func() { e.Done, e.ReqSize, e.RespSize, e.DurationMs = true, n, recv, time.Since(start).Milliseconds() })
}
