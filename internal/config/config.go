package config

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

type Rule struct {
	From     string `json:"from"` // e.g. "https://api.example.com/v1/*"
	To       string `json:"to"`   // e.g. "http://localhost:8080/v1/*" or "file:///mocks/*"
	Disabled bool   `json:"disabled,omitempty"`
	// Operation is the exact GraphQL operation name the rule is limited to; empty matches any request.
	Operation string `json:"operation,omitempty"`
}

type Config struct {
	All     bool     `json:"all"`
	Filter  []string `json:"filter"`            // with All=false: only these hosts; accepts "*.example.com"
	Exclude []string `json:"exclude,omitempty"` // never decrypted (they pass as a tunnel)
	Rules   []Rule   `json:"rules"`
}

// rawConfig is the file as written on disk; "all" is a pointer so "absent" is distinguishable from false.
type rawConfig struct {
	All     *bool    `json:"all"`
	Filter  []string `json:"filter"`
	Exclude []string `json:"exclude"`
	Rules   []Rule   `json:"rules"`
}

// Parse turns the config file bytes into a Config. An explicit "all" wins; without it, everything is
// intercepted only when the filter is empty. A "*" entry in the filter always forces All.
func Parse(b []byte) (Config, error) {
	var raw rawConfig
	if err := json.Unmarshal(b, &raw); err != nil {
		return Config{}, err
	}
	c := Config{Exclude: raw.Exclude, Rules: raw.Rules}
	star := false
	for _, f := range raw.Filter {
		if strings.TrimSpace(f) == "*" {
			star = true
		} else {
			c.Filter = append(c.Filter, f)
		}
	}
	switch {
	case star:
		c.All = true
	case raw.All != nil:
		c.All = *raw.All
	default:
		c.All = len(c.Filter) == 0
	}
	return c, nil
}

// Load reads the config file; when it does not exist it creates one that intercepts every site.
func Load(p string) (Config, error) {
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		c := Config{All: true, Filter: []string{}, Rules: []Rule{}}
		if err := Save(p, c); err != nil {
			return Config{}, fmt.Errorf("no pude crear %s: %w", p, err)
		}
		log.Printf("%s no existía: lo creé interceptando todos los sitios.", p)
		return c, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("no pude leer %s: %w", p, err)
	}
	c, err := Parse(b)
	if err != nil {
		return Config{}, fmt.Errorf("config inválida: %w", err)
	}
	return c, nil
}

// Save writes the file atomically (temp file + rename).
func Save(path string, cfg Config) error {
	if cfg.Rules == nil {
		cfg.Rules = []Rule{}
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rules-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	return os.Rename(tmp.Name(), path)
}

// StripPort removes the port from "host:port" (and the brackets of an IPv6 literal).
func StripPort(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

func hostMatches(pattern, host string) bool {
	host = strings.ToLower(StripPort(host))
	pattern = strings.ToLower(pattern)
	if strings.HasPrefix(pattern, "*.") {
		base := pattern[2:]
		return host == base || strings.HasSuffix(host, "."+base)
	}
	return host == pattern
}

// Intercepts: exclusions win; with All everything is intercepted; otherwise only the hosts in the filter.
func (c Config) Intercepts(host string) bool {
	for _, x := range c.Exclude {
		if hostMatches(x, host) {
			return false
		}
	}
	if c.All {
		return true
	}
	for _, f := range c.Filter {
		if hostMatches(f, host) {
			return true
		}
	}
	return false
}

// MapURL applies the first enabled rule that matches. A trailing "*" in From captures the rest of the path.
// ops are the names of the GraphQL operations of the request (nil if it is not GraphQL).
func (c Config) MapURL(u *url.URL, ops []string) (*url.URL, bool) {
	nu, i := MatchRules(c.Rules, u, ops)
	return nu, i >= 0
}

// onlyOperation requires every operation to be the wanted one, so a single mock never answers a mixed batch.
func onlyOperation(want string, ops []string) bool {
	for _, op := range ops {
		if op != want {
			return false
		}
	}
	return len(ops) > 0
}

// localPath appends the rest of the request path to the base folder of a "file://.../*" rule.
// The rest is decoded first and then cleaned as absolute, so ".." (also as %2e%2e) never leaves base.
func localPath(base string, u *url.URL, prefix string) string {
	rest, ok := strings.CutPrefix(u.Scheme+"://"+u.Host+u.EscapedPath(), prefix)
	if !ok {
		rest = ""
	}
	if dec, err := url.PathUnescape(rest); err == nil {
		rest = dec
	}
	return strings.TrimSuffix(base, "/") + path.Clean("/"+filepath.ToSlash(rest))
}

func MatchRules(rules []Rule, u *url.URL, ops []string) (*url.URL, int) {
	full := u.Scheme + "://" + u.Host + u.RequestURI()
	for i, r := range rules {
		if r.Disabled || r.Operation != "" && !onlyOperation(r.Operation, ops) {
			continue
		}
		prefix, wildcard := strings.CutSuffix(r.From, "*")
		if wildcard {
			if !strings.HasPrefix(full, prefix) {
				continue
			}
		} else if full != r.From && u.Scheme+"://"+u.Host+u.Path != r.From {
			continue
		}
		if file, ok := strings.CutPrefix(r.To, "file://"); ok {
			// rules.json is not validated on load: a relative path would let the request pick any file.
			if !strings.HasPrefix(file, "/") {
				log.Printf("regla inválida %q: file:// necesita una ruta absoluta", r.To)
				continue
			}
			if base, star := strings.CutSuffix(file, "*"); star {
				file = localPath(base, u, prefix)
			}
			return &url.URL{Scheme: "file", Path: file}, i
		}
		var target string
		if wildcard {
			target = strings.TrimSuffix(r.To, "*") + strings.TrimPrefix(full, prefix)
		} else {
			target = r.To
			if u.RawQuery != "" && !strings.Contains(r.To, "?") {
				target += "?" + u.RawQuery
			}
		}
		nu, err := url.Parse(target)
		if err != nil {
			log.Printf("regla inválida %q: %v", r.To, err)
			continue
		}
		return nu, i
	}
	return u, -1
}
