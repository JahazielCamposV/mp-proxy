package inspector

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

// Backend is what the inspector needs from the proxy.
type Backend interface {
	Intercepts(host string) bool
	Sites() config.Sites
	SetSites(config.Sites) (config.Sites, error)
	Rules() []config.Rule
	SetRules([]config.Rule) error
	ValidateRules([]config.Rule) ([]string, bool)
	// Replay runs a request through the proxy path and returns the id of the captured row and the status.
	Replay(req *http.Request, of int64, applyRules bool) (id int64, status int)
	Addr() string
	ConfigPath() string
	BodyLimit() int
}

type server struct {
	b     Backend
	store *capture.Store
}

// New returns the inspector: the web UI and its API, only reachable from the local machine.
func New(b Backend, store *capture.Store) http.Handler {
	s := &server{b: b, store: store}
	mux := http.NewServeMux()
	registerWeb(mux)

	mux.HandleFunc("GET /api/entries/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		e, ok := s.store.Get(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, e)
	})

	mux.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			writeJSON(w, []int64{})
			return
		}
		writeJSON(w, s.store.Search(q))
	})

	mux.HandleFunc("POST /api/clear", func(w http.ResponseWriter, r *http.Request) {
		s.store.Clear()
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming no soportado", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		ch := s.store.Subscribe()
		defer s.store.Unsubscribe(ch)

		snap, _ := json.Marshal(map[string]any{"t": "reset", "list": s.store.Summaries()})
		w.Write([]byte("data: "))
		w.Write(snap)
		w.Write([]byte("\n\n"))
		fl.Flush()

		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case msg := <-ch:
				w.Write([]byte("data: "))
				w.Write(msg)
				w.Write([]byte("\n\n"))
				fl.Flush()
			case <-ping.C:
				w.Write([]byte(": ping\n\n"))
				fl.Flush()
			}
		}
	})

	mux.HandleFunc("GET /api/har", func(w http.ResponseWriter, r *http.Request) {
		var ids map[int64]bool
		if raw := r.URL.Query().Get("ids"); raw != "" {
			ids = map[int64]bool{}
			for _, s := range strings.Split(raw, ",") {
				if id, err := strconv.ParseInt(s, 10, 64); err == nil {
					ids[id] = true
				}
			}
		}
		name := "mapproxy-" + time.Now().Format("20060102-150405") + ".har"
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		json.NewEncoder(w).Encode(capture.BuildHAR(s.store.All(ids)))
	})

	s.registerRuleRoutes(mux)
	s.registerReplayRoutes(mux)
	return guardLocal(mux)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
