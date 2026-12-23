package inspector

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

type rulesPayload struct {
	Rules []config.Rule `json:"rules"`
	URL   string        `json:"url,omitempty"`
	// Operation is only used by /api/rules/test: the GraphQL operation name to probe with.
	Operation string `json:"operation,omitempty"`
}

func (s *server) registerRuleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rules", func(w http.ResponseWriter, r *http.Request) {
		sc := s.b.Sites()
		writeJSON(w, map[string]any{"all": sc.All, "filter": sc.Filter, "exclude": sc.Exclude, "rules": s.b.Rules(), "configPath": s.b.ConfigPath(), "proxyAddr": s.b.Addr()})
	})

	mux.HandleFunc("PUT /api/rules", func(w http.ResponseWriter, r *http.Request) {
		var in rulesPayload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			http.Error(w, "JSON inválido", http.StatusBadRequest)
			return
		}
		if in.Rules == nil {
			in.Rules = []config.Rule{}
		}
		if errs, ok := s.b.ValidateRules(in.Rules); !ok {
			writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]any{"errors": errs})
			return
		}
		if err := s.b.SetRules(in.Rules); err != nil {
			// The rules are already active in memory; only saving failed.
			writeJSON(w, map[string]any{"rules": s.b.Rules(), "saveError": err.Error()})
			return
		}
		s.store.Broadcast(map[string]any{"t": "rules", "count": len(in.Rules)})
		writeJSON(w, map[string]any{"rules": s.b.Rules()})
	})

	mux.HandleFunc("PUT /api/filter", func(w http.ResponseWriter, r *http.Request) {
		var in config.Sites
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			http.Error(w, "JSON inválido", http.StatusBadRequest)
			return
		}
		out, err := s.b.SetSites(in)
		if out.Filter == nil && err != nil {
			writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		resp := map[string]any{"all": out.All, "filter": out.Filter, "exclude": out.Exclude}
		if err != nil {
			resp["saveError"] = err.Error()
		}
		s.store.Broadcast(map[string]any{"t": "rules"})
		writeJSON(w, resp)
	})

	mux.HandleFunc("POST /api/rules/test", func(w http.ResponseWriter, r *http.Request) {
		var in rulesPayload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			http.Error(w, "JSON inválido", http.StatusBadRequest)
			return
		}
		u, err := url.Parse(strings.TrimSpace(in.URL))
		if err != nil || u.Host == "" {
			writeJSON(w, map[string]any{"error": "URL inválida"})
			return
		}
		u.Host = strings.TrimSuffix(strings.TrimSuffix(u.Host, ":443"), ":80")
		if !s.b.Intercepts(u.Host) {
			writeJSON(w, map[string]any{"rule": -1, "note": "Ese host no está en el filtro: pasaría directo, sin interceptar."})
			return
		}
		var ops []string
		if op := strings.TrimSpace(in.Operation); op != "" {
			ops = []string{op}
		}
		target, i := config.MatchRules(in.Rules, u, ops)
		if i < 0 {
			writeJSON(w, map[string]any{"rule": -1, "note": "Ninguna regla activa coincide: iría al servidor original."})
			return
		}
		writeJSON(w, map[string]any{"rule": i, "target": target.String()})
	})
}

// guardLocal stops another web page open in your browser from changing the rules
// (CSRF) and an external domain from pointing at this port (DNS rebinding).
func guardLocal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(r.Host)
		if h := config.StripPort(host); h != "127.0.0.1" && h != "localhost" && h != "::1" && h != "[::1]" {
			http.Error(w, "host no permitido", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "origen no permitido", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
