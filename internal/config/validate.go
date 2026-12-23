package config

import (
	"fmt"
	"net/url"
	"strings"
)

// ValidateRules returns one message per rule ("" if it is fine). intercepts says whether a host is intercepted.
func ValidateRules(rules []Rule, intercepts func(host string) bool) ([]string, bool) {
	errs := make([]string, len(rules))
	ok := true
	for i, r := range rules {
		if msg := ValidateRule(r, intercepts); msg != "" {
			errs[i], ok = msg, false
		}
	}
	return errs, ok
}

// ValidateRule returns the reason a rule is not acceptable ("" if it is fine).
func ValidateRule(r Rule, intercepts func(host string) bool) string {
	from, to := strings.TrimSpace(r.From), strings.TrimSpace(r.To)
	if from == "" || to == "" {
		return "Falta el origen o el destino."
	}
	if strings.Contains(strings.TrimSuffix(from, "*"), "*") {
		return "El * solo puede ir al final del origen."
	}
	if strings.Contains(strings.TrimSuffix(to, "*"), "*") {
		return "El * solo puede ir al final del destino."
	}
	if strings.HasSuffix(to, "*") && !strings.HasSuffix(from, "*") {
		return "El destino termina en * pero el origen no."
	}
	fu, err := url.Parse(strings.TrimSuffix(from, "*"))
	if err != nil || (fu.Scheme != "http" && fu.Scheme != "https") || fu.Host == "" {
		return "El origen debe ser una URL completa, ej. https://www.sitio.com/api/*"
	}
	if strings.HasSuffix(from, "*") && fu.Path == "" {
		return "Un origen con * debe llevar una / después del host, ej. https://www.sitio.com/*"
	}
	if !intercepts(fu.Host) {
		return fmt.Sprintf("%s no se está interceptando (revisa Sitios y exclusiones arriba), así que la regla nunca se aplicaría.", fu.Hostname())
	}
	if file, ok := strings.CutPrefix(to, "file://"); ok {
		if !strings.HasPrefix(file, "/") {
			return "El destino file:// necesita una ruta absoluta, ej. file:///ruta/mock.json"
		}
		if strings.HasSuffix(file, "*") && !strings.HasSuffix(file, "/*") {
			return "Un destino file:// con * debe terminar en /*, ej. file:///ruta/mocks/*"
		}
		return ""
	}
	tu, err := url.Parse(strings.TrimSuffix(to, "*"))
	if err != nil || (tu.Scheme != "http" && tu.Scheme != "https") || tu.Host == "" {
		return "El destino debe ser una URL completa (ej. http://localhost:8080/api/*) o un archivo (ej. file:///ruta/mock.json)"
	}
	return ""
}
