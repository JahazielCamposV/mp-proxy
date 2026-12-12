package inspector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type replayIn struct {
	Method     string      `json:"method"`
	URL        string      `json:"url"`
	Headers    http.Header `json:"headers"`
	Body       string      `json:"body"`
	ReplayOf   int64       `json:"replayOf"`
	ApplyRules bool        `json:"applyRules"`
}

// registerReplayRoutes: the inspector sends a request (edited or new) and the proxy runs it
// through the same path as the browser traffic, so it is captured as one more row.
func (s *server) registerReplayRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/replay", func(w http.ResponseWriter, r *http.Request) {
		var in replayIn
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(s.b.BodyLimit())+(1<<20))).Decode(&in); err != nil {
			http.Error(w, "JSON inválido", http.StatusBadRequest)
			return
		}
		in.Method = strings.ToUpper(strings.TrimSpace(in.Method))
		if in.Method == "" {
			in.Method = http.MethodGet
		}
		u, err := url.Parse(strings.TrimSpace(in.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]string{"error": "La URL debe ser completa, ej. https://qa.sitio.com/graphql"})
			return
		}
		if !s.b.Intercepts(u.Host) {
			writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]string{"error": u.Hostname() + " no se está interceptando (está excluido o fuera de Sitios)."})
			return
		}
		if in.ReplayOf == 0 {
			in.ReplayOf = -1
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		var body *strings.Reader
		if in.Body != "" {
			body = strings.NewReader(in.Body)
		}
		var req *http.Request
		if body != nil {
			req, err = http.NewRequestWithContext(ctx, in.Method, u.String(), body)
		} else {
			req, err = http.NewRequestWithContext(ctx, in.Method, u.String(), nil)
		}
		if err != nil {
			writeJSONStatus(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		for k, vv := range in.Headers {
			ck := http.CanonicalHeaderKey(strings.TrimSpace(k))
			if ck == "" || ck == "Host" || ck == "Content-Length" {
				continue
			}
			for _, v := range vv {
				req.Header.Add(ck, v)
			}
		}

		id, status := s.b.Replay(req, in.ReplayOf, in.ApplyRules)
		writeJSON(w, map[string]any{"id": id, "status": status})
	})
}
