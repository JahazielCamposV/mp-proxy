// mapproxy: local HTTP/HTTPS debugging proxy with per-site interception, route mapping and a web inspector.
//
//	./mapproxy -chrome -open https://www.example.com/
//
// See README.md.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/JahazielCamposV/mp-proxy/internal/browser"
	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
	"github.com/JahazielCamposV/mp-proxy/internal/inspector"
	"github.com/JahazielCamposV/mp-proxy/internal/proxy"
)

// validateFlags checks the numeric flags and parses -upstream-proxy (nil when empty). Only http proxies are
// supported: dialTunnel speaks plain HTTP CONNECT to the upstream.
func validateFlags(maxEntries, bodyMB int, upstreamProxy string) (*url.URL, error) {
	if maxEntries < 1 {
		return nil, fmt.Errorf("-max debe ser al menos 1 (recibí %d)", maxEntries)
	}
	if bodyMB < 0 {
		return nil, fmt.Errorf("-body-mb no puede ser negativo (recibí %d)", bodyMB)
	}
	if upstreamProxy == "" {
		return nil, nil
	}
	u, err := url.Parse(upstreamProxy)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("-upstream-proxy inválido: %q", upstreamProxy)
	}
	if u.Scheme != "http" {
		return nil, fmt.Errorf("-upstream-proxy solo soporta http:// (recibí %q)", upstreamProxy)
	}
	return u, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8888", "dirección del proxy")
	uiAddr := flag.String("ui", "127.0.0.1:8889", "dirección del inspector web")
	cfgPath := flag.String("config", "rules.json", "archivo de reglas")
	chrome := flag.Bool("chrome", false, "abrir un Chrome aislado que confía solo en esta CA y usa este proxy")
	openURL := flag.String("open", "", "URL a abrir en el Chrome aislado")
	maxEntries := flag.Int("max", 5000, "peticiones que se guardan en memoria")
	bodyMB := flag.Int("body-mb", 5, "MB máximos que se guardan por body")
	upstreamProxy := flag.String("upstream-proxy", "", "proxy corporativo por el que debe salir el tráfico, ej. http://proxy.empresa.com:8080")
	bypass := flag.String("upstream-bypass", "", "dominios que salen directo, sin el proxy corporativo, separados por coma (ej. intranet.example,qa.example.com)")
	insecure := flag.Bool("insecure-upstream", false, "aceptar certificados inválidos o autofirmados de los servidores interceptados (QA/dev)")
	flag.Parse()

	upstreamURL, err := validateFlags(*maxEntries, *bodyMB, *upstreamProxy)
	if err != nil {
		log.Fatal(err)
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	authority, err := ca.Open("mapproxy-ca.crt", "mapproxy-ca.key", ca.Constraints(cfg.All, cfg.Filter))
	if err != nil {
		log.Fatal(err)
	}

	uiURL := "http://" + *uiAddr + "/"
	store := capture.NewStore(*maxEntries)
	opts := proxy.Options{
		ConfigPath: *cfgPath, Config: cfg, CA: authority, Store: store,
		BodyLimit: *bodyMB << 20, UIURL: uiURL, Addr: *addr, Insecure: *insecure,
	}
	if upstreamURL != nil {
		opts.Upstream = upstreamURL
		if *bypass != "" {
			opts.Bypass = strings.Split(*bypass, ",")
		}
		log.Printf("saliendo a través del proxy corporativo %s (directo: localhost, IPs privadas %v)", upstreamURL.Redacted(), opts.Bypass)
	}
	if *insecure {
		log.Printf("AVISO: -insecure-upstream activo, no se validan los certificados de los servidores interceptados")
	}
	p := proxy.New(opts)

	uiLn, err := net.Listen("tcp", *uiAddr)
	if err != nil {
		log.Fatalf("inspector: %v", err)
	}
	go func() { log.Fatal(http.Serve(uiLn, inspector.New(p, store))) }()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("proxy: %v", err)
	}
	if cfg.All {
		log.Printf("proxy en %s | interceptando TODOS los sitios (excluidos: %v) | reglas: %d", ln.Addr(), cfg.Exclude, len(cfg.Rules))
	} else {
		log.Printf("proxy en %s | sitios: %v (excluidos: %v) | reglas: %d", ln.Addr(), cfg.Filter, cfg.Exclude, len(cfg.Rules))
	}
	log.Printf("inspector en %s", uiURL)

	if *chrome {
		go browser.Launch(ln.Addr().(*net.TCPAddr).Port, authority.Cert(), uiURL, *openURL)
	}
	log.Fatal(http.Serve(ln, p))
}
