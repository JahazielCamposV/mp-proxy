package config

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

var hostRe = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]*[a-z0-9])?)(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// normalizeSite accepts "qa.sitio.com", "*.sitio.com" or a pasted URL ("https://qa.sitio.com/path").
// An IP is not a valid site: the CA name constraints are DNS names. normalizeExclusion also accepts IPs.
func normalizeSite(in string) (string, error)      { return normalizeHost(in, false) }
func normalizeExclusion(in string) (string, error) { return normalizeHost(in, true) }

func normalizeHost(in string, allowIP bool) (string, error) {
	s := strings.ToLower(strings.TrimSpace(in))
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("%q no es un dominio válido", in)
		}
		s = u.Host
	}
	s = strings.TrimSuffix(StripPort(strings.Trim(s, "/")), ".")
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		if !allowIP {
			return "", fmt.Errorf("%q es una IP: usa el nombre del host", in)
		}
		return ip.String(), nil
	}
	if !hostRe.MatchString(s) {
		return "", fmt.Errorf("%q no es un dominio válido (ej. qa.sitio.com o *.sitio.com)", in)
	}
	return s, nil
}

// Sites is the part of the config that decides what is intercepted.
type Sites struct {
	All     bool     `json:"all"`
	Filter  []string `json:"filter"`
	Exclude []string `json:"exclude"`
}

func cleanSites(in []string, normalize func(string) (string, error)) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range in {
		s, err := normalize(x)
		if err != nil {
			return nil, err
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// CleanFilter normalizes and deduplicates the sites of the intercept filter (IPs are rejected).
func CleanFilter(in []string) ([]string, error) { return cleanSites(in, normalizeSite) }

// CleanExclude normalizes and deduplicates the exclusions (IPs are accepted).
func CleanExclude(in []string) ([]string, error) { return cleanSites(in, normalizeExclusion) }
