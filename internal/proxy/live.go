package proxy

import (
	"log"
	"net/url"
	"strings"

	"github.com/JahazielCamposV/mp-proxy/internal/ca"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// Intercepts reports whether the host is decrypted under the current config.
func (p *Proxy) Intercepts(host string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.Intercepts(host)
}

// MapURL applies the current rules (they can change at any time from the inspector).
func (p *Proxy) MapURL(u *url.URL, ops []string) (*url.URL, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.MapURL(u, ops)
}

// Sites returns a copy of what is intercepted.
func (p *Proxy) Sites() config.Sites {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return config.Sites{All: p.cfg.All, Filter: append([]string{}, p.cfg.Filter...), Exclude: append([]string{}, p.cfg.Exclude...)}
}

// Rules returns a copy of the mapping rules.
func (p *Proxy) Rules() []config.Rule {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]config.Rule{}, p.cfg.Rules...)
}

// SetSites changes live what is intercepted; it reissues the CA (same key) only when the scope changes.
// cfgMu keeps a single writer: the CA, the in-memory config and the saved file never interleave between changes.
// On a save error the change stays applied and the cleaned sites come back with the error.
func (p *Proxy) SetSites(in config.Sites) (config.Sites, error) {
	filter, err := config.CleanFilter(in.Filter)
	if err != nil {
		return config.Sites{}, err
	}
	exclude, err := config.CleanExclude(in.Exclude)
	if err != nil {
		return config.Sites{}, err
	}
	p.cfgMu.Lock()
	defer p.cfgMu.Unlock()
	if err := p.ca.Restrict(ca.Constraints(in.All, filter)); err != nil {
		return config.Sites{}, err
	}
	p.mu.Lock()
	p.cfg.All, p.cfg.Filter, p.cfg.Exclude = in.All, filter, exclude
	next := config.Config{All: in.All, Filter: filter, Exclude: exclude, Rules: append([]config.Rule{}, p.cfg.Rules...)}
	p.mu.Unlock()
	log.Printf("sitios: todos=%v lista=%v excluidos=%v", in.All, filter, exclude)
	return config.Sites{All: in.All, Filter: filter, Exclude: exclude}, config.Save(p.cfgPath, next)
}

// ValidateRules checks the rules against the sites that are currently intercepted.
func (p *Proxy) ValidateRules(rules []config.Rule) ([]string, bool) {
	return config.ValidateRules(rules, p.Intercepts)
}

// SetRules replaces the mapping rules and saves the config; the rules stay applied if saving fails.
func (p *Proxy) SetRules(rules []config.Rule) error {
	for i := range rules {
		rules[i].From = strings.TrimSpace(rules[i].From)
		rules[i].To = strings.TrimSpace(rules[i].To)
		rules[i].Operation = strings.TrimSpace(rules[i].Operation)
	}
	p.cfgMu.Lock()
	defer p.cfgMu.Unlock()
	p.mu.Lock()
	p.cfg.Rules = rules
	cfg := config.Config{All: p.cfg.All, Filter: append([]string{}, p.cfg.Filter...), Exclude: append([]string{}, p.cfg.Exclude...), Rules: rules}
	p.mu.Unlock()
	return config.Save(p.cfgPath, cfg)
}
